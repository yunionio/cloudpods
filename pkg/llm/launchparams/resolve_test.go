package launchparams

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func findArg(args []api.LLMLaunchPreviewArg, key string) string {
	for _, arg := range args {
		if arg.Key == key {
			return arg.Value
		}
	}
	return ""
}

func findArgSource(args []api.LLMLaunchPreviewArg, key string) string {
	for _, arg := range args {
		if arg.Key == key {
			return arg.Source
		}
	}
	return ""
}

func TestEngineDefaultsVersionGate(t *testing.T) {
	modern := EngineDefaults("vllm", "0.11.0", []string{"llm"})
	if findArg(modern, "enable-prompt-tokens-details") != "" || findArgSource(modern, "enable-prompt-tokens-details") != SourceEngineDefault {
		t.Fatalf("modern vllm defaults = %#v", modern)
	}
	old := EngineDefaults("vllm", "0.6.3", []string{"llm"})
	for _, arg := range old {
		if arg.Key == "enable-prompt-tokens-details" {
			t.Fatalf("old vllm must not get prompt token details: %#v", old)
		}
	}
	emb := EngineDefaults("vllm", "0.10.0", []string{"embedding"})
	if findArg(emb, "runner") != "pooling" {
		t.Fatalf("embedding vllm defaults = %#v", emb)
	}
	sg := EngineDefaults("sglang", "", []string{"embedding"})
	if findArg(sg, "enable-cache-report") != "" || findArg(sg, "is-embedding") != "" {
		t.Fatalf("sglang embedding defaults = %#v", sg)
	}
}

func TestResolveLayeringAndSources(t *testing.T) {
	args, warnings, errs := Resolve(Input{
		Engine:               "vllm",
		BackendVersion:       "0.11.0",
		Categories:           []string{"llm"},
		PresetParameters:     []string{"--max-model-len=8192", "--dtype=bfloat16"},
		SKUParameters:        []string{"max-model-len=4096"},
		DeploymentParameters: []string{"max-model-len=2048", "enable-prefix-caching"},
	})
	if len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("unexpected warnings=%v errs=%v", warnings, errs)
	}
	if got := findArg(args, "max-model-len"); got != "2048" {
		t.Fatalf("max-model-len = %q", got)
	}
	if got := findArgSource(args, "max-model-len"); got != SourceDeploymentOverride {
		t.Fatalf("max-model-len source = %q", got)
	}
	if got := findArgSource(args, "dtype"); got != SourceModelPreset {
		t.Fatalf("dtype source = %q", got)
	}
	if got := findArg(args, "enable-prefix-caching"); got != "" {
		t.Fatalf("enable-prefix-caching = %q", got)
	}
	if got := findArg(args, "enable-prompt-tokens-details"); got != "" {
		t.Fatalf("engine default missing")
	}
}

func TestResolveRejectsProtectedAndInvalidArgs(t *testing.T) {
	_, _, errs := Resolve(Input{
		Engine:               "vllm",
		BackendVersion:       "0.11.0",
		DeploymentParameters: []string{"tensor-parallel-size=2", "bad key"},
	})
	if len(errs) < 1 {
		t.Fatalf("expected errors, got %#v", errs)
	}
	if err := ValidateDeploymentParameters("vllm", []string{"--port=9000"}); err == nil {
		t.Fatal("port override must be rejected")
	}
	if err := ValidateDeploymentParameters("sglang", []string{"mem-fraction-static=0.8"}); err != nil {
		t.Fatalf("valid sglang override rejected: %v", err)
	}
	if ProtectedKeys("sglang", false)["is-embedding"] {
		t.Fatal("is-embedding must not be protected in sglang load preview")
	}
	if err := ValidateDeploymentParameters("sglang", []string{"is-embedding"}); err != nil {
		t.Fatalf("is-embedding must be allowed in sglang backend parameters: %v", err)
	}
}

