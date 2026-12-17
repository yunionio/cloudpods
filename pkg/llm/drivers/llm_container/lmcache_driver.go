package llm_container

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/lmcache"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
)

func init() {
	models.RegisterLLMContainerDriver(newLMCache())
}

type lmcacheDriver struct {
	baseDriver
}

func newLMCache() models.ILLMContainerDriver {
	return &lmcacheDriver{baseDriver: newBaseDriver(api.LLM_CONTAINER_LMCACHE)}
}

func (d *lmcacheDriver) GetSpec(sku *models.SLLMSku) interface{} {
	return nil
}

func (d *lmcacheDriver) GetEffectiveSpec(llm *models.SLLM, sku *models.SLLMSku) interface{} {
	return nil
}

func cacheRole(llm *models.SLLM) string {
	if llm == nil {
		return ""
	}
	return llm.CacheRole()
}

func (d *lmcacheDriver) ValidateLLMCreateData(ctx context.Context, userCred mcclient.TokenCredential, sku *models.SLLMSku, input *api.LLMCreateInput) (*api.LLMCreateInput, error) {
	if input == nil {
		return nil, httperrors.NewInputParameterError("lmcache create input is empty")
	}
	ownerId := strings.TrimSpace(input.OwnerId)
	if ownerId == "" {
		ownerId = strings.TrimSpace(input.LLMDeploymentId)
	}
	if ownerId == "" {
		return nil, httperrors.NewInputParameterError("lmcache instance requires a cache service owner")
	}
	obj, err := models.GetLLMCacheServiceManager().FetchById(ownerId)
	if err != nil {
		return nil, httperrors.NewInputParameterError("lmcache instance requires a cache service")
	}
	svc, ok := obj.(*models.SLLMCacheService)
	if !ok {
		return nil, httperrors.NewInputParameterError("lmcache instance requires a cache service")
	}
	// A cache pod may only be attached by a caller that can see its service;
	// otherwise cross-project ids would leak into another tenant's instance list.
	if err := db.IsObjectRbacAllowed(ctx, svc, userCred, policy.PolicyActionGet); err != nil {
		return nil, err
	}
	role := ""
	if input.LLMSpec != nil && input.LLMSpec.LMCache != nil {
		role = strings.ToLower(strings.TrimSpace(input.LLMSpec.LMCache.Role))
	}
	if !api.IsLLMCacheInstanceRole(role) {
		return nil, httperrors.NewInputParameterError("lmcache role must be server or coordinator")
	}
	if role == api.LLM_CACHE_INSTANCE_ROLE_SERVER && strings.TrimSpace(input.PreferHost) == "" {
		return nil, httperrors.NewInputParameterError("lmcache server requires a host")
	}
	return input, nil
}

func (d *lmcacheDriver) PodProfile(llm *models.SLLM, sku *models.SLLMSku) models.PodProfile {
	profile := models.PodProfile{
		SkipModelMount: true,
		SkipGPU:        true,
	}
	if cacheRole(llm) == api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR {
		profile.HostIPC = false
		profile.VcpuCount = 1
		profile.VmemSizeMB = 2048
		profile.Ports = []int{api.LLM_CACHE_COORDINATOR_PORT}
		return profile
	}
	profile.HostIPC = true
	profile.VcpuCount = api.LLM_CACHE_DEFAULT_CPU
	profile.VmemSizeMB = api.LLM_CACHE_DEFAULT_MEMORY_MB + api.LLM_CACHE_CONTAINER_OVERHEAD_MB
	svc := cacheServiceOf(llm)
	if svc != nil {
		// The cache capacity is the L1 size; keep the service config
		// authoritative so a recreate picks up the current value even if the
		// internal SKU was created earlier.
		if mem := svc.Memory; mem > 0 {
			profile.VmemSizeMB = mem + api.LLM_CACHE_CONTAINER_OVERHEAD_MB
		}
	}
	if sku != nil && sku.Cpu > 0 {
		profile.VcpuCount = sku.Cpu
	}
	profile.Ports = []int{api.LLM_CACHE_ZMQ_PORT, api.LLM_CACHE_METRICS_PORT}
	if svc != nil && svc.EnableP2P {
		profile.Ports = append(profile.Ports, api.LLM_CACHE_P2P_PORT)
	}
	return profile
}

func cacheServiceOf(llm *models.SLLM) *models.SLLMCacheService {
	if llm == nil || !llm.IsCacheOwner() {
		return nil
	}
	_, ownerId := llm.EffectiveOwner()
	obj, err := models.GetLLMCacheServiceManager().FetchById(ownerId)
	if err != nil {
		return nil
	}
	svc, _ := obj.(*models.SLLMCacheService)
	return svc
}

