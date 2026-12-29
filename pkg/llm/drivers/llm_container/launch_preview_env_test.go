package llm_container

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
)

func previewEnv(t *testing.T, out *api.LLMLaunchPreviewOutput, key string) api.LLMLaunchPreviewEnv {
	t.Helper()
	for _, env := range out.Envs {
		if env.Key == key {
			return env
		}
	}
	t.Fatalf("missing env %q in %#v", key, out.Envs)
	return api.LLMLaunchPreviewEnv{}
}

func TestVLLMLaunchPreviewEnvs(t *testing.T) {
	out := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:                 "vllm",
		BackendVersion:         "0.11.0",
		Categories:             []string{"llm"},
		Distributed:            true,
		ParallelMode:           "dp",
		PDEnabled:              true,
		ExtendedKVCacheEnabled: true,
		SKUEnvs: []api.Env{
			{Key: "HF_ENDPOINT", Value: "https://example.com"},
			{Key: "CUSTOM_ENV", Value: "custom-value"},
		},
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	if env := previewEnv(t, out, "HUGGING_FACE_HUB_CACHE"); env.Value != api.LLM_VLLM_CACHE_DIR || env.Source != launchparams.SourcePlatform {
		t.Fatalf("cache env = %#v", env)
	}
	if env := previewEnv(t, out, "HF_ENDPOINT"); env.Value != "https://example.com" || env.Source != launchparams.SourceSKU {
		t.Fatalf("hf endpoint env = %#v", env)
	}
	if env := previewEnv(t, out, "CUSTOM_ENV"); env.Value != "custom-value" || env.Source != launchparams.SourceSKU {
		t.Fatalf("custom env = %#v", env)
	}
	if env := previewEnv(t, out, "NCCL_SOCKET_IFNAME"); env.Value != "eth0" || !env.Locked {
		t.Fatalf("nccl env = %#v", env)
	}
	if env := previewEnv(t, out, "VLLM_DP_MASTER_IP"); env.Value != "" || !env.Locked {
		t.Fatalf("dp master env = %#v", env)
	}
	if env := previewEnv(t, out, "VLLM_NIXL_SIDE_CHANNEL_HOST"); !env.Locked {
		t.Fatalf("pd env = %#v", env)
	}
	if env := previewEnv(t, out, "PYTHONHASHSEED"); env.Value != "0" || !env.Locked {
		t.Fatalf("cache env = %#v", env)
	}
}

func TestSGLangLaunchPreviewEnvs(t *testing.T) {
	out := launchparams.Preview(&api.LLMLaunchPreviewRequest{
		Engine:      "sglang",
		Categories:  []string{"llm"},
		Distributed: true,
	})
	if len(out.Errors) != 0 {
		t.Fatalf("errors = %#v", out.Errors)
	}
	if env := previewEnv(t, out, "HUGGING_FACE_HUB_CACHE"); env.Value != api.LLM_SGLANG_CACHE_DIR {
		t.Fatalf("cache env = %#v", env)
	}
	if env := previewEnv(t, out, "HF_ENDPOINT"); env.Value != api.LLM_SGLANG_HF_ENDPOINT {
		t.Fatalf("hf endpoint env = %#v", env)
	}
	if env := previewEnv(t, out, "GLOO_SOCKET_IFNAME"); env.Value != "eth0" || !env.Locked {
		t.Fatalf("gloo env = %#v", env)
	}
}
