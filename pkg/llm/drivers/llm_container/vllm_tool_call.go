package llm_container

import (
	"context"
	"path/filepath"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
	"yunion.io/x/onecloud/pkg/llm/models"
)

const (
	vllmArgEnableAutoToolChoice = "enable-auto-tool-choice"
	vllmArgToolCallParser       = "tool-call-parser"
	vllmArgReasoningParser      = "reasoning-parser"
)

func applyVLLMToolCallDefaults(ctx context.Context, input *api.LLMSkuCreateInput) error {
	if input == nil || input.LLMType != string(api.LLM_CONTAINER_VLLM) {
		return nil
	}
	// Pooling/classification models (embedding, reranker, image) do not serve chat
	// completions; forcing tool-call flags makes vLLM abort at startup.
	if skuCategoriesNeedNoToolCallDefaults(input.Categories) {
		return nil
	}
	if input.LLMSpec == nil {
		input.LLMSpec = &api.LLMSpec{}
	}
	if input.LLMSpec.Vllm == nil {
		input.LLMSpec.Vllm = &api.LLMSpecVllm{}
	}

	candidates := collectToolCallCandidates(ctx, input)
	eng, ok := launchparams.Get(string(api.LLM_CONTAINER_VLLM))
	if !ok {
		return nil
	}
	defaults := eng.ToolCallDefaults(input.Categories, candidates)
	explicitAutoChoice := inputHasVLLMRuntimeArg(input, vllmArgEnableAutoToolChoice)
	explicitParser := inputHasVLLMRuntimeArg(input, vllmArgToolCallParser)

	if len(defaults) == 0 {
		if explicitAutoChoice && !explicitParser {
			return errors.Wrap(httperrors.ErrInputParameter, "enable-auto-tool-choice requires tool-call-parser for unknown vLLM model")
		}
		return nil
	}
	for _, arg := range defaults {
		if arg.Key == vllmArgToolCallParser && explicitParser {
			continue
		}
		if arg.Key == vllmArgReasoningParser && inputHasVLLMRuntimeArg(input, vllmArgReasoningParser) {
			continue
		}
		appendVLLMCustomizedArgIfMissing(input, arg.Key, arg.Value)
	}
	return nil
}

func collectToolCallCandidates(ctx context.Context, input *api.LLMSkuCreateInput) []string {
	if input == nil {
		return nil
	}
	out := make([]string, 0, 8+len(input.MountedModels)*3)
	add := func(s string) {
		s = normalizeToolCallCandidate(s)
		if s != "" {
			out = append(out, s)
		}
	}
	add(input.HuggingfaceRepoId)
	add(input.ModelScopeModelId)
	add(input.LocalPath)
	if input.LocalPath != "" {
		add(filepath.Base(input.LocalPath))
	}
	if input.ModelSpec != nil {
		add(input.ModelSpec.RepoId)
		add(input.ModelSpec.ModelName)
		add(input.ModelSpec.ModelTag)
		add(input.ModelSpec.Revision)
	}
	if input.LLMSpec != nil && input.LLMSpec.Vllm != nil {
		add(input.LLMSpec.Vllm.PreferredModel)
		if input.LLMSpec.Vllm.PreferredModel != "" {
			add(filepath.Base(input.LLMSpec.Vllm.PreferredModel))
		}
	}
	for _, id := range input.MountedModels {
		add(id)
		if ctx == nil || strings.TrimSpace(id) == "" {
			continue
		}
		obj, err := models.GetInstantModelManager().FetchById(id)
		if err != nil {
			continue
		}
		im, ok := obj.(*models.SInstantModel)
		if !ok || im == nil {
			continue
		}
		add(im.ModelName)
		add(im.ModelId)
		add(im.ModelTag)
	}
	return out
}

func normalizeToolCallCandidate(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func inputHasVLLMRuntimeArg(input *api.LLMSkuCreateInput, key string) bool {
	key = normalizeVLLMRuntimeArgKey(key)
	if input == nil || key == "" {
		return false
	}
	if vllmCustomizedArgsHaveKey(input.LLMSpec, key) {
		return true
	}
	for _, item := range input.BackendParameters {
		arg, ok, err := parseBackendParameterArg(item)
		if err != nil || !ok {
			continue
		}
		if normalizeVLLMRuntimeArgKey(arg.Key) == key {
			return true
		}
	}
	return false
}

func vllmCustomizedArgsHaveKey(spec *api.LLMSpec, key string) bool {
	if spec == nil || spec.Vllm == nil {
		return false
	}
	key = normalizeVLLMRuntimeArgKey(key)
	for _, arg := range spec.Vllm.CustomizedArgs {
		if arg != nil && normalizeVLLMRuntimeArgKey(arg.Key) == key {
			return true
		}
	}
	return false
}

func normalizeVLLMRuntimeArgKey(key string) string {
	return strings.TrimPrefix(strings.TrimSpace(key), "--")
}

func appendVLLMCustomizedArgIfMissing(input *api.LLMSkuCreateInput, key string, value string) {
	if input == nil {
		return
	}
	if input.LLMSpec == nil {
		input.LLMSpec = &api.LLMSpec{}
	}
	if input.LLMSpec.Vllm == nil {
		input.LLMSpec.Vllm = &api.LLMSpecVllm{}
	}
	if vllmCustomizedArgsHaveKey(input.LLMSpec, key) {
		return
	}
	input.LLMSpec.Vllm.CustomizedArgs = append(input.LLMSpec.Vllm.CustomizedArgs, &api.VllmCustomizedArg{
		Key:   key,
		Value: value,
	})
}
