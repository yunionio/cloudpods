package models

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/llm/utils/vram"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	computemodules "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
)

const (
	autoGpuMemoryUtilizationSafetyFactor = 1.10
	autoGpuMemoryUtilizationMin          = 0.05
	autoGpuMemoryUtilizationMax          = 1.0

	// defaultGpuMemoryUtilization is the vLLM selector default when the flag
	// is omitted. KV cache is whatever remains inside this fraction of each card.
	defaultGpuMemoryUtilization = 0.9

	sglangAutoGpuMemoryMetadataReserveMB = 512

	// Omni TTS (qwen3_tts) two-stage shared-GPU auto stage-overrides.
	ttsStageOverridesLargeGpuMB   = 24 * 1024
	ttsStageOverridesSmallGpuMB   = 12 * 1024
	ttsStageOverridesTotalUtilCap = 0.90
	ttsStageOverridesUtilFloor    = 0.15
	ttsStageOverridesUtilCeil     = 0.50
	ttsStageOverridesWeightFrac0  = 0.65
	ttsStageOverridesWeightFrac1  = 0.35
	ttsStageOverridesKvFloorUtil  = 0.05
	ttsStageOverridesRemainFrac0  = 0.70
	ttsStageOverridesRemainFrac1  = 0.30
	// Observed on ~8.5GiB: max_model_len=4096 needs ~450 MiB KV for the talker.
	ttsStageOverridesKvMiBPer4kTok = 450.0
	ttsStageOverridesDefaultMaxLen = 4096
	ttsStageOverridesMinMaxLen     = 1024
	ttsStageOverridesMaxLenAlign   = 256
)

var omniStageConfigRuntimeArgKeys = []string{
	"stage-overrides",
	"stage-configs-path",
	"deploy-config",
}

func boolPtrValue(v *bool) bool {
	return v != nil && *v
}

func deploymentAutoGpuMemoryUtilizationEnabled(auto *bool, llmType string) bool {
	if auto != nil {
		return *auto
	}
	_, ok := gpuMemoryUtilizationRuntimeArgKey(llmType)
	return ok
}

func defaultDeploymentAutoGpuMemoryUtilization(input *api.LLMDeploymentCreateInput, sku *SLLMSku, llmType string) {
	if input == nil || input.GpuMemoryUtilization != nil || input.AutoGpuMemoryUtilization != nil {
		return
	}
	if !deploymentAutoGpuMemoryUtilizationEnabled(nil, llmType) {
		return
	}
	if !skuCanAutoGpuMemoryUtilization(sku) {
		return
	}
	enabled := true
	input.AutoGpuMemoryUtilization = &enabled
}

// disableDeploymentAutoGpuMemoryUtilizationForLocalPath forces auto GPU memory utilization off for host-mounted SKUs.
func disableDeploymentAutoGpuMemoryUtilizationForLocalPath(input *api.LLMDeploymentCreateInput, sku *SLLMSku) {
	if input == nil || sku == nil || !SkuHasLocalHostPathModel(sku) {
		return
	}
	disabled := false
	input.AutoGpuMemoryUtilization = &disabled
}

// skuCanAutoGpuMemoryUtilization reports whether auto GPU memory utilization can be derived for sku.
// Host-mounted local_path SKUs always opt out; use gpu_memory_utilization manually when needed.
func skuCanAutoGpuMemoryUtilization(sku *SLLMSku) bool {
	if sku == nil {
		return true
	}
	return !SkuHasLocalHostPathModel(sku)
}

func validateDeploymentGpuMemoryUtilization(util *float64, auto *bool, llmType string) error {
	needsRuntimeArg := util != nil || boolPtrValue(auto)
	if util != nil {
		if *util <= 0 || *util > 1 {
			return errors.Wrap(httperrors.ErrInputParameter, "gpu_memory_utilization must be > 0 and <= 1")
		}
	}
	if util != nil && boolPtrValue(auto) {
		return errors.Wrap(httperrors.ErrInputParameter, "gpu_memory_utilization and auto_gpu_memory_utilization are mutually exclusive")
	}
	if !needsRuntimeArg {
		return nil
	}
	if _, ok := gpuMemoryUtilizationRuntimeArgKey(llmType); !ok {
		return errors.Wrapf(httperrors.ErrInputParameter, "gpu_memory_utilization is not supported for llm_type %q", llmType)
	}
	return nil
}

func gpuMemoryUtilizationRuntimeArgKey(llmType string) (string, bool) {
	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM:
		return "gpu-memory-utilization", true
	case api.LLM_CONTAINER_SGLANG:
		return "mem-fraction-static", true
	default:
		return "", false
	}
}

// skuGpuMemoryUtilization is the fraction of each whole card that vLLM/SGLang
// will use. Explicit SKU args win; otherwise LLM backends default to 0.9 when
// the flag is omitted. 0 means the runtime does not use this fraction
// (compare the model claim directly).
func skuGpuMemoryUtilization(sku *SLLMSku) float64 {
	if sku == nil {
		return 0
	}
	if v, ok := explicitGpuMemoryUtilization(sku); ok {
		return v
	}
	if _, ok := gpuMemoryUtilizationRuntimeArgKey(sku.LLMType); ok {
		return defaultGpuMemoryUtilization
	}
	return 0
}

func explicitGpuMemoryUtilization(sku *SLLMSku) (float64, bool) {
	if sku == nil {
		return 0, false
	}
	key, ok := gpuMemoryUtilizationRuntimeArgKey(sku.LLMType)
	if !ok {
		return 0, false
	}
	keys := []string{key}
	if v, ok := floatFromBackendParameters(sku.BackendParameters, keys); ok {
		return v, true
	}
	switch api.LLMContainerType(sku.LLMType) {
	case api.LLM_CONTAINER_VLLM:
		if sku.LLMSpec == nil || sku.LLMSpec.Vllm == nil {
			return 0, false
		}
		for _, arg := range sku.LLMSpec.Vllm.CustomizedArgs {
			if arg == nil || !runtimeArgKeyIn(arg.Key, keys) {
				continue
			}
			if v, ok := parseGpuMemoryUtilizationValue(arg.Value); ok {
				return v, true
			}
		}
	case api.LLM_CONTAINER_SGLANG:
		if sku.LLMSpec == nil || sku.LLMSpec.SGLang == nil {
			return 0, false
		}
		for _, arg := range sku.LLMSpec.SGLang.CustomizedArgs {
			if arg == nil || !runtimeArgKeyIn(arg.Key, keys) {
				continue
			}
			if v, ok := parseGpuMemoryUtilizationValue(arg.Value); ok {
				return v, true
			}
		}
	}
	return 0, false
}

