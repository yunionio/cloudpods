package launchparams

import (
	"fmt"
	"strconv"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

const (
	SourcePlatform           = "platform"
	SourceModelPreset        = "model_preset"
	SourceEngineDefault      = "engine_default"
	SourceSKU                = "sku"
	SourceDeploymentOverride = "deployment_override"
	SourceAuto               = "auto"

	CodeInvalidArg     = "INVALID_BACKEND_PARAMETER"
	CodeProtectedArg   = "PROTECTED_BACKEND_PARAMETER"
	CodeVersionUnknown = "BACKEND_VERSION_UNKNOWN"
)

type Input struct {
	Engine               string
	BackendVersion       string
	Categories           []string
	PresetParameters     []string
	SKUParameters        []string
	SKUEngineParameters  []api.LLMLaunchPreviewArg
	ResolvedParameters   []api.LLMLaunchPreviewArg
	DeploymentParameters []string
	ExtraEngineDefaults  []api.LLMLaunchPreviewArg
	PlatformArgs         []api.LLMLaunchPreviewArg
}

func normalizeEngine(engine string) string {
	return strings.ToLower(strings.TrimSpace(engine))
}

func hasCategory(cats []string, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	for _, c := range cats {
		if strings.ToLower(strings.TrimSpace(c)) == want {
			return true
		}
	}
	return false
}

func needNoToolCallDefaults(cats []string) bool {
	for _, c := range []string{"embedding", "reranker", "image", "speech_to_text", "text_to_speech"} {
		if hasCategory(cats, c) {
			return true
		}
	}
	return false
}

func parseVersion(version string) (major, minor, patch int, ok bool) {
	v := strings.ToLower(strings.TrimSpace(version))
	v = strings.TrimPrefix(v, "v")
	if v == "" {
		return 0, 0, 0, false
	}
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return 0, 0, 0, false
	}
	parsePart := func(s string) (int, bool) {
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == 0 {
			return 0, false
		}
		n, err := strconv.Atoi(s[:end])
		return n, err == nil
	}
	major, ok = parsePart(parts[0])
	if !ok {
		return 0, 0, 0, false
	}
	minor, ok = parsePart(parts[1])
	if !ok {
		return 0, 0, 0, false
	}
	patch = 0
	if len(parts) >= 3 && parts[2] != "" {
		patch, ok = parsePart(parts[2])
		if !ok {
			return 0, 0, 0, false
		}
	}
	return major, minor, patch, true
}

func versionAtLeast(version string, minMajor, minMinor, minPatch int) bool {
	major, minor, patch, ok := parseVersion(version)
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

func parseArg(item string, protected map[string]bool) (key, value string, err error) {
	item = strings.TrimSpace(item)
	if item == "" {
		return "", "", nil
	}
	if strings.HasPrefix(item, "--") {
		item = strings.TrimSpace(strings.TrimPrefix(item, "--"))
	} else if strings.HasPrefix(item, "-") {
		return "", "", fmt.Errorf("only long flags are supported: %q", "--"+strings.TrimLeft(item, "-"))
	}
	if item == "" {
		return "", "", fmt.Errorf("empty flag")
	}
	key = item
	value = ""
	if idx := strings.Index(item, "="); idx >= 0 {
		key = strings.TrimSpace(item[:idx])
		value = item[idx+1:]
	} else if fields := strings.Fields(item); len(fields) > 1 {
		key = fields[0]
		value = strings.TrimSpace(item[len(key):])
	}
	if strings.HasPrefix(key, "--") {
		key = strings.TrimPrefix(key, "--")
	}
	if key == "" {
		return "", "", fmt.Errorf("empty flag")
	}
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return "", "", fmt.Errorf("invalid flag %q", key)
	}
	if protected[key] {
		return "", "", fmt.Errorf("flag %q is controlled by the platform", key)
	}
	return key, value, nil
}

func renderArg(key, value string) string {
	if value == "" {
		return "--" + key
	}
	if strings.ContainsAny(value, " \t'\"") {
		return fmt.Sprintf("--%s %s", key, strconv.Quote(value))
	}
	return fmt.Sprintf("--%s %s", key, value)
}

type mergedArg struct {
	api.LLMLaunchPreviewArg
}

func applyLayer(
	out *[]mergedArg,
	index map[string]int,
	items []api.LLMLaunchPreviewArg,
) {
	for _, item := range items {
		if strings.TrimSpace(item.Key) == "" {
			continue
		}
		item.Flag = "--" + item.Key
		item.Rendered = renderArg(item.Key, item.Value)
		item.Overridable = !item.Locked
		if idx, ok := index[item.Key]; ok {
			(*out)[idx] = mergedArg{item}
			continue
		}
		index[item.Key] = len(*out)
		*out = append(*out, mergedArg{item})
	}
}

