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

package models

import (
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestLLMMetricsScrapeDecision(t *testing.T) {
	cases := []struct {
		name       string
		backend    string
		isFollower bool
		model      string
		want       bool
	}{
		{"vllm single pod", string(api.LLM_CONTAINER_VLLM), false, "qwen3-8b", true},
		{"vllm leader", string(api.LLM_CONTAINER_VLLM), false, "qwen3-8b", true},
		{"vllm follower is headless", string(api.LLM_CONTAINER_VLLM), true, "qwen3-8b", false},
		{"sglang", string(api.LLM_CONTAINER_SGLANG), false, "qwen3-8b", true},
		{"ollama has no stable metrics", string(api.LLM_CONTAINER_OLLAMA), false, "qwen3:8b", false},
		{"no mounted model", string(api.LLM_CONTAINER_VLLM), false, "", false},
		{"blank model", string(api.LLM_CONTAINER_VLLM), false, "   ", false},
		{"dify", string(api.LLM_CONTAINER_DIFY), false, "app", false},
		{"comfyui", string(api.LLM_CONTAINER_COMFYUI), false, "flux", false},
	}
	for _, c := range cases {
		if got := llmMetricsScrapeDecision(c.backend, c.isFollower, c.model); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBuildLLMMetricsTargetNilForNonInference(t *testing.T) {
	sku := &SLLMSku{LLMType: string(api.LLM_CONTAINER_DIFY)}
	if got := BuildLLMMetricsTarget(&SLLM{}, sku); got != nil {
		t.Fatalf("dify must not produce a metrics target: %+v", got)
	}
	if got := BuildLLMMetricsTarget(nil, sku); got != nil {
		t.Fatal("nil llm must not produce a target")
	}
	if got := BuildLLMMetricsTarget(&SLLM{}, nil); got != nil {
		t.Fatal("nil sku must not produce a target")
	}
}

func TestBuildLLMMetricsTargetFollower(t *testing.T) {
	// BuildLLMMetricsTarget queries mounted models and the deployment manager
	// through the DB, so only the DB-free follower decision is asserted here:
	// a follower never scrapes even when the backend supports metrics.
	if llmMetricsScrapeDecision(string(api.LLM_CONTAINER_VLLM), true, "qwen3-8b") {
		t.Fatal("follower must not be scraped")
	}
}

func TestAttachLLMMetricsTarget(t *testing.T) {
	data := &computeapi.ServerCreateInput{}
	target := &api.LLMMetricsTarget{
		LLMId:       "llm-1",
		LLMName:     "qwen",
		Backend:     string(api.LLM_CONTAINER_VLLM),
		Scrape:      true,
		MetricsPort: api.LLM_VLLM_DEFAULT_PORT,
	}
	if err := AttachLLMMetricsTarget(data, target); err != nil {
		t.Fatalf("attach: %v", err)
	}
	raw, ok := data.Metadata[api.LLMPodMetadataMetrics]
	if !ok {
		t.Fatalf("metadata key %q missing: %v", api.LLMPodMetadataMetrics, data.Metadata)
	}
	decoded, err := api.DecodeLLMMetricsTarget(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded == nil || decoded.LLMId != target.LLMId || decoded.MetricsPort != target.MetricsPort {
		t.Fatalf("round trip mismatch: %+v", decoded)
	}

	// Existing metadata (e.g. the post-stop cleanup config) must survive.
	other := &computeapi.ServerCreateInput{}
	other.Metadata = map[string]string{"post_stop_cleanup_config": "{}"}
	if err := AttachLLMMetricsTarget(other, target); err != nil {
		t.Fatalf("attach on existing metadata: %v", err)
	}
	if len(other.Metadata) != 2 || other.Metadata["post_stop_cleanup_config"] != "{}" {
		t.Fatalf("existing metadata was dropped: %v", other.Metadata)
	}
}

func TestAttachLLMMetricsTargetNoop(t *testing.T) {
	data := &computeapi.ServerCreateInput{}
	if err := AttachLLMMetricsTarget(data, nil); err != nil {
		t.Fatalf("nil target: %v", err)
	}
	if len(data.Metadata) != 0 {
		t.Fatalf("nil target must not touch metadata: %v", data.Metadata)
	}
	if err := AttachLLMMetricsTarget(nil, &api.LLMMetricsTarget{}); err != nil {
		t.Fatalf("nil input: %v", err)
	}
}
