package models

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"
	"yunion.io/x/sqlchemy"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/apis/notify"
	notifyapi "yunion.io/x/onecloud/pkg/apis/notify"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/cloudcommon/notifyclient"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/options"
	llmutils "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	baseoptions "yunion.io/x/onecloud/pkg/mcclient/options"
	computeoptions "yunion.io/x/onecloud/pkg/mcclient/options/compute"
	"yunion.io/x/onecloud/pkg/util/logclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

var llmManager *SLLMManager

func init() {
	GetLLMManager()
}

func GetLLMManager() *SLLMManager {
	if llmManager != nil {
		return llmManager
	}
	llmManager = &SLLMManager{
		SLLMBaseManager: NewSLLMBaseManager(
			SLLM{},
			"llms_tbl",
			"llm",
			"llms",
		),
	}
	llmManager.SetVirtualObject(llmManager)
	return llmManager
}

func requireLLMGetAllowed(ctx context.Context, userCred mcclient.TokenCredential, llm *SLLM) error {
	return db.IsObjectRbacAllowed(ctx, llm, userCred, policy.PolicyActionGet)
}

// FetchAccessibleLLM fetches an LLM by id or name and requires get permission.
func FetchAccessibleLLM(ctx context.Context, userCred mcclient.TokenCredential, idStr string) (*SLLM, error) {
	llmObj, err := GetLLMManager().FetchByIdOrName(ctx, userCred, strings.TrimSpace(idStr))
	if err != nil {
		return nil, err
	}
	llm := llmObj.(*SLLM)
	if err := requireLLMGetAllowed(ctx, userCred, llm); err != nil {
		return nil, err
	}
	return llm, nil
}

type SLLMManager struct {
	SLLMBaseManager
}

