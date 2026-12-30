package models

import (
	"context"
	"path"
	"path/filepath"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
	"yunion.io/x/onecloud/pkg/mcclient"
)

func launchPreviewSpecArgs(spec *api.LLMSpec, engine, source string) []api.LLMLaunchPreviewArg {
	if spec == nil {
		return nil
	}
	eng, ok := launchparams.Get(engine)
	if !ok {
		return nil
	}
	out := eng.ExtractCustomizedArgs(spec)
	for i := range out {
		out[i].Source = source
		out[i].Reason = "stored engine specification"
	}
	return out
}

// previewResolvedDeploymentArgs exposes runtime-only defaults (default
// max-model-len and Omni auto stage overrides) in the preview so the command
// shown to users matches the actual launch configuration.
func previewResolvedDeploymentArgs(ctx context.Context, userCred mcclient.TokenCredential, deploy *SLLMDeployment, sku *SLLMSku, engine string) []api.LLMLaunchPreviewArg {
	if sku == nil {
		return nil
	}
	var args []api.LLMLaunchPreviewArg
	if api.IsLLMOmniCategory(sku.Categories) {
		resolved, err := BuildDeploymentResolvedGpuMemoryLLMSpec(ctx, userCred, deploy, sku)
		if err != nil {
			log.Warningf("launch preview resolve Omni deployment args: %v", err)
			return nil
		}
		args = launchPreviewSpecArgs(resolved, engine, launchparams.SourceAuto)
		for i := range args {
			args[i].Locked = false
			args[i].Overridable = true
			args[i].Reason = "auto-resolved deployment launch parameter"
		}
		return args
	}
	spec := applyDefaultDeploymentMaxModelLen(nil, deploy, sku)
	args = launchPreviewSpecArgs(spec, engine, launchparams.SourcePlatform)
	for i := range args {
		args[i].Locked = false
		args[i].Overridable = true
		args[i].Reason = "platform default context length; override with deployment parameters"
	}
	return args
}

func launchPreviewPreferredModel(spec *api.LLMSpec) string {
	if spec == nil {
		return ""
	}
	if e := spec.Engine(); e != nil {
		return strings.TrimSpace(e.PreferredModel)
	}
	return ""
}

func launchPreviewAddCandidate(out *[]string, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	*out = append(*out, value, filepath.Base(value))
}

func launchPreviewAddMountedModelCandidates(out *[]string, modelIDs []string) {
	for _, id := range modelIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		obj, err := GetInstantModelManager().FetchById(id)
		if err != nil {
			continue
		}
		im, ok := obj.(*SInstantModel)
		if !ok || im == nil {
			continue
		}
		launchPreviewAddCandidate(out, im.ModelName)
		launchPreviewAddCandidate(out, im.ModelId)
		launchPreviewAddCandidate(out, im.ModelTag)
	}
}

func launchPreviewModelPath(engine, preferred string) string {
	eng, ok := launchparams.Get(engine)
	if !ok {
		return ""
	}
	name := strings.TrimSpace(preferred)
	if name == "" {
		name = "<model>"
	} else {
		name = filepath.Base(name)
	}
	return path.Join(eng.ModelsRoot(), name)
}

func launchPreviewServedName(preferred string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		return "<served-model-name>"
	}
	return filepath.Base(preferred)
}

func previewGpuMemoryParam(engine string) string {
	eng, ok := launchparams.Get(engine)
	if !ok {
		return ""
	}
	return eng.GPUUtilizationParam()
}

func previewHasGpuMemoryParam(engine string, layers ...[]string) bool {
	key := previewGpuMemoryParam(engine)
	if key == "" {
		return false
	}
	for _, layer := range layers {
		for _, raw := range layer {
			raw = strings.TrimSpace(strings.TrimLeft(raw, "-"))
			if idx := strings.IndexAny(raw, "= "); idx >= 0 {
				raw = raw[:idx]
			}
			if raw == key {
				return true
			}
		}
	}
	return false
}

