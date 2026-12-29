package models

import (
	"context"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestSkuGpuMemoryUtilizationDefaultAndExplicit(t *testing.T) {
	if skuGpuMemoryUtilization(nil) != 0 {
		t.Fatal("nil sku utilization should be 0")
	}
	ollama := &SLLMSku{LLMType: string(api.LLM_CONTAINER_OLLAMA)}
	if skuGpuMemoryUtilization(ollama) != 0 {
		t.Fatalf("ollama utilization = %v, want 0", skuGpuMemoryUtilization(ollama))
	}

	plain := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	if skuGpuMemoryUtilization(plain) != defaultGpuMemoryUtilization {
		t.Fatalf("default vllm utilization = %v, want %v", skuGpuMemoryUtilization(plain), defaultGpuMemoryUtilization)
	}

	explicit := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		BackendParameters: []string{"--gpu-memory-utilization=0.9"},
	}
	if skuGpuMemoryUtilization(explicit) != 0.9 {
		t.Fatalf("explicit 0.9 = %v", skuGpuMemoryUtilization(explicit))
	}
	if skuGpuMemoryUtilization(explicit) != skuGpuMemoryUtilization(plain) {
		t.Fatal("explicit 0.9 should match the vLLM default")
	}

	bySpec := &SLLMSku{
		LLMType: string(api.LLM_CONTAINER_VLLM),
		LLMSpec: &api.LLMSpec{
			Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
				CustomizedArgs: []*api.VllmCustomizedArg{{Key: "gpu-memory-utilization", Value: "0.85"}},
			}},
		},
	}
	if skuGpuMemoryUtilization(bySpec) != 0.85 {
		t.Fatalf("customized arg utilization = %v, want 0.85", skuGpuMemoryUtilization(bySpec))
	}

	sglang := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_SGLANG),
		BackendParameters: []string{"--mem-fraction-static", "0.8"},
	}
	if skuGpuMemoryUtilization(sglang) != 0.8 {
		t.Fatalf("sglang mem-fraction-static = %v, want 0.8", skuGpuMemoryUtilization(sglang))
	}
}

func TestSkuHasExplicitGpuMemoryUtilization(t *testing.T) {
	if skuHasExplicitGpuMemoryUtilization(nil) {
		t.Fatal("nil sku should not have explicit GPU util")
	}

	plain := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	if skuHasExplicitGpuMemoryUtilization(plain) {
		t.Fatal("SKU without backend args should not have explicit GPU util")
	}

	byBackend := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		BackendParameters: []string{"--max-model-len=4096", "--gpu-memory-utilization=0.9"},
	}
	if !skuHasExplicitGpuMemoryUtilization(byBackend) {
		t.Fatal("backend_parameters gpu-memory-utilization should count as explicit")
	}

	bySpec := &SLLMSku{
		LLMType: string(api.LLM_CONTAINER_VLLM),
		LLMSpec: &api.LLMSpec{
			Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
				CustomizedArgs: []*api.VllmCustomizedArg{{Key: "gpu-memory-utilization", Value: "0.85"}},
			}},
		},
	}
	if !skuHasExplicitGpuMemoryUtilization(bySpec) {
		t.Fatal("vllm customized_args gpu-memory-utilization should count as explicit")
	}

	sglang := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_SGLANG),
		BackendParameters: []string{"--mem-fraction-static=0.8"},
	}
	if !skuHasExplicitGpuMemoryUtilization(sglang) {
		t.Fatal("sglang mem-fraction-static should count as explicit")
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecSkipsExplicitSkuArg(t *testing.T) {
	auto := true
	deploy := &SLLMDeployment{AutoGpuMemoryUtilization: &auto}
	sku := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		BackendParameters: []string{"--gpu-memory-utilization=0.9"},
	}
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("expected only default max-model-len, got %#v", spec)
	}
	if arg := spec.Vllm.CustomizedArgs[0]; arg.Key != "max-model-len" || arg.Value != "8192" {
		t.Fatalf("default context arg = %#v", arg)
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecSkipsDeploymentOverride(t *testing.T) {
	auto := true
	deploy := &SLLMDeployment{
		AutoGpuMemoryUtilization: &auto,
		BackendParameters:        []string{"--gpu-memory-utilization=0.82"},
	}
	sku := &SLLMSku{
		LLMType: string(api.LLM_CONTAINER_VLLM),
	}
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("expected only default max-model-len, got %#v", spec)
	}
	if arg := spec.Vllm.CustomizedArgs[0]; arg.Key != "max-model-len" || arg.Value != "8192" {
		t.Fatalf("default context arg = %#v", arg)
	}
}

