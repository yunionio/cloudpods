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

package llm

import (
	"testing"
)

func TestLLMMetricsTargetEncodeDecode(t *testing.T) {
	target := &LLMMetricsTarget{
		LLMId:          "llm-1",
		LLMName:        "qwen",
		DeploymentId:   "dep-1",
		DeploymentName: "dep",
		Backend:        string(LLM_CONTAINER_VLLM),
		Role:           LLM_DIST_ROLE_LEADER,
		DistGroup:      1,
		DistRank:       0,
		Model:          "qwen3-8b",
		Scrape:         true,
		MetricsPort:    LLM_VLLM_DEFAULT_PORT,
		MetricsPath:    DefaultLLMMetricsPath,
	}
	encoded, err := target.Encode()
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeLLMMetricsTarget(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded == nil {
		t.Fatal("decoded target is nil")
	}
	if *decoded != *target {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", *decoded, *target)
	}
}

func TestDecodeLLMMetricsTargetEmpty(t *testing.T) {
	for _, raw := range []string{"", "  ", "{}"} {
		got, err := DecodeLLMMetricsTarget(raw)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if got != nil {
			t.Fatalf("%q: expected nil target, got %+v", raw, got)
		}
	}
}

func TestDecodeLLMMetricsTargetDefaults(t *testing.T) {
	raw := `{"llm_id":"llm-1","llm_name":"qwen","backend":"sglang"}`
	got, err := DecodeLLMMetricsTarget(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.MetricsPort != LLM_SGLANG_DEFAULT_PORT {
		t.Fatalf("metrics port = %d, want %d", got.MetricsPort, LLM_SGLANG_DEFAULT_PORT)
	}
	if got.MetricsPath != DefaultLLMMetricsPath {
		t.Fatalf("metrics path = %q, want %q", got.MetricsPath, DefaultLLMMetricsPath)
	}
}

func TestDecodeLLMMetricsTargetLMCacheDefaults(t *testing.T) {
	raw := `{"llm_id":"cache-1","llm_name":"cache","backend":"lmcache","cache_service_id":"svc-1","cache_role":"server"}`
	got, err := DecodeLLMMetricsTarget(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.MetricsPort != LLM_CACHE_METRICS_PORT {
		t.Fatalf("metrics port = %d, want %d", got.MetricsPort, LLM_CACHE_METRICS_PORT)
	}
	if got.MetricsPath != DefaultLLMMetricsPath {
		t.Fatalf("metrics path = %q, want %q", got.MetricsPath, DefaultLLMMetricsPath)
	}
	if got.CacheServiceId != "svc-1" || got.CacheRole != "server" {
		t.Fatalf("cache metadata = %+v", got)
	}
}

func TestSupportsLLMMetricsScrape(t *testing.T) {
	cases := map[string]bool{
		string(LLM_CONTAINER_VLLM):    true,
		string(LLM_CONTAINER_SGLANG):  true,
		string(LLM_CONTAINER_LMCACHE): true,
		string(LLM_CONTAINER_OLLAMA):  false,
		string(LLM_CONTAINER_DIFY):    false,
		"":                            false,
	}
	for backend, want := range cases {
		if got := SupportsLLMMetricsScrape(backend); got != want {
			t.Fatalf("%q: got %v, want %v", backend, got, want)
		}
	}
}
