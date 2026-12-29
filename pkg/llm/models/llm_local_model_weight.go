package models

import (
	"context"
	"strconv"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/modelweight"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	localModelWeightProperty       = "local_model_weight_bytes"
	localModelInspectPathProperty  = "local_model_inspected_path"
	localModelKVBytesProperty      = "local_model_kv_bytes_per_token"
	localModelInspectErrorProperty = "local_model_inspect_error"
)

func sanitizeLocalModelWeightCacheProperties(props map[string]string) {
	if props == nil {
		return
	}
	delete(props, localModelWeightProperty)
	delete(props, localModelInspectPathProperty)
	delete(props, localModelKVBytesProperty)
	delete(props, localModelInspectErrorProperty)
}

func sanitizeLocalModelWeightCacheForUpdate(sku *SLLMSku, input *api.LLMSkuUpdateInput) {
	if input == nil {
		return
	}
	if input.Properties == nil && sku != nil && len(sku.Properties) > 0 {
		pathChanged := input.LocalPath != nil && strings.TrimSpace(*input.LocalPath) != strings.TrimSpace(sku.LocalPath)
		sourceChanged := input.Source != nil && strings.TrimSpace(*input.Source) != strings.TrimSpace(sku.Source)
		if pathChanged || sourceChanged {
			input.Properties = make(map[string]string, len(sku.Properties))
			for k, v := range sku.Properties {
				input.Properties[k] = v
			}
		}
	}
	sanitizeLocalModelWeightCacheProperties(input.Properties)
}

func withLocalModelInspectionCache(props map[string]string, path string, weightBytes, kvBytes int64) map[string]string {
	if props == nil {
		props = map[string]string{}
	}
	props[localModelInspectPathProperty] = strings.TrimSpace(path)
	if weightBytes > 0 {
		props[localModelWeightProperty] = strconv.FormatInt(weightBytes, 10)
	} else {
		delete(props, localModelWeightProperty)
	}
	if kvBytes > 0 {
		props[localModelKVBytesProperty] = strconv.FormatInt(kvBytes, 10)
	} else {
		delete(props, localModelKVBytesProperty)
	}
	delete(props, localModelInspectErrorProperty)
	return props
}

func withLocalModelInspectionError(props map[string]string, err error) map[string]string {
	if props == nil {
		props = map[string]string{}
	}
	delete(props, localModelWeightProperty)
	delete(props, localModelInspectPathProperty)
	delete(props, localModelKVBytesProperty)
	if err != nil {
		props[localModelInspectErrorProperty] = err.Error()
	} else {
		delete(props, localModelInspectErrorProperty)
	}
	return props
}

func inspectLocalPathModelMetrics(path string) (int64, int64, error) {
	result, err := modelweight.InspectDir(path)
	if err != nil {
		return 0, 0, err
	}
	var kvBytes int64
	if value, kvErr := modelweight.KVBytesPerToken(path); kvErr == nil && value > 0 {
		kvBytes = value
	}
	return result.WeightBytes, kvBytes, nil
}

func localModelCachedWeightBytes(sku *SLLMSku) (int64, bool) {
	if sku == nil || sku.Properties == nil {
		return 0, false
	}
	path := strings.TrimSpace(sku.LocalPath)
	if path == "" || strings.TrimSpace(sku.Properties[localModelInspectPathProperty]) != path {
		return 0, false
	}
	raw := strings.TrimSpace(sku.Properties[localModelWeightProperty])
	if raw == "" {
		return 0, false
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, false
	}
	return value, true
}

func localModelCachedKVBytesPerToken(sku *SLLMSku) (int64, bool) {
	if sku == nil || sku.Properties == nil {
		return 0, false
	}
	path := strings.TrimSpace(sku.LocalPath)
	if path == "" || strings.TrimSpace(sku.Properties[localModelInspectPathProperty]) != path {
		return 0, false
	}
	raw := strings.TrimSpace(sku.Properties[localModelKVBytesProperty])
	if raw == "" {
		return 0, false
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, false
	}
	return value, true
}

