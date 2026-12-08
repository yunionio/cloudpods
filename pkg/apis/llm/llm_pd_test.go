package llm

import "testing"

func TestPDDisaggregationConfigValidateAndNormalize(t *testing.T) {
	cfg := &PDDisaggregationConfig{Enabled: true}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	cfg.Normalize()
	if cfg.Mode != LLM_PD_MODE_VLLM_NIXL {
		t.Fatalf("mode = %q", cfg.Mode)
	}
	if cfg.Prefill.Replicas != 1 || cfg.Decode.Replicas != 1 {
		t.Fatalf("replicas P=%d D=%d", cfg.Prefill.Replicas, cfg.Decode.Replicas)
	}
	if cfg.KVLoadFailurePolicy != LLM_PD_KV_LOAD_FAIL {
		t.Fatalf("policy = %q", cfg.KVLoadFailurePolicy)
	}
	if cfg.Placement != "" {
		t.Fatalf("placement = %q", cfg.Placement)
	}
	legacy := &PDDisaggregationConfig{Enabled: true, Prefill: PDRoleSpec{Nnodes: 2}}
	legacy.Normalize()
	if legacy.Prefill.PP != 2 || legacy.Prefill.Nnodes != 0 {
		t.Fatalf("folded prefill = %+v", legacy.Prefill)
	}

	bad := &PDDisaggregationConfig{Enabled: true, Mode: "nope"}
	if err := bad.Validate(); err == nil {
		t.Fatal("expected invalid mode error")
	}
}

func TestIsLLMPDRole(t *testing.T) {
	if !IsLLMPDRole(LLM_PD_ROLE_ROUTER) {
		t.Fatal("router should be valid")
	}
	if IsLLMPDRole("leader") {
		t.Fatal("leader is not a PD role")
	}
}