func parseLayer(
	items []string,
	source, reason string,
	protected map[string]bool,
) ([]api.LLMLaunchPreviewArg, []api.LLMLaunchPreviewError) {
	out := make([]api.LLMLaunchPreviewArg, 0, len(items))
	errs := make([]api.LLMLaunchPreviewError, 0)
	for _, raw := range items {
		key, value, err := parseArg(raw, protected)
		if err != nil {
			errs = append(errs, api.LLMLaunchPreviewError{
				Code: CodeInvalidArg, Message: err.Error(), Arg: strings.TrimSpace(raw),
			})
			continue
		}
		if key == "" {
			continue
		}
		out = append(out, api.LLMLaunchPreviewArg{
			Key: key, Value: value, Source: source, Reason: reason,
		})
	}
	return out, errs
}

// Resolve merges engine defaults, model presets, SKU parameters and deployment
// overrides into the final argument list.
func Resolve(in Input) ([]api.LLMLaunchPreviewArg, []api.LLMLaunchPreviewWarning, []api.LLMLaunchPreviewError) {
	eng, ok := Get(in.Engine)
	if !ok {
		return nil, nil, []api.LLMLaunchPreviewError{{
			Code:    CodeInvalidArg,
			Message: fmt.Sprintf("launch preview is only supported for registered inference engines, got %q", in.Engine),
		}}
	}
	warnings := make([]api.LLMLaunchPreviewWarning, 0)
	if strings.TrimSpace(in.BackendVersion) == "" && hasCategory(in.Categories, "llm") {
		warnings = append(warnings, api.LLMLaunchPreviewWarning{
			Code:    CodeVersionUnknown,
			Message: "backend_version is empty; version-gated defaults are skipped",
		})
	}
	userProtected := eng.ProtectedKeys(false)
	deployProtected := eng.ProtectedKeys(true)

	effective := make([]mergedArg, 0, 16)
	index := map[string]int{}

	applyLayer(&effective, index, eng.DefaultArgs(in.BackendVersion, in.Categories))
	applyLayer(&effective, index, in.ExtraEngineDefaults)

	presetArgs, errs := parseLayer(in.PresetParameters, SourceModelPreset, "model engine preset", userProtected)
	errors := append([]api.LLMLaunchPreviewError(nil), errs...)
	applyLayer(&effective, index, presetArgs)

	skuArgs, errs := parseLayer(in.SKUParameters, SourceSKU, "SKU backend parameters", userProtected)
	errors = append(errors, errs...)
	applyLayer(&effective, index, skuArgs)

	applyLayer(&effective, index, in.SKUEngineParameters)
	applyLayer(&effective, index, in.ResolvedParameters)

	deployArgs, errs := parseLayer(in.DeploymentParameters, SourceDeploymentOverride, "deployment launch override", deployProtected)
	errors = append(errors, errs...)
	applyLayer(&effective, index, deployArgs)

	platform := make([]api.LLMLaunchPreviewArg, 0, len(in.PlatformArgs))
	for _, arg := range in.PlatformArgs {
		if strings.TrimSpace(arg.Key) == "" {
			continue
		}
		arg.Flag = "--" + arg.Key
		arg.Rendered = renderArg(arg.Key, arg.Value)
		if arg.Source == "" {
			arg.Source = SourcePlatform
			arg.Locked = true
			arg.Overridable = false
		}
		platform = append(platform, arg)
	}
	// Keep platform-managed rows in their stable positions: an editable platform
	// row (e.g. auto gpu-memory-utilization) overridden at deployment level is
	// replaced in place instead of appearing twice or jumping to the end.
	out := make([]api.LLMLaunchPreviewArg, 0, len(platform)+len(effective))
	outIndex := make(map[string]int, len(platform)+len(effective))
	for _, arg := range platform {
		if idx, ok := outIndex[arg.Key]; ok {
			out[idx] = arg
			continue
		}
		outIndex[arg.Key] = len(out)
		out = append(out, arg)
	}
	for _, item := range effective {
		arg := item.LLMLaunchPreviewArg
		if idx, ok := outIndex[arg.Key]; ok {
			if out[idx].Locked {
				continue
			}
			out[idx] = arg
			continue
		}
		outIndex[arg.Key] = len(out)
		out = append(out, arg)
	}
	return out, warnings, errors
}

// ValidateDeploymentParameters validates deployment-level backend parameters
// against the engine's protected keys and flag syntax.
func ValidateDeploymentParameters(engine string, params []string) error {
	if normalizeEngine(engine) == "" || len(params) == 0 {
		return nil
	}
	protected := ProtectedKeys(engine, true)
	errs := make([]string, 0)
	for _, raw := range params {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		if _, _, err := parseArg(raw, protected); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// ToCustomizedArgs converts deployment overrides into engine runtime args while
// preserving order and last-wins semantics.
func ToCustomizedArgs(engine string, params []string) (keys []string, values []string, err error) {
	protected := ProtectedKeys(engine, true)
	for _, raw := range params {
		key, value, err := parseArg(raw, protected)
		if err != nil {
			return nil, nil, err
		}
		if key == "" {
			continue
		}
		replaced := false
		for i := range keys {
			if keys[i] == key {
				values[i] = value
				replaced = true
				break
			}
		}
		if !replaced {
			keys = append(keys, key)
			values = append(values, value)
		}
	}
	return keys, values, nil
}
