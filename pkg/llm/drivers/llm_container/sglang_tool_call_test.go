package llm_container

import (
	"context"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestApplySGLangToolCallDefaultsRespectsBackendParameters(t *testing.T) {
	input := &api.LLMSkuCreateInput{
		LLMType:           string(api.LLM_CONTAINER_SGLANG),
		ModelScopeModelId: "Qwen/Qwen3-8B",
		BackendParameters: []string{
			"--tool-call-parser=custom-tool",
			"--reasoning-parser=custom-reasoning",
		},
	}
	if err := applySGLangToolCallDefaults(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if input.LLMSpec == nil || input.LLMSpec.SGLang == nil {
		t.Fatal("expected SGLang spec to be initialized")
	}
	for _, arg := range input.LLMSpec.SGLang.CustomizedArgs {
		if arg.Key == sglangArgToolCallParser || arg.Key == sglangArgReasoningParser {
			t.Fatalf("inferred default %s=%s overrides backend_parameters: %#v",
				arg.Key, arg.Value, input.LLMSpec.SGLang.CustomizedArgs)
		}
	}
}

func TestApplySGLangToolCallDefaultsStillFillsMissingKeys(t *testing.T) {
	input := &api.LLMSkuCreateInput{
		LLMType:           string(api.LLM_CONTAINER_SGLANG),
		ModelScopeModelId: "Qwen/Qwen3-8B",
		BackendParameters: []string{"--tool-call-parser=custom-tool"},
	}
	if err := applySGLangToolCallDefaults(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if input.LLMSpec == nil || input.LLMSpec.SGLang == nil {
		t.Fatal("expected SGLang spec to be initialized")
	}
	foundReasoning := false
	for _, arg := range input.LLMSpec.SGLang.CustomizedArgs {
		if arg.Key == sglangArgToolCallParser {
			t.Fatalf("explicit tool-call-parser should not be overridden: %#v", arg)
		}
		if arg.Key == sglangArgReasoningParser && arg.Value == "qwen3" {
			foundReasoning = true
		}
	}
	if !foundReasoning {
		t.Fatalf("missing inferred reasoning parser: %#v", input.LLMSpec.SGLang.CustomizedArgs)
	}
}
