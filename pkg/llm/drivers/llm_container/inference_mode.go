package llm_container

import (
	"strconv"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/models"
)

// Older vLLM images abort on unknown argparse flags, so defaults are only
// injected when the SKU declares a backend version at or above the threshold.
// Verify against the actual image (`vllm serve --help`) before changing it.
const (
	vllmRunnerMinVersionMajor = 0
	vllmRunnerMinVersionMinor = 10
	vllmRunnerMinVersionPatch = 0

	vllmPromptTokensDetailsMinVersionMajor = 0
	vllmPromptTokensDetailsMinVersionMinor = 6
	vllmPromptTokensDetailsMinVersionPatch = 4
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
	switch strings.ToLower(strings.TrimSpace(llmType)) {
	case string(api.LLM_CONTAINER_SGLANG):
		out := []runtimeArg{{Key: "enable-metrics"}}
		if len(cats) == 0 || api.HasLLMModelCategory(cats, api.LLM_MODEL_CATEGORY_LLM) {
			out = append(out, runtimeArg{Key: "enable-cache-report"})
		}
		if api.IsLLMEmbeddingCategory(cats) {
			out = append(out, runtimeArg{Key: "is-embedding"})
		}
		return out
	case string(api.LLM_CONTAINER_VLLM):
		var out []runtimeArg
		if len(cats) == 0 || api.HasLLMModelCategory(cats, api.LLM_MODEL_CATEGORY_LLM) {
			if vllmSupportsPromptTokensDetails(backendVersion) {
				out = append(out, runtimeArg{Key: "enable-prompt-tokens-details"})
			}
		}
		if api.IsLLMOmniCategory(cats) {
			out = append(out, runtimeArg{Key: "omni"})
		}
		if api.IsLLMEmbeddingCategory(cats) || api.IsLLMRerankerCategory(cats) {
			if vllmSupportsRunnerFlag(backendVersion) {
				out = append(out, runtimeArg{Key: "runner", Value: "pooling"})
			}
		}
		return out
	}
	return nil
}

// vllmSupportsRunnerFlag parses versions like "0.11.0", "v0.11.0", "0.10",
// "0.9.2". Unparseable or empty versions return false so we never inject a
// flag the image may not understand.
func vllmSupportsRunnerFlag(version string) bool {
	return backendVersionAtLeast(version, vllmRunnerMinVersionMajor, vllmRunnerMinVersionMinor, vllmRunnerMinVersionPatch)
}

// vllmSupportsPromptTokensDetails gates --enable-prompt-tokens-details, which
// first appeared in vLLM v0.6.4.
func vllmSupportsPromptTokensDetails(version string) bool {
	return backendVersionAtLeast(
		version,
		vllmPromptTokensDetailsMinVersionMajor,
		vllmPromptTokensDetailsMinVersionMinor,
		vllmPromptTokensDetailsMinVersionPatch,
	)
}

func backendVersionAtLeast(version string, minMajor, minMinor, minPatch int) bool {
	major, minor, patch, ok := parseBackendVersion(version)
	if !ok {
		return false
	}
	if major != minMajor {
		return major > minMajor
	}
	if minor != minMinor {
		return minor > minMinor
	}
	return patch >= minPatch
}

func parseBackendVersion(version string) (major, minor, patch int, ok bool) {
	v := strings.ToLower(strings.TrimSpace(version))
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return 0, 0, 0, false
	}
	// Cut pre-release/build suffixes such as "0.11.0rc1" or "0.11.0+cu124".
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	majorPart := stripNonDigits(parts[0])
	minorPart := stripNonDigits(parts[1])
	if majorPart == "" || minorPart == "" {
		return 0, 0, 0, false
	}
	majorVal, err := strconv.Atoi(majorPart)
	if err != nil {
		return 0, 0, 0, false
	}
	minorVal, err := strconv.Atoi(minorPart)
	if err != nil {
		return 0, 0, 0, false
	}
	patchVal := 0
	if len(parts) >= 3 {
		patchPart := stripNonDigits(parts[2])
		if patchPart != "" {
			patchVal, err = strconv.Atoi(patchPart)
			if err != nil {
				return 0, 0, 0, false
			}
		}
	}
	return majorVal, minorVal, patchVal, true
}

// stripNonDigits keeps the leading digit run of s (e.g. "11rc1" → "11").
func stripNonDigits(s string) string {
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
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
