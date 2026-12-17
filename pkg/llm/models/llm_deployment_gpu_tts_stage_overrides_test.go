package models

import (
	"encoding/json"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestBuildTtsStageOverridesJSONLargeGpuSkips(t *testing.T) {
	if _, ok := buildTtsStageOverridesJSON(24*1024, 3000); ok {
		t.Fatal("24GiB card should keep YAML defaults")
	}
	if _, ok := buildTtsStageOverridesJSON(0, 3000); ok {
		t.Fatal("zero gpu memory should skip")
	}
}

func TestBuildTtsStageOverridesJSONSmallGpuRaisesBudget(t *testing.T) {
	raw, ok := buildTtsStageOverridesJSON(8509, 2800)
	if !ok {
		t.Fatal("8.5GiB card should emit stage-overrides")
	}
	var got map[string]ttsStageOverride
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal: %v raw=%s", err, raw)
	}
	stage0, ok := got["0"]
	if !ok {
		t.Fatalf("missing stage 0: %s", raw)
	}
	stage1, ok := got["1"]
	if !ok {
		t.Fatalf("missing stage 1: %s", raw)
	}
	if stage0.GpuMemoryUtilization < 0.30 {
		t.Fatalf("stage0 util should rise above YAML 0.3, got %.2f", stage0.GpuMemoryUtilization)
	}
	if stage0.MaxModelLen < ttsStageOverridesMinMaxLen || stage0.MaxModelLen > ttsStageOverridesDefaultMaxLen {
		t.Fatalf("stage0 max_model_len out of range: %d", stage0.MaxModelLen)
	}
	if stage0.MaxModelLen%ttsStageOverridesMaxLenAlign != 0 {
		t.Fatalf("stage0 max_model_len not aligned: %d", stage0.MaxModelLen)
	}
	if stage0.MaxNumBatchedTokens != stage0.MaxModelLen {
		t.Fatalf("stage0 max_num_batched_tokens=%d want %d", stage0.MaxNumBatchedTokens, stage0.MaxModelLen)
	}
	if stage0.MaxNumSeqs != 4 || stage1.MaxNumSeqs != 4 {
		t.Fatalf("small card max_num_seqs want 4, got stage0=%d stage1=%d", stage0.MaxNumSeqs, stage1.MaxNumSeqs)
	}
	if stage0.GpuMemoryUtilization+stage1.GpuMemoryUtilization > ttsStageOverridesTotalUtilCap+0.001 {
		t.Fatalf("util sum %.2f exceeds cap %.2f", stage0.GpuMemoryUtilization+stage1.GpuMemoryUtilization, ttsStageOverridesTotalUtilCap)
	}
	if stage1.MaxModelLen != ttsStageOverridesDefaultMaxLen {
		t.Fatalf("stage1 max_model_len=%d want %d", stage1.MaxModelLen, ttsStageOverridesDefaultMaxLen)
	}
}

func TestBuildTtsStageOverridesJSONMidGpuSeqs(t *testing.T) {
	raw, ok := buildTtsStageOverridesJSON(16*1024, 3000)
	if !ok {
		t.Fatal("16GiB card should emit stage-overrides")
	}
	var got map[string]ttsStageOverride
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["0"].MaxNumSeqs != 8 || got["1"].MaxNumSeqs != 8 {
		t.Fatalf(">=12GiB max_num_seqs want 8, got %#v", got)
	}
}

func TestSkuHasExplicitOmniStageConfig(t *testing.T) {
	if skuHasExplicitOmniStageConfig(nil) {
		t.Fatal("nil sku")
	}
	plain := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	if skuHasExplicitOmniStageConfig(plain) {
		t.Fatal("plain sku should not have stage config")
	}
	byBackend := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		BackendParameters: []string{"--stage-configs-path=/etc/omni.yaml"},
	}
	if !skuHasExplicitOmniStageConfig(byBackend) {
		t.Fatal("backend stage-configs-path should count")
	}
	bySpec := &SLLMSku{
		LLMType: string(api.LLM_CONTAINER_VLLM),
		LLMSpec: &api.LLMSpec{
			Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
				CustomizedArgs: []*api.VllmCustomizedArg{{Key: "deploy-config", Value: "{}"}},
			}},
		},
	}
	if !skuHasExplicitOmniStageConfig(bySpec) {
		t.Fatal("customized deploy-config should count")
	}
}

func TestBuildTtsStageOverridesLLMSpec(t *testing.T) {
	if buildTtsStageOverridesLLMSpec("") != nil {
		t.Fatal("empty json should yield nil spec")
	}
	spec := buildTtsStageOverridesLLMSpec(`{"0":{"gpu_memory_utilization":0.4}}`)
	if spec == nil || spec.Vllm == nil || len(spec.Vllm.CustomizedArgs) != 1 {
		t.Fatalf("unexpected spec: %#v", spec)
	}
	if spec.Vllm.CustomizedArgs[0].Key != "stage-overrides" {
		t.Fatalf("key=%q", spec.Vllm.CustomizedArgs[0].Key)
	}
}
