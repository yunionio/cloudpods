package launchparams

import (
	"strconv"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

type vllmEngine struct{}

func init() { Register(&vllmEngine{}) }

func (e *vllmEngine) Key() string         { return string(api.LLM_CONTAINER_VLLM) }
func (e *vllmEngine) DisplayName() string { return "vLLM" }
func (e *vllmEngine) ExecPrefix() []string {
	return strings.Fields(api.LLM_VLLM_EXEC_PATH)
}
func (e *vllmEngine) ModelsRoot() string          { return api.LLM_VLLM_MODELS_PATH }
func (e *vllmEngine) GPUUtilizationParam() string { return "gpu-memory-utilization" }

func (e *vllmEngine) DefaultArgs(backendVersion string, categories []string) []api.LLMLaunchPreviewArg {
	out := make([]api.LLMLaunchPreviewArg, 0, 4)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{
			Key: key, Value: value, Source: SourceEngineDefault,
			Overridable: true, Reason: reason,
		})
	}
	isLLM := len(categories) == 0 || hasCategory(categories, "llm")
	embedding := hasCategory(categories, "embedding")
	reranker := hasCategory(categories, "reranker")
	if isLLM && versionAtLeast(backendVersion, 0, 6, 4) {
		add("enable-prompt-tokens-details", "", "vLLM >= 0.6.4 reports cached prompt tokens in usage")
	}
	if hasCategory(categories, "image") || hasCategory(categories, "text_to_speech") {
		add("omni", "", "vLLM-Omni serves image generation and text-to-speech models")
	}
	if (embedding || reranker) && versionAtLeast(backendVersion, 0, 10, 0) {
		add("runner", "pooling", "vLLM >= 0.10 pooling runner for embedding/reranker models")
	}
	return out
}

func (e *vllmEngine) DefaultEnvs() []api.LLMLaunchPreviewEnv {
	return []api.LLMLaunchPreviewEnv{
		{
			Key:    "HUGGING_FACE_HUB_CACHE",
			Value:  api.LLM_VLLM_CACHE_DIR,
			Source: SourcePlatform,
			Reason: "Hugging Face cache directory inside the container",
		},
		{
			Key:    "HF_ENDPOINT",
			Value:  api.LLM_VLLM_HF_ENDPOINT,
			Source: SourcePlatform,
			Reason: "Hugging Face mirror endpoint",
		},
	}
}

func (e *vllmEngine) IncompatibleGlobalKeys(categories []string) map[string]bool {
	if !api.IsLLMOmniCategory(categories) {
		return nil
	}
	return map[string]bool{
		"max-model-len":          true,
		"gpu-memory-utilization": true,
		"tensor-parallel-size":   true,
	}
}

func (e *vllmEngine) PlatformEnvs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewEnv {
	out := distributedPreviewEnvs(req)
	if req == nil {
		return out
	}
	if req.Distributed && strings.EqualFold(strings.TrimSpace(req.ParallelMode), "dp") {
		out = append(out,
			api.LLMLaunchPreviewEnv{
				Key:    "VLLM_DP_MASTER_IP",
				Source: SourcePlatform,
				Locked: true,
				Reason: "resolved from the data-parallel coordinator at launch",
			},
			api.LLMLaunchPreviewEnv{
				Key:    "VLLM_DP_MASTER_PORT",
				Source: SourcePlatform,
				Locked: true,
				Reason: "derived from the selected topology at launch",
			},
		)
	}
	if req.PDEnabled {
		out = append(out,
			api.LLMLaunchPreviewEnv{
				Key:    "VLLM_NIXL_SIDE_CHANNEL_HOST",
				Source: SourcePlatform,
				Locked: true,
				Reason: "resolved for each prefill/decode role at launch",
			},
			api.LLMLaunchPreviewEnv{
				Key:    "VLLM_NIXL_SIDE_CHANNEL_PORT",
				Source: SourcePlatform,
				Locked: true,
				Reason: "resolved for each prefill/decode role at launch",
			},
			api.LLMLaunchPreviewEnv{
				Key:    "UCX_NET_DEVICES",
				Source: SourcePlatform,
				Locked: true,
				Reason: "resolved from the distributed transport interface at launch",
			},
		)
	}
	if req.ExtendedKVCacheEnabled {
		out = append(out, api.LLMLaunchPreviewEnv{
			Key:    "PYTHONHASHSEED",
			Value:  "0",
			Source: SourcePlatform,
			Locked: true,
			Reason: "required for shared KV cache deterministic hashing",
		})
	}
	return out
}