func floatFromBackendParameters(items []string, keys []string) (float64, bool) {
	var foundVal float64
	found := false
	for i := range items {
		key, value, ok := splitBackendParameterFlag(items[i])
		if !ok || !runtimeArgKeyIn(key, keys) {
			continue
		}
		if value == "" && i+1 < len(items) {
			next := strings.TrimSpace(items[i+1])
			if next != "" && !strings.HasPrefix(next, "-") {
				value = next
			}
		}
		if v, ok := parseGpuMemoryUtilizationValue(value); ok {
			foundVal = v
			found = true
		}
	}
	return foundVal, found
}

func parseGpuMemoryUtilizationValue(value string) (float64, bool) {
	value = trimArgumentValue(value)
	if value == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(value, 64)
	if err != nil || v <= 0 || v > 1 {
		return 0, false
	}
	return v, true
}

func calculateAutoGpuMemoryUtilization(requiredVramMB int64, gpuMemoryMB int64, tensorParallelSize int) (float64, error) {
	if requiredVramMB <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "mounted model gpu_memory_required is empty")
	}
	return calculateAutoGpuMemoryUtilizationFromPerGPURequired(
		float64(requiredVramMB)/float64(normalizeTensorParallelSize(tensorParallelSize)),
		gpuMemoryMB,
		false,
	)
}

func calculateAutoGpuMemoryUtilizationClampMax(requiredVramMB int64, gpuMemoryMB int64, tensorParallelSize int) (float64, error) {
	if requiredVramMB <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "mounted model gpu_memory_required is empty")
	}
	return calculateAutoGpuMemoryUtilizationFromPerGPURequired(
		float64(requiredVramMB)/float64(normalizeTensorParallelSize(tensorParallelSize)),
		gpuMemoryMB,
		true,
	)
}

func instantModelEstimatedVramRequirementMB(model *SInstantModel) int64 {
	if model == nil {
		return 0
	}
	return int64(vram.EstimateClaimMbWithContext(model.WeightSizeBytes, model.LlmType, api.LLM_DEFAULT_CONTEXT_TOKENS))
}

func runtimeArgKeyIn(key string, keys []string) bool {
	key = normalizeRuntimeArgKey(key)
	for _, candidate := range keys {
		if key == candidate {
			return true
		}
	}
	return false
}

func runtimeHasExplicitTokenLimit(sku *SLLMSku) bool {
	if sku == nil {
		return false
	}
	switch api.LLMContainerType(sku.LLMType) {
	case api.LLM_CONTAINER_VLLM:
		return runtimeHasExplicitArg(sku, []string{"max-model-len"})
	default:
		return false
	}
}

// skuHasExplicitGpuMemoryUtilization reports whether the SKU already sets the
// backend GPU memory fraction (vLLM gpu-memory-utilization / SGLang mem-fraction-static)
// via backend_parameters or type-specific customized args.
func skuHasExplicitGpuMemoryUtilization(sku *SLLMSku) bool {
	if sku == nil {
		return false
	}
	key, ok := gpuMemoryUtilizationRuntimeArgKey(sku.LLMType)
	if !ok {
		return false
	}
	return runtimeHasExplicitArg(sku, []string{key})
}

func runtimeHasExplicitArg(sku *SLLMSku, keys []string) bool {
	if sku == nil {
		return false
	}
	if backendParametersContainRuntimeArg(sku.BackendParameters, keys) {
		return true
	}
	switch api.LLMContainerType(sku.LLMType) {
	case api.LLM_CONTAINER_VLLM:
		if sku.LLMSpec == nil || sku.LLMSpec.Vllm == nil {
			return false
		}
		for _, arg := range sku.LLMSpec.Vllm.CustomizedArgs {
			if arg != nil && runtimeArgKeyIn(arg.Key, keys) {
				return true
			}
		}
	case api.LLM_CONTAINER_SGLANG:
		if sku.LLMSpec == nil || sku.LLMSpec.SGLang == nil {
			return false
		}
		for _, arg := range sku.LLMSpec.SGLang.CustomizedArgs {
			if arg != nil && runtimeArgKeyIn(arg.Key, keys) {
				return true
			}
		}
	}
	return false
}

func backendParametersContainRuntimeArg(items []string, keys []string) bool {
	for i := range items {
		argKey, _, ok := splitBackendParameterFlag(items[i])
		if ok && runtimeArgKeyIn(argKey, keys) {
			return true
		}
	}
	return false
}

func tokenLimitFromBackendParameters(items []string, keys []string) (int64, bool) {
	var tokenLimit int64
	found := false
	for i := range items {
		key, value, ok := splitBackendParameterFlag(items[i])
		if !ok || !runtimeArgKeyIn(key, keys) {
			continue
		}
		if value == "" && i+1 < len(items) {
			next := strings.TrimSpace(items[i+1])
			if next == "-1" || !strings.HasPrefix(next, "-") {
				value = next
			}
		}
		if val, ok := parseTokenLimitValue(value); ok {
			tokenLimit = val
			found = true
		}
	}
	return tokenLimit, found
}