func inspectLocalModelWeightAsync(skuId string) {
	skuId = strings.TrimSpace(skuId)
	if skuId == "" {
		return
	}
	obj, err := GetLLMSkuManager().FetchById(skuId)
	if err != nil {
		log.Warningf("fetch local_path SKU %s for model inspection: %v", skuId, err)
		return
	}
	sku, ok := obj.(*SLLMSku)
	if !ok || !SkuHasLocalHostPathModel(sku) {
		return
	}
	weightBytes, kvBytes, inspectErr := inspectLocalPathModelMetrics(sku.LocalPath)
	if inspectErr != nil {
		log.Warningf("local_path SKU %s model weight inspection unavailable: %v", sku.LocalPath, inspectErr)
		if _, updateErr := db.Update(sku, func() error {
			sku.Properties = withLocalModelInspectionError(sku.Properties, inspectErr)
			return nil
		}); updateErr != nil {
			log.Warningf("persist local model inspection error for sku %s: %v", sku.Id, updateErr)
		}
		return
	}
	if _, updateErr := db.Update(sku, func() error {
		sku.Properties = withLocalModelInspectionCache(sku.Properties, sku.LocalPath, weightBytes, kvBytes)
		return nil
	}); updateErr != nil {
		log.Warningf("persist local model inspection cache for sku %s: %v", sku.Id, updateErr)
	}
}

func localPathModelWeightBytes(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) (int64, error) {
	_ = ctx
	_ = userCred
	if sku == nil || !SkuHasLocalHostPathModel(sku) {
		return 0, errors.Error("sku is not a local_path host-mounted model")
	}
	if bytes, ok := localModelCachedWeightBytes(sku); ok {
		return bytes, nil
	}
	bytes, kvBytes, err := inspectLocalPathModelMetrics(sku.LocalPath)
	if err != nil {
		return 0, errors.Wrapf(err, "inspect local_path model %s", sku.LocalPath)
	}
	if strings.TrimSpace(sku.Id) != "" {
		_, updateErr := db.Update(sku, func() error {
			sku.Properties = withLocalModelInspectionCache(sku.Properties, sku.LocalPath, bytes, kvBytes)
			return nil
		})
		if updateErr != nil {
			log.Warningf("persist local model weight bytes for sku %s: %v", sku.Id, updateErr)
		}
	}
	return bytes, nil
}

func autoGpuMemoryUtilizationModelWeightBytes(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) (int64, error) {
	if sku == nil {
		return 0, errors.Error("empty sku")
	}
	if SkuHasLocalHostPathModel(sku) {
		return localPathModelWeightBytes(ctx, userCred, sku)
	}
	modelIds := sku.GetMountedModels()
	if len(modelIds) == 0 {
		return 0, httperrors.NewInputParameterError("auto_gpu_memory_utilization requires mounted models: configure mounted_models on the LLM SKU")
	}
	weightBytes := maxMountedInstantModelWeightBytes(modelIds)
	if weightBytes <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "mounted model weight size is empty")
	}
	return weightBytes, nil
}

// previewAutoGpuMemoryUtilizationModelWeightBytes resolves the weight bytes
// available to launch preview without touching the filesystem or database.
func previewAutoGpuMemoryUtilizationModelWeightBytes(sku *SLLMSku) (int64, error) {
	if sku == nil {
		return 0, errors.Error("empty sku")
	}
	if SkuHasLocalHostPathModel(sku) {
		bytes, ok := localModelCachedWeightBytes(sku)
		if !ok {
			return 0, errors.Error("local_path model weight cache is unavailable")
		}
		return bytes, nil
	}
	modelIds := sku.GetMountedModels()
	if len(modelIds) == 0 {
		return 0, errors.Error("mounted model weight size is unavailable")
	}
	weightBytes := maxMountedInstantModelWeightBytes(modelIds)
	if weightBytes <= 0 {
		return 0, errors.Error("mounted model weight size is unavailable")
	}
	return weightBytes, nil
}
