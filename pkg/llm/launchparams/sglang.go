package launchparams

import (
	"strconv"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

type sglangEngine struct{}

func init() { Register(&sglangEngine{}) }

func (e *sglangEngine) Key() string         { return string(api.LLM_CONTAINER_SGLANG) }
func (e *sglangEngine) DisplayName() string { return "SGLang" }
func (e *sglangEngine) ExecPrefix() []string {
	return strings.Fields(api.LLM_SGLANG_EXEC_PATH)
}
func (e *sglangEngine) ModelsRoot() string          { return api.LLM_SGLANG_MODELS_PATH }
func (e *sglangEngine) GPUUtilizationParam() string { return "mem-fraction-static" }

func (e *sglangEngine) DefaultArgs(backendVersion string, categories []string) []api.LLMLaunchPreviewArg {
	_ = backendVersion
	out := make([]api.LLMLaunchPreviewArg, 0, 4)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{
			Key: key, Value: value, Source: SourceEngineDefault,
			Overridable: true, Reason: reason,
		})
	}
	isLLM := len(categories) == 0 || hasCategory(categories, "llm")
	add("enable-metrics", "", "SGLang exposes /metrics for platform monitoring")
	if isLLM {
		add("enable-cache-report", "", "SGLang reports cached prompt tokens in usage")
	}
	if hasCategory(categories, "embedding") {
		add("is-embedding", "", "SGLang embedding model mode")
	}
	return out
}

func (e *sglangEngine) DefaultEnvs() []api.LLMLaunchPreviewEnv {
	return []api.LLMLaunchPreviewEnv{
		{
			Key:    "HUGGING_FACE_HUB_CACHE",
			Value:  api.LLM_SGLANG_CACHE_DIR,
			Source: SourcePlatform,
			Reason: "Hugging Face cache directory inside the container",
		},
		{
			Key:    "HF_ENDPOINT",
			Value:  api.LLM_SGLANG_HF_ENDPOINT,
			Source: SourcePlatform,
			Reason: "Hugging Face mirror endpoint",
		},
	}
}

func (e *sglangEngine) IncompatibleGlobalKeys(categories []string) map[string]bool {
	_ = categories
	return nil
}

func (e *sglangEngine) PlatformEnvs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewEnv {
	return distributedPreviewEnvs(req)
}

func (e *sglangEngine) ProtectedKeys(forDeploymentOverride bool) map[string]bool {
	keys := map[string]bool{
		"model-path": true, "served-model-name": true, "host": true,
		"port": true, "tp-size": true,
	}
	if forDeploymentOverride {
		keys["pp-size"] = true
		keys["dp-size"] = true
		keys["kv-transfer-config"] = true
	}
	return keys
}

func (e *sglangEngine) PlatformArgs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewArg {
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
		port = api.LLM_SGLANG_DEFAULT_PORT
	}
	out := make([]api.LLMLaunchPreviewArg, 0, 8)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{Key: key, Value: value, Reason: reason})
	}
	add("model-path", modelPath, "resolved from the mounted model at launch")
	add("served-model-name", servedName, "derived from mounted model or preferred model")
	add("host", "0.0.0.0", "platform API bind address")
	add("port", strconv.Itoa(port), "platform API port")
	add("tp-size", strconv.Itoa(gpuCount), "derived from attached GPU count and topology")
	if req.PipelineParallelSize >= 2 {
		add("pp-size", strconv.Itoa(req.PipelineParallelSize), "deployment pipeline parallel setting")
	}
	if req.GpuMemoryUtilization != nil {
		arg := api.LLMLaunchPreviewArg{
			Key:    "mem-fraction-static",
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

func (e *sglangEngine) ToolCallDefaults(categories []string, modelCandidates []string) []api.LLMLaunchPreviewArg {
	if needNoToolCallDefaults(categories) {
		return nil
	}
	candidates := normalizePreviewCandidates(modelCandidates)
	if len(candidates) == 0 {
		return nil
	}
	profile, ok := resolveSGLangToolCallProfile(candidates)
	if !ok {
		return nil
	}
	out := make([]api.LLMLaunchPreviewArg, 0, 2)
	add := func(key, value, reason string) {
		out = append(out, api.LLMLaunchPreviewArg{
			Key: key, Value: value, Source: SourceEngineDefault,
			Overridable: true, Reason: reason,
		})
	}
	add(sglangArgToolCallParser, profile.parser, "inferred tool-call parser from model name")
	if profile.reasoningParser != "" {
		add(sglangArgReasoningParser, profile.reasoningParser, "inferred reasoning parser from model name")
	}
	return out
}

func (e *sglangEngine) ExtractCustomizedArgs(spec *api.LLMSpec) []api.LLMLaunchPreviewArg {
	if spec == nil || spec.SGLang == nil {
		return nil
	}
	out := make([]api.LLMLaunchPreviewArg, 0, len(spec.SGLang.CustomizedArgs))
	for _, arg := range spec.SGLang.CustomizedArgs {
		if arg == nil {
			continue
		}
		out = append(out, api.LLMLaunchPreviewArg{Key: arg.Key, Value: arg.Value})
	}
	return out
}

func (e *sglangEngine) MergeCustomizedArgs(spec *api.LLMSpec, keys, values []string) *api.LLMSpec {
	if spec == nil {
		spec = &api.LLMSpec{}
	}
	if spec.SGLang == nil {
		spec.SGLang = &api.LLMSpecSGLang{}
	}
	keySet := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		keySet[key] = struct{}{}
	}
	existing := make([]*api.SGLangCustomizedArg, 0, len(spec.SGLang.CustomizedArgs)+len(keys))
	for _, arg := range spec.SGLang.CustomizedArgs {
		if arg == nil {
			continue
		}
		if _, replaced := keySet[strings.TrimSpace(strings.TrimLeft(arg.Key, "-"))]; replaced {
			continue
		}
		existing = append(existing, arg)
	}
	for i := range keys {
		existing = append(existing, &api.SGLangCustomizedArg{Key: keys[i], Value: values[i]})
	}
	spec.SGLang.CustomizedArgs = existing
	return spec
}