func splitBackendParameterFlag(item string) (string, string, bool) {
	item = strings.TrimSpace(item)
	if item == "" || strings.HasPrefix(item, "-") && !strings.HasPrefix(item, "--") {
		return "", "", false
	}
	item = strings.TrimSpace(strings.TrimPrefix(item, "--"))
	if item == "" {
		return "", "", false
	}
	key := item
	value := ""
	if idx := strings.Index(item, "="); idx >= 0 {
		key = strings.TrimSpace(item[:idx])
		value = item[idx+1:]
	} else if fields := strings.Fields(item); len(fields) > 1 {
		key = fields[0]
		value = strings.TrimSpace(item[len(key):])
	}
	return key, trimArgumentValue(value), true
}

func normalizeRuntimeArgKey(key string) string {
	return strings.TrimPrefix(strings.TrimSpace(key), "--")
}

func trimArgumentValue(value string) string {
	value = strings.TrimSpace(value)
	return strings.Trim(value, `"'`)
}

func parseTokenLimitValue(value string) (int64, bool) {
	value = trimArgumentValue(value)
	if value == "" {
		return 0, false
	}
	if strings.EqualFold(value, "auto") {
		return 0, true
	}
	if val, err := strconv.ParseInt(value, 10, 64); err == nil {
		if val <= 0 {
			return 0, true
		}
		return val, true
	}

	multiplier := float64(1)
	number := value
	switch value[len(value)-1] {
	case 'k':
		multiplier = 1000
		number = value[:len(value)-1]
	case 'K':
		multiplier = 1024
		number = value[:len(value)-1]
	case 'm':
		multiplier = 1000 * 1000
		number = value[:len(value)-1]
	case 'M':
		multiplier = 1024 * 1024
		number = value[:len(value)-1]
	case 'g':
		multiplier = 1000 * 1000 * 1000
		number = value[:len(value)-1]
	case 'G':
		multiplier = 1024 * 1024 * 1024
		number = value[:len(value)-1]
	}
	parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
	if err != nil || parsed <= 0 {
		return 0, false
	}
	return int64(math.Ceil(parsed * multiplier)), true
}

func calculateAutoGpuMemoryUtilizationFromPerGPURequired(perGPURequiredMB float64, gpuMemoryMB int64, clampToMax bool) (float64, error) {
	if gpuMemoryMB <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "gpu memory_mb is empty")
	}
	raw := perGPURequiredMB * autoGpuMemoryUtilizationSafetyFactor / float64(gpuMemoryMB)
	log.Infof("auto gpu_memory_utilization calc: perGPURequiredMB=%.2f gpuMemoryMB=%d safetyFactor=%.2f raw=%.4f clampToMax=%v max=%.2f min=%.2f",
		perGPURequiredMB, gpuMemoryMB, autoGpuMemoryUtilizationSafetyFactor, raw, clampToMax, autoGpuMemoryUtilizationMax, autoGpuMemoryUtilizationMin)
	if raw > autoGpuMemoryUtilizationMax {
		if clampToMax {
			log.Infof("auto gpu_memory_utilization clamp: raw=%.4f -> %.2f", raw, autoGpuMemoryUtilizationMax)
			return autoGpuMemoryUtilizationMax, nil
		}
		return 0, errors.Wrapf(httperrors.ErrInputParameter,
			"model requires %.2f GPU memory utilization, exceeds max %.2f", raw, autoGpuMemoryUtilizationMax)
	}
	if raw < autoGpuMemoryUtilizationMin {
		log.Infof("auto gpu_memory_utilization raise: raw=%.4f -> %.2f", raw, autoGpuMemoryUtilizationMin)
		raw = autoGpuMemoryUtilizationMin
	}
	result := math.Ceil(raw*100) / 100
	log.Infof("auto gpu_memory_utilization result: %.2f", result)
	return result, nil
}

// skuDevicesHaveHami reports whether any SKU device uses HAMI sharing after normalization.
func skuDevicesHaveHami(sku *SLLMSku) bool {
	if sku == nil || sku.Devices == nil {
		return false
	}
	for i := range *sku.Devices {
		dev := (*sku.Devices)[i]
		normalizeLLMSkuDevice(&dev)
		if dev.SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI {
			return true
		}
	}
	return false
}

// resolveHamiAllocatedMemoryMB returns the per-GPU HAMI slice size (MiB) used as
// the visible GPU memory for auto gpu-memory-utilization. Prefer device.MemoryMb;
// otherwise ceil-split EstimateVramClaimMb across devices. Returns the minimum
// across devices.
func resolveHamiAllocatedMemoryMB(sku *SLLMSku) (int64, error) {
	claim := 0
	if sku != nil {
		claim = sku.EstimateVramClaimMb()
	}
	return resolveHamiAllocatedMemoryMBWithClaim(sku, claim)
}

func resolveHamiAllocatedMemoryMBWithClaim(sku *SLLMSku, claimMb int) (int64, error) {
	if sku == nil || sku.Devices == nil || len(*sku.Devices) == 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "HAMI allocated memory requires GPU devices")
	}
	n := len(*sku.Devices)
	perDevFromClaim := 0
	if claimMb > 0 && n > 0 {
		perDevFromClaim = (claimMb + n - 1) / n
	}
	var minMem int64
	for i := range *sku.Devices {
		dev := (*sku.Devices)[i]
		normalizeLLMSkuDevice(&dev)
		mem := dev.MemoryMb
		if mem <= 0 {
			mem = perDevFromClaim
		}
		if mem <= 0 {
			return 0, errors.Wrap(httperrors.ErrInputParameter,
				"HAMI allocated memory is 0: set devices[].memory_mb or mount InstantModel with weight_size_bytes")
		}
		if minMem == 0 || int64(mem) < minMem {
			minMem = int64(mem)
		}
	}
	return minMem, nil
}

