package models

import (
	"context"
	"database/sql"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/sets"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

func init() {
	GetLLMCacheServiceManager()
}

var llmCacheServiceManager *SLLMCacheServiceManager

func GetLLMCacheServiceManager() *SLLMCacheServiceManager {
	if llmCacheServiceManager != nil {
		return llmCacheServiceManager
	}
	llmCacheServiceManager = &SLLMCacheServiceManager{
		SLLMServiceBaseManager: SLLMServiceBaseManager{
			SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
				SLLMCacheService{},
				"llm_cache_services_tbl",
				"llm_cache_service",
				"llm_cache_services",
			),
		},
	}
	llmCacheServiceManager.SetVirtualObject(llmCacheServiceManager)
	return llmCacheServiceManager
}

type SLLMCacheServiceManager struct {
	SLLMServiceBaseManager
}

// SLLMCacheService is a shared KV cache service. It owns SLLM cache pods
// (server/coordinator) and is independent from SLLMDeployment.
type SLLMCacheService struct {
	SLLMServiceBase

	// Image that provides the cache binaries (llm_type=lmcache).
	LLMImageId string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required"`
	// NetworkId is required to create cache pods.
	NetworkId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`

	Memory                   int     `nullable:"false" default:"20480" list:"user" create:"optional" update:"user" json:"memory"`
	ChunkSize                int     `nullable:"false" default:"0" list:"user" create:"optional" update:"user"`
	EnableP2P                bool    `nullable:"false" default:"false" list:"user" create:"optional" update:"user" json:"enable_p2p"`
	EvictionPolicy           string  `width:"32" charset:"ascii" nullable:"false" default:"LRU" list:"user" create:"optional" update:"user"`
	EvictionTriggerWatermark float64 `nullable:"false" default:"0.85" list:"user" create:"optional" update:"user"`
	EvictionRatio            float64 `nullable:"false" default:"0.1" list:"user" create:"optional" update:"user"`
	// IsolatedIPC must match the engine connector's lmcache.mp.isolated_ipc.
	IsolatedIPC bool `nullable:"false" default:"false" list:"user" create:"optional" update:"user"`

	CacheStatus         string `width:"32" charset:"ascii" nullable:"false" default:"pending" list:"user"`
	Version             string `width:"64" charset:"ascii" nullable:"true" list:"user"`
	VersionProbeStatus  string `width:"32" charset:"ascii" nullable:"false" default:"pending" list:"user"`
	VersionProbeMessage string `width:"512" charset:"utf8" nullable:"true" list:"user"`
}

// OwnerKind implements ILLMService.
func (svc *SLLMCacheService) OwnerKind() string { return api.LLMOwnerKindCacheService }

// ManagedSkuId implements ILLMService.
func (svc *SLLMCacheService) ManagedSkuId() string { return svc.ManagedLLMSkuId }

// SyncChildren implements ILLMService.
func (svc *SLLMCacheService) SyncChildren(ctx context.Context, userCred mcclient.TokenCredential) error {
	if svc.Status == api.LLM_STATUS_DELETING || svc.Status == api.LLM_STATUS_START_DELETE {
		return nil
	}
	if err := ReconcileCacheServiceInstances(ctx, userCred, svc); err != nil {
		return err
	}
	// Recover lifecycle status after a successful reconcile; readiness is
	// reported separately in cache_status.
	switch svc.Status {
	case "", api.LLM_STATUS_CREATE_FAIL, api.LLM_STATUS_START_FAIL:
		return svc.SetStatus(ctx, userCred, api.STATUS_READY, "")
	}
	return nil
}

// OnChildStatusChanged implements ILLMService.
func (svc *SLLMCacheService) OnChildStatusChanged(ctx context.Context, userCred mcclient.TokenCredential, llm *SLLM, oldStatus string) error {
	_ = oldStatus
	if err := svc.RefreshCacheStatus(ctx, userCred); err != nil {
		return err
	}
	if llm == nil || llm.Status != api.LLM_STATUS_RUNNING {
		return nil
	}
	if llm.CacheRole() != api.LLM_CACHE_INSTANCE_ROLE_SERVER {
		return nil
	}
	if err := ProbeCacheServiceVersion(ctx, userCred, svc); err != nil {
		log.Warningf("probe cache service %s: %s", svc.Id, err)
	}
	return advertiseRunningCacheServer(ctx, userCred, llm)
}

// BeforeDelete implements ILLMService.
func (svc *SLLMCacheService) BeforeDelete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return nil
}

// RealDelete implements ILLMService.
func (svc *SLLMCacheService) RealDelete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return svc.SVirtualResourceBase.Delete(ctx, userCred)
}

func (svc *SLLMCacheService) cacheNetworkId() string {
	if svc == nil {
		return ""
	}
	return strings.TrimSpace(svc.NetworkId)
}

func (man *SLLMCacheServiceManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input *api.LLMCacheServiceCreateInput,
) (*api.LLMCacheServiceCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = man.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate VirtualResourceCreateInput")
	}
	api.NormalizeLLMCacheServiceCreate(input)
	if err := api.ValidateLLMCacheServiceCreate(input); err != nil {
		return input, httperrors.NewInputParameterError("%s", err.Error())
	}
	imgObj, err := GetLLMImageManager().FetchByIdOrName(ctx, userCred, input.LLMImageId)
	if err != nil {
		if errors.Cause(err) == sql.ErrNoRows {
			return input, httperrors.NewResourceNotFoundError2(GetLLMImageManager().Keyword(), input.LLMImageId)
		}
		return input, errors.Wrap(err, "fetch llm image")
	}
	image := imgObj.(*SLLMImage)
	if image.LLMType != string(api.LLM_IMAGE_TYPE_LMCACHE) {
		return input, httperrors.NewInputParameterError("llm_image_id must be llm_type=lmcache")
	}
	input.LLMImageId = image.GetId()
	input.PreferHosts = normalizePreferHostInputs(input.PreferHosts)
	input.NetworkId = strings.TrimSpace(input.NetworkId)
	return input, nil
}

func (svc *SLLMCacheService) PostCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	svc.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	_, _ = db.Update(svc, func() error {
		if svc.CacheStatus == "" {
			svc.CacheStatus = api.LLM_CACHE_STATUS_PENDING
		}
		if svc.VersionProbeStatus == "" {
			svc.VersionProbeStatus = api.LLM_CACHE_VERSION_PROBE_PENDING
		}
		return nil
	})
	if err := svc.StartSyncTask(ctx, userCred, nil); err != nil {
		log.Errorf("llm cache service %s StartSyncTask: %v", svc.Id, err)
	}
}

func (svc *SLLMCacheService) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.LLMCacheServiceUpdateInput,
) (*api.LLMCacheServiceUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = svc.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, err
	}
	if input.Memory != nil && *input.Memory < 1024 {
		return input, httperrors.NewInputParameterError("memory must be >= 1024 (MB)")
	}
	if input.ChunkSize != nil && *input.ChunkSize < 1 {
		return input, httperrors.NewInputParameterError("chunk_size must be >= 1")
	}
	if input.EvictionTriggerWatermark != nil {
		w := *input.EvictionTriggerWatermark
		if w < 0 || w > 1 {
			return input, httperrors.NewInputParameterError("eviction_trigger_watermark must be in [0,1]")
		}
	}
	if input.EvictionRatio != nil {
		r := *input.EvictionRatio
		if r < 0 || r > 1 {
			return input, httperrors.NewInputParameterError("eviction_ratio must be in [0,1]")
		}
	}
	if input.PreferHosts != nil {
		hosts := normalizePreferHostInputs(*input.PreferHosts)
		input.PreferHosts = &hosts
	}
	if input.NetworkId != nil {
		n := strings.TrimSpace(*input.NetworkId)
		input.NetworkId = &n
	}
	changed := svc.cacheConfigRebuildFields(input)
	if len(changed) > 0 {
		running, err := cachePodsExist(svc.Id)
		if err != nil {
			return input, err
		}
		if running {
			return input, httperrors.NewConflictError(
				"%s cannot be changed while cache pods are running; delete and recreate the cache service",
				strings.Join(changed, ", "))
		}
	}
	return input, nil
}

// cacheConfigRebuildFields lists fields whose change requires new containers.
func (svc *SLLMCacheService) cacheConfigRebuildFields(input *api.LLMCacheServiceUpdateInput) []string {
	changed := make([]string, 0, 5)
	if input.Memory != nil && *input.Memory != svc.Memory {
		changed = append(changed, "memory")
	}
	if input.ChunkSize != nil && *input.ChunkSize != svc.ChunkSize {
		changed = append(changed, "chunk_size")
	}
	if input.EnableP2P != nil && *input.EnableP2P != svc.EnableP2P {
		changed = append(changed, "enable_p2p")
	}
	if input.EvictionPolicy != nil && strings.TrimSpace(*input.EvictionPolicy) != "" && strings.TrimSpace(*input.EvictionPolicy) != svc.EvictionPolicy {
		changed = append(changed, "eviction_policy")
	}
	if input.EvictionTriggerWatermark != nil && *input.EvictionTriggerWatermark != svc.EvictionTriggerWatermark {
		changed = append(changed, "eviction_trigger_watermark")
	}
	if input.EvictionRatio != nil && *input.EvictionRatio != svc.EvictionRatio {
		changed = append(changed, "eviction_ratio")
	}
	if input.IsolatedIPC != nil && *input.IsolatedIPC != svc.IsolatedIPC {
		changed = append(changed, "isolated_ipc")
	}
	if input.NetworkId != nil && strings.TrimSpace(*input.NetworkId) != svc.cacheNetworkId() {
		changed = append(changed, "network_id")
	}
	return changed
}

func cachePodsExist(serviceId string) (bool, error) {
	rows, err := listCacheServiceLLMs(serviceId)
	if err != nil {
		return false, err
	}
	for i := range rows {
		if !IsLLMDeleting(rows[i].Status) {
			return true, nil
		}
	}
	return false, nil
}

func (svc *SLLMCacheService) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	svc.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if err := svc.StartSyncTask(ctx, userCred, nil); err != nil {
		log.Errorf("llm cache service %s StartSyncTask after update: %v", svc.Id, err)
	}
}

func (svc *SLLMCacheService) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	deps, err := listDeploymentsReferencingCacheService(svc.Id)
	if err != nil {
		return errors.Wrap(err, "query deployments using cache service")
	}
	if len(deps) > 0 {
		return httperrors.NewNotEmptyError("cache service is referenced by %d deployment(s)", len(deps))
	}
	return svc.SVirtualResourceBase.ValidateDeleteCondition(ctx, info)
}

func (svc *SLLMCacheService) CustomizeDelete(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) error {
	return startLLMServiceDeleteTask(ctx, userCred, svc)
}

func (svc *SLLMCacheService) StartSyncTask(ctx context.Context, userCred mcclient.TokenCredential, data jsonutils.JSONObject) error {
	return startCacheServiceSyncTask(ctx, userCred, svc, data)
}

func startCacheServiceSyncTask(ctx context.Context, userCred mcclient.TokenCredential, svc *SLLMCacheService, data jsonutils.JSONObject) error {
	params, _ := data.(*jsonutils.JSONDict)
	task, err := taskman.TaskManager.NewTask(ctx, "LLMCacheServiceSyncTask", svc, userCred, params, "", "", nil)
	if err != nil {
		return err
	}
	return task.ScheduleRun(nil)
}

func (svc *SLLMCacheService) PerformSyncstatus(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	return nil, svc.StartSyncTask(ctx, userCred, nil)
}

// PerformRebuild deletes all cache pods and lets the reconciler recreate them
// with the current container template (image args, /dev/shm mode, GPU env).
// Use it after upgrading the llm service or the host agent; a plain container
// restart keeps the OCI env created from the old template.
func (svc *SLLMCacheService) PerformRebuild(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	if svc.Status == api.LLM_STATUS_DELETING || svc.Status == api.LLM_STATUS_START_DELETE {
		return nil, httperrors.NewConflictError("cache service is being deleted")
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMCacheServiceRebuildTask", svc, userCred, nil, "", "", nil)
	if err != nil {
		return nil, errors.Wrap(err, "NewTask LLMCacheServiceRebuildTask")
	}
	if err := task.ScheduleRun(nil); err != nil {
		return nil, errors.Wrap(err, "schedule LLMCacheServiceRebuildTask")
	}
	return nil, nil
}

func (man *SLLMCacheServiceManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input *api.LLMCacheServiceListInput,
) (*sqlchemy.SQuery, error) {
	return man.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, input.VirtualResourceListInput)
}

func (man *SLLMCacheServiceManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.LLMCacheServiceDetails {
	rows := make([]api.LLMCacheServiceDetails, len(objs))
	virtRows := man.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	imageIds := sets.NewString()
	networkIds := sets.NewString()
	svcIds := make([]string, 0, len(objs))
	for i := range objs {
		svc := objs[i].(*SLLMCacheService)
		rows[i] = api.LLMCacheServiceDetails{
			VirtualResourceDetails: virtRows[i],
			LLMServiceDetailsBase: api.LLMServiceDetailsBase{
				ServiceKind: api.LLMOwnerKindCacheService,
				PreferHosts: svc.PreferHosts,
				LLMSkuId:    svc.cacheSkuId(),
			},
			LLMImageId: svc.LLMImageId,
			NetworkId:  svc.NetworkId,
			LLMCacheConfig: api.LLMCacheConfig{
				Memory:                   svc.Memory,
				ChunkSize:                svc.ChunkSize,
				EnableP2P:                svc.EnableP2P,
				EvictionPolicy:           svc.EvictionPolicy,
				EvictionTriggerWatermark: svc.EvictionTriggerWatermark,
				EvictionRatio:            svc.EvictionRatio,
				IsolatedIPC:              svc.IsolatedIPC,
			},
			LLMCacheState: api.LLMCacheState{
				CacheStatus:         svc.CacheStatus,
				Version:             svc.Version,
				VersionProbeStatus:  svc.VersionProbeStatus,
				VersionProbeMessage: svc.VersionProbeMessage,
			},
		}
		if svc.LLMImageId != "" {
			imageIds.Insert(svc.LLMImageId)
		}
		if strings.TrimSpace(svc.NetworkId) != "" {
			networkIds.Insert(strings.TrimSpace(svc.NetworkId))
		}
		svcIds = append(svcIds, svc.Id)
	}
	summaries := summarizeCacheServices(svcIds)
	for i := range objs {
		svc := objs[i].(*SLLMCacheService)
		summary := summaries[svc.Id]
		rows[i].Instances = summary.Instances
		rows[i].ReadyServers = summary.ReadyServers
		rows[i].DesiredServers = summary.DesiredServers
		rows[i].CoordinatorReady = summary.CoordinatorReady
		rows[i].ChildCount = summary.ChildCount
	}
	if imageIds.Len() > 0 {
		names, err := db.FetchIdNameMap2(GetLLMImageManager(), imageIds.List())
		if err == nil {
			for i := range objs {
				svc := objs[i].(*SLLMCacheService)
				rows[i].LLMImageName = names[svc.LLMImageId]
			}
		}
	}
	if networkIds.Len() > 0 {
		networks, err := fetchNetworks(ctx, userCred, networkIds.List())
		if err == nil {
			for i := range objs {
				svc := objs[i].(*SLLMCacheService)
				if net, ok := networks[strings.TrimSpace(svc.NetworkId)]; ok {
					rows[i].Network = net.Name
				}
			}
		} else {
			log.Errorf("fail to retrieve cache service network info %s", err)
		}
	}
	return rows
}
