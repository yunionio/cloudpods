package launchparams

import (
	"fmt"
	"strings"
	"sync"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// Engine describes one inference backend's launch-argument contract. All
// engine-specific branching lives behind this interface; callers resolve an
// Engine from the registry and use it uniformly.
type Engine interface {
	Key() string
	DisplayName() string

	DefaultArgs(backendVersion string, categories []string) []api.LLMLaunchPreviewArg
	DefaultEnvs() []api.LLMLaunchPreviewEnv
	ProtectedKeys(forDeploymentOverride bool) map[string]bool
	ToolCallDefaults(categories []string, modelCandidates []string) []api.LLMLaunchPreviewArg
	PlatformArgs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewArg
	IncompatibleGlobalKeys(categories []string) map[string]bool
	PlatformEnvs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewEnv
	ExecPrefix() []string
	ModelsRoot() string
	GPUUtilizationParam() string

	ExtractCustomizedArgs(spec *api.LLMSpec) []api.LLMLaunchPreviewArg
	MergeCustomizedArgs(spec *api.LLMSpec, keys, values []string) *api.LLMSpec
}

var (
	engineMu sync.RWMutex
	engines  = map[string]Engine{}
)

func Register(engine Engine) {
	if engine == nil {
		return
	}
	engineMu.Lock()
	defer engineMu.Unlock()
	engines[normalizeEngine(engine.Key())] = engine
}

func Get(engine string) (Engine, bool) {
	engineMu.RLock()
	defer engineMu.RUnlock()
	e, ok := engines[normalizeEngine(engine)]
	return e, ok
}

// EngineDefaults is a registry lookup wrapper kept for callers that only need
// version/category defaults.
func EngineDefaults(engine, backendVersion string, categories []string) []api.LLMLaunchPreviewArg {
	eng, ok := Get(engine)
	if !ok {
		return nil
	}
	return eng.DefaultArgs(backendVersion, categories)
}

// ProtectedKeys returns the engine's platform-managed flags.
func ProtectedKeys(engine string, forDeploymentOverride bool) map[string]bool {
	eng, ok := Get(engine)
	if !ok {
		return map[string]bool{}
	}
	return eng.ProtectedKeys(forDeploymentOverride)
}

// Preview resolves a driver-neutral preview request through the registered
// engine implementation.
func Preview(req *api.LLMLaunchPreviewRequest) *api.LLMLaunchPreviewOutput {
	if req == nil {
		return &api.LLMLaunchPreviewOutput{
			Args: []api.LLMLaunchPreviewArg{},
			Errors: []api.LLMLaunchPreviewError{{
				Code: CodeInvalidArg, Message: "empty launch preview request",
			}},
		}
	}
	eng, ok := Get(req.Engine)
	if !ok {
		return &api.LLMLaunchPreviewOutput{
			Engine:         strings.ToLower(strings.TrimSpace(req.Engine)),
			BackendVersion: strings.TrimSpace(req.BackendVersion),
			Image:          req.Image,
			Args:           []api.LLMLaunchPreviewArg{},
			Errors: []api.LLMLaunchPreviewError{{
				Code:    CodeInvalidArg,
				Message: fmt.Sprintf("launch preview is not supported for engine %q", req.Engine),
			}},
		}
	}
	blocked := eng.IncompatibleGlobalKeys(req.Categories)
	skuEngineArgs := req.SKUEngineParameters
	if len(blocked) > 0 && len(skuEngineArgs) > 0 {
		filtered := make([]api.LLMLaunchPreviewArg, 0, len(skuEngineArgs))
		for _, arg := range skuEngineArgs {
			if blocked[strings.TrimSpace(strings.TrimLeft(arg.Key, "-"))] {
				continue
			}
			filtered = append(filtered, arg)
		}
		skuEngineArgs = filtered
	}
	args, warnings, errs := Resolve(Input{
		Engine:               eng.Key(),
		BackendVersion:       req.BackendVersion,
		Categories:           req.Categories,
		PresetParameters:     filterIncompatibleRawArgs(req.PresetParameters, blocked),
		SKUParameters:        filterIncompatibleRawArgs(req.SKUParameters, blocked),
		SKUEngineParameters:  skuEngineArgs,
		ResolvedParameters:   req.ResolvedParameters,
		DeploymentParameters: filterIncompatibleRawArgs(req.DeploymentParameters, blocked),
		ExtraEngineDefaults:  eng.ToolCallDefaults(req.Categories, req.ModelCandidates),
		PlatformArgs:         eng.PlatformArgs(req),
	})
	out := &api.LLMLaunchPreviewOutput{
		Engine:         eng.Key(),
		BackendVersion: strings.TrimSpace(req.BackendVersion),
		Image:          req.Image,
		Args:           args,
		Envs:           resolvePreviewEnvs(eng, req),
		Warnings:       warnings,
		Errors:         errs,
	}
	if len(errs) == 0 {
		parts := append([]string(nil), eng.ExecPrefix()...)
		for _, arg := range args {
			parts = append(parts, arg.Rendered)
		}
		out.Command = strings.Join(parts, " ")
	}
	if req.Distributed {
		out.Warnings = append(out.Warnings, api.LLMLaunchPreviewWarning{
			Code:    "DISTRIBUTED_ARGS_RESOLVED_AT_LAUNCH",
			Message: "some multi-node distributed arguments are resolved from the selected topology at deployment time",
		})
	}
	return out
}

// FilterIncompatibleParameters strips flags that the engine rejects globally for
// the given model categories (for example Omni's global gpu-memory-utilization).
func FilterIncompatibleParameters(engine string, categories []string, params []string) []string {
	eng, ok := Get(engine)
	if !ok {
		return params
	}
	return filterIncompatibleRawArgs(params, eng.IncompatibleGlobalKeys(categories))
}

func filterIncompatibleRawArgs(items []string, blocked map[string]bool) []string {
	if len(items) == 0 || len(blocked) == 0 {
		return items
	}
	out := make([]string, 0, len(items))
	for i := 0; i < len(items); i++ {
		raw := strings.TrimSpace(items[i])
		key := strings.TrimLeft(raw, "-")
		inlineValue := false
		if idx := strings.IndexAny(key, "= "); idx >= 0 {
			key = key[:idx]
			inlineValue = true
		}
		if blocked[strings.TrimSpace(key)] {
			if !inlineValue && i+1 < len(items) {
				next := strings.TrimSpace(items[i+1])
				if next != "" && !strings.HasPrefix(next, "-") {
					i++
				}
			}
			continue
		}
		out = append(out, items[i])
	}
	return out
}
