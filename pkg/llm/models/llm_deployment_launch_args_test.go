package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestApplyDeploymentBackendParameters(t *testing.T) {
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_VLLM)}
	deploy := &SLLMDeployment{BackendParameters: []string{"--max-model-len=4096", "dtype=auto"}}
	spec := &api.LLMSpec{Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
		CustomizedArgs: []*api.VllmCustomizedArg{
			{Key: "max-model-len", Value: "8192"},
			{Key: "enable-auto-tool-choice", Value: ""},
		},
	}}}
	got, err := ApplyDeploymentBackendParameters(deploy, sku, spec)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Vllm == nil {
		t.Fatalf("got %#v", got)
	}
	values := map[string]string{}
	for _, arg := range got.Vllm.CustomizedArgs {
		if _, exists := values[arg.Key]; exists {
			t.Fatalf("duplicate key %q in %#v", arg.Key, got.Vllm.CustomizedArgs)
		}
		values[arg.Key] = arg.Value
	}
	if values["max-model-len"] != "4096" || values["dtype"] != "auto" || values["enable-auto-tool-choice"] != "" {
		t.Fatalf("customized args = %#v", values)
	}
	if len(got.Vllm.CustomizedArgs) != 3 {
		t.Fatalf("args = %#v", got.Vllm.CustomizedArgs)
	}
}

func TestApplyDeploymentBackendParametersRejectsProtected(t *testing.T) {
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_SGLANG)}
	deploy := &SLLMDeployment{BackendParameters: []string{"tp-size=2"}}
	if _, err := ApplyDeploymentBackendParameters(deploy, sku, nil); err == nil {
		t.Fatal("expected protected key rejection")
	}
}

func TestApplyDeploymentBackendParametersSkipsOmniGlobalFlags(t *testing.T) {
	sku := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_IMAGE},
	}
	deploy := &SLLMDeployment{BackendParameters: []string{
		"--gpu-memory-utilization=0.9",
		"--max-model-len=4096",
		"--stage-overrides={}",
	}}
	got, err := ApplyDeploymentBackendParameters(deploy, sku, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Vllm == nil || len(got.Vllm.CustomizedArgs) != 1 || got.Vllm.CustomizedArgs[0].Key != "stage-overrides" {
		t.Fatalf("omni args = %#v", got)
	}
}