// previewDeploymentDraftFromExisting builds the create-shaped preview draft for
// an existing deployment, overlaying any request fields the caller is editing.
func previewSkuFromSpec(skuSpec *api.LLMSkuCreateInput, engine string, categories []string) *SLLMSku {
	if skuSpec == nil {
		return nil
	}
	sku := &SLLMSku{
		LLMType:           engine,
		LLMSpec:           skuSpec.LLMSpec,
		Source:            skuSpec.Source,
		HuggingfaceRepoId: skuSpec.HuggingfaceRepoId,
		ModelScopeModelId: skuSpec.ModelScopeModelId,
		LocalPath:         skuSpec.LocalPath,
		Categories:        categories,
		BackendParameters: skuSpec.BackendParameters,
	}
	sku.SLLMSkuBase.HostPaths = skuSpec.HostPaths
	sku.SLLMSkuBase.Devices = skuSpec.Devices
	sku.MountedModels = append([]string(nil), skuSpec.MountedModels...)
	return sku
}

func previewDeploymentDraftFromExisting(deploy *SLLMDeployment, input *api.LLMDeploymentLaunchPreviewInput) api.LLMDeploymentCreateInput {
	draft := api.LLMDeploymentCreateInput{
		LLMSkuId:                 deploy.LLMSkuId,
		DistributedInference:     deploy.DistributedInference,
		Nnodes:                   deploy.Nnodes,
		ParallelMode:             deploy.ParallelMode,
		PipelineParallelSize:     deploy.PipelineParallelSize,
		PDConfig:                 deploy.PDConfig,
		ExtendedKVCache:          deploy.GetExtendedKVCache(),
		GpuMemoryUtilization:     deploy.GpuMemoryUtilization,
		AutoGpuMemoryUtilization: deploy.AutoGpuMemoryUtilization,
		BackendParameters:        append([]string(nil), deploy.BackendParameters...),
	}
	if deploy.BackendEnvs != nil {
		draft.BackendEnvs = append(api.Envs(nil), (*deploy.BackendEnvs)...)
	}
	if input == nil {
		return draft
	}
	if strings.TrimSpace(input.LLMSkuId) != "" {
		draft.LLMSkuId = input.LLMSkuId
	}
	if input.SkuSpec != nil {
		draft.SkuSpec = input.SkuSpec
	}
	if input.BackendParameters != nil {
		draft.BackendParameters = append([]string(nil), input.BackendParameters...)
	}
	if input.BackendEnvs != nil {
		draft.BackendEnvs = append(api.Envs(nil), input.BackendEnvs...)
	}
	if input.GpuMemoryUtilization != nil {
		draft.GpuMemoryUtilization = input.GpuMemoryUtilization
	}
	if input.AutoGpuMemoryUtilization != nil {
		draft.AutoGpuMemoryUtilization = input.AutoGpuMemoryUtilization
	}
	if input.DistributedInference != nil {
		draft.DistributedInference = input.DistributedInference
	}
	if input.Nnodes != 0 {
		draft.Nnodes = input.Nnodes
	}
	if input.ParallelMode != "" {
		draft.ParallelMode = input.ParallelMode
	}
	if input.PipelineParallelSize != 0 {
		draft.PipelineParallelSize = input.PipelineParallelSize
	}
	if input.PDConfig != nil {
		draft.PDConfig = input.PDConfig
	}
	if input.ExtendedKVCache != nil {
		draft.ExtendedKVCache = input.ExtendedKVCache
	}
	return draft
}

// PreviewDeploymentLaunch resolves the effective startup arguments for a
// deployment draft or an existing deployment being edited, without creating
// or updating any resources.
func PreviewDeploymentLaunch(ctx context.Context, userCred mcclient.TokenCredential, input *api.LLMDeploymentLaunchPreviewInput) (*api.LLMLaunchPreviewOutput, error) {
	if input == nil {
		return nil, errors.Error("empty deployment preview input")
	}
	draft := input.LLMDeploymentCreateInput
	if deployId := strings.TrimSpace(input.LLMDeploymentId); deployId != "" {
		depObj, err := GetLLMDeploymentManager().FetchByIdOrName(ctx, userCred, deployId)
		if err != nil {
			return nil, errors.Wrapf(err, "fetch LLMDeployment %s", deployId)
		}
		deploy, ok := depObj.(*SLLMDeployment)
		if !ok {
			return nil, errors.Errorf("LLMDeployment %s has unexpected type", deployId)
		}
		if err := db.IsObjectRbacAllowed(ctx, deploy, userCred, policy.PolicyActionGet); err != nil {
			return nil, err
		}
		draft = previewDeploymentDraftFromExisting(deploy, input)
	}
	return previewDeploymentLaunchDraft(ctx, userCred, &draft)
}

