package models

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestSanitizeLocalModelWeightCacheProperties(t *testing.T) {
	props := map[string]string{
		localModelWeightProperty:       "999",
		localModelInspectPathProperty:  "/tmp/model",
		localModelKVBytesProperty:      "123",
		localModelInspectErrorProperty: "forged error",
		"keep":                         "value",
	}
	sanitizeLocalModelWeightCacheProperties(props)
	if len(props) != 1 || props["keep"] != "value" {
		t.Fatalf("sanitized properties = %#v", props)
	}
}

func TestSanitizeLocalModelWeightCacheForUpdateClearsCacheOnLocalPathChange(t *testing.T) {
	sku := localPathTestSku()
	sku.Properties = map[string]string{
		localModelWeightProperty:      "1024",
		localModelInspectPathProperty: sku.LocalPath,
		localModelKVBytesProperty:     "64",
		"keep":                        "value",
	}
	newPath := "/data/models/Other"
	input := &api.LLMSkuUpdateInput{LocalPath: &newPath}
	sanitizeLocalModelWeightCacheForUpdate(sku, input)
	if input.Properties == nil {
		t.Fatal("expected cleaned properties to be written on local_path change")
	}
	if input.Properties["keep"] != "value" {
		t.Fatalf("custom property lost: %#v", input.Properties)
	}
	for _, key := range []string{localModelWeightProperty, localModelInspectPathProperty, localModelKVBytesProperty} {
		if _, ok := input.Properties[key]; ok {
			t.Fatalf("cache property %s was not cleared: %#v", key, input.Properties)
		}
	}

	forged := map[string]string{
		localModelWeightProperty:      "999",
		localModelInspectPathProperty: sku.LocalPath,
		localModelKVBytesProperty:     "999",
		"keep":                        "new",
	}
	input = &api.LLMSkuUpdateInput{
		LLMSkuBaseUpdateInput: api.LLMSkuBaseUpdateInput{Properties: forged},
	}
	sanitizeLocalModelWeightCacheForUpdate(sku, input)
	if len(input.Properties) != 1 || input.Properties["keep"] != "new" {
		t.Fatalf("forged cache properties not removed: %#v", input.Properties)
	}
}

func TestPreviewAutoGpuMemoryWeightBytesReadsCacheOnly(t *testing.T) {
	sku := localPathTestSku()
	sku.LocalPath = "/path/that/does/not/exist"
	if _, err := previewAutoGpuMemoryUtilizationModelWeightBytes(sku); err == nil {
		t.Fatal("uncached local_path sku should not be inspected during preview")
	} else if strings.Contains(err.Error(), sku.LocalPath) {
		t.Fatalf("preview error leaks local path: %v", err)
	}
	if len(sku.Properties) != 0 {
		t.Fatalf("preview mutated sku properties: %#v", sku.Properties)
	}
	sku.Properties = map[string]string{
		localModelInspectPathProperty: sku.LocalPath,
		localModelWeightProperty:      "1073741824",
		localModelKVBytesProperty:     "65536",
	}
	got, err := previewAutoGpuMemoryUtilizationModelWeightBytes(sku)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1073741824 {
		t.Fatalf("cached weight bytes = %d", got)
	}
	kv, ok := localModelCachedKVBytesPerToken(sku)
	if !ok || kv != 65536 {
		t.Fatalf("cached kv bytes = %d, ok=%v", kv, ok)
	}
}

func TestMaskSensitivePreviewEnvValues(t *testing.T) {
	envs := []api.LLMLaunchPreviewEnv{
		{Key: "API_KEY", Value: "secret"},
		{Key: "HF_ENDPOINT", Value: "https://hf.example"},
		{Key: "EMPTY_SECRET", Value: ""},
	}
	maskSensitivePreviewEnvValues(envs)
	if envs[0].Value != "***" {
		t.Fatalf("sensitive env not masked: %#v", envs[0])
	}
	if envs[1].Value != "https://hf.example" || envs[2].Value != "" {
		t.Fatalf("non-sensitive env mutated: %#v", envs)
	}
}

func TestPreviewSkuFromSpecPreservesBuildFields(t *testing.T) {
	spec := &api.LLMSkuCreateInput{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		Source:            api.LLM_MODEL_SOURCE_LOCAL_PATH,
		LocalPath:         "/data/models/Qwen3-8B",
		Categories:        []string{api.LLM_MODEL_CATEGORY_LLM},
		BackendParameters: []string{"--max-model-len=4096"},
		LLMSpec:           &api.LLMSpec{},
	}
	spec.MountedModels = []string{"im-1"}
	spec.HostPaths = &api.HostPaths{{Type: "directory", Path: spec.LocalPath}}
	spec.Devices = &api.Devices{{Model: "GPU"}}
	sku := previewSkuFromSpec(spec, spec.LLMType, spec.Categories)
	if sku == nil {
		t.Fatal("nil sku")
	}
	if sku.Source != spec.Source || sku.LocalPath != spec.LocalPath || sku.LLMType != spec.LLMType {
		t.Fatalf("identity fields lost: %#v", sku)
	}
	if sku.HostPaths != spec.HostPaths || sku.Devices != spec.Devices {
		t.Fatalf("mount/device fields lost: %#v", sku)
	}
	if len(sku.MountedModels) != 1 || sku.MountedModels[0] != "im-1" {
		t.Fatalf("mounted models lost: %#v", sku.MountedModels)
	}
	if len(sku.BackendParameters) != 1 || sku.BackendParameters[0] != "--max-model-len=4096" {
		t.Fatalf("backend parameters lost: %#v", sku.BackendParameters)
	}
}
