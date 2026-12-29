package service

import "testing"

func TestDecodeLLMDeploymentLaunchPreviewInput(t *testing.T) {
	cases := []struct {
		name        string
		body        string
		wantSku     string
		wantDep     string
		wantWrapped bool
		wantErr     bool
	}{
		{"sku id", `{"llm_sku_id":"sku-1"}`, "sku-1", "", false, false},
		{"deployment id", `{"llm_deployment_id":"dep-1"}`, "", "dep-1", false, false},
		{"catalog spec", `{"sku_spec":{"llm_type":"vllm","cpu":4,"memory":8192}}`, "", "", false, false},
		{"wrapped singular", `{"llm_deployment":{"llm_sku_id":"sku-2"}}`, "sku-2", "", true, false},
		{"wrapped plural", `{"llm_deployments":{"llm_sku_id":"sku-3"}}`, "sku-3", "", true, false},
		{"missing", `{"name":"demo"}`, "", "", false, true},
		{"empty body", ``, "", "", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			input, _, wrapped, err := decodeLLMDeploymentLaunchPreviewInput([]byte(c.body))
			if c.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if input.LLMSkuId != c.wantSku {
				t.Fatalf("llm_sku_id=%q want %q", input.LLMSkuId, c.wantSku)
			}
			if input.LLMDeploymentId != c.wantDep {
				t.Fatalf("llm_deployment_id=%q want %q", input.LLMDeploymentId, c.wantDep)
			}
			if wrapped != c.wantWrapped {
				t.Fatalf("wrapped=%v want %v", wrapped, c.wantWrapped)
			}
			if c.wantSku == "" && c.wantDep == "" && (input.SkuSpec == nil || input.SkuSpec.LLMType != "vllm") {
				t.Fatalf("sku_spec = %#v", input.SkuSpec)
			}
		})
	}
}