func previewDeploymentLaunchDraft(ctx context.Context, userCred mcclient.TokenCredential, input *api.LLMDeploymentCreateInput) (*api.LLMLaunchPreviewOutput, error) {
	if input == nil {
		return nil, errors.Error("empty deployment preview input")
	}
	engine := ""
	backendVersion := ""
	image := ""
	categories := []string{}
	presetParams := []string{}
	skuParams := []string{}
	engineArgs := []api.LLMLaunchPreviewArg{}
	skuEnvs := []api.Env{}
	candidates := []string{}
	gpuCount := 0
	preferred := ""
	var skuObj *SLLMSku

	if len(input.LLMSkuId) > 0 {
		skuGeneric, err := GetLLMSkuManager().FetchByIdOrName(ctx, userCred, input.LLMSkuId)
		if err != nil {
			return nil, errors.Wrapf(err, "fetch LLMSku %s", input.LLMSkuId)
		}
		sku := skuGeneric.(*SLLMSku)
		skuObj = sku
		engine = sku.LLMType
		backendVersion = sku.BackendVersion
		image = sku.GetLLMImageId()
		categories = api.NormalizeLLMModelCategories(sku.Categories)
		skuParams = append(skuParams, sku.BackendParameters...)
		engineArgs = launchPreviewSpecArgs(sku.LLMSpec, engine, launchparams.SourceSKU)
		if sku.Envs != nil {
			skuEnvs = append(skuEnvs, (*sku.Envs)...)
		}
		gpuCount = skuDeviceCount(sku)
		preferred = launchPreviewPreferredModel(sku.LLMSpec)
		launchPreviewAddCandidate(&candidates, sku.HuggingfaceRepoId)
		launchPreviewAddCandidate(&candidates, sku.ModelScopeModelId)
		launchPreviewAddCandidate(&candidates, sku.LocalPath)
		launchPreviewAddCandidate(&candidates, preferred)
		launchPreviewAddMountedModelCandidates(&candidates, sku.GetMountedModels())
	} else if input.SkuSpec != nil && input.SkuSpec.LLMType != "" {
		skuSpec := input.SkuSpec
		engine = skuSpec.LLMType
		backendVersion = skuSpec.BackendVersion
		image = skuSpec.LLMImageId
		categories = api.NormalizeLLMModelCategories(skuSpec.Categories)
		presetParams = append(presetParams, skuSpec.BackendParameters...)
		engineArgs = launchPreviewSpecArgs(skuSpec.LLMSpec, engine, launchparams.SourceModelPreset)
		if skuSpec.Envs != nil {
			skuEnvs = append(skuEnvs, (*skuSpec.Envs)...)
		}
		if skuSpec.Devices != nil {
			gpuCount = len(*skuSpec.Devices)
		}
		preferred = launchPreviewPreferredModel(skuSpec.LLMSpec)
		launchPreviewAddCandidate(&candidates, skuSpec.HuggingfaceRepoId)
		launchPreviewAddCandidate(&candidates, skuSpec.ModelScopeModelId)
		launchPreviewAddCandidate(&candidates, skuSpec.LocalPath)
		launchPreviewAddCandidate(&candidates, preferred)
		launchPreviewAddMountedModelCandidates(&candidates, skuSpec.MountedModels)
		if ms := input.ModelSpec; ms != nil {
			launchPreviewAddCandidate(&candidates, ms.RepoId)
			launchPreviewAddCandidate(&candidates, ms.ModelName)
			launchPreviewAddCandidate(&candidates, ms.ModelTag)
			launchPreviewAddCandidate(&candidates, ms.Revision)
		}
		skuObj = previewSkuFromSpec(skuSpec, engine, categories)
	} else {
		return nil, errors.Error("either llm_sku_id or sku_spec.llm_type is required for launch preview")
	}

	if img, err := GetLLMImageManager().FetchById(image); err == nil {
		if imageObj, ok := img.(*SLLMImage); ok && strings.TrimSpace(imageObj.Name) != "" {
			image = imageObj.Name
		}
	}

	if _, ok := launchparams.Get(engine); !ok {
		return &api.LLMLaunchPreviewOutput{
			Engine:         engine,
			BackendVersion: backendVersion,
			Image:          image,
			Args:           []api.LLMLaunchPreviewArg{},
			Errors: []api.LLMLaunchPreviewError{{
				Code:    launchparams.CodeInvalidArg,
				Message: "launch preview is only supported for registered inference engines",
			}},
		}, nil
	}

	skuRef := skuObj
	if skuRef == nil {
		skuRef = &SLLMSku{LLMType: engine}
		if input.SkuSpec != nil {
			skuRef.BackendParameters = input.SkuSpec.BackendParameters
			skuRef.LLMSpec = input.SkuSpec.LLMSpec
			skuRef.Devices = input.SkuSpec.Devices
		}
	}
	skuRef.Categories = categories
	deployDraft := &SLLMDeployment{
		BackendParameters:        append([]string(nil), input.BackendParameters...),
		GpuMemoryUtilization:     input.GpuMemoryUtilization,
		AutoGpuMemoryUtilization: input.AutoGpuMemoryUtilization,
	}
	resolvedPreviewArgs := previewResolvedDeploymentArgs(ctx, userCred, deployDraft, skuRef, engine)

	drv, err := GetLLMContainerDriverWithError(api.LLMContainerType(engine))
	if err != nil {
		return nil, errors.Wrapf(err, "get driver for %s", engine)
	}
	previewDrv, ok := drv.(ILLMContainerLaunchPreview)
	if !ok {
		return nil, errors.Errorf("driver %s does not support launch preview", engine)
	}

	engineParamKeys := make([]string, 0, len(engineArgs))
	for _, arg := range engineArgs {
		engineParamKeys = append(engineParamKeys, arg.Key)
	}
	explicitGpuParam := previewHasGpuMemoryParam(engine, skuParams, presetParams, engineParamKeys, input.BackendParameters)
	// Auto GPU utilization is computed even when a deployment override exists so
	// its editable platform row stays in the same position while the override
	// replaces it in place; otherwise editing the value makes the row jump from
	// the platform section to the deployment-override section on every refresh.
	autoRequested := input.GpuMemoryUtilization == nil &&
		deploymentAutoGpuMemoryUtilizationEnabled(input.AutoGpuMemoryUtilization, engine) &&
		!api.IsLLMOmniCategory(categories)
	autoDisabledLocalPath := autoRequested && SkuHasLocalHostPathModel(skuRef) && !skuCanAutoGpuMemoryUtilization(skuRef)
	autoGpuEnabled := autoRequested && !autoDisabledLocalPath
	autoGpuRequested := autoGpuEnabled && !explicitGpuParam
	var autoGpuUtil *float64
	var autoGpuErr error
	if autoGpuEnabled {
		weightBytes, err := previewAutoGpuMemoryUtilizationModelWeightBytes(skuRef)
		if err != nil {
			autoGpuErr = err
		} else if gpuMemoryMB, err := resolveSkuGpuMemoryMB(ctx, userCred, skuRef); err != nil {
			autoGpuErr = err
		} else {
			tp := skuDeviceCount(skuRef)
			if tp <= 0 {
				tp = gpuCount
			}
			if tp <= 0 {
				tp = 1
			}
			maxModelLen := effectiveMaxModelLenForParams(skuRef, input.BackendParameters)
			kvBytes, _ := localModelCachedKVBytesPerToken(skuRef)
			if util, err := calculateAutoGpuMemoryUtilizationWithKV(skuRef, weightBytes, gpuMemoryMB, tp, maxModelLen, kvBytes); err != nil {
				autoGpuErr = err
			} else {
				autoGpuUtil = &util
			}
		}
	}
	gpuMemoryUtilization := input.GpuMemoryUtilization
	if api.IsLLMOmniCategory(categories) {
		gpuMemoryUtilization = nil
	} else if gpuMemoryUtilization == nil && autoGpuUtil != nil {
		gpuMemoryUtilization = autoGpuUtil
	}

	req := &api.LLMLaunchPreviewRequest{
		Engine:                   engine,
		BackendVersion:           backendVersion,
		Image:                    image,
		Categories:               categories,
		ModelCandidates:          candidates,
		ModelPath:                launchPreviewModelPath(engine, preferred),
		ServedName:               launchPreviewServedName(preferred),
		GPUCount:                 gpuCount,
		Distributed:              input.DistributedInference != nil && *input.DistributedInference,
		Nnodes:                   input.Nnodes,
		ParallelMode:             api.NormalizeLLMDeploymentParallelMode(input.ParallelMode),
		PipelineParallelSize:     input.PipelineParallelSize,
		PresetParameters:         presetParams,
		SKUParameters:            skuParams,
		SKUEngineParameters:      engineArgs,
		SKUEnvs:                  skuEnvs,
		DeploymentEnvs:           input.BackendEnvs,
		ResolvedParameters:       resolvedPreviewArgs,
		DeploymentParameters:     input.BackendParameters,
		GpuMemoryUtilization:     gpuMemoryUtilization,
		GpuMemoryUtilizationAuto: autoGpuEnabled && autoGpuUtil != nil,
		PDEnabled:                input.PDConfig != nil && input.PDConfig.IsEnabled(),
		ExtendedKVCacheEnabled:   input.ExtendedKVCache != nil && input.ExtendedKVCache.Enabled,
	}
	out, err := previewDrv.PreviewLaunch(ctx, userCred, req)
	if err != nil {
		return nil, err
	}
	if out != nil {
		maskSensitivePreviewEnvValues(out.Envs)
		if autoGpuRequested && autoGpuUtil != nil {
			out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
				Code:    "GPU_MEMORY_UTILIZATION_AUTO",
				Message: "GPU memory utilization is estimated automatically from the model size and can be overridden",
				Arg:     previewGpuMemoryParam(engine),
			})
		}
		if autoGpuRequested && autoGpuUtil == nil {
			if autoGpuErr != nil {
				log.Warningf("launch preview auto gpu_memory_utilization unavailable: %v", autoGpuErr)
			}
			out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
				Code:    "GPU_MEMORY_UTILIZATION_AUTO_UNAVAILABLE",
				Message: "GPU memory utilization could not be estimated automatically; set gpu_memory_utilization explicitly",
				Arg:     previewGpuMemoryParam(engine),
			})
		}
		if autoDisabledLocalPath {
			out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
				Code:    "GPU_MEMORY_UTILIZATION_AUTO_UNAVAILABLE",
				Message: "local_path model weight cache is unavailable; set gpu_memory_utilization explicitly",
				Arg:     previewGpuMemoryParam(engine),
			})
		}
		if input.PDConfig != nil && input.PDConfig.IsEnabled() {
			out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
				Code:    "PD_ARGS_RESOLVED_AT_LAUNCH",
				Message: "PD connector and role-specific arguments are resolved for each prefill/decode role at launch",
			})
		}
		if input.ExtendedKVCache != nil && input.ExtendedKVCache.Enabled {
			out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
				Code:    "KV_CACHE_ARGS_RESOLVED_AT_LAUNCH",
				Message: "extended KV cache connector arguments are resolved from the selected cache service at launch",
			})
		}
	}
	return out, nil
}

func maskSensitivePreviewEnvValues(envs []api.LLMLaunchPreviewEnv) {
	for i := range envs {
		if envs[i].Value != "" && isSensitiveDeploymentEnvKey(envs[i].Key) {
			envs[i].Value = "***"
		}
	}
}
