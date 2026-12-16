package llm_container

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestBuildVLLMServeFlagsOmitsTensorParallelForOmni(t *testing.T) {
	flags := buildVLLMServeFlags("/data/models/Qwen3-TTS", 1, nil, nil, nil, true)
	joined := strings.Join(flags, " ")
	if strings.Contains(joined, "tensor-parallel-size") {
		t.Fatalf("omni flags must omit global tensor-parallel-size, got %v", flags)
	}
	if !strings.Contains(joined, "--model ") {
		t.Fatalf("expected --model in flags, got %v", flags)
	}
}

func TestBuildVLLMServeFlagsKeepsTensorParallelForLLM(t *testing.T) {
	flags := buildVLLMServeFlags("/data/models/Qwen3-8B", 2, nil, nil, nil, false)
	joined := strings.Join(flags, " ")
	if !strings.Contains(joined, "--tensor-parallel-size 2") {
		t.Fatalf("llm flags must keep tensor-parallel-size, got %v", flags)
	}
}

func TestBuildVLLMServeFlagsOmniIgnoresProtectedBackendTP(t *testing.T) {
	// tensor-parallel-size is a protected runtime key: backend_parameters cannot
	// reintroduce the global flag after Omni omits it (same as non-Omni merge).
	flags := buildVLLMServeFlags(
		"/data/models/Qwen3-TTS",
		1,
		[]string{"--tensor-parallel-size=2"},
		nil,
		nil,
		true,
	)
	joined := strings.Join(flags, " ")
	if strings.Contains(joined, "tensor-parallel-size") {
		t.Fatalf("protected backend TP must not reappear for omni, got %v", flags)
	}
}

func TestBuildVLLMEntrypointScriptOmniOmitsGlobalTP(t *testing.T) {
	script := buildVLLMEntrypointScript("/data/models/Qwen3-TTS", 1, []string{"--omni"}, nil, false, nil, true)
	if strings.Contains(script, "--tensor-parallel-size") {
		t.Fatalf("omni entrypoint must omit global TP, got %q", script)
	}
	if !strings.Contains(script, "--omni") {
		t.Fatalf("expected --omni in entrypoint, got %q", script)
	}
}

func TestFilterOmniIncompatibleGlobalArgs(t *testing.T) {
	params := []string{
		"--omni",
		"--max-model-len=8192",
		"--gpu-memory-utilization=0.44",
		"--trust-remote-code",
	}
	got := filterOmniIncompatibleBackendParameters(params)
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "max-model-len") || strings.Contains(joined, "gpu-memory-utilization") {
		t.Fatalf("omni filter must drop stage globals, got %v", got)
	}
	if !strings.Contains(joined, "--omni") || !strings.Contains(joined, "trust-remote-code") {
		t.Fatalf("omni filter must keep unrelated flags, got %v", got)
	}

	args := []*api.VllmCustomizedArg{
		{Key: "max-model-len", Value: "8192"},
		{Key: "trust-remote-code", Value: ""},
	}
	filtered := filterOmniIncompatibleVllmCustomizedArgs(args)
	if len(filtered) != 1 || filtered[0].Key != "trust-remote-code" {
		t.Fatalf("customized args after omni filter: %#v", filtered)
	}
}

func TestBuildVLLMServeFlagsKeepsStageOverrides(t *testing.T) {
	overrides := `{"0":{"gpu_memory_utilization":0.45,"max_model_len":2048},"1":{"gpu_memory_utilization":0.4}}`
	flags := buildVLLMServeFlags(
		"/data/models/Qwen3-TTS",
		1,
		[]string{"--omni"},
		&api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
			CustomizedArgs: []*api.VllmCustomizedArg{
				{Key: "stage-overrides", Value: overrides},
			},
		}},
		nil,
		true,
	)
	joined := strings.Join(flags, " ")
	if !strings.Contains(joined, "stage-overrides") {
		t.Fatalf("expected stage-overrides in flags, got %v", flags)
	}
	if !strings.Contains(joined, "gpu_memory_utilization") {
		t.Fatalf("expected stage override payload in flags, got %v", flags)
	}
	filtered := filterOmniIncompatibleVllmCustomizedArgs([]*api.VllmCustomizedArg{
		{Key: "stage-overrides", Value: overrides},
		{Key: "max-model-len", Value: "8192"},
	})
	if len(filtered) != 1 || filtered[0].Key != "stage-overrides" {
		t.Fatalf("omni filter must keep stage-overrides, got %#v", filtered)
	}
}
