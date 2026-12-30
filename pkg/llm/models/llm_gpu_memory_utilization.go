package models

import (
	"strings"

	"yunion.io/x/log"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/llm/memcalc"
	"yunion.io/x/onecloud/pkg/llm/modelweight"
)

func deviceIsUnifiedMemory(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(model, "gb10") || strings.Contains(model, "dgx spark")
}

func skuMemoryDeviceProfiles(sku *SLLMSku) []memcalc.DeviceProfile {
	if sku == nil || sku.Devices == nil {
		return nil
	}
	out := make([]memcalc.DeviceProfile, 0, len(*sku.Devices))
	for i := range *sku.Devices {
		dev := (*sku.Devices)[i]
		normalized := dev
		normalizeLLMSkuDevice(&normalized)
		out = append(out, memcalc.DeviceProfile{
			Model:         dev.Model,
			MemoryMB:      int64(dev.MemoryMb),
			HAMISlice:     normalized.SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI,
			UnifiedMemory: deviceIsUnifiedMemory(dev.Model),
		})
	}
	return out
}

func normalizeRuntimeParamKey(key string) string {
	key = strings.TrimSpace(strings.TrimLeft(key, "-"))
	key = strings.ReplaceAll(key, "_", "-")
	return strings.ToLower(key)
}

type skuParameterReader struct {
	sku *SLLMSku
}

func (r skuParameterReader) wantedKeys(keys []string) map[string]struct{} {
	wanted := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		wanted[normalizeRuntimeParamKey(key)] = struct{}{}
	}
	return wanted
}

func (r skuParameterReader) lookup(keys []string) (string, bool) {
	if r.sku == nil {
		return "", false
	}
	wanted := r.wantedKeys(keys)
	var foundValue string
	found := false
	items := r.sku.BackendParameters
	for i := 0; i < len(items); i++ {
		key, value, ok := splitBackendParameterFlag(items[i])
		if !ok {
			continue
		}
		if _, ok := wanted[normalizeRuntimeParamKey(key)]; !ok {
			continue
		}
		if value == "" && i+1 < len(items) {
			next := strings.TrimSpace(items[i+1])
			if next != "" && (next == "-1" || !strings.HasPrefix(next, "-")) {
				value = next
				i++
			}
		}
		foundValue = value
		found = true
	}
	if r.sku.LLMSpec != nil {
		apply := func(key, value string) {
			if _, ok := wanted[normalizeRuntimeParamKey(key)]; ok {
				foundValue = strings.TrimSpace(value)
				found = true
			}
		}
		switch strings.ToLower(strings.TrimSpace(r.sku.LLMType)) {
		case "vllm":
			if r.sku.LLMSpec.Vllm != nil {
				for _, arg := range r.sku.LLMSpec.Vllm.CustomizedArgs {
					if arg != nil {
						apply(arg.Key, arg.Value)
					}
				}
			}
		case "sglang":
			if r.sku.LLMSpec.SGLang != nil {
				for _, arg := range r.sku.LLMSpec.SGLang.CustomizedArgs {
					if arg != nil {
						apply(arg.Key, arg.Value)
					}
				}
			}
		}
	}
	return foundValue, found
}

func (r skuParameterReader) Value(keys ...string) (string, bool) {
	return r.lookup(keys)
}

func (r skuParameterReader) IntValue(keys ...string) (int64, bool) {
	raw, ok := r.lookup(keys)
	if !ok || strings.TrimSpace(raw) == "" {
		return 0, false
	}
	value, ok := parseTokenLimitValue(raw)
	if !ok {
		return 0, false
	}
	return value, true
}

func (r skuParameterReader) BoolValue(keys ...string) bool {
	raw, ok := r.lookup(keys)
	if !ok {
		return false
	}
	raw = strings.ToLower(strings.TrimSpace(raw))
	return raw == "" || raw == "true" || raw == "1" || raw == "yes"
}

func effectiveMaxModelLenForParams(sku *SLLMSku, params []string) int {
	if val, ok := tokenLimitFromBackendParameters(params, []string{"max-model-len"}); ok && val > 0 {
		return int(val)
	}
	return effectiveMaxModelLen(sku)
}

func effectiveMaxModelLenForDeployment(deploy *SLLMDeployment, sku *SLLMSku) int {
	if deploy == nil {
		return effectiveMaxModelLen(sku)
	}
	return effectiveMaxModelLenForParams(sku, deploy.BackendParameters)
}

func skuModelKVBytesPerToken(sku *SLLMSku) int64 {
	if sku == nil || !SkuHasLocalHostPathModel(sku) {
		return 0
	}
	value, err := modelweight.KVBytesPerToken(sku.LocalPath)
	if err != nil {
		log.Debugf("read model KV cache config for sku %s: %v", sku.Id, err)
		return 0
	}
	return value
}

func buildAutoGpuMemoryUtilizationInput(sku *SLLMSku, weightBytes int64, gpuMemoryMB int64, tensorParallelSize int, maxModelLen int) memcalc.Input {
	if maxModelLen <= 0 {
		maxModelLen = effectiveMaxModelLen(sku)
	}
	input := memcalc.Input{
		Devices:            skuMemoryDeviceProfiles(sku),
		GPUMemoryMB:        gpuMemoryMB,
		TensorParallelSize: tensorParallelSize,
		WeightBytes:        weightBytes,
		MaxModelLen:        maxModelLen,
		KVBytesPerToken:    skuModelKVBytesPerToken(sku),
		Parameters:         skuParameterReader{sku: sku},
	}
	if sku != nil {
		input.Engine = sku.LLMType
		input.Categories = sku.Categories
	}
	return input
}

func calculateAutoGpuMemoryUtilization(sku *SLLMSku, weightBytes int64, gpuMemoryMB int64, tensorParallelSize int, maxModelLen int) (float64, error) {
	return memcalc.AutoUtilization(buildAutoGpuMemoryUtilizationInput(sku, weightBytes, gpuMemoryMB, tensorParallelSize, maxModelLen))
}

func calculateAutoGpuMemoryUtilizationWithKV(sku *SLLMSku, weightBytes int64, gpuMemoryMB int64, tensorParallelSize int, maxModelLen int, kvBytesPerToken int64) (float64, error) {
	input := buildAutoGpuMemoryUtilizationInput(sku, weightBytes, gpuMemoryMB, tensorParallelSize, maxModelLen)
	input.KVBytesPerToken = kvBytesPerToken
	return memcalc.AutoUtilization(input)
}