type SLLM struct {
	SLLMBase
	// MountedModels overrides the SKU's mounted_models when non-empty; otherwise SKU's value is used.
	SMountedModelsResource

	LLMSkuId   string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required"`
	LLMImageId string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required"`

	// OwnerKind/OwnerId identify the parent service: the owner manager keyword
	// (llm_deployment | llm_cache_service) and its row id.
	OwnerKind string `width:"32" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	OwnerId   string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`

	// LLMDeploymentId is the legacy owner column. It is still written for
	// deployment-owned instances during the rollout window and read as a
	// fallback when OwnerId is empty.
	LLMDeploymentId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`

	// 秒装应用配额（可安装的总容量限制）
	InstantModelQuotaGb int `list:"user" update:"user" create:"optional" default:"0" nullable:"false"`

	// LLMSpec overrides/extends sku LLMSpec when building container; merged with sku.LLMSpec (llm priority).
	LLMSpec *api.LLMSpec `json:"llm_spec,omitempty" length:"long" list:"user" create:"optional" update:"user"`

	// FailureReason keeps the normalized root cause while the instance is in
	// a failure status (create_fail/start_fail/...). Cleared on recovery.
	FailureReason string `charset:"utf8" length:"long" nullable:"true" list:"user" json:"failure_reason,omitempty"`
}

// CustomizeCreate saves Dify customized envs from create input when present.
func (llm *SLLM) CustomizeCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) error {
	if err := llm.SLLMBase.CustomizeCreate(ctx, userCred, ownerId, query, data); err != nil {
		return err
	}
	return nil
}

func (llm *SLLM) PostCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	llm.SLLMBase.PostCreate(ctx, userCred, ownerId, query, data)
	if err := llm.SyncSpecIndex(ctx); err != nil {
		log.Errorf("SLLM.PostCreate sync spec index %s: %s", llm.Id, err)
	}
}

func (llm *SLLM) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	llm.SLLMBase.PostUpdate(ctx, userCred, query, data)
	if err := llm.SyncSpecIndex(ctx); err != nil {
		log.Errorf("SLLM.PostUpdate sync spec index %s: %s", llm.Id, err)
	}
}

// GetEffectiveMountedModels returns the effective mounted model ids: llm's override takes priority over sku's when non-empty.
func GetEffectiveMountedModels(llm *SLLM, sku *SLLMSku) []string {
	if llm != nil && len(llm.MountedModels) > 0 {
		return llm.MountedModels
	}
	if sku != nil {
		return sku.GetMountedModels()
	}
	return nil
}

func devicesIsEmpty(d *api.Devices) bool {
	return d == nil || d.IsZero()
}

// ValidateRequireDevices errors if neither input nor existing llm nor sku supplies devices. For create, pass nil for llmCurDevices.
func ValidateRequireDevices(
	llmType string,
	inputDevices *api.Devices,
	llmCurDevices *api.Devices,
	sku *SLLMSku,
) error {
	effectiveDevices := llmCurDevices
	if inputDevices != nil {
		effectiveDevices = inputDevices
	}
	if devicesIsEmpty(effectiveDevices) && sku != nil {
		effectiveDevices = sku.Devices
	}
	if devicesIsEmpty(effectiveDevices) {
		return httperrors.NewInputParameterError("GPU devices are required for %s: set GPU in the request or configure GPU on the LLM SKU", llmType)
	}
	return nil
}

var llmContainerTypesRequireGPUDevices = map[api.LLMContainerType]struct{}{
	api.LLM_CONTAINER_VLLM:    {},
	api.LLM_CONTAINER_SGLANG:  {},
	api.LLM_CONTAINER_OLLAMA:  {},
	api.LLM_CONTAINER_COMFYUI: {},
}

// ValidateDeploymentDevices ensures the deployment SKU (existing or sku_spec) has GPU devices when required by llm_type.
func ValidateDeploymentDevices(llmType string, sku *SLLMSku) error {
	if sku == nil || llmType == "" {
		return nil
	}
	if _, ok := llmContainerTypesRequireGPUDevices[api.LLMContainerType(llmType)]; !ok {
		return nil
	}
	return ValidateRequireDevices(llmType, nil, nil, sku)
}

func skuFromLLMSkuCreateInput(input *api.LLMSkuCreateInput) *SLLMSku {
	if input == nil {
		return nil
	}
	sku := &SLLMSku{
		LLMType:   input.LLMType,
		Source:    input.Source,
		LocalPath: input.LocalPath,
		SLLMSkuBase: SLLMSkuBase{
			Devices:   input.Devices,
			HostPaths: input.HostPaths,
		},
	}
	if len(input.PreferHosts) > 0 {
		sku.PreferHosts = append([]string(nil), input.PreferHosts...)
	}
	return sku
}

// ValidateRequireMountedModels errors if neither input nor existing llm nor sku supplies mounted_models. For create, pass nil/empty for llmCurMountedModels.
func ValidateRequireMountedModels(
	llmType string,
	inputMountedModels []string,
	llmCurMountedModels []string,
	sku *SLLMSku,
) error {
	if sku != nil && SkuHasLocalHostPathModel(sku) {
		return nil
	}
	effectiveModels := llmCurMountedModels
	if inputMountedModels != nil {
		effectiveModels = inputMountedModels
	}
	if len(effectiveModels) == 0 && sku != nil {
		effectiveModels = sku.GetMountedModels()
	}
	if len(effectiveModels) == 0 {
		return httperrors.NewInputParameterError("mounted models are required for %s: set mounted_models in the request or configure models on the LLM SKU", llmType)
	}
	return nil
}

// validateMountedModelsAgainstLLMType ensures every id exists and is compatible with the given llm_type, replacing names with ids in-place.
func validateMountedModelsAgainstLLMType(ctx context.Context, userCred mcclient.TokenCredential, mountedModels []string, llmType string) ([]string, error) {
	out := make([]string, len(mountedModels))
	for i, mdl := range mountedModels {
		instMdl, err := GetInstantModelManager().FetchByIdOrName(ctx, userCred, mdl)
		if err != nil {
			return nil, errors.Wrapf(err, "validate mounted model %s", mdl)
		}
		instantModel := instMdl.(*SInstantModel)
		if !api.IsLLMInstantModelCompatible(api.LLMContainerType(instantModel.LlmType), api.LLMContainerType(llmType)) {
			return nil, errors.Wrapf(httperrors.ErrInvalidStatus, "mounted model %s is not of type %s", mdl, llmType)
		}
		out[i] = instantModel.GetId()
	}
	return out, nil
}

func (man *SLLMManager) ValidateCreateData(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, input *api.LLMCreateInput) (*api.LLMCreateInput, error) {
	var err error
	input.LLMBaseCreateInput, err = man.SLLMBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.LLMBaseCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate LLMBaseCreateInput")
	}
	if err := normalizeLLMOwnerInput(input); err != nil {
		return input, err
	}
	sku, err := GetLLMSkuManager().FetchByIdOrName(ctx, userCred, input.LLMSkuId)
	if err != nil {
		return input, errors.Wrap(err, "fetch LLMSku")
	}
	lSku := sku.(*SLLMSku)
	if err := ValidateLLMSkuReadyForUse(lSku); err != nil {
		return input, err
	}
	input.LLMSkuId = lSku.Id
	ownerServiceId := input.OwnerId
	if ownerServiceId == "" {
		ownerServiceId = input.LLMDeploymentId
	}
	if err := validateDistributedMemberCreateInput(input); err != nil {
		return input, err
	}
	if err := validateDistributedMemberWritePermission(userCred, ownerServiceId, input); err != nil {
		return input, err
	}
	if err := validatePDRoleCreateInput(ownerServiceId, input); err != nil {
		return input, err
	}
	imageID := PDRouterImageID(inputSpecPDRole(input), input.LLMImageId, lSku.GetLLMImageId())
	if imageID != lSku.GetLLMImageId() {
		imgObj, err := GetLLMImageManager().FetchById(imageID)
		if err != nil {
			return input, errors.Wrapf(err, "fetch pd router image %s", imageID)
		}
		img := imgObj.(*SLLMImage)
		if img.Status != api.STATUS_READY {
			return input, httperrors.NewInvalidStatusError("pd router image %s status is %s", img.Id, img.Status)
		}
		if img.LLMType != "" && img.LLMType != lSku.LLMType {
			return input, httperrors.NewInputParameterError("pd router image %s type %s does not match sku type %s", img.Id, img.LLMType, lSku.LLMType)
		}
		imageID = img.Id
	}
	input.LLMImageId = imageID

	if input.LLMSpec != nil {
		drv := lSku.GetLLMContainerDriver()
		spec, err := drv.ValidateLLMCreateSpec(ctx, userCred, lSku, input.LLMSpec)
		if err != nil {
			return input, errors.Wrap(err, "validate LLM create spec")
		}
		input.LLMSpec = spec
	}

	if len(input.MountedModels) > 0 {
		ids, err := validateMountedModelsAgainstLLMType(ctx, userCred, input.MountedModels, lSku.LLMType)
		if err != nil {
			return input, errors.Wrap(err, "validate mounted_models")
		}
		input.MountedModels = ids
	}

	drv := lSku.GetLLMContainerDriver()
	input, err = drv.ValidateLLMCreateData(ctx, userCred, lSku, input)
	if err != nil {
		return input, err
	}

	return input, nil
}

// normalizeLLMOwnerInput fills owner_kind/owner_id from the legacy deployment
// column and dual-writes llm_deployment_id for deployment-owned instances.
func normalizeLLMOwnerInput(input *api.LLMCreateInput) error {
	if input == nil {
		return nil
	}
	if input.OwnerId == "" && input.LLMDeploymentId != "" {
		input.OwnerKind = api.LLMOwnerKindDeployment
		input.OwnerId = input.LLMDeploymentId
	}
	if input.OwnerId == "" {
		return nil
	}
	if input.OwnerKind == "" {
		input.OwnerKind = api.LLMOwnerKindDeployment
	}
	switch input.OwnerKind {
	case api.LLMOwnerKindDeployment:
		if input.LLMDeploymentId == "" {
			input.LLMDeploymentId = input.OwnerId
		}
	case api.LLMOwnerKindCacheService:
		input.LLMDeploymentId = ""
	default:
		return httperrors.NewInputParameterError("invalid owner_kind %q", input.OwnerKind)
	}
	return nil
}

// inputSpecDist returns the distributed membership declared in the create spec.
func inputSpecDist(input *api.LLMCreateInput) api.DistMembership {
	if input == nil || input.LLMSpec == nil {
		return api.DistMembership{}
	}
	if e := input.LLMSpec.Engine(); e != nil {
		return e.Dist
	}
	return api.DistMembership{}
}

// inputSpecPDRole returns the PD role declared in the create spec.
func inputSpecPDRole(input *api.LLMCreateInput) string {
	if input == nil || input.LLMSpec == nil {
		return ""
	}
	if e := input.LLMSpec.Engine(); e != nil {
		return strings.ToLower(strings.TrimSpace(e.PD.Role))
	}
	return ""
}

// validateDistributedMemberWritePermission keeps dist placement internal.
// A caller may only supply it while attaching to a deployment (the group-create
// task always does) or as a system administrator.
func validateDistributedMemberWritePermission(userCred mcclient.TokenCredential, ownerId string, input *api.LLMCreateInput) error {
	if inputSpecDist(input).Nnodes < 2 {
		return nil
	}
	if ownerId != "" {
		return nil
	}
	if userCred != nil && userCred.HasSystemAdminPrivilege() {
		return nil
	}
	return httperrors.NewForbiddenError("dist fields are managed by the deployment task")
}

// validateDistributedMemberCreateInput enforces internal consistency for the
// distributed membership declared in llm_spec.
func validateDistributedMemberCreateInput(input *api.LLMCreateInput) error {
	d := inputSpecDist(input)
	if d.IsZero() {
		return nil
	}
	if d.Nnodes < 2 {
		if d.Rank != 0 || d.LeaderId != "" || d.MasterAddr != "" {
			return httperrors.NewInputParameterError("dist_rank, dist_leader_id and dist_master_addr require dist_nnodes >= 2")
		}
		return nil
	}
	if d.Rank < 0 || d.Rank >= d.Nnodes {
		return httperrors.NewInputParameterError("dist_rank must be within [0, dist_nnodes)")
	}
	if d.Group < 0 {
		return httperrors.NewInputParameterError("dist_group must be >= 0")
	}
	if d.Role == "" {
		return httperrors.NewInputParameterError("dist_role is required when dist_nnodes >= 2")
	}
	if d.Rank == 0 {
		if d.Role != api.LLM_DIST_ROLE_LEADER {
			return httperrors.NewInputParameterError("distributed leader must have dist_role=leader")
		}
		if d.LeaderId != "" {
			return httperrors.NewInputParameterError("distributed leader must not set dist_leader_id")
		}
		if d.MasterPort != 0 || d.DPRPCPort != 0 {
			return httperrors.NewInputParameterError("distributed leader must not set dist_master_port/dist_dp_rpc_port")
		}
	} else {
		if d.Role != api.LLM_DIST_ROLE_FOLLOWER {
			return httperrors.NewInputParameterError("distributed follower must have dist_role=follower and rank > 0")
		}
		if d.LeaderId == "" {
			return httperrors.NewInputParameterError("distributed follower requires dist_leader_id")
		}
	}
	return nil
}

// validatePDRoleCreateInput validates the PD role in spec and the cache role.
func validatePDRoleCreateInput(ownerId string, input *api.LLMCreateInput) error {
	if input == nil {
		return nil
	}
	pdRole := inputSpecPDRole(input)
	if pdRole != "" {
		if !api.IsLLMPDRole(pdRole) {
			return httperrors.NewInputParameterError("invalid pd role %q", pdRole)
		}
		if ownerId == "" {
			return httperrors.NewInputParameterError("pd role requires owner_kind/owner_id")
		}
		if input.OwnerKind != api.LLMOwnerKindDeployment {
			return httperrors.NewInputParameterError("pd role requires owner_kind=%s", api.LLMOwnerKindDeployment)
		}
		if pdRole == api.LLM_PD_ROLE_ROUTER && !inputSpecDist(input).IsZero() {
			return httperrors.NewInputParameterError("pd_role=router cannot set dist")
		}
		e := input.LLMSpec.EnsureEngine(driverTypeOfInput(input))
		e.PD = api.PDPlacement{Role: pdRole}
	}
	cacheRole := inputSpecCacheRole(input)
	if cacheRole == "" {
		return nil
	}
	if !api.IsLLMCacheInstanceRole(cacheRole) {
		return httperrors.NewInputParameterError("lmcache role %q must be server or coordinator", cacheRole)
	}
	if ownerId == "" {
		return httperrors.NewInputParameterError("lmcache role requires owner_kind/owner_id")
	}
	if input.OwnerKind != api.LLMOwnerKindCacheService {
		return httperrors.NewInputParameterError("lmcache role %q requires owner_kind=%s", cacheRole, api.LLMOwnerKindCacheService)
	}
	input.LLMSpec.EnsureLMCache().Role = cacheRole
	return nil
}

// inputSpecCacheRole returns the cache role declared in the create spec.
func inputSpecCacheRole(input *api.LLMCreateInput) string {
	if input == nil || input.LLMSpec == nil || input.LLMSpec.LMCache == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(input.LLMSpec.LMCache.Role))
}

// driverTypeOfInput picks the backend used to carry placement. The SKU type is
// not known here; the container driver normalizes it later if needed.
func driverTypeOfInput(input *api.LLMCreateInput) string {
	if input != nil && input.LLMSpec != nil {
		if input.LLMSpec.SGLang != nil {
			return string(api.LLM_CONTAINER_SGLANG)
		}
	}
	return string(api.LLM_CONTAINER_VLLM)
}

func (man *SLLMManager) BatchCreateValidateCreateData(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, input api.LLMCreateInput) (*jsonutils.JSONDict, error) {
	data, err := man.ValidateCreateData(ctx, userCred, ownerId, query, &input)
	if err != nil {
		return nil, err
	}
	return data.JSON(data), nil
}

func (man *SLLMManager) ListItemFilter(ctx context.Context, q *sqlchemy.SQuery, userCred mcclient.TokenCredential, input api.LLMListInput) (*sqlchemy.SQuery, error) {
	q, err := man.SLLMBaseManager.ListItemFilter(ctx, q, userCred, input.LLMBaseListInput)
	if err != nil {
		return q, errors.Wrap(err, "VirtualResourceBaseManager.ListItemFilter")
	}

	if len(input.LLMSku) > 0 {
		skuObj, err := GetLLMSkuManager().FetchByIdOrName(ctx, userCred, input.LLMSku)
		if err != nil {
			if errors.Cause(err) == sql.ErrNoRows {
				return nil, httperrors.NewResourceNotFoundError2(GetLLMSkuManager().KeywordPlural(), input.LLMSku)
			} else {
				return nil, errors.Wrap(err, "GetLLMSkuManager.FetchByIdOrName")
			}
		}
		q = q.Equals("llm_sku_id", skuObj.GetId())
	}
	if len(input.LLMImage) > 0 {
		imgObj, err := GetLLMImageManager().FetchByIdOrName(ctx, userCred, input.LLMImage)
		if err != nil {
			if errors.Cause(err) == sql.ErrNoRows {
				return nil, httperrors.NewResourceNotFoundError2(GetLLMImageManager().KeywordPlural(), input.LLMImage)
			} else {
				return nil, errors.Wrap(err, "LLMImageManager.FetchByIdOrName")
			}
		}
		q = q.Equals("llm_image_id", imgObj.GetId())
	}
	if len(input.LLMType) > 0 {
		skuQ := GetLLMSkuManager().Query().SubQuery()
		q = q.Join(skuQ, sqlchemy.Equals(q.Field("llm_sku_id"), skuQ.Field("id")))
		q = q.Filter(sqlchemy.Equals(skuQ.Field("llm_type"), input.LLMType))
	}
	if len(input.LLMTypes) > 0 {
		skuQ := GetLLMSkuManager().Query().SubQuery()
		q = q.Join(skuQ, sqlchemy.Equals(q.Field("llm_sku_id"), skuQ.Field("id")))
		q = q.Filter(sqlchemy.In(skuQ.Field("llm_type"), input.LLMTypes))
	}
	if len(input.LLMDeployment) > 0 {
		modelObj, err := GetLLMDeploymentManager().FetchByIdOrName(ctx, userCred, input.LLMDeployment)
		if err != nil {
			if errors.Cause(err) == sql.ErrNoRows {
				return nil, httperrors.NewResourceNotFoundError2(GetLLMDeploymentManager().KeywordPlural(), input.LLMDeployment)
			}
			return nil, errors.Wrap(err, "GetLLMDeploymentManager.FetchByIdOrName")
		}
		q = filterByOwner(q, api.LLMOwnerKindDeployment, modelObj.GetId())
	}
	if input.LLMDeploymentId != "" {
		q = filterByOwner(q, api.LLMOwnerKindDeployment, input.LLMDeploymentId)
	}
	if input.OwnerId != "" {
		kind := input.OwnerKind
		if kind == "" {
			kind = api.LLMOwnerKindDeployment
		}
		q = filterByOwner(q, kind, input.OwnerId)
	}
	if input.DistRole != "" {
		q = FilterBySpecIndex(q, "dist_role", api.SpecStr(input.DistRole))
	}
	if input.DistGroup != nil {
		q = FilterBySpecIndex(q, "dist_group", api.SpecInt(*input.DistGroup))
	}
	if input.DistRank != nil {
		q = FilterBySpecIndex(q, "dist_rank", api.SpecInt(*input.DistRank))
	}
	if input.DistNnodes != nil {
		q = FilterBySpecIndex(q, "dist_nnodes", api.SpecInt(*input.DistNnodes))
	}
	if input.DistLeaderId != "" {
		q = FilterBySpecIndex(q, "dist_leader_id", api.SpecStr(input.DistLeaderId))
	}
	if input.PDRole != "" {
		q = FilterBySpecIndex(q, "pd_role", api.SpecStr(input.PDRole))
	}
	if input.LMCacheRole != "" {
		q = FilterBySpecIndex(q, "lmcache_role", api.SpecStr(input.LMCacheRole))
	}
	if len(input.SpecFilter) > 0 {
		filters, err := ParseSpecFilters(input.SpecFilter)
		if err != nil {
			return nil, httperrors.NewInputParameterError("%s", err.Error())
		}
		for _, f := range filters {
			q = FilterBySpecIndex(q, f.Key, f.Value)
		}
	}
	// KV-cache pods are hidden from the generic inference instance list when
	// the caller asks for it; show/detail requests must leave them visible.
	if input.ExcludeCachePods {
		q = q.Filter(sqlchemy.OR(
			sqlchemy.IsNullOrEmpty(q.Field("owner_kind")),
			sqlchemy.NotEquals(q.Field("owner_kind"), api.LLMOwnerKindCacheService),
		))
	}

	return q, nil
}

func (man *SLLMManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.LLMListDetails {
	virtRows := man.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	llms := []SLLM{}
	jsonutils.Update(&llms, objs)
	res := make([]api.LLMListDetails, len(objs))
	for i := 0; i < len(res); i++ {
		res[i].VirtualResourceDetails = virtRows[i]
	}

	ids := make([]string, len(llms))
	skuIds := make([]string, len(llms))
	imgIds := make([]string, len(llms))
	serverIds := []string{}
	networkIds := []string{}
	for idx, llm := range llms {
		ids[idx] = llm.Id
		skuIds[idx] = llm.LLMSkuId
		imgIds[idx] = llm.LLMImageId
		if !utils.IsInArray(llm.CmpId, serverIds) {
			serverIds = append(serverIds, llm.CmpId)
		}
		if len(llm.NetworkId) > 0 {
			networkIds = append(networkIds, llm.NetworkId)
		}
		mountedModelInfo, _ := llm.FetchMountedModelInfo()
		res[idx].MountedModelInfos = mountedModelInfo
		res[idx].NetworkType = llm.NetworkType
		res[idx].NetworkId = llm.NetworkId
		res[idx].OwnerKind = llm.OwnerKind
		res[idx].OwnerId = llm.OwnerId
		res[idx].LLMDeploymentId = llm.DeploymentId()
		res[idx].DistRole = llm.GetDistRole()
		res[idx].DistRank = llm.GetDistRank()
		res[idx].DistNnodes = llm.GetDistNnodes()
		res[idx].DistLeaderId = llm.GetDistLeaderId()
		res[idx].DistGroup = llm.GetDistGroup()
		res[idx].DistMasterAddr = llm.GetDistMasterAddr()
		res[idx].DistMasterPort = llm.GetDistMasterPort()
		res[idx].DistDPRPCPort = llm.GetDistDPRPCPort()
		res[idx].PDRole = llm.GetPDRole()
		res[idx].LMCacheRole = llm.CacheRole()
		res[idx].FailureReason = llm.FailureReason
	}

	// fetch volume
	volumeQ := GetVolumeManager().Query().In("llm_Id", ids)
	volumes := []SVolume{}
	db.FetchModelObjects(GetVolumeManager(), volumeQ, &volumes)
	for _, volume := range volumes {
		for i, id := range ids {
			if id == volume.LLMId {
				res[i].Volume = api.Volume{
					Id:          volume.CmpId,
					Name:        volume.Name,
					TemplateId:  volume.TemplateId,
					StorageType: volume.StorageType,
					SizeMB:      volume.SizeMB,
				}
			}
		}
	}

	// fetch sku
	skus := make(map[string]SLLMSku)
	err := db.FetchModelObjectsByIds(GetLLMSkuManager(), "id", skuIds, &skus)
	if err == nil {
		for i := range llms {
			if sku, ok := skus[llms[i].LLMSkuId]; ok {
				res[i].LLMSku = sku.Name
				res[i].LLMType = sku.LLMType
				res[i].VcpuCount = sku.Cpu
				res[i].VmemSizeMb = sku.Memory
				res[i].Devices = sku.Devices
				if llms[i].BandwidthMb != 0 {
					res[i].EffectBandwidthMbps = llms[i].BandwidthMb
				} else {
					res[i].EffectBandwidthMbps = sku.Bandwidth
				}
			}
		}
	} else {
		log.Errorf("FetchModelObjectsByIds LLMSkuManager fail %s", err)
	}

	// fetch image
	images := make(map[string]SLLMImage)
	err = db.FetchModelObjectsByIds(GetLLMImageManager(), "id", imgIds, &images)
	if err == nil {
		for i := range llms {
			if image, ok := images[llms[i].LLMImageId]; ok {
				res[i].LLMImage = image.Name
				res[i].LLMImageLable = image.ImageLabel
				res[i].LLMImageName = image.ImageName
				res[i].AppName = image.AppName
			}
		}
	} else {
		log.Errorf("FetchModelObjectsByIds GetLLMImageManager fail %s", err)
	}

	// fetch network
	if len(networkIds) > 0 {
		networks, err := fetchNetworks(ctx, userCred, networkIds)
		if err == nil {
			for i, llm := range llms {
				if net, ok := networks[llm.NetworkId]; ok {
					res[i].Network = net.Name
				}
			}
		} else {
			log.Errorf("fail to retrieve network info %s", err)
		}
	}

	// fetch host
	if len(serverIds) > 0 {
		// allow query cmp server
		serverMap := make(map[string]computeapi.ServerDetails)
		s := auth.GetAdminSession(ctx, options.Options.Region)
		params := computeoptions.ServerListOptions{}
		limit := 1000
		params.Limit = &limit
		details := true
		params.Details = &details
		params.Scope = "maxallowed"
		offset := 0
		for offset < len(serverIds) {
			lastIdx := offset + limit
			if lastIdx > len(serverIds) {
				lastIdx = len(serverIds)
			}
			params.Id = serverIds[offset:lastIdx]
			results, err := compute.Servers.List(s, jsonutils.Marshal(params))
			if err != nil {
				log.Errorf("query servers fails %s", err)
				break
			} else {
				offset = lastIdx
				for i := range results.Data {
					guest := computeapi.ServerDetails{}
					err := results.Data[i].Unmarshal(&guest)
					if err == nil {
						serverMap[guest.Id] = guest
					}
				}
			}
		}

		for i := range llms {
			llmStatus := api.LLM_STATUS_UNKNOWN
			llm := llms[i]
			if guest, ok := serverMap[llm.CmpId]; ok {
				// find guest
				if len(guest.Containers) == 0 {
					llmStatus = api.LLM_LLM_STATUS_NO_CONTAINER
				} else {
					llmCtr := guest.Containers[0]
					if llmCtr == nil {
						llmStatus = api.LLM_LLM_STATUS_NO_CONTAINER
					} else {
						llmStatus = llmCtr.Status
					}
				}

				res[i].Server = guest.Name
				res[i].StartTime = guest.LastStartAt
				res[i].Host = guest.Host
				res[i].HostId = guest.HostId
				res[i].HostAccessIp = guest.HostAccessIp
				res[i].HostEIP = guest.HostEIP
				res[i].Zone = guest.Zone
				res[i].ZoneId = guest.ZoneId
				res[i].VcpuCount = guest.VcpuCount
				res[i].VmemSizeMb = guest.VmemSize

				adbMappedPort := -1
				// for j := range res[i].AccessInfo {
				// 	res[i].AccessInfo[j].DesktopIp = guest.IPs
				// 	res[i].AccessInfo[j].ServerIp = guest.HostAccessIp
				// 	res[i].AccessInfo[j].PublicIp = guest.HostEIP
				// 	/*if res[i].AccessInfo[j].ListenPort == api.DESKTOP_ADB_PORT {
				// 		adbMappedPort = res[i].AccessInfo[j].AccessPort
				// 	}*/
				// }

				if adbMappedPort >= 0 {
					res[i].AdbAccess = fmt.Sprintf("%s:%d", guest.HostAccessIp, adbMappedPort)
					if len(res[i].HostEIP) > 0 {
						res[i].AdbPublic = fmt.Sprintf("%s:%d", guest.HostEIP, adbMappedPort)
					}
				}
			} else {
				llmStatus = api.LLM_LLM_STATUS_NO_SERVER
			}
			res[i].LLMStatus = llmStatus
		}
	}

	return res
}

func (lm *SLLMManager) OnCreateComplete(ctx context.Context, items []db.IModel, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data []jsonutils.JSONObject) {
	parentTaskId, _ := data[0].GetString("parent_task_id")
	err := runBatchCreateTask(ctx, items, userCred, data, "LLMBatchCreateTask", parentTaskId)
	if err != nil {
		for i := range items {
			llm := items[i].(*SLLM)
			llm.SetStatus(ctx, userCred, api.LLM_STATUS_CREATE_FAIL, err.Error())
		}
	}
}

func runBatchCreateTask(
	ctx context.Context,
	items []db.IModel,
	userCred mcclient.TokenCredential,
	data []jsonutils.JSONObject,
	taskName string,
	parentTaskId string,
) error {
	taskItems := make([]db.IStandaloneModel, len(items))
	for i, t := range items {
		taskItems[i] = t.(db.IStandaloneModel)
	}
	params := jsonutils.NewDict()
	params.Set("data", jsonutils.NewArray(data...))

	task, err := taskman.TaskManager.NewParallelTask(ctx, taskName, taskItems, userCred, params, parentTaskId, "")
	if err != nil {
		return errors.Wrapf(err, "NewParallelTask %s", taskName)
	}

	return task.ScheduleRun(nil)
}

func (llm *SLLM) CustomizeDelete(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) error {
	return llm.StartDeleteTask(ctx, userCred, "")
}

// SetStatus overrides the base implementation to push replica health updates
// to the parent SLLMDeployment whenever the instance crosses the running
// boundary or enters/leaves a deployment-relevant failure status.
func (llm *SLLM) SetStatus(ctx context.Context, userCred mcclient.TokenCredential, status string, reason string) error {
	oldStatus := llm.Status
	// Deletion is terminal for the instance lifecycle: concurrent restart,
	// start/stop or syncstatus tasks must not move it back to a non-delete
	// status while the delete task is tearing the server down.
	if IsLLMDeleting(oldStatus) &&
		status != api.LLM_STATUS_START_DELETE &&
		status != api.LLM_STATUS_DELETING &&
		status != api.LLM_STATUS_DELETE_FAILED &&
		status != api.LLM_STATUS_DELETED {
		log.Infof("SLLM.SetStatus: instance %s(%s) is %s, ignore status %s (%s)", llm.Name, llm.Id, oldStatus, status, reason)
		return nil
	}
	effectiveReason := reason
	if IsLLMFailureStatus(status) {
		normalized := NormalizeLLMFailureReason(reason)
		if normalized == "" {
			normalized = reason
		}
		effectiveReason = mergeLLMFailureReason(llm.FailureReason, normalized)
	}
	if err := llm.SLLMBase.SetStatus(ctx, userCred, status, effectiveReason); err != nil {
		return err
	}
	reasonChanged, err := llm.updateFailureReason(ctx, userCred, status, effectiveReason)
	if err != nil {
		return err
	}
	owner, err := llm.Owner()
	if err != nil {
		log.Warningf("SLLM.SetStatus: resolve owner: %s", err)
		return nil
	}
	if owner == nil {
		return nil
	}
	if oldStatus != llm.Status || reasonChanged {
		if err := owner.OnChildStatusChanged(ctx, userCred, llm, oldStatus); err != nil {
			log.Warningf("SLLM.SetStatus: %s %s: %s", owner.OwnerKind(), owner.GetId(), err)
		}
	}
	return nil
}

func (llm *SLLM) updateFailureReason(ctx context.Context, userCred mcclient.TokenCredential, status string, reason string) (bool, error) {
	newReason := ""
	if IsLLMFailureStatus(status) {
		newReason = reason
	}
	if llm.FailureReason == newReason {
		return false, nil
	}
	if _, err := db.Update(llm, func() error {
		llm.FailureReason = newReason
		return nil
	}); err != nil {
		return false, errors.Wrap(err, "update failure reason")
	}
	if status == llm.Status && IsLLMFailureStatus(status) {
		notes := fmt.Sprintf("%s: %s", status, newReason)
		db.OpsLog.LogEvent(llm, db.ACT_UPDATE_STATUS, notes, userCred)
		logclient.AddSimpleActionLog(llm, logclient.ACT_UPDATE_STATUS, notes, userCred, false)
	}
	return true, nil
}

func shouldSyncDeploymentOnLLMStatusChange(oldStatus string, newStatus string) bool {
	if oldStatus == newStatus {
		return false
	}
	if oldStatus == api.LLM_STATUS_RUNNING || newStatus == api.LLM_STATUS_RUNNING {
		return true
	}
	return isDeploymentReplicaFailureStatus(oldStatus) != isDeploymentReplicaFailureStatus(newStatus)
}

func (llm *SLLM) GetLLMSku(skuId string) (*SLLMSku, error) {
	if len(skuId) == 0 {
		skuId = llm.LLMSkuId
	}
	sku, err := GetLLMSkuManager().FetchById(skuId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch LLMSku")
	}
	return sku.(*SLLMSku), nil
}

func (llm *SLLM) ValidateUpdateData(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.LLMUpdateInput) (api.LLMUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = llm.SLLMBase.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate VirtualResourceBaseUpdateInput")
	}

	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil {
		return input, errors.Wrap(err, "fetch LLMSku")
	}

	if len(input.MountedModels) > 0 {
		ids, err := validateMountedModelsAgainstLLMType(ctx, userCred, input.MountedModels, sku.LLMType)
		if err != nil {
			return input, errors.Wrap(err, "validate mounted_models")
		}
		input.MountedModels = ids
	}

	drv := sku.GetLLMContainerDriver()
	out, err := drv.ValidateLLMUpdateData(ctx, userCred, llm, sku, &input)
	if err != nil {
		return input, err
	}
	if out != nil {
		input = *out
	}

	if input.LLMSpec == nil {
		return input, nil
	}
	spec, err := drv.ValidateLLMUpdateSpec(ctx, userCred, llm, input.LLMSpec)
	if err != nil {
		return input, errors.Wrap(err, "validate LLM update spec")
	}
	input.LLMSpec = spec
	return input, nil
}

func (llm *SLLM) GetLargeLanguageModelName(name string) (modelName string, modelTag string, err error) {
	if name == "" {
		return "", "", errors.Wrap(errors.ErrInvalidStatus, "model name is empty")
	}
	parts := strings.Split(name, ":")
	modelName = parts[0]
	modelTag = "latest"
	if len(parts) == 2 {
		modelTag = parts[1]
	}
	return
}

func (llm *SLLM) GetLLMImage() (*SLLMImage, error) {
	return llm.getImage(llm.LLMImageId)
}

func (llm *SLLM) GetLLMSContainer(ctx context.Context) (*computeapi.SContainer, error) {
	llmCtr, err := llm.GetLLMContainer()
	if err != nil {
		return nil, errors.Wrap(err, "GetLLMContainer")
	}
	return llmCtr.GetSContainer(ctx)
}

func (llm *SLLM) GetLLMContainer() (*SLLMContainer, error) {
	return GetLLMContainerManager().FetchByLLMId(llm.Id)
}

func (llm *SLLM) SyncLLMContainer(ctx context.Context, userCred mcclient.TokenCredential, server *computeapi.ServerDetails) (*SLLMContainer, error) {
	curCtr, _ := llm.GetLLMContainer()
	if curCtr != nil {
		return curCtr, nil
	}
	drv := llm.GetLLMContainerDriver()
	ctr, err := drv.GetPrimaryContainer(ctx, llm, server.Containers)
	if err != nil {
		return nil, errors.Wrap(err, "GetPrimaryContainer")
	}
	llmCtr, err := GetLLMContainerManager().CreateOnLLM(ctx, userCred, llm.GetOwnerId(), llm, ctr.Id, ctr.Name)
	if nil != err {
		return nil, errors.Wrapf(err, "create llm container on llm %s", ctr.Id)
	}
	return llmCtr, nil
}

func (llm *SLLM) GetLLMContainerDriver() ILLMContainerDriver {
	sku, _ := llm.GetLLMSku(llm.LLMSkuId)
	return sku.GetLLMContainerDriver()
}

func (llm *SLLM) StartCreateTask(ctx context.Context, userCred mcclient.TokenCredential, input api.LLMCreateInput, parentTaskId string) error {
	llm.SetStatus(ctx, userCred, commonapi.STATUS_CREATING, "")
	params := jsonutils.Marshal(input).(*jsonutils.JSONDict)
	var err = func() error {
		task, err := taskman.TaskManager.NewTask(ctx, "LLMCreateTask", llm, userCred, params, parentTaskId, "", nil)
		if err != nil {
			return errors.Wrapf(err, "NewTask")
		}
		return task.ScheduleRun(params)
	}()
	if err != nil {
		llm.SetStatus(ctx, userCred, api.LLM_STATUS_CREATE_FAIL, err.Error())
		return err
	}
	return nil
}

func (llm *SLLM) StartPullModelTask(ctx context.Context, userCred mcclient.TokenCredential, input *jsonutils.JSONDict, parentTaskId string) error {
	task, err := taskman.TaskManager.NewTask(ctx, "LLMPullModelTask", llm, userCred, input, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrapf(err, "NewTask")
	}
	return task.ScheduleRun(nil)
}

func (llm *SLLM) StartDeleteTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	llm.SetStatus(ctx, userCred, api.LLM_STATUS_START_DELETE, "StartDeleteTask")
	task, err := taskman.TaskManager.NewTask(ctx, "LLMDeleteTask", llm, userCred, nil, parentTaskId, "", nil)
	if err != nil {
		return err
	}
	return task.ScheduleRun(nil)
}

func (llm *SLLM) ServerCreate(ctx context.Context, userCred mcclient.TokenCredential, s *mcclient.ClientSession, input *api.LLMCreateInput) (string, error) {
	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if nil != err {
		return "", errors.Wrap(err, "GetLLMSku")
	}
	llmImage, err := llm.GetLLMImage()
	if nil != err {
		return "", errors.Wrap(err, "GetLLMImage")
	}

	data, err := GetLLMPodCreateInput(ctx, userCred, input, llm, sku, llmImage, "")
	if nil != err {
		return "", errors.Wrap(err, "GetPodCreateInput")
	}
	log.Infof("PodCreateInput Data: %s", jsonutils.Marshal(data).String())

	resp, err := compute.Servers.Create(s, jsonutils.Marshal(data))
	if nil != err {
		return "", errors.Wrap(err, "Servers.Create")
	}
	id, err := resp.GetString("id")
	if nil != err {
		return "", errors.Wrap(err, "resp.GetString")
	}

	return id, nil
}

// rejectDistributedMemberLifecycle blocks per-instance lifecycle actions on
// members of a multi-host replica. vLLM/SGLang ranks must start, stop and
// restart together, so only the deployment-level action is safe.
func (llm *SLLM) rejectDistributedMemberLifecycle(action string) error {
	if llm == nil || !llm.IsDistributedMember() {
		return nil
	}
	return httperrors.NewConflictError(
		"llm %s is a member of distributed replica group %d; perform %s on the llm deployment instead",
		llm.Name, llm.GetDistGroup(), action)
}

func (llm *SLLM) PerformStart(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	if err := llm.rejectDistributedMemberLifecycle("start"); err != nil {
		return nil, err
	}
	// can't start while it's already running
	if utils.IsInStringArray(llm.Status, computeapi.VM_RUNNING_STATUS) {
		return nil, errors.Wrapf(errors.ErrInvalidStatus, "llm id: %s status: %s", llm.Id, llm.Status)
	}

	if _, err := llm.GetVolume(); err != nil {
		if errors.Cause(err) != errors.ErrNotFound {
			return nil, errors.Wrap(err, "GetVolume")
		}
		// Diskless instances are fine; only SKUs that request a data disk
		// require the volume to exist.
		sku, skuErr := llm.GetLLMSku(llm.LLMSkuId)
		if skuErr != nil {
			return nil, errors.Wrap(skuErr, "GetLLMSku")
		}
		if SkuHasDataDisk(sku) {
			return nil, errors.Wrapf(errors.ErrNotSupported, "llm id: %s missing volume", llm.Id)
		}
	}
	taskinput := &api.LLMRestartTaskInput{
		LLMId:     llm.Id,
		LLMStatus: api.LLM_STATUS_READY,
	}
	_, err := llm.StartRestartTask(ctx, userCred, taskinput, "")
	if err != nil {
		return nil, errors.Wrap(err, "StartRestartTask")
	}
	return nil, nil
}

func (d *SLLM) StartStartTaskInternal(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	d.SetStatus(ctx, userCred, computeapi.VM_STARTING, "")
	task, err := taskman.TaskManager.NewTask(ctx, "LLMStartTask", d, userCred, nil, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrapf(err, "NewTask")
	}
	return task.ScheduleRun(nil)
}

func (llm *SLLM) StartStartTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	task, err := taskman.TaskManager.NewTask(ctx, "LLMStartTask", llm, userCred, nil, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask")
	}
	return task.ScheduleRun(nil)
}

func (llm *SLLM) PerformStop(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	if err := llm.rejectDistributedMemberLifecycle("stop"); err != nil {
		return nil, err
	}
	if llm.Status == computeapi.VM_READY {
		return nil, errors.Wrapf(errors.ErrInvalidStatus, "llm id: %s status: %s", llm.Id, llm.Status)
	}
	llm.SetStatus(ctx, userCred, computeapi.VM_START_STOP, "perform stop")
	err := llm.StartLLMStopTask(ctx, userCred, "", false)
	if err != nil {
		return nil, errors.Wrap(err, "StartStopTask")
	}
	return nil, nil
}

func (llm *SLLM) ValidateRestartInput(ctx context.Context, userCred mcclient.TokenCredential, input *api.LLMRestartInput) (*api.LLMRestartTaskInput, error) {
	if input == nil {
		input = &api.LLMRestartInput{}
	}
	if len(llm.CmpId) == 0 {
		return nil, errors.Wrap(errors.ErrInvalidStatus, "empty cmp_id")
	}

	srv, err := llm.GetServer(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "GetServer")
	}

	if !input.Force {
		if (llm.Status != api.LLM_STATUS_READY && llm.Status != api.LLM_STATUS_RUNNING) || (srv.Status != computeapi.VM_READY && !utils.IsInArray(srv.Status, computeapi.VM_RUNNING_STATUS)) {
			return nil, errors.Wrapf(errors.ErrInvalidStatus, "invalid llm status %s", llm.Status)
		}
	}

	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil {
		return nil, errors.Wrap(err, "GetLLMSku")
	}

	return &api.LLMRestartTaskInput{
		ImageId: sku.GetLLMImageId(),
		Force:   input.Force,
	}, nil
}

func (llm *SLLM) PerformRestart(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input *api.LLMRestartInput) (jsonutils.JSONObject, error) {
	if err := llm.rejectDistributedMemberLifecycle("restart"); err != nil {
		return nil, err
	}
	taskInput, err := llm.ValidateRestartInput(ctx, userCred, input)
	if err != nil {
		return nil, errors.Wrap(err, "ValidateRestartInput")
	}
	_, err = llm.StartRestartTask(ctx, userCred, taskInput, "")
	if err != nil {
		return nil, errors.Wrap(err, "StartRestartTask")
	}
	return nil, nil
}

func (llm *SLLM) StartRestartTask(ctx context.Context, userCred mcclient.TokenCredential, params *api.LLMRestartTaskInput, parentTaskId string) (*taskman.STask, error) {
	key := "perform_restart"
	if params.ResetDataDisk {
		key = "perform_reset"
	}
	llm.SetStatus(ctx, userCred, api.LLM_STATUS_START_RESTART, key)
	taskName := "LLMRestartTask"
	if params.ResetDataDisk {
		taskName = "LLMResetTask"
	}
	params.LLMId = llm.Id
	task, err := taskman.TaskManager.NewTask(ctx, taskName, llm, userCred, jsonutils.Marshal(params).(*jsonutils.JSONDict), parentTaskId, "", nil)
	if err != nil {
		return nil, errors.Wrap(err, "NewTask")
	}
	if err := task.ScheduleRun(nil); err != nil {
		return nil, errors.Wrap(err, "ScheduleRun")
	}
	return task, nil
}

func (llm *SLLM) PerformReset(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input *api.LLMRestartInput) (jsonutils.JSONObject, error) {
	if err := llm.rejectDistributedMemberLifecycle("reset"); err != nil {
		return nil, err
	}
	taskInput, err := llm.ValidateRestartInput(ctx, userCred, input)
	if err != nil {
		return nil, errors.Wrap(err, "ValidateRestartInput")
	}
	_, err = llm.StartResetTask(ctx, userCred, taskInput, "")
	if err != nil {
		return nil, errors.Wrap(err, "StartRestartTask")
	}
	return nil, nil
}

func (llm *SLLM) StartResetTask(ctx context.Context, userCred mcclient.TokenCredential, params *api.LLMRestartTaskInput, parentTaskId string) (*taskman.STask, error) {
	llm.SetStatus(ctx, userCred, api.LLM_STATUS_START_RESTART, "perform_reset")
	task, err := taskman.TaskManager.NewTask(ctx, "LLMResetTask", llm, userCred, jsonutils.Marshal(params).(*jsonutils.JSONDict), parentTaskId, "", nil)
	if err != nil {
		return nil, errors.Wrapf(err, "NewTask")
	}
	if err := task.ScheduleRun(nil); err != nil {
		return nil, errors.Wrap(err, "ScheduleRun")
	}
	return task, nil
}

func (llm *SLLM) NotifyRequest(ctx context.Context, userCred mcclient.TokenCredential, action notify.SAction, model jsonutils.JSONObject, success bool) {
	obj := func(ctx context.Context, details *jsonutils.JSONDict) {}
	if model != nil {
		obj = func(ctx context.Context, details *jsonutils.JSONDict) {
			details.Set("customize_details", model)
		}
	}
	notifyclient.EventNotify(ctx, userCred, notifyclient.SEventNotifyParam{
		Obj:                 llm,
		Action:              action,
		ObjDetailsDecorator: obj,
		IsFail:              !success,
		ResourceType:        notifyapi.TOPIC_RESOURCE_LLM,
	})
}

func (llm *SLLM) StartLLMStopTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string, force bool) error {
	params := jsonutils.NewDict()
	if force {
		params.Set("force", jsonutils.JSONTrue)
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMStopTask", llm, userCred, params, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask")
	}
	err = task.ScheduleRun(nil)
	if err != nil {
		return errors.Wrap(err, "ScheduleRun")
	}
	return nil
}

func (llm *SLLM) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	if err := llm.rejectDistributedMemberLifecycle("delete"); err != nil {
		return err
	}
	if err := llm.SLLMBase.ValidateDeleteCondition(ctx, info); err != nil {
		return err
	}
	// Check for associated MCPAgents
	cnt, err := GetMCPAgentManager().Query().Equals("llm_id", llm.Id).CountWithError()
	if err != nil {
		return errors.Wrap(err, "GetMCPAgentManager().Query().CountWithError")
	}
	if cnt > 0 {
		return httperrors.NewConflictError("LLM is being used by %d MCPAgents", cnt)
	}
	cnt, err = GetLLMRouterAgentManager().Query().Equals("llm_id", llm.Id).CountWithError()
	if err != nil {
		return errors.Wrap(err, "GetLLMRouterAgentManager().Query().CountWithError")
	}
	if cnt > 0 {
		return httperrors.NewConflictError("LLM is being used by %d LLMRouterAgents", cnt)
	}
	return nil
}

func (llm *SLLM) WaitContainerStatus(ctx context.Context, userCred mcclient.TokenCredential, targetStatus []string, timeoutSecs int) (*computeapi.SContainer, error) {
	llmCtr, err := llm.GetLLMContainer()
	if err != nil {
		return nil, errors.Wrap(err, "GetLLMContainer")
	}
	return llmutils.WaitContainerStatus(ctx, llmCtr.CmpId, targetStatus, timeoutSecs)
}

func (llm *SLLM) PerformSyncstatus(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data api.LLMSyncStatusInput) (jsonutils.JSONObject, error) {
	llm.SetStatus(ctx, userCred, api.LLM_STATUS_START_SYNCSTATUS, "perform syncstatus")
	err := llm.StartSyncStatusTask(ctx, userCred, "")
	if err != nil {
		return nil, errors.Wrap(err, "StartSyncStatusTask")
	}
	return nil, nil
}

func (llm *SLLM) StartSyncStatusTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	task, err := taskman.TaskManager.NewTask(ctx, "LLMSyncStatusTask", llm, userCred, nil, parentTaskId, "")
	if err != nil {
		return errors.Wrap(err, "NewTask")
	}
	err = task.ScheduleRun(nil)
	if err != nil {
		return errors.Wrap(err, "ScheduleRun")
	}
	return nil
}

func (llm *SLLM) FindAccessInfos(protocol string) ([]SAccessInfo, error) {
	q := GetAccessInfoManager().Query()
	q = q.Equals("llm_id", llm.Id)
	if protocol != "" {
		q = q.Equals("protocol", protocol)
	}

	accessInfos := make([]SAccessInfo, 0)
	err := db.FetchModelObjects(GetAccessInfoManager(), q, &accessInfos)
	if err != nil {
		return nil, errors.Wrap(err, "FetchModelObjects")
	}

	if len(accessInfos) == 0 {
		return nil, errors.ErrNotFound
	}
	return accessInfos, nil
}

func (llm *SLLM) FindAllAccessInfos() ([]SAccessInfo, error) {
	return llm.FindAccessInfos("")
}

func (llm *SLLM) FindAccessInfoByEnv(protocol string, envKey string) (*SAccessInfo, error) {
	ainfos, err := llm.FindAccessInfos(protocol)
	if err != nil {
		return nil, errors.Wrapf(err, "FindAccessInfo by env %s", envKey)
	}
	for _, ainfo := range ainfos {
		for _, env := range ainfo.PortMappingEnvs {
			if env.Key == envKey {
				return &ainfo, nil
			}
		}
	}
	return nil, errors.ErrNotFound
}

func (llm *SLLM) getHostAccessIp(ctx context.Context, isPublic bool) (string, error) {
	server, err := llm.GetServer(ctx)
	if err != nil {
		return "", errors.Wrap(err, "GetServer")
	}
	if isPublic {
		return server.HostEIP, nil
	}
	return server.HostAccessIp, nil
}

func (llm *SLLM) GetHostEIP(ctx context.Context) (string, error) {
	return llm.getHostAccessIp(ctx, true)
}

type LLMAccessInfoInput struct {
	HostInternalIp string
	HostPublicIp   string
	ServerIp       string
	AccessInfos    []SAccessInfo
}

func (llm *SLLM) GetLLMAccessInfoInput(ctx context.Context, userCred mcclient.TokenCredential) (*LLMAccessInfoInput, error) {
	accessInfos, _ := llm.FindAllAccessInfos()
	server, err := llm.GetServer(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "GetServer")
	}
	hostInternalIp := server.HostAccessIp
	hostPublicIp := server.HostEIP
	ips := strings.Split(strings.TrimSpace(server.IPs), ",")
	if len(ips) == 0 || len(strings.TrimSpace(ips[0])) == 0 {
		return nil, errors.Error("server IPs is empty")
	}
	serverIp := strings.TrimSpace(ips[0])
	return &LLMAccessInfoInput{
		HostInternalIp: hostInternalIp,
		HostPublicIp:   hostPublicIp,
		ServerIp:       serverIp,
		AccessInfos:    accessInfos,
	}, nil
}

func (llm *SLLM) GetLLMAccessUrlInfo(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (*api.LLMAccessUrlInfo, error) {
	if llm.CmpId == "" {
		return nil, nil
	}
	input, err := llm.GetLLMAccessInfoInput(ctx, userCred)
	if err != nil {
		return nil, errors.Wrap(err, "GetLLMAccessInfoInput")
	}

	return llm.GetLLMContainerDriver().GetLLMAccessUrlInfo(ctx, userCred, llm, input)
}

func (llm *SLLM) GetDetailsUrl(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (*api.LLMAccessUrlInfo, error) {
	return llm.GetLLMAccessUrlInfo(ctx, userCred, query)
}

func GetLLMAccessUrlInfo(ctx context.Context, userCred mcclient.TokenCredential, llm *SLLM, input *LLMAccessInfoInput, protocol string, defaultPort int) (*api.LLMAccessUrlInfo, error) {
	port := defaultPort
	accessUrl := input.ServerIp
	hasPortMapping := false
	if len(input.AccessInfos) != 0 {
		hasPortMapping = true
		aInfo := input.AccessInfos[0]
		port = aInfo.AccessPort
		accessUrl = input.HostInternalIp
		if input.HostPublicIp != "" {
			accessUrl = input.HostPublicIp
		}
	}

	ret := &api.LLMAccessUrlInfo{
		LoginUrl: fmt.Sprintf("%s://%s:%d", protocol, accessUrl, port),
	}
	if hasPortMapping {
		ret.InternalUrl = fmt.Sprintf("%s://%s:%d", protocol, input.HostInternalIp, port)
		if input.HostPublicIp != "" {
			ret.PublicUrl = fmt.Sprintf("%s://%s:%d", protocol, input.HostPublicIp, port)
		}
	}

	return ret, nil
}

func (llm *SLLM) GetDetailsLoginInfo(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (*api.LLMAccessInfo, error) {
	if llm.CmpId == "" {
		return nil, nil
	}
	accessUrl, err := llm.GetLLMAccessUrlInfo(ctx, userCred, query)
	if err != nil {
		return nil, errors.Wrap(err, "GetLLMAccessUrlInfo")
	}
	output := &api.LLMAccessInfo{
		LLMAccessUrlInfo: *accessUrl,
	}
	drv := llm.GetLLMContainerDriver()
	if loginInfoDrv, ok := drv.(ILLMContainerLoginInfo); ok {
		info, err := loginInfoDrv.GetLoginInfo(ctx, userCred, llm)
		if err != nil {
			return nil, errors.Wrap(err, "GetLoginInfo")
		}
		if info != nil {
			if info.Username != "" {
				output.Username = info.Username
			}
			if info.Password != "" {
				output.Password = info.Password
			}
			if len(info.Extra) > 0 {
				output.Extra = info.Extra
			}
		}
	}
	return output, nil
}

func fetchNetworks(ctx context.Context, userCred mcclient.TokenCredential, networkIds []string) (map[string]computeapi.NetworkDetails, error) {
	s := auth.GetSession(ctx, userCred, "")
	params := computeoptions.ServerListOptions{}
	params.Id = networkIds
	limit := len(networkIds)
	params.Limit = &limit
	params.Scope = "maxallowed"
	results, err := compute.Networks.List(s, jsonutils.Marshal(params))
	if err != nil {
		return nil, errors.Wrap(err, "Networks.List")
	}
	networks := make(map[string]computeapi.NetworkDetails)
	for i := range results.Data {
		net := computeapi.NetworkDetails{}
		err := results.Data[i].Unmarshal(&net)
		if err == nil {
			networks[net.Id] = net
		}
	}
	return networks, nil
}

func (man *SLLMManager) GetAvailableNetwork(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	s := auth.GetSession(ctx, userCred, "")

	ret := jsonutils.NewDict()

	q := jsonutils.NewDict()
	if query != nil {
		q.Update(query)
	}
	q.Set("server_type", jsonutils.NewString(string(computeapi.NETWORK_TYPE_HOSTLOCAL)))
	q.Set("is_auto_alloc", jsonutils.NewBool(true))
	q.Set("status", jsonutils.NewString(computeapi.NETWORK_STATUS_AVAILABLE))
	q.Set("limit", jsonutils.NewInt(1))

	result, err := compute.Networks.List(s, q)
	if err == nil && result.Total > 0 {
		ret.Add(jsonutils.NewInt(int64(result.Total)), "auto_alloc_network_hostlocal_count")
	}

	q.Set("server_type", jsonutils.NewString(string(computeapi.NETWORK_TYPE_GUEST)))
	q.Set("vpc_id", jsonutils.NewString(computeapi.DEFAULT_VPC_ID))

	resultGuest, err := compute.Networks.List(s, q)
	if err == nil && resultGuest.Total > 0 {
		ret.Add(jsonutils.NewInt(int64(resultGuest.Total)), "auto_alloc_network_guest_count")
	}

	return ret, nil
}

func (man *SLLMManager) performProviderModels(ctx context.Context, input api.LLMProviderModelsInput) (*api.LLMProviderModelsOutput, error) {
	input.URL = strings.TrimSpace(input.URL)
	if input.URL == "" {
		return nil, httperrors.NewMissingParameterError("url")
	}
	if input.ProviderType == "" {
		return nil, httperrors.NewMissingParameterError("provider_type")
	}
	if !api.IsLLMClientType(string(input.ProviderType)) {
		return nil, httperrors.NewInputParameterError("invalid provider_type %q", input.ProviderType)
	}

	drv, err := GetLLMClientDriverWithError(input.ProviderType)
	if err != nil {
		return nil, httperrors.NewNotSupportedError("provider_type %q is not supported", input.ProviderType)
	}
	modelLister, ok := drv.(ILLMClientModelLister)
	if !ok {
		return nil, httperrors.NewNotSupportedError("provider_type %q does not support listing models", input.ProviderType)
	}

	models, err := modelLister.ListModels(ctx, input.URL)
	if err != nil {
		return nil, httperrors.NewBadGatewayError("list models from %q via %q: %v", input.ProviderType, input.URL, err)
	}

	return &api.LLMProviderModelsOutput{
		ProviderType: input.ProviderType,
		URL:          input.URL,
		Models:       models,
	}, nil
}

func (man *SLLMManager) GetProviderModels(ctx context.Context, _ mcclient.TokenCredential, query jsonutils.JSONObject) (*api.LLMProviderModelsOutput, error) {
	input := api.LLMProviderModelsInput{}
	if query != nil {
		if err := query.Unmarshal(&input); err != nil {
			return nil, errors.Wrap(err, "unmarshal provider models input")
		}
	}
	return man.performProviderModels(ctx, input)
}

func (man *SLLMManager) PerformProviderModels(ctx context.Context, _ mcclient.TokenCredential, query jsonutils.JSONObject, input api.LLMProviderModelsInput) (*api.LLMProviderModelsOutput, error) {
	if input.URL == "" && query != nil {
		if err := query.Unmarshal(&input); err != nil {
			return nil, errors.Wrap(err, "unmarshal provider models query")
		}
	}
	return man.performProviderModels(ctx, input)
}

func (llm *SLLM) StartBindVolumeTask(ctx context.Context, userCred mcclient.TokenCredential, volumeId string, autoStart bool, parenentTaskId string) (*taskman.STask, error) {
	llm.SetStatus(ctx, userCred, api.LLM_STATUS_START_BIND, "perform bind volume")
	params := api.LLMVolumeInput{
		LLMId:     llm.Id,
		VolumeId:  volumeId,
		AutoStart: autoStart,
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMAttachTask", llm, userCred, jsonutils.Marshal(params).(*jsonutils.JSONDict), parenentTaskId, "", nil)
	if err != nil {
		return nil, errors.Wrap(err, "NewTask")
	}
	err = task.ScheduleRun(nil)
	if err != nil {
		return nil, errors.Wrap(err, "ScheduleRun")
	}
	return task, nil
}

func (llm *SLLM) ChangeServerNetworkConfig(ctx context.Context, bandwidth int, whitePrefixes []string, noSync bool) error {
	s := auth.GetAdminSession(ctx, options.Options.Region)
	params := baseoptions.BaseListOptions{}
	params.Scope = "max"
	limit := 0
	params.Limit = &limit
	serverNicObjs, err := compute.Servernetworks.ListDescendent(s, llm.CmpId, jsonutils.Marshal(params))
	if err != nil {
		return errors.Wrap(err, "compute.Servernetworks.ListDescendent")
	} else if len(serverNicObjs.Data) == 0 {
		return errors.Wrap(httperrors.ErrEmptyRequest, "compute.Servernetworks.ListDescendent")
	}
	gns := computeapi.GuestnetworkDetails{}
	err = serverNicObjs.Data[0].Unmarshal(&gns)
	if err != nil {
		return errors.Wrap(err, "Unmarshal GuestnetworkDetails")
	}
	if gns.BwLimit != bandwidth {
		// need to change bandwidth
		params := computeapi.ServerChangeBandwidthInput{}
		params.Mac = gns.MacAddr
		params.Index = 0
		params.Bandwidth = bandwidth
		params.NoSync = &noSync
		_, err := compute.Servers.PerformAction(s, llm.CmpId, "change-bandwidth", jsonutils.Marshal(params))
		if err != nil {
			return errors.Wrap(err, "compute.Servers.PerformAction change-bandwidth")
		}
	}
	/*if len(adbWhitePrefixes) > 0 {
		for _, pm := range gns.PortMappings {
			if pm.Port == apis.PHONE_ADB_PORT {
				// verify adb port remote ips
				remoteIps := stringutils2.NewSortedStrings(pm.RemoteIps)
				remoteIps2 := stringutils2.NewSortedStrings(adbWhitePrefixes)
				if !stringutils2.Equals(remoteIps, remoteIps2) {
					// need to update remote Ips
					params := computeapi.GuestnetworkUpdateInput{}
					for i := range gns.PortMappings {
						npm := gns.PortMappings[i]
						if gns.PortMappings[i].Port == apis.PHONE_ADB_PORT {
							npm.RemoteIps = adbWhitePrefixes
						}
						params.PortMappings = append(params.PortMappings, npm)
					}
					_, err := compute.Servernetworks.Update(s, gns.GuestId, gns.NetworkId, nil, jsonutils.Marshal(params))
					if err != nil {
						return errors.Wrap(err, "Servernetworks.Update")
					}
				}
				break
			}
		}
	}*/
	return nil
}

func (llm *SLLM) PerformNetConfig(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.LLMChangeNetworkInput,
) (jsonutils.JSONObject, error) {
	err := llm.ChangeServerNetworkConfig(ctx, input.BandwidthMb, input.WhitePrefxies, false)
	if err != nil {
		return nil, errors.Wrap(err, "changeServerNetworkConfig")
	}

	if llm.BandwidthMb != input.BandwidthMb {
		_, err := db.Update(llm, func() error {
			llm.BandwidthMb = input.BandwidthMb
			return nil
		})
		if err != nil {
			return nil, errors.Wrap(err, "update")
		}
	}

	return nil, nil
}

func (llm *SLLM) purgeModelList() error {
	return GetLLMInstantModelManager().purgeModelList(llm.Id)
}
