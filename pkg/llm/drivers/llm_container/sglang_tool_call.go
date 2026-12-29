package llm_container

import (
	"context"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
)

const (
	sglangArgToolCallParser  = "tool-call-parser"
	sglangArgReasoningParser = "reasoning-parser"
)

func applySGLangToolCallDefaults(ctx context.Context, input *api.LLMSkuCreateInput) error {
	if input == nil || input.LLMType != string(api.LLM_CONTAINER_SGLANG) {
		return nil
	}
	// Pooling/classification models do not serve chat completions; tool-call
	// parser flags would be meaningless (and can break startup).
	if skuCategoriesNeedNoToolCallDefaults(input.Categories) {
		return nil
	}
	if input.LLMSpec == nil {
		input.LLMSpec = &api.LLMSpec{}
	}
	if input.LLMSpec.SGLang == nil {
		input.LLMSpec.SGLang = &api.LLMSpecSGLang{}
	}

	candidates := collectToolCallCandidates(ctx, input)
	eng, ok := launchparams.Get(string(api.LLM_CONTAINER_SGLANG))
	if !ok {
		return nil
	}
	defaults := eng.ToolCallDefaults(input.Categories, candidates)
	for _, arg := range defaults {
		if inputHasSGLangRuntimeArg(input, arg.Key) {
			continue
		}
		appendSGLangCustomizedArgIfMissing(input, arg.Key, arg.Value)
	}
	return nil
}

func inputHasSGLangRuntimeArg(input *api.LLMSkuCreateInput, key string) bool {
	key = normalizeSGLangRuntimeArgKey(key)
	if input == nil || key == "" {
		return false
	}
	if sglangCustomizedArgsHaveKey(input.LLMSpec, key) {
		return true
	}
	for _, item := range input.BackendParameters {
		arg, ok, err := parseBackendParameterArg(item)
		if err != nil || !ok {
			continue
		}
		if normalizeSGLangRuntimeArgKey(arg.Key) == key {
			return true
		}
	}
	return false
}

func sglangCustomizedArgsHaveKey(spec *api.LLMSpec, key string) bool {
	if spec == nil || spec.SGLang == nil {
		return false
	}
	key = normalizeSGLangRuntimeArgKey(key)
	for _, arg := range spec.SGLang.CustomizedArgs {
		if arg != nil && normalizeSGLangRuntimeArgKey(arg.Key) == key {
			return true
		}
	}
	return false
}

func normalizeSGLangRuntimeArgKey(key string) string {
	return strings.TrimPrefix(strings.TrimSpace(key), "--")
}

func appendSGLangCustomizedArgIfMissing(input *api.LLMSkuCreateInput, key string, value string) {
	if input == nil {
		return
	}
	if input.LLMSpec == nil {
		input.LLMSpec = &api.LLMSpec{}
	}
	if input.LLMSpec.SGLang == nil {
		input.LLMSpec.SGLang = &api.LLMSpecSGLang{}
	}
	if sglangCustomizedArgsHaveKey(input.LLMSpec, key) {
		return
	}
	input.LLMSpec.SGLang.CustomizedArgs = append(input.LLMSpec.SGLang.CustomizedArgs, &api.SGLangCustomizedArg{
		Key:   key,
		Value: value,
	})
}