func (d *lmcacheDriver) GetContainerSpecs(ctx context.Context, llm *models.SLLM, image *models.SLLMImage, sku *models.SLLMSku, props []string, devices []computeapi.SIsolatedDevice, diskId string) ([]*computeapi.PodContainerCreateInput, error) {
	svc := cacheServiceOf(llm)
	role := cacheRole(llm)
	var spec computeapi.ContainerSpec
	name := "lmcache-server"
	switch role {
	case api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR:
		name = "lmcache-coordinator"
		spec = BuildLMCacheCoordinatorContainerSpec(image, lmcache.CoordinatorCmd{Port: api.LLM_CACHE_COORDINATOR_PORT})
	default:
		cmd := lmcache.ServerCmd{
			ZmqPort:     api.LLM_CACHE_ZMQ_PORT,
			MetricsPort: api.LLM_CACHE_METRICS_PORT,
			MaxWorkers:  api.LLM_CACHE_DEFAULT_MAX_WORKERS,
		}
		if svc != nil {
			cmd.MemoryMB = svc.Memory
			cmd.ChunkSize = svc.ChunkSize
			cmd.EvictionPolicy = svc.EvictionPolicy
			cmd.EvictionTriggerWatermark = svc.EvictionTriggerWatermark
			cmd.EvictionRatio = svc.EvictionRatio
			cmd.IsolatedIPC = svc.IsolatedIPC
			if svc.EnableP2P {
				if coord := models.FindRunningCacheCoordinator(svc.Id); coord != nil && coord.Ip != "" {
					cmd.CoordinatorURL = fmt.Sprintf("http://%s", net.JoinHostPort(coord.Ip, strconv.Itoa(api.LLM_CACHE_COORDINATOR_PORT)))
				}
			}
		}
		spec = BuildLMCacheServerContainerSpec(image, cmd)
	}
	return []*computeapi.PodContainerCreateInput{{
		Name:          name,
		ContainerSpec: spec,
	}}, nil
}

func (d *lmcacheDriver) GetLLMAccessUrlInfo(ctx context.Context, userCred mcclient.TokenCredential, llm *models.SLLM, input *models.LLMAccessInfoInput) (*api.LLMAccessUrlInfo, error) {
	port := api.LLM_CACHE_METRICS_PORT
	if cacheRole(llm) == api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR {
		port = api.LLM_CACHE_COORDINATOR_PORT
	}
	return models.GetLLMAccessUrlInfo(ctx, userCred, llm, input, "http", port)
}

// StartLLM records the P2P advertise command once the server has an IP.
func (d *lmcacheDriver) StartLLM(ctx context.Context, userCred mcclient.TokenCredential, llm *models.SLLM) error {
	if cacheRole(llm) != api.LLM_CACHE_INSTANCE_ROLE_SERVER {
		return nil
	}
	if err := advertiseCacheServerP2P(ctx, userCred, llm); err != nil {
		log.Warningf("lmcache %s advertise p2p: %v", llm.Id, err)
	}
	svc := cacheServiceOf(llm)
	if svc == nil {
		return nil
	}
	if err := models.ProbeCacheServiceVersion(ctx, userCred, svc); err != nil {
		log.Warningf("lmcache %s probe version: %v", llm.Id, err)
	}
	return nil
}

func advertiseCacheServerP2P(ctx context.Context, userCred mcclient.TokenCredential, llm *models.SLLM) error {
	svc := cacheServiceOf(llm)
	if svc == nil || !svc.EnableP2P || llm == nil || strings.TrimSpace(llm.CmpId) == "" {
		return nil
	}
	ip := strings.TrimSpace(llm.LLMIp)
	if ip == "" {
		server, err := llm.GetServer(ctx)
		if err != nil {
			return errors.Wrap(err, "get cache server")
		}
		if len(server.Nics) > 0 {
			ip = strings.TrimSpace(server.Nics[0].IpAddr)
		}
	}
	if ip == "" {
		return nil
	}
	coord := models.FindRunningCacheCoordinator(svc.Id)
	if coord == nil || strings.TrimSpace(coord.Ip) == "" {
		return nil
	}
	cmd := lmcache.ServerCmd{
		MemoryMB:                 svc.Memory,
		ChunkSize:                svc.ChunkSize,
		ZmqPort:                  api.LLM_CACHE_ZMQ_PORT,
		MetricsPort:              api.LLM_CACHE_METRICS_PORT,
		EvictionPolicy:           svc.EvictionPolicy,
		EvictionTriggerWatermark: svc.EvictionTriggerWatermark,
		EvictionRatio:            svc.EvictionRatio,
		MaxWorkers:               api.LLM_CACHE_DEFAULT_MAX_WORKERS,
		IsolatedIPC:              svc.IsolatedIPC,
		CoordinatorURL:           fmt.Sprintf("http://%s", net.JoinHostPort(coord.Ip, strconv.Itoa(api.LLM_CACHE_COORDINATOR_PORT))),
		CoordinatorAdvertiseIP:   ip,
		P2PAdvertiseURL:          fmt.Sprintf("http://%s", net.JoinHostPort(ip, strconv.Itoa(api.LLM_CACHE_P2P_PORT))),
	}
	s := auth.GetSession(ctx, userCred, "")
	_, err := compute.Servers.SetMetadata(s, llm.CmpId, jsonutils.Marshal(map[string]string{
		"lmcache_p2p_cmd": strings.Join(cmd.Args(), " "),
	}))
	return err
}