func calculateDeploymentAutoGpuMemoryUtilization(sku *SLLMSku, requiredVramMB int64, gpuMemoryMB int64, tensorParallelSize int) (float64, error) {
	// HAMI visible memory is the slice (MemoryRequest / CUDA_DEVICE_MEMORY_LIMIT),
	// not the physical card. Caller must pass allocated slice as gpuMemoryMB.
	// When required ≈ allocated, safety factor may exceed 1.0 — clamp instead of error.
	if skuDevicesHaveHami(sku) {
		return calculateAutoGpuMemoryUtilizationClampMax(requiredVramMB, gpuMemoryMB, tensorParallelSize)
	}
	if sku != nil && api.LLMContainerType(sku.LLMType) == api.LLM_CONTAINER_SGLANG {
		return calculateSGLangAutoGpuMemoryUtilization(sku, requiredVramMB, gpuMemoryMB, tensorParallelSize)
	}
	return calculateAutoGpuMemoryUtilization(requiredVramMB, gpuMemoryMB, tensorParallelSize)
}

func calculateSGLangAutoGpuMemoryUtilization(sku *SLLMSku, requiredVramMB int64, gpuMemoryMB int64, tensorParallelSize int) (float64, error) {
	modelUtilization, err := calculateAutoGpuMemoryUtilization(requiredVramMB, gpuMemoryMB, tensorParallelSize)
	if err != nil {
		return 0, err
	}
	runtimeUtilization, err := calculateSGLangMemFractionStatic(sku, gpuMemoryMB, tensorParallelSize)
	if err != nil {
		return 0, err
	}
	if runtimeUtilization > modelUtilization {
		return runtimeUtilization, nil
	}
	return modelUtilization, nil
}

func calculateSGLangMemFractionStatic(sku *SLLMSku, gpuMemoryMB int64, tensorParallelSize int) (float64, error) {
	if gpuMemoryMB <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "gpu memory_mb is empty")
	}
	tpSize := int64(normalizeTensorParallelSize(tensorParallelSize))
	if val, ok := sglangRuntimeIntArg(sku, []string{"tp-size", "tensor-parallel-size"}); ok && val > 0 {
		tpSize = val
	}
	ppSize := int64(1)
	if val, ok := sglangRuntimeIntArg(sku, []string{"pp-size", "pipeline-parallel-size"}); ok && val > 0 {
		ppSize = val
	}
	chunkedPrefillSize, cudaGraphMaxBS := sglangRuntimeReserveDefaults(gpuMemoryMB, tpSize)
	if val, ok := sglangRuntimeIntArg(sku, []string{"chunked-prefill-size"}); ok {
		chunkedPrefillSize = val
	}
	if val, ok := sglangRuntimeIntArg(sku, []string{"cuda-graph-max-bs", "cuda-graph-max-bs-decode"}); ok && val > 0 {
		cudaGraphMaxBS = val
	}

	reservedMemMB := float64(sglangAutoGpuMemoryMetadataReserveMB)
	if chunkedPrefillSize > 0 {
		reservedMemMB += float64(maxInt64(chunkedPrefillSize, 2048)) * 1.5
	} else if maxPrefillTokens, ok := sglangRuntimeIntArg(sku, []string{"max-prefill-tokens"}); ok && maxPrefillTokens > 0 {
		reservedMemMB += float64(maxInt64(maxPrefillTokens, 2048)) * 1.5
	} else {
		reservedMemMB += 2048 * 1.5
	}
	reservedMemMB += float64(cudaGraphMaxBS) * 2
	reservedMemMB += float64(tpSize*ppSize) / 8 * 1024
	if gpuMemoryMB > 60*1024 && reservedMemMB < 10*1024 {
		reservedMemMB = 10 * 1024
	}

	utilization := (float64(gpuMemoryMB) - reservedMemMB) / float64(gpuMemoryMB)
	if utilization > autoGpuMemoryUtilizationMax {
		utilization = autoGpuMemoryUtilizationMax
	}
	if utilization < autoGpuMemoryUtilizationMin {
		utilization = autoGpuMemoryUtilizationMin
	}
	return math.Round(utilization*1000) / 1000, nil
}

func sglangRuntimeReserveDefaults(gpuMemoryMB int64, tpSize int64) (int64, int64) {
	if gpuMemoryMB < 20*1024 {
		return 2048, 8
	}
	if gpuMemoryMB < 35*1024 {
		if tpSize < 4 {
			return 2048, 24
		}
		return 2048, 80
	}
	if gpuMemoryMB < 60*1024 {
		if tpSize < 4 {
			return 4096, 32
		}
		return 4096, 160
	}
	if gpuMemoryMB < 160*1024 {
		if tpSize < 4 {
			return 8192, 256
		}
		return 8192, 512
	}
	return 16384, 512
}

func sglangRuntimeIntArg(sku *SLLMSku, keys []string) (int64, bool) {
	if sku == nil {
		return 0, false
	}
	if val, ok := tokenLimitFromBackendParameters(sku.BackendParameters, keys); ok {
		return val, true
	}
	if sku.LLMSpec == nil || sku.LLMSpec.SGLang == nil {
		return 0, false
	}
	for _, arg := range sku.LLMSpec.SGLang.CustomizedArgs {
		if arg == nil || !runtimeArgKeyIn(arg.Key, keys) {
			continue
		}
		if val, ok := parseTokenLimitValue(arg.Value); ok {
			return val, true
		}
	}
	return 0, false
}

func maxInt64(a int64, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func normalizeTensorParallelSize(tensorParallelSize int) int {
	if tensorParallelSize <= 0 {
		return 1
	}
	return tensorParallelSize
}

func buildDeploymentGpuMemoryLLMSpec(deploy *SLLMDeployment, sku *SLLMSku) (*api.LLMSpec, error) {
	if deploy == nil || sku == nil || deploy.GpuMemoryUtilization == nil {
		return nil, nil
	}
	return buildGpuMemoryUtilizationLLMSpec(sku.LLMType, *deploy.GpuMemoryUtilization)
}

func buildGpuMemoryUtilizationLLMSpec(llmType string, utilization float64) (*api.LLMSpec, error) {
	key, ok := gpuMemoryUtilizationRuntimeArgKey(llmType)
	if !ok {
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "gpu_memory_utilization is not supported for llm_type %q", llmType)
	}
	value := formatGpuMemoryUtilization(utilization)
	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM:
		return &api.LLMSpec{
			Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
				CustomizedArgs: []*api.VllmCustomizedArg{{Key: key, Value: value}},
			}},
		}, nil
	case api.LLM_CONTAINER_SGLANG:
		return &api.LLMSpec{
			SGLang: &api.LLMSpecSGLang{LLMEngineSpec: api.LLMEngineSpec{
				CustomizedArgs: []*api.SGLangCustomizedArg{{Key: key, Value: value}},
			}},
		}, nil
	default:
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "gpu_memory_utilization is not supported for llm_type %q", llmType)
	}
}