func TestResolveWarnsUnknownVersion(t *testing.T) {
	_, warnings, errs := Resolve(Input{
		Engine:     "vllm",
		Categories: []string{"llm"},
	})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	found := false
	for _, w := range warnings {
		if w.Code == CodeVersionUnknown {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected version unknown warning, got %#v", warnings)
	}
}

func TestResolveEnvsLastWinsAndPreservesOrder(t *testing.T) {
	envs := ResolveEnvs(
		[]api.LLMLaunchPreviewEnv{
			{Key: "BASE", Value: "one", Source: SourcePlatform},
			{Key: "HF_ENDPOINT", Value: "default", Source: SourcePlatform},
		},
		[]api.LLMLaunchPreviewEnv{
			{Key: "HF_ENDPOINT", Value: "override", Source: SourceSKU},
			{Key: "EXTRA", Value: "x", Source: SourceSKU},
		},
	)
	if len(envs) != 3 {
		t.Fatalf("envs = %#v", envs)
	}
	if envs[0].Key != "BASE" || envs[1].Key != "HF_ENDPOINT" || envs[2].Key != "EXTRA" {
		t.Fatalf("env order = %#v", envs)
	}
	if envs[1].Value != "override" || envs[1].Source != SourceSKU {
		t.Fatalf("merged env = %#v", envs[1])
	}
}

func TestPreviewEnvsDeploymentOverride(t *testing.T) {
	out := Preview(&api.LLMLaunchPreviewRequest{
		Engine:     "vllm",
		Categories: []string{"llm"},
		SKUEnvs: []api.Env{
			{Key: "HF_ENDPOINT", Value: "https://sku.example"},
			{Key: "KEEP", Value: "sku"},
		},
		DeploymentEnvs: []api.Env{
			{Key: "HF_ENDPOINT", Value: "https://deploy.example"},
			{Key: "EXTRA", Value: "x"},
		},
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	byKey := map[string]api.LLMLaunchPreviewEnv{}
	for _, env := range out.Envs {
		byKey[env.Key] = env
	}
	env := byKey["HF_ENDPOINT"]
	if env.Value != "https://deploy.example" || env.Source != SourceDeploymentOverride {
		t.Fatalf("hf endpoint = %#v", env)
	}
	if byKey["KEEP"].Value != "sku" || byKey["EXTRA"].Value != "x" {
		t.Fatalf("envs = %#v", out.Envs)
	}
}

func TestResolveResolvedParametersAndDeploymentOverride(t *testing.T) {
	args, warnings, errs := Resolve(Input{
		Engine:         "vllm",
		BackendVersion: "0.11.0",
		Categories:     []string{"llm"},
		ResolvedParameters: []api.LLMLaunchPreviewArg{
			{
				Key:         "max-model-len",
				Value:       "8192",
				Source:      SourcePlatform,
				Overridable: true,
				Reason:      "platform default context length",
			},
		},
	})
	if len(warnings) != 0 || len(errs) != 0 {
		t.Fatalf("unexpected warnings=%v errs=%v", warnings, errs)
	}
	if got := findArg(args, "max-model-len"); got != "8192" {
		t.Fatalf("max-model-len = %q", got)
	}
	if got := findArgSource(args, "max-model-len"); got != SourcePlatform {
		t.Fatalf("max-model-len source = %q", got)
	}
	for _, arg := range args {
		if arg.Key == "max-model-len" && (!arg.Overridable || arg.Locked) {
			t.Fatalf("default max-model-len should be editable: %#v", arg)
		}
	}

	args, _, errs = Resolve(Input{
		Engine:         "vllm",
		BackendVersion: "0.11.0",
		Categories:     []string{"llm"},
		ResolvedParameters: []api.LLMLaunchPreviewArg{
			{Key: "max-model-len", Value: "8192", Source: SourcePlatform, Overridable: true},
		},
		DeploymentParameters: []string{"--max-model-len=4096"},
	})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	count := 0
	for i, arg := range args {
		if arg.Key != "max-model-len" {
			continue
		}
		count++
		if arg.Value != "4096" || arg.Source != SourceDeploymentOverride {
			t.Fatalf("overridden max-model-len = %#v", arg)
		}
		if i+1 < len(args) && args[i+1].Key == "max-model-len" {
			t.Fatalf("duplicate max-model-len rows: %#v", args)
		}
	}
	if count != 1 {
		t.Fatalf("expected one max-model-len row, got %d: %#v", count, args)
	}
}

func TestToCustomizedArgsLastWins(t *testing.T) {
	keys, values, err := ToCustomizedArgs("vllm", []string{"max-model-len=4096", "--dtype=auto", "max-model-len=8192"})
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] != "max-model-len" || values[0] != "8192" || keys[1] != "dtype" || values[1] != "auto" {
		t.Fatalf("keys=%v values=%v", keys, values)
	}
}

func TestPreviewMergesPlatformAndDeploymentOverrideInPlace(t *testing.T) {
	util := 0.85
	out := Preview(&api.LLMLaunchPreviewRequest{
		Engine:                   "vllm",
		BackendVersion:           "0.11.0",
		Categories:               []string{"llm"},
		ModelPath:                "/data/models/Qwen3-8B",
		ServedName:               "Qwen3-8B",
		GPUCount:                 1,
		GpuMemoryUtilization:     &util,
		GpuMemoryUtilizationAuto: true,
		DeploymentParameters:     []string{"--gpu-memory-utilization=0.75"},
	})
	count := 0
	index := -1
	for i, arg := range out.Args {
		if arg.Key != "gpu-memory-utilization" {
			continue
		}
		count++
		index = i
		if arg.Value != "0.75" || arg.Source != SourceDeploymentOverride || arg.Locked {
			t.Fatalf("merged gpu util arg = %#v", arg)
		}
	}
	if count != 1 {
		t.Fatalf("expected one gpu-memory-utilization row, got %d: %#v", count, out.Args)
	}
	for i, arg := range out.Args {
		if arg.Key == "enable-prompt-tokens-details" && i < index {
			t.Fatalf("overridden platform row jumped after engine defaults: %#v", out.Args)
		}
	}
}

func TestOmniPreviewDropsGlobalUnsupportedArgs(t *testing.T) {
	util := 0.9
	out := Preview(&api.LLMLaunchPreviewRequest{
		Engine:               "vllm",
		Categories:           []string{"image"},
		ModelPath:            "/data/models/Qwen-Image",
		ServedName:           "qwen-image",
		GPUCount:             2,
		GpuMemoryUtilization: &util,
		SKUParameters:        []string{"--tensor-parallel-size=2"},
		DeploymentParameters: []string{
			"--gpu-memory-utilization=0.9",
			"--max-model-len=4096",
			"--stage-overrides={\"0\":{}}",
		},
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	for _, key := range []string{"gpu-memory-utilization", "max-model-len", "tensor-parallel-size"} {
		if findArg(out.Args, key) != "" {
			t.Fatalf("omni preview must not contain global %s: %#v", key, out.Args)
		}
	}
	if strings.Contains(out.Command, "--gpu-memory-utilization") || strings.Contains(out.Command, "--max-model-len") || strings.Contains(out.Command, "--tensor-parallel-size") {
		t.Fatalf("omni command contains unsupported global flag: %q", out.Command)
	}
	if !strings.Contains(out.Command, "--omni") || !strings.Contains(out.Command, "--stage-overrides") {
		t.Fatalf("omni command = %q", out.Command)
	}
}
