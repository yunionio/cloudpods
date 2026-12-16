package models

import (
	"context"
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/appctx"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/sets"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/lockman"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// CacheServerEndpoint is a running cache server a inference pod can attach to.
type CacheServerEndpoint struct {
	Ip      string
	ZmqPort int
}

func cacheRoleOf(llm *SLLM) string {
	if llm == nil {
		return ""
	}
	return llm.CacheRole()
}

// cacheServerHost resolves the host of a cache pod from its container server.
// It is the only host source: there is no separate placement column.
func cacheServerHost(llm *SLLM) string {
	if llm == nil || strings.TrimSpace(llm.CmpId) == "" {
		return ""
	}
	return strings.TrimSpace(FetchLLMHostIdsByCmpIds(context.Background(), []string{llm.CmpId})[llm.CmpId])
}

func listCacheServiceLLMs(serviceId string) ([]SLLM, error) {
	q := GetLLMManager().Query().
		Equals("owner_kind", api.LLMOwnerKindCacheService).
		Equals("owner_id", serviceId)
	var rows []SLLM
	if err := db.FetchModelObjects(GetLLMManager(), q, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func cacheLLMDeleting(status string) bool {
	return IsLLMDeleting(status)
}

// IsLLMDeleting reports whether an instance is already being deleted.
func IsLLMDeleting(status string) bool {
	return status == api.LLM_STATUS_DELETING || status == api.LLM_STATUS_START_DELETE
}

// FindRunningCacheServerOnHost returns the running server endpoint on hostId.
func FindRunningCacheServerOnHost(cacheServiceId, hostId string) (*CacheServerEndpoint, error) {
	llm, err := FindRunningCacheServerLLMOnHost(cacheServiceId, hostId)
	if err != nil || llm == nil {
		return nil, err
	}
	return &CacheServerEndpoint{Ip: llm.LLMIp, ZmqPort: api.LLM_CACHE_ZMQ_PORT}, nil
}

// FindRunningCacheServerLLMOnHost returns the running server instance (not just
// its endpoint) so callers can resolve a reachable address and inspect config.
func FindRunningCacheServerLLMOnHost(cacheServiceId, hostId string) (*SLLM, error) {
	cacheServiceId = strings.TrimSpace(cacheServiceId)
	hostId = strings.TrimSpace(hostId)
	if cacheServiceId == "" || hostId == "" {
		return nil, nil
	}
	rows, err := listCacheServiceLLMs(cacheServiceId)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		llm := &rows[i]
		if cacheRoleOf(llm) != api.LLM_CACHE_INSTANCE_ROLE_SERVER || llm.Status != api.LLM_STATUS_RUNNING {
			continue
		}
		if cacheServerHost(llm) != hostId {
			continue
		}
		if strings.TrimSpace(llm.LLMIp) == "" {
			continue
		}
		return llm, nil
	}
	return nil, nil
}

// RequireRunningCacheServerOnHost verifies that the cache service has a
// running server on hostId before an engine pod is created there. Engine
// containers resolve --kv-transfer-config at build time from the cache server
// on their host, so a missing or still-starting server must fail the instance
// instead of silently producing an engine without a shared cache.
func RequireRunningCacheServerOnHost(cacheServiceId, hostId string) error {
	cacheServiceId = strings.TrimSpace(cacheServiceId)
	hostId = strings.TrimSpace(hostId)
	if cacheServiceId == "" {
		return nil
	}
	if hostId == "" {
		return errors.Errorf("cache service %s: engine placement host is unknown", cacheServiceId)
	}
	rows, err := listCacheServiceLLMs(cacheServiceId)
	if err != nil {
		return err
	}
	pending := 0
	for i := range rows {
		llm := &rows[i]
		if cacheRoleOf(llm) != api.LLM_CACHE_INSTANCE_ROLE_SERVER || IsLLMDeleting(llm.Status) {
			continue
		}
		host := cacheServerHost(llm)
		if host == "" {
			pending++
			continue
		}
		if host != hostId {
			continue
		}
		if llm.Status == api.LLM_STATUS_RUNNING {
			return nil
		}
		return errors.Errorf("cache service %s server on host %s is %s; wait for it to become running",
			cacheServiceId, hostId, llm.Status)
	}
	if pending > 0 {
		return errors.Errorf("cache service %s has %d cache server pod(s) still starting and none placed on host %s yet; retry once they are running",
			cacheServiceId, pending, hostId)
	}
	return errors.Errorf("cache service %s has no server on host %s; add the host to the cache service prefer_hosts and wait for its server to become running",
		cacheServiceId, hostId)
}

// CacheServerAttachWaitTimeout bounds how long an engine create waits for the
// cache server on its planned host to become running.
const CacheServerAttachWaitTimeout = 5 * time.Minute

// EnsureCacheServersOnHosts creates a cache server pod on each planned host
// that does not have one yet. It does not wait for the pods to start; callers
// follow up with WaitForRunningCacheServerOnHost.
func EnsureCacheServersOnHosts(ctx context.Context, userCred mcclient.TokenCredential, cacheServiceId string, hosts []string) error {
	cacheServiceId = strings.TrimSpace(cacheServiceId)
	if cacheServiceId == "" || len(hosts) == 0 {
		return nil
	}
	obj, err := GetLLMCacheServiceManager().FetchById(cacheServiceId)
	if err != nil {
		return errors.Wrapf(err, "fetch cache service %s", cacheServiceId)
	}
	svc := obj.(*SLLMCacheService)
	lockman.LockObject(ctx, svc)
	defer lockman.ReleaseObject(ctx, svc)

	if _, err := ensureCacheServiceSKU(ctx, userCred, svc); err != nil {
		return errors.Wrap(err, "ensure cache sku")
	}
	existing, err := listCacheServiceLLMs(svc.Id)
	if err != nil {
		return err
	}
	haveHost := sets.NewString()
	pending := 0
	for i := range existing {
		llm := &existing[i]
		if cacheRoleOf(llm) != api.LLM_CACHE_INSTANCE_ROLE_SERVER || IsLLMDeleting(llm.Status) {
			continue
		}
		if host := cacheServerHost(llm); host != "" {
			haveHost.Insert(host)
			continue
		}
		pending++
	}
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if host == "" || haveHost.Has(host) {
			continue
		}
		// A pod whose host is not resolved yet may be heading to this host;
		// creating another one risks duplicates. The caller's wait handles it.
		if pending > 0 {
			continue
		}
		if err := createCacheLLM(ctx, userCred, svc, api.LLM_CACHE_INSTANCE_ROLE_SERVER, host); err != nil {
			return errors.Wrapf(err, "create cache server on host %s", host)
		}
	}
	return nil
}

// WaitForRunningCacheServerOnHost polls until the cache service has a running
// server on hostId or the timeout expires.
func WaitForRunningCacheServerOnHost(ctx context.Context, cacheServiceId, hostId string, timeout time.Duration) error {
	if strings.TrimSpace(cacheServiceId) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var lastErr error
	for {
		if err := RequireRunningCacheServerOnHost(cacheServiceId, hostId); err == nil {
			return nil
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return errors.Wrapf(lastErr, "wait for cache service %s server on host %s", cacheServiceId, hostId)
		case <-time.After(5 * time.Second):
		}
	}
}

// WaitForCacheServiceServersRunning waits until every desired host of the
// cache service has a running server pod with a resolved IP.
func WaitForCacheServiceServersRunning(ctx context.Context, cacheServiceId string) error {
	obj, err := GetLLMCacheServiceManager().FetchById(cacheServiceId)
	if err != nil {
		return errors.Wrapf(err, "fetch cache service %s", cacheServiceId)
	}
	svc := obj.(*SLLMCacheService)
	hosts, err := svc.DesiredHosts(ctx)
	if err != nil {
		return errors.Wrap(err, "list cache service desired hosts")
	}
	for _, hostId := range hosts {
		if err := WaitForRunningCacheServerOnHost(ctx, cacheServiceId, hostId, CacheServerAttachWaitTimeout); err != nil {
			return err
		}
	}
	return nil
}

// RestartDeploymentsUsingCacheService restarts every deployment that
// references cacheServiceId so its engine containers are rebuilt with the
// current cache server endpoint. Best-effort across deployments: all failures
// are logged and the first error is returned.
func RestartDeploymentsUsingCacheService(ctx context.Context, userCred mcclient.TokenCredential, cacheServiceId string) error {
	depIds, err := listDeploymentsReferencingCacheService(cacheServiceId)
	if err != nil {
		return err
	}
	var firstErr error
	for _, depId := range depIds {
		obj, err := GetLLMDeploymentManager().FetchById(depId)
		if err != nil {
			log.Warningf("restart deployment %s after cache rebuild: %v", depId, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		dep := obj.(*SLLMDeployment)
		if err := dep.StartRestartTask(ctx, userCred, true); err != nil {
			log.Warningf("restart deployment %s after cache rebuild: %v", dep.Name, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		log.Infof("cache service %s rebuilt: restarted deployment %s to refresh cache endpoint", cacheServiceId, dep.Name)
	}
	return firstErr
}

// ResolveCacheServerEndpoint returns the ZMQ address an engine pod in
// engine.NetworkId can use to reach the cache server.
//
// Same-network traffic goes straight to the cache pod IP. Everything else
// falls back to the cache pod's host-mapped ZMQ port on the host access IP,
// which is the only stable route when the engine runs on a hostlocal (CNI)
// network or in a different VPC. It returns an error when no reachable route
// exists; callers must not attach silently in that case.
func ResolveCacheServerEndpoint(ctx context.Context, engine, server *SLLM) (*CacheServerEndpoint, error) {
	if engine == nil || server == nil {
		return nil, errors.Error("cache endpoint requires both engine and server")
	}
	if strings.TrimSpace(server.LLMIp) == "" {
		return nil, errors.Errorf("cache server %s has no pod ip yet", server.Id)
	}
	engineNet, serverNet := strings.TrimSpace(engine.NetworkId), strings.TrimSpace(server.NetworkId)
	if engineNet != "" && engineNet == serverNet {
		return &CacheServerEndpoint{Ip: server.LLMIp, ZmqPort: api.LLM_CACHE_ZMQ_PORT}, nil
	}
	if engineNet == "" && strings.TrimSpace(server.NetworkType) == string(computeapi.NETWORK_TYPE_HOSTLOCAL) {
		// The default LLM network resolves to the host-local CNI bridge, and
		// the cache service selected the auto host-local network. Pods on the
		// same host share that bridge, so the pod IP is the direct route.
		return &CacheServerEndpoint{Ip: server.LLMIp, ZmqPort: api.LLM_CACHE_ZMQ_PORT}, nil
	}
	if strings.TrimSpace(server.CmpId) == "" {
		return nil, errors.Errorf("cache server %s has no container server; cannot resolve host-mapped port", server.Id)
	}
	servers := FetchLLMServerMap(ctx, []string{server.CmpId})
	detail, ok := servers[server.CmpId]
	if !ok || strings.TrimSpace(detail.HostAccessIp) == "" {
		return nil, errors.Errorf("cache server %s: host access ip unavailable", server.Id)
	}
	hostPort, ok := ServerHostMappedPort(&detail, api.LLM_CACHE_ZMQ_PORT)
	if !ok {
		return nil, errors.Errorf(
			"cache server %s is on network %q but engine %s uses %q and the cache pod has no host-mapped port %d; "+
				"attach the engine and cache service to the same network or enable --enable-container-cni-portmap on the host",
			server.Id, strings.TrimSpace(server.NetworkId), engine.Id, strings.TrimSpace(engine.NetworkId), api.LLM_CACHE_ZMQ_PORT)
	}
	return &CacheServerEndpoint{Ip: detail.HostAccessIp, ZmqPort: hostPort}, nil
}

// FindRunningCacheCoordinator returns the running coordinator endpoint.
func FindRunningCacheCoordinator(cacheServiceId string) *CacheServerEndpoint {
	rows, err := listCacheServiceLLMs(cacheServiceId)
	if err != nil || len(rows) == 0 {
		return nil
	}
	for i := range rows {
		llm := &rows[i]
		if cacheRoleOf(llm) != api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR || llm.Status != api.LLM_STATUS_RUNNING {
			continue
		}
		if strings.TrimSpace(llm.LLMIp) == "" {
			continue
		}
		return &CacheServerEndpoint{Ip: llm.LLMIp, ZmqPort: api.LLM_CACHE_COORDINATOR_PORT}
	}
	return nil
}

// ReconcileCacheServiceInstances creates or deletes SLLM pods to match the desired hosts.
// Pod creation goes through LLMCreateTask. This function does not wait for the guest to run.
func ReconcileCacheServiceInstances(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService) error {
	if svc == nil {
		return nil
	}
	lockman.LockObject(ctx, svc)
	defer lockman.ReleaseObject(ctx, svc)

	if _, err := ensureCacheServiceSKU(ctx, userCred, svc); err != nil {
		return errors.Wrap(err, "ensure cache sku")
	}

	desiredHosts, err := svc.DesiredHosts(ctx)
	if err != nil {
		return errors.Wrap(err, "desired hosts")
	}
	desired := sets.NewString(desiredHosts...)

	existing, err := listCacheServiceLLMs(svc.Id)
	if err != nil {
		return err
	}
	var coordinator *SLLM
	servers := make([]*SLLM, 0, len(existing))
	cmpIds := make([]string, 0, len(existing))
	for i := range existing {
		llm := &existing[i]
		if cacheLLMDeleting(llm.Status) {
			continue
		}
		switch cacheRoleOf(llm) {
		case api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR:
			coordinator = llm
		case api.LLM_CACHE_INSTANCE_ROLE_SERVER:
			servers = append(servers, llm)
			if id := strings.TrimSpace(llm.CmpId); id != "" {
				cmpIds = append(cmpIds, id)
			}
		}
	}
	hostByCmp := map[string]string{}
	if len(cmpIds) > 0 {
		hostByCmp = FetchLLMHostIdsByCmpIds(ctx, cmpIds)
	}
	serversByHost := map[string]*SLLM{}
	pendingServers := make([]*SLLM, 0)
	for _, llm := range servers {
		if strings.TrimSpace(llm.CmpId) == "" {
			pendingServers = append(pendingServers, llm)
			continue
		}
		host := strings.TrimSpace(hostByCmp[llm.CmpId])
		if host == "" {
			pendingServers = append(pendingServers, llm)
			continue
		}
		if _, ok := serversByHost[host]; ok {
			// Duplicate pod for one host: keep the first, remove the rest.
			if err := llm.StartDeleteTask(ctx, userCred, ""); err != nil {
				return errors.Wrapf(err, "delete duplicate server on host %s", host)
			}
			continue
		}
		serversByHost[host] = llm
	}
	// A pod without a resolved host is still starting. Do not create more
	// servers until it either lands (CmpId appears) or fails.
	pendingActive := false
	for _, llm := range pendingServers {
		// A pod that never resolves a host is either still starting or orphaned
		// (e.g. its create task never ran). Give it a grace period, then remove
		// it so reconcile can try again.
		stale := !llm.CreatedAt.IsZero() && time.Since(llm.CreatedAt) > 10*time.Minute
		switch {
		case stale,
			llm.Status == api.LLM_STATUS_CREATE_FAIL,
			llm.Status == api.LLM_STATUS_START_FAIL,
			llm.Status == api.LLM_STATUS_DELETE_FAILED:
			if err := llm.StartDeleteTask(ctx, userCred, ""); err != nil {
				return errors.Wrapf(err, "delete failed server %s", llm.Id)
			}
		default:
			pendingActive = true
		}
	}

	if svc.EnableP2P {
		if coordinator == nil {
			if err := createCacheLLM(ctx, userCred, svc, api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR, ""); err != nil {
				return errors.Wrap(err, "create coordinator")
			}
		}
	} else if coordinator != nil {
		if err := coordinator.StartDeleteTask(ctx, userCred, ""); err != nil {
			return errors.Wrap(err, "delete coordinator")
		}
	}

	for hostId, llm := range serversByHost {
		if !desired.Has(hostId) {
			if err := llm.StartDeleteTask(ctx, userCred, ""); err != nil {
				return errors.Wrapf(err, "delete server on host %s", hostId)
			}
		}
	}
	if pendingActive {
		return svc.RefreshCacheStatus(ctx, userCred)
	}
	for _, hostId := range desiredHosts {
		if serversByHost[hostId] != nil {
			continue
		}
		if err := createCacheLLM(ctx, userCred, svc, api.LLM_CACHE_INSTANCE_ROLE_SERVER, hostId); err != nil {
			return errors.Wrapf(err, "create server on host %s", hostId)
		}
	}
	return svc.RefreshCacheStatus(ctx, userCred)
}

func createCacheLLM(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService, role, hostId string) error {
	if strings.TrimSpace(svc.cacheNetworkId()) == "" {
		return httperrors.NewInputParameterError("network_id is required to start cache instance")
	}
	skuId := svc.cacheSkuId()
	if strings.TrimSpace(skuId) == "" {
		return errors.Error("cache service has no sku")
	}
	name := cacheLLMName(svc.Name, role, hostId)
	input := api.LLMCreateInput{
		LLMBaseCreateInput: api.LLMBaseCreateInput{
			AutoStart:  true,
			PreferHost: hostId,
			Nets:       []*computeapi.NetworkConfig{{Network: svc.cacheNetworkId()}},
		},
		LLMSkuId:   skuId,
		LLMImageId: svc.LLMImageId,
		LLMSpec: &api.LLMSpec{
			LMCache: &api.LLMSpecLMCache{Role: role},
		},
	}
	ApplyOwner(&input, svc)
	createCtx := context.WithValue(ctx, appctx.APP_CONTEXT_KEY_AUTH_TOKEN, userCred)
	handler := db.NewModelHandler(GetLLMManager())
	params := jsonutils.Marshal(input).(*jsonutils.JSONDict)
	params.Set("name", jsonutils.NewString(name))
	params.Remove("generate_name")
	if _, err := handler.Create(createCtx, jsonutils.NewDict(), params, nil); err != nil {
		return err
	}
	log.Infof("cache service %s created %s llm %s", svc.Id, role, name)
	return nil
}

func cacheLLMName(serviceName, role, hostId string) string {
	name := fmt.Sprintf("%s-%s", serviceName, role)
	if hostId != "" {
		short := hostId
		if len(short) > 8 {
			short = short[:8]
		}
		name = fmt.Sprintf("%s-%s", name, short)
	}
	if len(name) > 120 {
		name = name[:120]
	}
	return name
}

func ensureCacheServiceSKU(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService) (string, error) {
	if id := svc.cacheSkuId(); id != "" {
		if _, err := GetLLMSkuManager().FetchById(id); err == nil {
			return id, nil
		}
	}
	mem := svc.Memory + api.LLM_CACHE_CONTAINER_OVERHEAD_MB
	if svc.Memory <= 0 {
		mem = api.LLM_CACHE_DEFAULT_MEMORY_MB + api.LLM_CACHE_CONTAINER_OVERHEAD_MB
	}
	name := cacheLLMName(svc.Name, "sku", svc.Id)
	input := api.LLMSkuCreateInput{
		LLMSKuBaseCreateInput: api.LLMSKuBaseCreateInput{
			Cpu:    api.LLM_CACHE_DEFAULT_CPU,
			Memory: mem,
		},
		LLMImageId: svc.LLMImageId,
		LLMType:    string(api.LLM_CONTAINER_LMCACHE),
	}
	createCtx := context.WithValue(ctx, appctx.APP_CONTEXT_KEY_AUTH_TOKEN, userCred)
	handler := db.NewModelHandler(GetLLMSkuManager())
	params := jsonutils.Marshal(input).(*jsonutils.JSONDict)
	params.Set("name", jsonutils.NewString(name))
	params.Remove("generate_name")
	resp, err := handler.Create(createCtx, jsonutils.NewDict(), params, nil)
	if err != nil {
		return "", err
	}
	id, _ := resp.GetString("id")
	if id == "" {
		return "", errors.Error("create cache sku response missing id")
	}
	// Store the internal SKU as a managed SKU so the delete task cascades its
	// cleanup. LLMSkuId is reserved for user-referenced SKUs.
	_, err = db.Update(svc, func() error {
		svc.ManagedLLMSkuId = id
		return nil
	})
	return id, err
}

// cacheSkuId returns the internal lmcache SKU of a cache service.
func (svc *SLLMCacheService) cacheSkuId() string {
	if svc == nil {
		return ""
	}
	if id := strings.TrimSpace(svc.ManagedLLMSkuId); id != "" {
		return id
	}
	return strings.TrimSpace(svc.LLMSkuId)
}

// cacheServiceSummary is the batched child summary used by list/details.
type cacheServiceSummary struct {
	Instances        []api.LLMCacheInstanceInfo
	ReadyServers     int
	DesiredServers   int
	ChildCount       int
	CoordinatorReady bool
}

// summarizeCacheServices loads the children of many cache services in one
// query and resolves their hosts with one batch lookup.
func summarizeCacheServices(serviceIds []string) map[string]cacheServiceSummary {
	out := make(map[string]cacheServiceSummary, len(serviceIds))
	if len(serviceIds) == 0 {
		return out
	}
	q := GetLLMManager().Query().
		Equals("owner_kind", api.LLMOwnerKindCacheService).
		In("owner_id", serviceIds)
	var rows []SLLM
	if err := db.FetchModelObjects(GetLLMManager(), q, &rows); err != nil {
		return out
	}
	cmpIds := make([]string, 0, len(rows))
	for i := range rows {
		if rows[i].CmpId != "" {
			cmpIds = append(cmpIds, rows[i].CmpId)
		}
	}
	hostByCmp := map[string]string{}
	if len(cmpIds) > 0 {
		hostByCmp = FetchLLMHostIdsByCmpIds(context.Background(), cmpIds)
	}
	for i := range rows {
		llm := &rows[i]
		summary := out[llm.OwnerId]
		summary.ChildCount++
		role := cacheRoleOf(llm)
		host := strings.TrimSpace(hostByCmp[llm.CmpId])
		info := api.LLMCacheInstanceInfo{
			Id:       llm.Id,
			Name:     llm.Name,
			Role:     role,
			HostId:   host,
			Status:   llm.Status,
			Ip:       llm.LLMIp,
			ServerId: llm.CmpId,
		}
		switch role {
		case api.LLM_CACHE_INSTANCE_ROLE_SERVER:
			info.ZmqPort = api.LLM_CACHE_ZMQ_PORT
			info.MetricsPort = api.LLM_CACHE_METRICS_PORT
			info.P2PPort = api.LLM_CACHE_P2P_PORT
			summary.DesiredServers++
			if llm.Status == api.LLM_STATUS_RUNNING {
				summary.ReadyServers++
			}
		case api.LLM_CACHE_INSTANCE_ROLE_COORDINATOR:
			info.CoordinatorPort = api.LLM_CACHE_COORDINATOR_PORT
			if llm.Status == api.LLM_STATUS_RUNNING {
				summary.CoordinatorReady = true
			}
		}
		summary.Instances = append(summary.Instances, info)
		out[llm.OwnerId] = summary
	}
	return out
}

// summarizeCacheInstances is the single-service form of summarizeCacheServices.
func summarizeCacheInstances(serviceId string) (infos []api.LLMCacheInstanceInfo, ready, desired int, coordReady bool) {
	summary := summarizeCacheServices([]string{serviceId})[serviceId]
	return summary.Instances, summary.ReadyServers, summary.DesiredServers, summary.CoordinatorReady
}

// RefreshCacheStatus recomputes the observed cache readiness column.
func (svc *SLLMCacheService) RefreshCacheStatus(ctx context.Context, userCred mcclient.TokenCredential) error {
	_, ready, desired, coordReady := summarizeCacheInstances(svc.Id)
	status := api.LLM_CACHE_STATUS_PENDING
	switch {
	case desired == 0 && !svc.EnableP2P:
		status = api.LLM_CACHE_STATUS_PENDING
	case svc.EnableP2P && !coordReady:
		status = api.LLM_CACHE_STATUS_PENDING
	case desired > 0 && ready == desired && (!svc.EnableP2P || coordReady):
		status = api.LLM_CACHE_STATUS_READY
	case ready > 0:
		status = api.LLM_CACHE_STATUS_DEGRADED
	default:
		status = api.LLM_CACHE_STATUS_PENDING
	}
	return svc.setCacheStatus(ctx, userCred, status)
}

// setCacheStatus persists the observed cache readiness.
func (svc *SLLMCacheService) setCacheStatus(ctx context.Context, userCred mcclient.TokenCredential, status string) error {
	if svc == nil || svc.CacheStatus == status {
		return nil
	}
	_, err := db.Update(svc, func() error {
		svc.CacheStatus = status
		return nil
	})
	return err
}

// DesiredHosts returns prefer_hosts union hosts of referencing deployments.
func (svc *SLLMCacheService) DesiredHosts(ctx context.Context) ([]string, error) {
	hosts := sets.NewString(normalizePreferHostInputs(svc.PreferHosts)...)
	deps, err := listDeploymentsReferencingCacheService(svc.Id)
	if err != nil {
		return nil, err
	}
	cmpIds := make([]string, 0)
	for _, depId := range deps {
		dep, err := GetLLMDeploymentManager().FetchById(depId)
		if err != nil {
			continue
		}
		deployment := dep.(*SLLMDeployment)
		// Include the deployment's pinned hosts even before its instances exist
		// so a freshly attached deployment can find a cache server on the host
		// its first replica will land on.
		var sku *SLLMSku
		if deployment.LLMSkuId != "" {
			if obj, err := GetLLMSkuManager().FetchById(deployment.LLMSkuId); err == nil {
				sku = obj.(*SLLMSku)
			}
		}
		for _, hostId := range GetDeploymentPreferHosts(deployment, sku) {
			if strings.TrimSpace(hostId) != "" {
				hosts.Insert(strings.TrimSpace(hostId))
			}
		}
		if deployment.ManualUnits != nil {
			for _, unit := range *deployment.ManualUnits {
				if strings.TrimSpace(unit.HostId) != "" {
					hosts.Insert(strings.TrimSpace(unit.HostId))
				}
			}
		}
		llms, err := ListServiceChildren(deployment)
		if err != nil {
			return nil, err
		}
		for i := range llms {
			llm := llms[i]
			if llm.IsPDRouter() {
				continue
			}
			if id := strings.TrimSpace(llm.CmpId); id != "" {
				cmpIds = append(cmpIds, id)
			} else if host := strings.TrimSpace(llm.PlacementHostId); host != "" {
				// The instance is created but not placed yet; keep its planned
				// host desired so the cache server is not reconciled away.
				hosts.Insert(host)
			}
		}
	}
	if len(cmpIds) > 0 {
		for _, hostId := range FetchLLMHostIdsByCmpIds(ctx, cmpIds) {
			if strings.TrimSpace(hostId) != "" {
				hosts.Insert(hostId)
			}
		}
	}
	return hosts.List(), nil
}

func advertiseRunningCacheServer(ctx context.Context, userCred mcclient.TokenCredential, llm *SLLM) error {
	drv := llm.GetLLMContainerDriver()
	if drv == nil {
		return nil
	}
	return drv.StartLLM(ctx, userCred, llm)
}

func findRunningCacheServer(cacheServiceId string) (*SLLM, error) {
	rows, err := listCacheServiceLLMs(cacheServiceId)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		llm := &rows[i]
		if cacheRoleOf(llm) == api.LLM_CACHE_INSTANCE_ROLE_SERVER && llm.Status == api.LLM_STATUS_RUNNING && strings.TrimSpace(llm.CmpId) != "" {
			return llm, nil
		}
	}
	return nil, nil
}