func TestBuildDeploymentLaunchLLMSpecWithExplicitOverrideKeepsContext(t *testing.T) {
	deploy := &SLLMDeployment{
		BackendParameters: []string{"--gpu-memory-utilization=0.50"},
	}
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	spec, err := BuildDeploymentLaunchLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil {
		t.Fatalf("expected launch spec, got %#v", spec)
	}
	values := map[string]string{}
	for _, arg := range spec.Vllm.CustomizedArgs {
		values[arg.Key] = arg.Value
	}
	if values["gpu-memory-utilization"] != "0.50" || values["max-model-len"] != "8192" {
		t.Fatalf("launch args = %#v", values)
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecExplicitFieldKeepsContext(t *testing.T) {
	util := 0.5
	deploy := &SLLMDeployment{GpuMemoryUtilization: &util}
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 2 {
		t.Fatalf("expected gpu util + max-model-len, got %#v", spec)
	}
}

func TestPreviewGpuMemoryParamUsesEngineSpec(t *testing.T) {
	if got := previewGpuMemoryParam("vllm"); got != "gpu-memory-utilization" {
		t.Fatalf("vllm param = %q", got)
	}
	if got := previewGpuMemoryParam("sglang"); got != "mem-fraction-static" {
		t.Fatalf("sglang param = %q", got)
	}
	if got := previewGpuMemoryParam("ollama"); got != "" {
		t.Fatalf("ollama param = %q", got)
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecSkipsOmniImageCategory(t *testing.T) {
	auto := true
	util := 0.5
	deploy := &SLLMDeployment{
		AutoGpuMemoryUtilization: &auto,
		GpuMemoryUtilization:     &util,
	}
	sku := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_IMAGE},
	}
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec != nil {
		t.Fatalf("expected nil omni image GPU memory LLMSpec, got %#v", spec)
	}
}

func TestBuildDeploymentResolvedGpuMemoryLLMSpecSkipsExplicitTtsStageOverrides(t *testing.T) {
	deploy := &SLLMDeployment{}
	sku := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		Categories:        []string{api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH},
		BackendParameters: []string{`--stage-overrides={"0":{"gpu_memory_utilization":0.2}}`},
	}
	spec, err := BuildDeploymentResolvedGpuMemoryLLMSpec(context.Background(), nil, deploy, sku)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spec != nil {
		t.Fatalf("expected nil when SKU already sets stage-overrides, got %#v", spec)
	}
}

func TestApplyResolvedGpuMemoryLLMSpecStripsStaleAutoArg(t *testing.T) {
	current := &api.LLMSpec{
		Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
			PreferredModel: "qwen",
			CustomizedArgs: []*api.VllmCustomizedArg{
				{Key: "gpu-memory-utilization", Value: "0.98"},
				{Key: "max-model-len", Value: "4096"},
			},
		}},
	}
	got := applyResolvedGpuMemoryLLMSpec(current, nil, string(api.LLM_CONTAINER_VLLM))
	if got == nil || got.Vllm == nil {
		t.Fatal("expected remaining spec after stripping gpu util")
	}
	if got.Vllm.PreferredModel != "qwen" {
		t.Fatalf("preferred model: %q", got.Vllm.PreferredModel)
	}
	if len(got.Vllm.CustomizedArgs) != 1 || got.Vllm.CustomizedArgs[0].Key != "max-model-len" {
		t.Fatalf("customized args after strip: %#v", got.Vllm.CustomizedArgs)
	}
}

func TestLLMRestartRequiresDeployment(t *testing.T) {
	for _, llmType := range []api.LLMContainerType{
		api.LLM_CONTAINER_VLLM,
		api.LLM_CONTAINER_OLLAMA,
		api.LLM_CONTAINER_SGLANG,
	} {
		if !llmRestartRequiresDeployment(string(llmType)) {
			t.Fatalf("%s restart should require deployment", llmType)
		}
	}
	if llmRestartRequiresDeployment(string(api.LLM_CONTAINER_HERMES_AGENT)) {
		t.Fatal("hermes-agent restart should not require deployment")
	}
}

func TestRefreshLLMGpuMemorySpecFromDeploymentSkipsHermesAgent(t *testing.T) {
	llm := &SLLM{
		LLMDeploymentId: "missing-deployment",
		LLMSpec: &api.LLMSpec{
			HermesAgent: &api.LLMSpecHermesAgent{Model: "qwen"},
		},
	}
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_HERMES_AGENT)}
	if err := RefreshLLMGpuMemorySpecFromDeployment(context.Background(), nil, llm, sku); err != nil {
		t.Fatalf("hermes-agent restart should skip gpu memory refresh, got %v", err)
	}
	if llm.LLMSpec == nil || llm.LLMSpec.HermesAgent == nil || llm.LLMSpec.HermesAgent.Model != "qwen" {
		t.Fatalf("hermes spec should stay unchanged, got %#v", llm.LLMSpec)
	}
}

func TestApplyResolvedGpuMemoryLLMSpecWritesResolvedArg(t *testing.T) {
	current := &api.LLMSpec{
		Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
			CustomizedArgs: []*api.VllmCustomizedArg{{Key: "gpu-memory-utilization", Value: "0.98"}},
		}},
	}
	resolved := &api.LLMSpec{
		Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
			CustomizedArgs: []*api.VllmCustomizedArg{{Key: "gpu-memory-utilization", Value: "0.9"}},
		}},
	}
	got := applyResolvedGpuMemoryLLMSpec(current, resolved, string(api.LLM_CONTAINER_VLLM))
	if got == nil || got.Vllm == nil || len(got.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("unexpected spec: %#v", got)
	}
	if got.Vllm.CustomizedArgs[0].Value != "0.9" {
		t.Fatalf("expected resolved 0.9, got %q", got.Vllm.CustomizedArgs[0].Value)
	}
}
