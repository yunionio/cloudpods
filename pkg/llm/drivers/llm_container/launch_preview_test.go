package llm_container

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
)

func previewArg(t *testing.T, out *api.LLMLaunchPreviewOutput, key string) api.LLMLaunchPreviewArg {
	t.Helper()
	for _, arg := range out.Args {
		if arg.Key == key {
			return arg
		}
	}
	t.Fatalf("missing arg %q in %#v", key, out.Args)
	return api.LLMLaunchPreviewArg{}
}

func TestVLLMLaunchPreview(t *testing.T) {
	out := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:               "vllm",
		BackendVersion:       "0.11.0",
		Categories:           []string{"llm"},
		ModelCandidates:      []string{"deepseek-v3.1"},
		ModelPath:            "/data/models/deepseek",
		ServedName:           "deepseek",
		GPUCount:             2,
		PresetParameters:     []string{"--max-model-len=8192"},
		DeploymentParameters: []string{"max-model-len=4096"},
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	if !strings.Contains(out.Command, "vllm serve --model /data/models/deepseek") {
		t.Fatalf("command = %q", out.Command)
	}
	if arg := previewArg(t, out, "tensor-parallel-size"); !arg.Locked || arg.Value != "2" {
		t.Fatalf("tp arg = %#v", arg)
	}
	if arg := previewArg(t, out, "max-model-len"); arg.Value != "4096" || arg.Source != "deployment_override" {
		t.Fatalf("max-model-len = %#v", arg)
	}
	if arg := previewArg(t, out, "enable-prompt-tokens-details"); arg.Source != "engine_default" {
		t.Fatalf("cache report arg = %#v", arg)
	}
	if arg := previewArg(t, out, "tool-call-parser"); arg.Value != "deepseek_v31" || arg.Source != "engine_default" {
		t.Fatalf("tool parser arg = %#v", arg)
	}
}

func TestLaunchPreviewAutoGpuMemoryUtilizationArgIsEditable(t *testing.T) {
	util := 0.85
	out := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:                   "vllm",
		BackendVersion:           "0.11.0",
		Categories:               []string{"llm"},
		ModelPath:                "/data/models/Qwen3-8B",
		ServedName:               "Qwen3-8B",
		GPUCount:                 1,
		GpuMemoryUtilization:     &util,
		GpuMemoryUtilizationAuto: true,
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	arg := previewArg(t, out, "gpu-memory-utilization")
	if arg.Value != "0.85" || arg.Source != launchparams.SourceAuto || arg.Locked || !arg.Overridable {
		t.Fatalf("auto gpu util arg = %#v", arg)
	}
	if !strings.Contains(out.Command, "--gpu-memory-utilization 0.85") {
		t.Fatalf("command = %q", out.Command)
	}

	sgOut := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:                   "sglang",
		Categories:               []string{"llm"},
		ModelPath:                "/data/models/Qwen3-8B",
		ServedName:               "Qwen3-8B",
		GPUCount:                 1,
		GpuMemoryUtilization:     &util,
		GpuMemoryUtilizationAuto: true,
	})
	sgArg := previewArg(t, sgOut, "mem-fraction-static")
	if sgArg.Value != "0.85" || sgArg.Source != launchparams.SourceAuto || !sgArg.Overridable {
		t.Fatalf("sglang auto gpu util arg = %#v", sgArg)
	}
}

func TestSGLangLaunchPreview(t *testing.T) {
	out := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:          "sglang",
		BackendVersion:  "0.5.6",
		Categories:      []string{"llm"},
		ModelCandidates: []string{"Qwen/Qwen3-8B"},
		ModelPath:       "/data/models/Qwen3-8B",
		ServedName:      "Qwen3-8B",
		GPUCount:        1,
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	if !strings.Contains(out.Command, "python3 -m sglang.launch_server --model-path /data/models/Qwen3-8B") {
		t.Fatalf("command = %q", out.Command)
	}
	if arg := previewArg(t, out, "enable-metrics"); arg.Source != "engine_default" {
		t.Fatalf("metrics arg = %#v", arg)
	}
	if arg := previewArg(t, out, "tool-call-parser"); arg.Value != "qwen" {
		t.Fatalf("tool parser arg = %#v", arg)
	}
}