func buildAutoGpuMemoryUtilizationLLMSpec(sku *SLLMSku, utilization float64) (*api.LLMSpec, error) {
	if sku == nil {
		return nil, nil
	}
	spec, err := buildGpuMemoryUtilizationLLMSpec(sku.LLMType, utilization)
	if err != nil {
		return nil, err
	}
	switch api.LLMContainerType(sku.LLMType) {
	case api.LLM_CONTAINER_VLLM:
		if spec != nil && spec.Vllm != nil && !runtimeHasExplicitTokenLimit(sku) {
			spec.Vllm.CustomizedArgs = append(spec.Vllm.CustomizedArgs, &api.VllmCustomizedArg{
				Key:   "max-model-len",
				Value: strconv.FormatInt(api.LLM_DEFAULT_CONTEXT_TOKENS, 10),
			})
		}
	}
	return spec, nil
}

func formatGpuMemoryUtilization(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// skuHasExplicitOmniStageConfig reports whether the SKU already sets a
// vLLM-Omni stage wiring flag (stage-overrides / stage-configs-path / deploy-config).
func skuHasExplicitOmniStageConfig(sku *SLLMSku) bool {
	return runtimeHasExplicitArg(sku, omniStageConfigRuntimeArgKeys)
}

type ttsStageOverride struct {
	GpuMemoryUtilization float64 `json:"gpu_memory_utilization"`
	MaxModelLen          int     `json:"max_model_len,omitempty"`
	MaxNumBatchedTokens  int     `json:"max_num_batched_tokens,omitempty"`
	MaxNumSeqs           int     `json:"max_num_seqs,omitempty"`
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func roundUtil2(v float64) float64 {
	return math.Round(v*100) / 100
}

func alignDownMaxModelLen(v int) int {
	if v < ttsStageOverridesMinMaxLen {
		return ttsStageOverridesMinMaxLen
	}
	if v > ttsStageOverridesDefaultMaxLen {
		return ttsStageOverridesDefaultMaxLen
	}
	aligned := v - (v % ttsStageOverridesMaxLenAlign)
	if aligned < ttsStageOverridesMinMaxLen {
		return ttsStageOverridesMinMaxLen
	}
	return aligned
}

// buildTtsStageOverridesJSON derives per-stage budgets for a 2-stage TTS
// pipeline that shares one physical GPU. Large cards (>=24GiB) keep the
// image YAML defaults (ok=false).
func buildTtsStageOverridesJSON(gpuMemoryMB, weightMB int64) (string, bool) {
	if gpuMemoryMB <= 0 || gpuMemoryMB >= ttsStageOverridesLargeGpuMB {
		return "", false
	}
	if weightMB < 0 {
		weightMB = 0
	}
	gpu := float64(gpuMemoryMB)
	weight := float64(weightMB)

	minU0 := weight*ttsStageOverridesWeightFrac0/gpu + ttsStageOverridesKvFloorUtil
	minU1 := weight*ttsStageOverridesWeightFrac1/gpu + ttsStageOverridesKvFloorUtil
	remain := ttsStageOverridesTotalUtilCap - minU0 - minU1
	u0 := minU0
	u1 := minU1
	if remain > 0 {
		u0 += remain * ttsStageOverridesRemainFrac0
		u1 += remain * ttsStageOverridesRemainFrac1
	}
	u0 = roundUtil2(clampFloat(u0, ttsStageOverridesUtilFloor, ttsStageOverridesUtilCeil))
	u1 = roundUtil2(clampFloat(u1, ttsStageOverridesUtilFloor, ttsStageOverridesUtilCeil))
	if sum := u0 + u1; sum > ttsStageOverridesTotalUtilCap && sum > 0 {
		scale := ttsStageOverridesTotalUtilCap / sum
		u0 = roundUtil2(clampFloat(u0*scale, ttsStageOverridesUtilFloor, ttsStageOverridesUtilCeil))
		u1 = roundUtil2(clampFloat(u1*scale, ttsStageOverridesUtilFloor, ttsStageOverridesUtilCeil))
		if u0+u1 > ttsStageOverridesTotalUtilCap {
			u1 = roundUtil2(ttsStageOverridesTotalUtilCap - u0)
			if u1 < ttsStageOverridesUtilFloor {
				u1 = ttsStageOverridesUtilFloor
			}
		}
	}

	kvBudgetMB := gpu*u0 - weight*ttsStageOverridesWeightFrac0
	maxLen0 := ttsStageOverridesDefaultMaxLen
	if kvBudgetMB > 0 {
		maxLen0 = int(kvBudgetMB / (ttsStageOverridesKvMiBPer4kTok / float64(ttsStageOverridesDefaultMaxLen)))
	} else {
		maxLen0 = ttsStageOverridesMinMaxLen
	}
	maxLen0 = alignDownMaxModelLen(maxLen0)

	maxNumSeqs := 8
	if gpuMemoryMB < ttsStageOverridesSmallGpuMB {
		maxNumSeqs = 4
	}

	payload := map[string]ttsStageOverride{
		"0": {
			GpuMemoryUtilization: u0,
			MaxModelLen:          maxLen0,
			MaxNumBatchedTokens:  maxLen0,
			MaxNumSeqs:           maxNumSeqs,
		},
		"1": {
			GpuMemoryUtilization: u1,
			MaxModelLen:          ttsStageOverridesDefaultMaxLen,
			MaxNumSeqs:           maxNumSeqs,
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func buildTtsStageOverridesLLMSpec(overridesJSON string) *api.LLMSpec {
	if overridesJSON == "" {
		return nil
	}
	return &api.LLMSpec{
		Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
			CustomizedArgs: []*api.VllmCustomizedArg{
				{Key: "stage-overrides", Value: overridesJSON},
			},
		}},
	}
}

type imageStageOverride struct {
	TensorParallelSize int `json:"tensor_parallel_size,omitempty"`
}

// buildImageStageOverridesJSON sets stage-0 tensor_parallel_size for single-stage
// diffusion / image omni when multiple GPUs are attached. gpuCount < 2 keeps
// the image YAML default (tp=1).
func buildImageStageOverridesJSON(gpuCount int) (string, bool) {
	if gpuCount < 2 {
		return "", false
	}
	payload := map[string]imageStageOverride{
		"0": {TensorParallelSize: gpuCount},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func buildImageStageOverridesLLMSpec(overridesJSON string) *api.LLMSpec {
	return buildTtsStageOverridesLLMSpec(overridesJSON)
}

func resolveSkuGpuMemoryMB(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) (int64, error) {
	if skuDevicesHaveHami(sku) {
		return resolveHamiAllocatedMemoryMB(sku)
	}
	return minGpuMemoryMB(ctx, userCred, sku.Devices)
}

func buildDeploymentOmniTtsStageOverridesLLMSpec(ctx context.Context, userCred mcclient.TokenCredential, deploy *SLLMDeployment, sku *SLLMSku) (*api.LLMSpec, error) {
	if deploy == nil || sku == nil {
		return nil, nil
	}
	if api.LLMContainerType(sku.LLMType) != api.LLM_CONTAINER_VLLM {
		log.Infof("skip TTS stage-overrides: deploy=%s sku=%s llmType=%s not vllm", deploy.Id, sku.Id, sku.LLMType)
		return nil, nil
	}
	if !api.HasLLMModelCategory(sku.Categories, api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH) {
		return nil, nil
	}
	if skuHasExplicitOmniStageConfig(sku) {
		log.Infof("skip TTS stage-overrides: sku=%s already has explicit stage config", sku.Id)
		return nil, nil
	}
	gpuMemoryMB, err := resolveSkuGpuMemoryMB(ctx, userCred, sku)
	if err != nil {
		return nil, err
	}
	weightMB := int64(sku.EstimateModelVramMb())
	overridesJSON, ok := buildTtsStageOverridesJSON(gpuMemoryMB, weightMB)
	if !ok {
		log.Infof("skip TTS stage-overrides: deploy=%s sku=%s gpuMemoryMB=%d weightMB=%d (YAML defaults ok)",
			deploy.Id, sku.Id, gpuMemoryMB, weightMB)
		return nil, nil
	}
	log.Infof("auto TTS stage-overrides: deploy=%s sku=%s gpuMemoryMB=%d weightMB=%d overrides=%s",
		deploy.Id, sku.Id, gpuMemoryMB, weightMB, overridesJSON)
	return buildTtsStageOverridesLLMSpec(overridesJSON), nil
}

func buildDeploymentOmniImageStageOverridesLLMSpec(deploy *SLLMDeployment, sku *SLLMSku) (*api.LLMSpec, error) {
	if deploy == nil || sku == nil {
		return nil, nil
	}
	if api.LLMContainerType(sku.LLMType) != api.LLM_CONTAINER_VLLM {
		log.Infof("skip image stage-overrides: deploy=%s sku=%s llmType=%s not vllm", deploy.Id, sku.Id, sku.LLMType)
		return nil, nil
	}
	if !api.HasLLMModelCategory(sku.Categories, api.LLM_MODEL_CATEGORY_IMAGE) {
		return nil, nil
	}
	if skuHasExplicitOmniStageConfig(sku) {
		log.Infof("skip image stage-overrides: sku=%s already has explicit stage config", sku.Id)
		return nil, nil
	}
	gpuCount := skuDeviceCount(sku)
	overridesJSON, ok := buildImageStageOverridesJSON(gpuCount)
	if !ok {
		log.Infof("skip image stage-overrides: deploy=%s sku=%s gpuCount=%d (tp=1 default)",
			deploy.Id, sku.Id, gpuCount)
		return nil, nil
	}
	log.Infof("auto image stage-overrides: deploy=%s sku=%s gpuCount=%d overrides=%s",
		deploy.Id, sku.Id, gpuCount, overridesJSON)
	return buildImageStageOverridesLLMSpec(overridesJSON), nil
}

func BuildDeploymentResolvedGpuMemoryLLMSpec(ctx context.Context, userCred mcclient.TokenCredential, deploy *SLLMDeployment, sku *SLLMSku) (*api.LLMSpec, error) {
	if deploy == nil || sku == nil {
		return nil, nil
	}
	// Omni multi-stage pipelines reject global --gpu-memory-utilization /
	// --max-model-len / --tensor-parallel-size. TTS may get auto
	// --stage-overrides sized to the attached GPU; image may get stage-level
	// tensor_parallel_size when multiple GPUs are attached.
	if api.IsLLMOmniCategory(sku.Categories) {
		if api.HasLLMModelCategory(sku.Categories, api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH) {
			return buildDeploymentOmniTtsStageOverridesLLMSpec(ctx, userCred, deploy, sku)
		}
		if api.HasLLMModelCategory(sku.Categories, api.LLM_MODEL_CATEGORY_IMAGE) {
			return buildDeploymentOmniImageStageOverridesLLMSpec(deploy, sku)
		}
		return nil, nil
	}
	if deploy.GpuMemoryUtilization != nil {
		return buildDeploymentGpuMemoryLLMSpec(deploy, sku)
	}
	if skuHasExplicitGpuMemoryUtilization(sku) {
		key, _ := gpuMemoryUtilizationRuntimeArgKey(sku.LLMType)
		log.Infof("skip auto gpu_memory_utilization: sku=%s already has explicit %s", sku.Id, key)
		return nil, nil
	}
	if !skuCanAutoGpuMemoryUtilization(sku) {
		return nil, nil
	}
	if !deploymentAutoGpuMemoryUtilizationEnabled(deploy.AutoGpuMemoryUtilization, sku.LLMType) {
		return nil, nil
	}
	tensorParallelSize := 1
	if sku.Devices != nil && len(*sku.Devices) > 0 {
		tensorParallelSize = len(*sku.Devices)
	}
	requiredVramMB, err := maxMountedModelVramRequirementMB(sku)
	if err != nil {
		return nil, err
	}
	gpuMemoryMB, err := resolveSkuGpuMemoryMB(ctx, userCred, sku)
	if err != nil {
		return nil, err
	}
	log.Infof("auto gpu_memory_utilization resolve: deploy=%s sku=%s/%s llmType=%s hami=%v requiredModelVramMB=%d (no KV) gpuMemoryMB=%d tensorParallelSize=%d",
		deploy.Id, sku.Id, sku.Name, sku.LLMType, skuDevicesHaveHami(sku), requiredVramMB, gpuMemoryMB, tensorParallelSize)
	utilization, err := calculateDeploymentAutoGpuMemoryUtilization(sku, requiredVramMB, gpuMemoryMB, tensorParallelSize)
	if err != nil {
		return nil, err
	}
	log.Infof("auto gpu_memory_utilization final: deploy=%s sku=%s utilization=%.2f", deploy.Id, sku.Id, utilization)
	return buildAutoGpuMemoryUtilizationLLMSpec(sku, utilization)
}

func cloneLLMSpec(spec *api.LLMSpec) *api.LLMSpec {
	if spec == nil {
		return nil
	}
	copied := &api.LLMSpec{}
	if err := jsonutils.Marshal(spec).Unmarshal(copied); err != nil {
		return spec
	}
	return copied
}

func stripLLMSpecCustomizedArg(spec *api.LLMSpec, llmType string, key string) {
	if spec == nil || key == "" {
		return
	}
	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM:
		if spec.Vllm == nil {
			return
		}
		spec.Vllm.CustomizedArgs = filterVllmCustomizedArgs(spec.Vllm.CustomizedArgs, key)
	case api.LLM_CONTAINER_SGLANG:
		if spec.SGLang == nil {
			return
		}
		spec.SGLang.CustomizedArgs = filterSGLangCustomizedArgs(spec.SGLang.CustomizedArgs, key)
	}
}

func filterVllmCustomizedArgs(args []*api.VllmCustomizedArg, key string) []*api.VllmCustomizedArg {
	if len(args) == 0 {
		return args
	}
	out := make([]*api.VllmCustomizedArg, 0, len(args))
	for _, arg := range args {
		if arg == nil || runtimeArgKeyIn(arg.Key, []string{key}) {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func filterSGLangCustomizedArgs(args []*api.SGLangCustomizedArg, key string) []*api.SGLangCustomizedArg {
	if len(args) == 0 {
		return args
	}
	out := make([]*api.SGLangCustomizedArg, 0, len(args))
	for _, arg := range args {
		if arg == nil || runtimeArgKeyIn(arg.Key, []string{key}) {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func mergeLLMSpecCustomizedArgs(dst *api.LLMSpec, src *api.LLMSpec, llmType string) {
	if dst == nil || src == nil {
		return
	}
	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM:
		if src.Vllm == nil {
			return
		}
		if dst.Vllm == nil {
			dst.Vllm = &api.LLMSpecVllm{}
		}
		for _, arg := range src.Vllm.CustomizedArgs {
			if arg == nil {
				continue
			}
			dst.Vllm.CustomizedArgs = filterVllmCustomizedArgs(dst.Vllm.CustomizedArgs, arg.Key)
			next := *arg
			dst.Vllm.CustomizedArgs = append(dst.Vllm.CustomizedArgs, &next)
		}
	case api.LLM_CONTAINER_SGLANG:
		if src.SGLang == nil {
			return
		}
		if dst.SGLang == nil {
			dst.SGLang = &api.LLMSpecSGLang{}
		}
		for _, arg := range src.SGLang.CustomizedArgs {
			if arg == nil {
				continue
			}
			dst.SGLang.CustomizedArgs = filterSGLangCustomizedArgs(dst.SGLang.CustomizedArgs, arg.Key)
			next := *arg
			dst.SGLang.CustomizedArgs = append(dst.SGLang.CustomizedArgs, &next)
		}
	}
}

func applyResolvedGpuMemoryLLMSpec(current *api.LLMSpec, resolved *api.LLMSpec, llmType string) *api.LLMSpec {
	key, ok := gpuMemoryUtilizationRuntimeArgKey(llmType)
	if !ok {
		return current
	}
	out := cloneLLMSpec(current)
	if out == nil {
		out = &api.LLMSpec{}
	}
	stripLLMSpecCustomizedArg(out, llmType, key)
	if resolved != nil {
		mergeLLMSpecCustomizedArgs(out, resolved, llmType)
	}
	if out.IsZero() {
		return nil
	}
	return out
}

// llmRestartRequiresDeployment reports inference backends whose restart must
// resolve the linked deployment. A missing row fails the restart.
func llmRestartRequiresDeployment(llmType string) bool {
	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM, api.LLM_CONTAINER_OLLAMA, api.LLM_CONTAINER_SGLANG:
		return true
	default:
		return false
	}
}

// RefreshLLMGpuMemorySpecFromDeployment rewrites instance LLMSpec GPU util args from the
// current deployment+SKU rules so restart applies the latest SKU backend parameters.
// vLLM, Ollama and SGLang fail when the linked deployment is missing.
// Other types, such as hermes-agent, skip this step.
func RefreshLLMGpuMemorySpecFromDeployment(ctx context.Context, userCred mcclient.TokenCredential, llm *SLLM, sku *SLLMSku) error {
	if llm == nil || llm.DeploymentId() == "" {
		return nil
	}
	var err error
	if sku == nil {
		sku, err = llm.GetLLMSku(llm.LLMSkuId)
		if err != nil {
			return errors.Wrap(err, "GetLLMSku")
		}
	}
	if !llmRestartRequiresDeployment(sku.LLMType) {
		return nil
	}
	depObj, err := GetLLMDeploymentManager().FetchById(llm.DeploymentId())
	if err != nil {
		return errors.Wrap(err, "fetch deployment")
	}
	deploy := depObj.(*SLLMDeployment)
	resolved, err := BuildDeploymentResolvedGpuMemoryLLMSpec(ctx, userCred, deploy, sku)
	if err != nil {
		return err
	}
	next := applyResolvedGpuMemoryLLMSpec(llm.LLMSpec, resolved, sku.LLMType)
	// Omni skips auto GMU/max-model-len; also drop a stale max-model-len left by
	// older auto injection so restart does not re-emit a global stage flag.
	if api.IsLLMOmniCategory(sku.Categories) {
		if next == nil {
			next = cloneLLMSpec(llm.LLMSpec)
		}
		stripLLMSpecCustomizedArg(next, sku.LLMType, "max-model-len")
		stripLLMSpecCustomizedArg(next, sku.LLMType, "gpu-memory-utilization")
		if next != nil && next.IsZero() {
			next = nil
		}
	}
	_, err = db.Update(llm, func() error {
		llm.LLMSpec = next
		return nil
	})
	if err != nil {
		return errors.Wrap(err, "update llm_spec gpu memory args")
	}
	if err := SyncLLMSpecIndex(ctx, llm); err != nil {
		log.Warningf("refresh gpu memory spec index %s: %s", llm.Id, err)
	}
	return nil
}

func maxMountedModelVramRequirementMB(sku *SLLMSku) (int64, error) {
	if sku != nil && SkuHasLocalHostPathModel(sku) {
		return 0, httperrors.NewInputParameterError(
			"auto_gpu_memory_utilization is not supported for local_path SKU: set gpu_memory_utilization manually or omit both")
	}
	modelIds := sku.GetMountedModels()
	if len(modelIds) == 0 {
		return 0, httperrors.NewInputParameterError("auto_gpu_memory_utilization requires mounted models: configure mounted_models on the LLM SKU")
	}
	// Model weights + framework only; KV headroom belongs in HAMI slice (EstimateVramClaimMb), not util numerator.
	requiredVramMB := int64(sku.EstimateModelVramMb())
	if requiredVramMB <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "mounted model vram requirement is empty")
	}
	return requiredVramMB, nil
}

func minGpuMemoryMB(ctx context.Context, userCred mcclient.TokenCredential, devices *api.Devices) (int64, error) {
	if devices == nil || len(*devices) == 0 {
		return 0, httperrors.NewInputParameterError("auto_gpu_memory_utilization requires GPU devices: configure GPU on the LLM SKU")
	}
	var minMemory int64
	for i := range *devices {
		memory, err := fetchMinIsolatedDeviceMemoryMB(ctx, userCred, (*devices)[i])
		if err != nil {
			return 0, err
		}
		if minMemory == 0 || memory < minMemory {
			minMemory = memory
		}
	}
	return minMemory, nil
}

func fetchMinIsolatedDeviceMemoryMB(ctx context.Context, userCred mcclient.TokenCredential, device api.Device) (int64, error) {
	_ = userCred
	session := auth.GetAdminSession(ctx, options.Options.Region)
	params := buildIsolatedDeviceMemoryParams(device)
	results, err := computemodules.IsolatedDevices.List(session, params)
	if err != nil {
		return 0, errors.Wrapf(err, "list isolated devices for %s", isolatedDeviceMemoryFilterDesc(device))
	}
	if len(results.Data) == 0 {
		return 0, errors.Wrapf(httperrors.ErrResourceNotFound,
			"matching isolated device not found for %s", isolatedDeviceMemoryFilterDesc(device))
	}
	memory, err := minIsolatedDeviceMemoryMB(results.Data)
	if err != nil {
		return 0, errors.Wrapf(err, "isolated devices for %s", isolatedDeviceMemoryFilterDesc(device))
	}
	return memory, nil
}

func buildIsolatedDeviceMemoryParams(device api.Device) *jsonutils.JSONDict {
	params := jsonutils.NewDict()
	dev := device
	normalizeLLMSkuDevice(&dev)
	// Exclusive GPUs must be unused. Virtual sharing modes (HAMI/UNLIMITED/MPS)
	// can still have free VRAM/slots while guest joins exist, so skip unused.
	if !utils.IsInStringArray(dev.SharingMode, computeapi.VIRTUAL_SHARING_MODES) {
		params.Set("unused", jsonutils.JSONTrue)
	}
	params.Set("show_baremetal_isolated_devices", jsonutils.JSONTrue)
	setStringArrayParam(params, "dev_type", dev.DevType)
	setStringArrayParam(params, "sharing_mode", dev.SharingMode)
	setStringArrayParam(params, "vendor", dev.Vendor)
	setStringArrayParam(params, "model", dev.Model)
	setStringArrayParam(params, "device_path", dev.DevicePath)
	return params
}

func setStringArrayParam(params *jsonutils.JSONDict, key string, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	params.Set(key, jsonutils.NewArray(jsonutils.NewString(value)))
}

func minIsolatedDeviceMemoryMB(rows []jsonutils.JSONObject) (int64, error) {
	var minMemory int64
	for i := range rows {
		if rows[i] == nil || !rows[i].Contains("memory_size") {
			continue
		}
		memory, err := rows[i].Int("memory_size")
		if err != nil {
			return 0, errors.Wrapf(err, "read isolated device memory_size at row %d", i)
		}
		if memory <= 0 {
			continue
		}
		if minMemory == 0 || memory < minMemory {
			minMemory = memory
		}
	}
	if minMemory <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "isolated devices have empty memory_size")
	}
	return minMemory, nil
}

func isolatedDeviceMemoryFilterDesc(device api.Device) string {
	return jsonutils.Marshal(device).String()
}