func (e *vllmEngine) ProtectedKeys(forDeploymentOverride bool) map[string]bool {
	keys := map[string]bool{
		"model": true, "served-model-name": true, "port": true,
		"tensor-parallel-size": true,
	}
	if forDeploymentOverride {
		keys["pipeline-parallel-size"] = true
		keys["data-parallel-size"] = true
		keys["kv-transfer-config"] = true
		keys["omni"] = true
	}
	return keys
}

func (e *vllmEngine) PlatformArgs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewArg {
	if req == nil {
		return nil
	}
	modelPath := strings.TrimSpace(req.ModelPath)
	if modelPath == "" {
		modelPath = "<model-path>"
	}
	servedName := strings.TrimSpace(req.ServedName)
	if servedName == "" {
		servedName = "<served-model-name>"
	}
	gpuCount := req.GPUCount
	if gpuCount <= 0 {
		gpuCount = 1
	}
	port := req.Port
	if port <= 0 {
		port = api.LLM_VLLM_DEFAULT_PORT
	}
	out := make([]api.LLMLaunchPreviewArg, 0, 8)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{Key: key, Value: value, Reason: reason})
	}
	add("model", modelPath, "resolved from the mounted model at launch")
	add("served-model-name", servedName, "derived from mounted model or preferred model")
	add("port", strconv.Itoa(port), "platform API port")
	if !(api.HasLLMModelCategory(req.Categories, api.LLM_MODEL_CATEGORY_IMAGE) ||
		api.HasLLMModelCategory(req.Categories, api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH)) {
		add("tensor-parallel-size", strconv.Itoa(gpuCount), "derived from attached GPU count and topology")
	}
	if req.PipelineParallelSize >= 2 {
		add("pipeline-parallel-size", strconv.Itoa(req.PipelineParallelSize), "deployment pipeline parallel setting")
	}
	if req.GpuMemoryUtilization != nil && !api.IsLLMOmniCategory(req.Categories) {
		arg := api.LLMLaunchPreviewArg{
			Key:    "gpu-memory-utilization",
			Value:  formatPreviewFloat(*req.GpuMemoryUtilization),
			Reason: "deployment GPU memory utilization",
		}
		if req.GpuMemoryUtilizationAuto {
			arg.Source = SourceAuto
			arg.Overridable = true
			arg.Reason = "estimated from model size; override manually if needed"
		}
		out = append(out, arg)
	}
	return out
}

func formatPreviewFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func (e *vllmEngine) ToolCallDefaults(categories []string, modelCandidates []string) []api.LLMLaunchPreviewArg {
	if needNoToolCallDefaults(categories) {
		return nil
	}
	candidates := normalizePreviewCandidates(modelCandidates)
	if len(candidates) == 0 {
		return nil
	}
	profile, ok := resolveVLLMToolCallProfile(candidates)
	if !ok {
		return nil
	}
	out := make([]api.LLMLaunchPreviewArg, 0, 3)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{
			Key: key, Value: value, Source: SourceEngineDefault,
			Overridable: true, Reason: reason,
		})
	}
	add(vllmArgEnableAutoToolChoice, "", "inferred from model name for tool calling")
	add(vllmArgToolCallParser, profile.parser, "inferred tool-call parser from model name")
	if profile.reasoningParser != "" {
		add(vllmArgReasoningParser, profile.reasoningParser, "inferred reasoning parser from model name")
	}
	return out
}

func (e *vllmEngine) ExtractCustomizedArgs(spec *api.LLMSpec) []api.LLMLaunchPreviewArg {
	if spec == nil || spec.Vllm == nil {
		return nil
	}
	out := make([]api.LLMLaunchPreviewArg, 0, len(spec.Vllm.CustomizedArgs))
	for _, arg := range spec.Vllm.CustomizedArgs {
		if arg == nil {
			continue
		}
		out = append(out, api.LLMLaunchPreviewArg{Key: arg.Key, Value: arg.Value})
	}
	return out
}

func (e *vllmEngine) MergeCustomizedArgs(spec *api.LLMSpec, keys, values []string) *api.LLMSpec {
	if spec == nil {
		spec = &api.LLMSpec{}
	}
	if spec.Vllm == nil {
		spec.Vllm = &api.LLMSpecVllm{}
	}
	keySet := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		keySet[key] = struct{}{}
	}
	existing := make([]*api.VllmCustomizedArg, 0, len(spec.Vllm.CustomizedArgs)+len(keys))
	for _, arg := range spec.Vllm.CustomizedArgs {
		if arg == nil {
			continue
		}
		if _, replaced := keySet[strings.TrimSpace(strings.TrimLeft(arg.Key, "-"))]; replaced {
			continue
		}
		existing = append(existing, arg)
	}
	for i := range keys {
		existing = append(existing, &api.VllmCustomizedArg{Key: keys[i], Value: values[i]})
	}
	spec.Vllm.CustomizedArgs = existing
	return spec
}
