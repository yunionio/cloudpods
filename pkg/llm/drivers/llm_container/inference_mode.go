package llm_container

import (
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
	"yunion.io/x/onecloud/pkg/llm/models"
)

// defaultServingArgs returns the backend flags required to serve a model of the
// given categories. The returned args are prepended to the SKU's
// backend_parameters, so any explicit user value for the same key wins
// (runtime-arg merging is last-wins).
//
// SGLang: causal-LM embedding models need `--is-embedding`; encoder architectures
// are auto-detected, so setting it unconditionally is harmless. Rerankers are
// ambiguous (cross-encoder needs it, decoder-only Qwen3-Reranker forbids it), so
// we never inject it for rerankers.
//
// SGLang exposes /metrics only when started with `--enable-metrics`; the host
// agent scrapes it for llm monitoring, so it is always injected here (a user
// override in backend_parameters still wins).
//
// vLLM: `--runner pooling` is only supported on newer builds; `--runner auto`
// already detects most pooling models, so we inject it only when the SKU
// declares a sufficiently new backend version. vLLM serves /metrics on the API
// port without extra flags. Chat models need `--enable-prompt-tokens-details`
// so streaming and non-streaming usage report `prompt_tokens_details.cached_tokens`;
// without it aiproxy request records show a zero prompt-cache hit rate even when
// prefix caching is active.
//
// SGLang similarly gates `prompt_tokens_details.cached_tokens` behind
// `--enable-cache-report` (default off), so aiproxy cannot attribute prefix-cache
// hits without it.
//
// vLLM-Omni: image / text_to_speech categories need `--omni`.
func defaultServingArgs(llmType, backendVersion string, cats []string) []runtimeArg {
	defs := launchparams.EngineDefaults(llmType, backendVersion, cats)
	out := make([]runtimeArg, 0, len(defs))
	for _, item := range defs {
		out = append(out, runtimeArg{Key: item.Key, Value: item.Value})
	}
	return out
}

// prependDefaultServingArgs puts category-derived flags in front of the user's
// backend parameters so explicit values override them.
func prependDefaultServingArgs(llmType, backendVersion string, cats []string, backendParameters []string) []string {
	defaults := defaultServingArgs(llmType, backendVersion, cats)
	if len(defaults) == 0 {
		return backendParameters
	}
	out := make([]string, 0, len(defaults)+len(backendParameters))
	for _, arg := range defaults {
		if arg.Value == "" {
			out = append(out, "--"+arg.Key)
			continue
		}
		out = append(out, "--"+arg.Key+"="+arg.Value)
	}
	return append(out, backendParameters...)
}

// skuBackendVersion returns the SKU's declared inference backend version.
func skuBackendVersion(sku *models.SLLMSku) string {
	if sku == nil {
		return ""
	}
	return sku.BackendVersion
}

// skuCategories returns the SKU's model categories.
func skuCategories(sku *models.SLLMSku) []string {
	if sku == nil {
		return nil
	}
	return sku.Categories
}

// skuCategoriesNeedNoToolCallDefaults reports whether the model categories
// exclude chat-completions serving (embedding / reranker / image / audio).
func skuCategoriesNeedNoToolCallDefaults(cats []string) bool {
	if len(cats) == 0 {
		return false
	}
	for _, want := range []string{
		api.LLM_MODEL_CATEGORY_EMBEDDING,
		api.LLM_MODEL_CATEGORY_RERANKER,
		api.LLM_MODEL_CATEGORY_IMAGE,
		api.LLM_MODEL_CATEGORY_SPEECH_TO_TEXT,
		api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH,
	} {
		if api.HasLLMModelCategory(cats, want) {
			return true
		}
	}
	return false
}
