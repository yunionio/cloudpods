package models

import (
	"context"
	"encoding/json"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestBuildImageStageOverridesJSON(t *testing.T) {
	if _, ok := buildImageStageOverridesJSON(0); ok {
		t.Fatal("0 GPUs should skip")
	}
	if _, ok := buildImageStageOverridesJSON(1); ok {
		t.Fatal("1 GPU should keep tp=1 default")
	}
	raw, ok := buildImageStageOverridesJSON(2)
	if !ok {
		t.Fatal("2 GPUs should emit stage-overrides")
	}
	var got map[string]imageStageOverride
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal: %v raw=%s", err, raw)
	}
	stage0, ok := got["0"]
	if !ok {
		t.Fatalf("missing stage 0: %s", raw)
	}
	if stage0.TensorParallelSize != 2 {
		t.Fatalf("tensor_parallel_size=%d want 2", stage0.TensorParallelSize)
	}
	if _, ok := got["1"]; ok {
		t.Fatalf("image overrides should only set stage 0, got %s", raw)
	}
}

func TestBuildDeploymentOmniImageStageOverridesLLMSpec(t *testing.T) {
	deploy := &SLLMDeployment{}
	deploy.Id = "dep-1"

	noDevices := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_IMAGE},
	}
	spec, err := buildDeploymentOmniImageStageOverridesLLMSpec(deploy, noDevices)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec != nil {
		t.Fatalf("expected nil without multi-GPU devices, got %#v", spec)
	}

	devs := api.Devices{
		{Model: "GeForce RTX 5060 Ti", SharingMode: "UNLIMITED"},
		{Model: "GeForce RTX 5060 Ti", SharingMode: "UNLIMITED"},
	}
	multi := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_IMAGE},
	}
	multi.Devices = &devs
	spec, err = buildDeploymentOmniImageStageOverridesLLMSpec(deploy, multi)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("expected stage-overrides LLMSpec, got %#v", spec)
	}
	if spec.Vllm.CustomizedArgs[0].Key != "stage-overrides" {
		t.Fatalf("key=%q", spec.Vllm.CustomizedArgs[0].Key)
	}
	var got map[string]imageStageOverride
	if err := json.Unmarshal([]byte(spec.Vllm.CustomizedArgs[0].Value), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["0"].TensorParallelSize != 2 {
		t.Fatalf("tensor_parallel_size=%d want 2", got["0"].TensorParallelSize)
	}

	explicit := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		Categories:        []string{api.LLM_MODEL_CATEGORY_IMAGE},
		BackendParameters: []string{`--stage-overrides={"0":{"tensor_parallel_size":4}}`},
	}
	explicit.Devices = &devs
	spec, err = buildDeploymentOmniImageStageOverridesLLMSpec(deploy, explicit)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec != nil {
		t.Fatalf("expected nil when SKU already sets stage-overrides, got %#v", spec)
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecImageMultiGpu(t *testing.T) {
	deploy := &SLLMDeployment{}
	devs := api.Devices{
		{Model: "A100", SharingMode: "UNLIMITED"},
		{Model: "A100", SharingMode: "UNLIMITED"},
	}
	sku := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_IMAGE},
	}
	sku.Devices = &devs
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("expected image stage-overrides, got %#v", spec)
	}
	if spec.Vllm.CustomizedArgs[0].Key != "stage-overrides" {
		t.Fatalf("key=%q", spec.Vllm.CustomizedArgs[0].Key)
	}
}
