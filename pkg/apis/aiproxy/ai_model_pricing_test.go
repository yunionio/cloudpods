// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package aiproxy

import "testing"

func TestNormalizeAiModelPricing(t *testing.T) {
	p := &SAiModelPricing{Currency: "usd", InputPerMillionMicros: 1000}
	if err := NormalizeAiModelPricing(p, "USD"); err != nil {
		t.Fatalf("valid pricing: %v", err)
	}
	if p.Version != AiModelPricingVersion || p.Currency != "USD" {
		t.Fatalf("normalized = %+v", p)
	}
	if err := NormalizeAiModelPricing(&SAiModelPricing{Currency: "CNY", InputPerMillionMicros: 1}, "USD"); err == nil {
		t.Fatal("currency mismatch must fail")
	}
	if err := NormalizeAiModelPricing(&SAiModelPricing{InputPerMillionMicros: 1}, "USD"); err == nil {
		t.Fatal("missing currency must fail")
	}
	if err := NormalizeAiModelPricing(&SAiModelPricing{Currency: "USD", InputPerMillionMicros: -1}, "USD"); err == nil {
		t.Fatal("negative price must fail")
	}
	if !(&SAiModelPricing{}).Unpriced() {
		t.Fatal("empty pricing must be unpriced")
	}
}

func TestNormalizeModelEndpoints(t *testing.T) {
	eps, err := NormalizeModelEndpoints(nil, ModelCategoryEmbedding)
	if err != nil || len(eps) != 1 || eps[0] != ModelEndpointEmbeddings {
		t.Fatalf("default endpoints = %v err=%v", eps, err)
	}
	if _, err := NormalizeModelEndpoints([]string{"bogus"}, ""); err == nil {
		t.Fatal("invalid endpoint must fail")
	}
	eps, err = NormalizeModelEndpoints([]string{" CHAT ", "chat", "responses"}, "")
	if err != nil || len(eps) != 2 {
		t.Fatalf("dedup endpoints = %v err=%v", eps, err)
	}
	if !SupportsEndpoint(eps, "chat") || SupportsEndpoint(eps, "images") {
		t.Fatal("SupportsEndpoint mismatch")
	}
}

func TestDeriveModelCostTier(t *testing.T) {
	if got := DeriveModelCostTier(&SAiModelPricing{}); got != "" {
		t.Fatalf("unpriced tier = %q", got)
	}
	if got := DeriveModelCostTier(&SAiModelPricing{InputPerMillionMicros: 1000}); got != ModelTierLow {
		t.Fatalf("low tier = %q", got)
	}
	if got := DeriveModelCostTier(&SAiModelPricing{InputPerMillionMicros: 20_000_000}); got != ModelTierHigh {
		t.Fatalf("high tier = %q", got)
	}
}

func TestPricingCostMicro(t *testing.T) {
	p := &SAiModelPricing{
		Version:                   1,
		Currency:                  "USD",
		InputPerMillionMicros:     1_000_000,
		OutputPerMillionMicros:    2_000_000,
		CacheReadPerMillionMicros: 500_000,
		ReasoningPerMillionMicros: 3_000_000,
		PerRequestMicros:          1,
	}
	// 1 per-request + 6*1 + 4*0.5 + 3*2 + 2*3 = 21
	if got := p.CostMicro(6, 4, 0, 5, 2); got != 21 {
		t.Fatalf("cost = %d, want 21", got)
	}
	if got := (&SAiModelPricing{}).CostMicro(100, 0, 0, 100, 0); got != 0 {
		t.Fatalf("unpriced cost = %d", got)
	}
}
