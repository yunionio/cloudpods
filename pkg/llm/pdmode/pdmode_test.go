package pdmode

import (
	"encoding/json"
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestRenderEngineInjectionVLLMNIXL(t *testing.T) {
	mode := MustGet(api.LLM_PD_MODE_VLLM_NIXL)
	inj, err := RenderEngineInjection(mode, api.LLM_PD_ROLE_PREFILL, Variables{
		WorkerIP:        "10.0.0.1",
		SideChannelPort: 5600,
		NetDevice:       "eth0",
		KVLoadFailure:   api.LLM_PD_KV_LOAD_FAIL,
	})
	if err != nil {
		t.Fatalf("RenderEngineInjection: %v", err)
	}
	if inj.Env["VLLM_NIXL_SIDE_CHANNEL_HOST"] != "10.0.0.1" {
		t.Fatalf("host env = %q", inj.Env["VLLM_NIXL_SIDE_CHANNEL_HOST"])
	}
	if inj.Env["VLLM_NIXL_SIDE_CHANNEL_PORT"] != "5600" {
		t.Fatalf("port env = %q", inj.Env["VLLM_NIXL_SIDE_CHANNEL_PORT"])
	}
	if len(inj.Args) != 2 || inj.Args[0] != "--kv-transfer-config" {
		t.Fatalf("args = %#v", inj.Args)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(inj.Args[1]), &cfg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if cfg["kv_connector"] != "NixlConnector" || cfg["kv_role"] != "kv_producer" {
		t.Fatalf("descriptor = %#v", cfg)
	}
}

func TestRenderRouterPlanRequiresPeers(t *testing.T) {
	mode := MustGet(api.LLM_PD_MODE_VLLM_NIXL)
	_, err := RenderRouterPlan(mode, Variables{WorkerIP: "0.0.0.0", Port: 8000})
	if err == nil {
		t.Fatal("expected error without peers")
	}
	plan, err := RenderRouterPlan(mode, Variables{
		WorkerIP:    "0.0.0.0",
		Port:        8000,
		PrefillURLs: []string{"http://10.0.0.1:8000"},
		DecodeURLs:  []string{"http://10.0.0.2:8000"},
	})
	if err != nil {
		t.Fatalf("RenderRouterPlan: %v", err)
	}
	joined := strings.Join(plan.Args, " ")
	if !strings.Contains(joined, "--enable-igw") || !strings.Contains(joined, "--prefill") {
		t.Fatalf("args = %s", joined)
	}
	if len(plan.Entrypoint) != 1 || plan.Entrypoint[0] != "vllm-router" {
		t.Fatalf("entrypoint = %#v", plan.Entrypoint)
	}
}
