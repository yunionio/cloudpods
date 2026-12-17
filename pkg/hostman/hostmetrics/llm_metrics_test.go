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

package hostmetrics

import (
	"math"
	"strings"
	"testing"
	"time"

	llmapi "yunion.io/x/onecloud/pkg/apis/llm"
)

const vllmMetricsFixture = `# HELP vllm:num_requests_running Number of requests currently running on GPU.
# TYPE vllm:num_requests_running gauge
vllm:num_requests_running{model_name="qwen3-8b"} 3.0
# HELP vllm:num_requests_waiting Number of requests waiting to be processed.
# TYPE vllm:num_requests_waiting gauge
vllm:num_requests_waiting{model_name="qwen3-8b"} 1.0
# HELP vllm:kv_cache_usage_perc KV-cache usage.
# TYPE vllm:kv_cache_usage_perc gauge
vllm:kv_cache_usage_perc{model_name="qwen3-8b"} 0.42
# HELP vllm:prefix_cache_hit_rate Prefix cache hit rate.
# TYPE vllm:prefix_cache_hit_rate gauge
vllm:prefix_cache_hit_rate{model_name="qwen3-8b"} 0.25
# HELP vllm:prompt_tokens_total Number of prefill tokens processed.
# TYPE vllm:prompt_tokens_total counter
vllm:prompt_tokens_total{model_name="qwen3-8b"} 1000.0
# HELP vllm:generation_tokens_total Number of generation tokens processed.
# TYPE vllm:generation_tokens_total counter
vllm:generation_tokens_total{model_name="qwen3-8b"} 2000.0
# HELP vllm:request_success_total Count of successfully processed requests.
# TYPE vllm:request_success_total counter
vllm:request_success_total{model_name="qwen3-8b",finished_reason="stop"} 10.0
vllm:request_success_total{model_name="qwen3-8b",finished_reason="length"} 3.0
# HELP vllm:time_to_first_token_seconds Histogram of time to first token in seconds.
# TYPE vllm:time_to_first_token_seconds histogram
vllm:time_to_first_token_seconds_bucket{model_name="qwen3-8b",le="0.1"} 2.0
vllm:time_to_first_token_seconds_bucket{model_name="qwen3-8b",le="+Inf"} 4.0
vllm:time_to_first_token_seconds_sum{model_name="qwen3-8b"} 0.8
vllm:time_to_first_token_seconds_count{model_name="qwen3-8b"} 4.0
# HELP vllm:request_time_per_output_token_seconds Histogram of time per output token.
# TYPE vllm:request_time_per_output_token_seconds histogram
vllm:request_time_per_output_token_seconds_sum{model_name="qwen3-8b"} 2.0
vllm:request_time_per_output_token_seconds_count{model_name="qwen3-8b"} 100.0
# HELP vllm:e2e_request_latency_seconds Histogram of e2e request latency.
# TYPE vllm:e2e_request_latency_seconds histogram
vllm:e2e_request_latency_seconds_sum{model_name="qwen3-8b"} 12.0
vllm:e2e_request_latency_seconds_count{model_name="qwen3-8b"} 4.0
# HELP vllm:inter_token_latency_seconds Histogram of inter-token latency.
# TYPE vllm:inter_token_latency_seconds histogram
vllm:inter_token_latency_seconds_sum{model_name="qwen3-8b"} 1.5
vllm:inter_token_latency_seconds_count{model_name="qwen3-8b"} 50.0
# HELP vllm:request_queue_time_seconds Histogram of queue time.
# TYPE vllm:request_queue_time_seconds histogram
vllm:request_queue_time_seconds_sum{model_name="qwen3-8b"} 0.4
vllm:request_queue_time_seconds_count{model_name="qwen3-8b"} 4.0
# HELP vllm:request_prefill_time_seconds Histogram of prefill time.
# TYPE vllm:request_prefill_time_seconds histogram
vllm:request_prefill_time_seconds_sum{model_name="qwen3-8b"} 0.6
vllm:request_prefill_time_seconds_count{model_name="qwen3-8b"} 4.0
# HELP vllm:request_decode_time_seconds Histogram of decode time.
# TYPE vllm:request_decode_time_seconds histogram
vllm:request_decode_time_seconds_sum{model_name="qwen3-8b"} 10.0
vllm:request_decode_time_seconds_count{model_name="qwen3-8b"} 4.0
`

const vllmOmniMetricsFixture = `# HELP vllm_omni:num_requests_running Number of requests currently running across all pipeline stages.
# TYPE vllm_omni:num_requests_running gauge
vllm_omni:num_requests_running{model_name="/data/models/Z-Image"} 1.0
# HELP vllm_omni:num_requests_waiting Number of requests waiting to be scheduled.
# TYPE vllm_omni:num_requests_waiting gauge
vllm_omni:num_requests_waiting{model_name="/data/models/Z-Image"} 2.0
# HELP vllm_omni:prompt_tokens_total Total prompt (input) tokens processed across all pipeline stages.
# TYPE vllm_omni:prompt_tokens_total counter
vllm_omni:prompt_tokens_total{model_name="/data/models/Z-Image"} 0.0
# HELP vllm_omni:generation_tokens_total Total generation (output) tokens produced across all pipeline stages.
# TYPE vllm_omni:generation_tokens_total counter
vllm_omni:generation_tokens_total{model_name="/data/models/Z-Image"} 0.0
# HELP vllm_omni:requests_success_total Total requests by completion reason.
# TYPE vllm_omni:requests_success_total counter
vllm_omni:requests_success_total{finished_reason="abort",model_name="/data/models/Z-Image"} 2.0
vllm_omni:requests_success_total{finished_reason="stop",model_name="/data/models/Z-Image"} 9.0
# HELP vllm_omni:requests_failed_total Total requests by failure reason.
# TYPE vllm_omni:requests_failed_total counter
vllm_omni:requests_failed_total{model_name="/data/models/Z-Image",reason="stage_error"} 2.0
# HELP vllm_omni:e2e_request_latency_s Pipeline-global end-to-end request latency in seconds.
# TYPE vllm_omni:e2e_request_latency_s histogram
vllm_omni:e2e_request_latency_s_bucket{le="20.0",model_name="/data/models/Z-Image"} 6.0
vllm_omni:e2e_request_latency_s_bucket{le="+Inf",model_name="/data/models/Z-Image"} 9.0
vllm_omni:e2e_request_latency_s_sum{model_name="/data/models/Z-Image"} 181.6
vllm_omni:e2e_request_latency_s_count{model_name="/data/models/Z-Image"} 9.0
# HELP vllm_omni:request_queue_wait_s Orchestrator admission wait in seconds.
# TYPE vllm_omni:request_queue_wait_s histogram
vllm_omni:request_queue_wait_s_bucket{le="+Inf",model_name="/data/models/Z-Image"} 9.0
vllm_omni:request_queue_wait_s_sum{model_name="/data/models/Z-Image"} 0.002
vllm_omni:request_queue_wait_s_count{model_name="/data/models/Z-Image"} 9.0
# HELP vllm_omni:image_ttfp_s Image time-to-first-output in seconds.
# TYPE vllm_omni:image_ttfp_s histogram
vllm_omni:image_ttfp_s_bucket{le="+Inf",model_name="/data/models/Z-Image",replica="0",stage="0"} 9.0
vllm_omni:image_ttfp_s_sum{model_name="/data/models/Z-Image",replica="0",stage="0"} 181.6
vllm_omni:image_ttfp_s_count{model_name="/data/models/Z-Image",replica="0",stage="0"} 9.0
# HELP vllm_omni:image_count_total Cumulative image count.
# TYPE vllm_omni:image_count_total counter
vllm_omni:image_count_total{model_name="/data/models/Z-Image"} 9.0
# HELP vllm_omni:peak_memory_mb Peak GPU memory in MB observed during a stage's generation.
# TYPE vllm_omni:peak_memory_mb gauge
vllm_omni:peak_memory_mb{model_name="/data/models/Z-Image",stage="0"} 15070.0
`

const sglangMetricsFixture = `# HELP sglang:num_running_reqs The number of running requests.
# TYPE sglang:num_running_reqs gauge
sglang:num_running_reqs 5.0
# HELP sglang:num_queue_reqs The number of requests in the queue.
# TYPE sglang:num_queue_reqs gauge
sglang:num_queue_reqs 2.0
# HELP sglang:token_usage The token usage.
# TYPE sglang:token_usage gauge
sglang:token_usage 0.31
# HELP sglang:cache_hit_rate The cache hit rate.
# TYPE sglang:cache_hit_rate gauge
sglang:cache_hit_rate 0.5
# HELP sglang:prompt_tokens_total The total number of prompt tokens.
# TYPE sglang:prompt_tokens_total counter
sglang:prompt_tokens_total 500.0
# HELP sglang:generation_tokens_total The total number of generation tokens.
# TYPE sglang:generation_tokens_total counter
sglang:generation_tokens_total 900.0
# HELP sglang:time_to_first_token_seconds The time to first token.
# TYPE sglang:time_to_first_token_seconds histogram
sglang:time_to_first_token_seconds_sum 0.5
sglang:time_to_first_token_seconds_count 5.0
# HELP sglang:request_time_per_output_token_seconds The time per output token.
# TYPE sglang:request_time_per_output_token_seconds histogram
sglang:request_time_per_output_token_seconds_sum 3.0
sglang:request_time_per_output_token_seconds_count 100.0
# HELP sglang:e2e_request_latency_seconds E2E latency.
# TYPE sglang:e2e_request_latency_seconds histogram
sglang:e2e_request_latency_seconds_sum 20.0
sglang:e2e_request_latency_seconds_count 5.0
# HELP sglang:inter_token_latency_seconds Inter-token latency.
# TYPE sglang:inter_token_latency_seconds histogram
sglang:inter_token_latency_seconds_sum 2.0
sglang:inter_token_latency_seconds_count 80.0
# HELP sglang:queue_time_seconds Queue time.
# TYPE sglang:queue_time_seconds histogram
sglang:queue_time_seconds_sum 1.0
sglang:queue_time_seconds_count 5.0
`

func assertField(t *testing.T, fields map[string]float64, key string, want float64) {
	t.Helper()
	got, ok := fields[key]
	if !ok {
		t.Fatalf("missing field %q in %v", key, fields)
	}
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("field %q = %v, want %v", key, got, want)
	}
}

func TestParseLLMMetricsTextVLLM(t *testing.T) {
	fields, histograms, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_VLLM), strings.NewReader(vllmMetricsFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, ok := histograms["ttft_seconds"]; !ok {
		t.Fatalf("expected ttft_seconds histogram vector, got %v", histograms)
	}
	assertField(t, fields, "requests_running", 3)
	assertField(t, fields, "requests_waiting", 1)
	assertField(t, fields, "kv_cache_usage", 42)
	assertField(t, fields, "prefix_cache_hit_rate", 25)
	assertField(t, fields, "prompt_tokens_total", 1000)
	assertField(t, fields, "generation_tokens_total", 2000)
	assertField(t, fields, "request_success_total", 13)
	assertField(t, fields, "ttft_seconds_sum", 0.8)
	assertField(t, fields, "ttft_seconds_count", 4)
	assertField(t, fields, "tpot_seconds_sum", 2.0)
	assertField(t, fields, "tpot_seconds_count", 100)
	assertField(t, fields, "e2e_seconds_sum", 12.0)
	assertField(t, fields, "e2e_seconds_count", 4)
	assertField(t, fields, "itl_seconds_sum", 1.5)
	assertField(t, fields, "itl_seconds_count", 50)
	assertField(t, fields, "queue_seconds_sum", 0.4)
	assertField(t, fields, "queue_seconds_count", 4)
	assertField(t, fields, "prefill_seconds_sum", 0.6)
	assertField(t, fields, "prefill_seconds_count", 4)
	assertField(t, fields, "decode_seconds_sum", 10.0)
	assertField(t, fields, "decode_seconds_count", 4)
}

func TestParseLLMMetricsTextVLLMOmni(t *testing.T) {
	fields, histograms, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_VLLM), strings.NewReader(vllmOmniMetricsFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, ok := histograms["e2e_seconds"]; !ok {
		t.Fatalf("expected e2e_seconds histogram vector, got %v", histograms)
	}
	if _, ok := histograms["ttft_seconds"]; !ok {
		t.Fatalf("expected ttft_seconds histogram vector from image_ttfp_s, got %v", histograms)
	}
	assertField(t, fields, "requests_running", 1)
	assertField(t, fields, "requests_waiting", 2)
	assertField(t, fields, "prompt_tokens_total", 0)
	assertField(t, fields, "generation_tokens_total", 0)
	assertField(t, fields, "request_success_total", 11)
	assertField(t, fields, "request_failed_total", 2)
	assertField(t, fields, "e2e_seconds_sum", 181.6)
	assertField(t, fields, "e2e_seconds_count", 9)
	assertField(t, fields, "queue_seconds_sum", 0.002)
	assertField(t, fields, "queue_seconds_count", 9)
	assertField(t, fields, "ttft_seconds_sum", 181.6)
	assertField(t, fields, "ttft_seconds_count", 9)
	assertField(t, fields, "image_count_total", 9)
	assertField(t, fields, "peak_memory_mb", 15070)
}

func TestDeriveLLMEngineGaugesOmniRates(t *testing.T) {
	prev := map[string]float64{
		"image_count_total":     4,
		"request_failed_total":  1,
		"request_success_total": 5,
		"e2e_seconds_sum":       100,
		"e2e_seconds_count":     5,
	}
	cur := map[string]float64{
		"image_count_total":     9,
		"request_failed_total":  2,
		"request_success_total": 11,
		"e2e_seconds_sum":       181.6,
		"e2e_seconds_count":     9,
	}
	got := deriveLLMEngineGauges(prev, cur, 10, prev, 10)
	assertField(t, got, "image_count_per_second", 0.5)
	assertField(t, got, "request_failed_per_second", 0.1)
	assertField(t, got, "request_success_per_second", 0.6)
	assertField(t, got, "e2e_seconds_avg", (181.6-100)/4)
}

func TestParseLLMMetricsTextSGLang(t *testing.T) {
	fields, _, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_SGLANG), strings.NewReader(sglangMetricsFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertField(t, fields, "requests_running", 5)
	assertField(t, fields, "requests_waiting", 2)
	assertField(t, fields, "kv_cache_usage", 31)
	assertField(t, fields, "prefix_cache_hit_rate", 50)
	assertField(t, fields, "prompt_tokens_total", 500)
	assertField(t, fields, "generation_tokens_total", 900)
	assertField(t, fields, "ttft_seconds_sum", 0.5)
	assertField(t, fields, "ttft_seconds_count", 5)
	assertField(t, fields, "tpot_seconds_sum", 3.0)
	assertField(t, fields, "tpot_seconds_count", 100)
	assertField(t, fields, "e2e_seconds_sum", 20.0)
	assertField(t, fields, "e2e_seconds_count", 5)
	assertField(t, fields, "itl_seconds_sum", 2.0)
	assertField(t, fields, "itl_seconds_count", 80)
	assertField(t, fields, "queue_seconds_sum", 1.0)
	assertField(t, fields, "queue_seconds_count", 5)
}

func TestParseLLMMetricsTextMultiSeriesAggregate(t *testing.T) {
	body := `# TYPE vllm:request_success_total counter
vllm:request_success_total{finished_reason="stop"} 10.0
vllm:request_success_total{finished_reason="length"} 5.0
vllm:request_success_total{finished_reason="abort"} 2.0
# TYPE vllm:num_requests_running gauge
vllm:num_requests_running{model_name="a"} 3.0
vllm:num_requests_running{model_name="b"} 2.0
# TYPE vllm:kv_cache_usage_perc gauge
vllm:kv_cache_usage_perc{model_name="a"} 0.2
vllm:kv_cache_usage_perc{model_name="b"} 0.4
# TYPE vllm:time_to_first_token_seconds histogram
vllm:time_to_first_token_seconds_sum{model_name="a"} 0.5
vllm:time_to_first_token_seconds_count{model_name="a"} 2.0
vllm:time_to_first_token_seconds_sum{model_name="b"} 1.5
vllm:time_to_first_token_seconds_count{model_name="b"} 3.0
`
	fields, _, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_VLLM), strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertField(t, fields, "request_success_total", 17)
	assertField(t, fields, "requests_running", 5)
	assertField(t, fields, "kv_cache_usage", 30)
	assertField(t, fields, "ttft_seconds_sum", 2.0)
	assertField(t, fields, "ttft_seconds_count", 5)
}

func TestDeriveLLMHistogramQuantiles(t *testing.T) {
	// Delta shape used to check p50/p95/p99 interpolation.
	les := []float64{0.1, 0.5, 1, 2, 5, math.Inf(1)}
	prev := map[string]llmHistVector{
		"ttft_seconds": {Les: les, Counts: []float64{2, 5, 8, 9, 10, 10}},
	}
	cur := map[string]llmHistVector{
		"ttft_seconds": {Les: les, Counts: []float64{3, 9, 15, 18, 20, 20}},
	}
	got := deriveLLMHistogramQuantiles(prev, cur)
	assertField(t, got, "ttft_seconds_p50", 0.5+0.5*(1.0/3.0))
	assertField(t, got, "ttft_seconds_p95", 2+3*0.5)
	assertField(t, got, "ttft_seconds_p99", 2+3*0.9)
}

func TestDeriveLLMHistogramQuantilesFirstSample(t *testing.T) {
	les := []float64{1, math.Inf(1)}
	cur := map[string]llmHistVector{
		"ttft_seconds": {Les: les, Counts: []float64{8, 10}},
	}
	// First sample falls back to lifetime quantiles so idle dashboards are not empty.
	got := deriveLLMHistogramQuantiles(nil, cur)
	if _, ok := got["ttft_seconds_p95"]; !ok {
		t.Fatalf("first sample should emit lifetime p95: %v", got)
	}
}

func TestDeriveLLMHistogramQuantilesIdleFallback(t *testing.T) {
	les := []float64{0.1, 0.5, 1, math.Inf(1)}
	prev := map[string]llmHistVector{
		"ttft_seconds": {Les: les, Counts: []float64{2, 5, 8, 10}},
	}
	cur := map[string]llmHistVector{
		"ttft_seconds": {Les: les, Counts: []float64{2, 5, 8, 10}}, // idle: no delta
	}
	got := deriveLLMHistogramQuantiles(prev, cur)
	if _, ok := got["ttft_seconds_p95"]; !ok {
		t.Fatalf("idle sample should emit lifetime p95: %v", got)
	}
}

func TestParseLLMMetricsTextUnsupportedBackend(t *testing.T) {
	if _, _, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_OLLAMA), strings.NewReader("")); err == nil {
		t.Fatal("expected error for ollama")
	}
}

func TestParseLLMMetricsTextPartial(t *testing.T) {
	body := `# TYPE vllm:num_requests_running gauge
vllm:num_requests_running 7.0
`
	fields, _, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_VLLM), strings.NewReader(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertField(t, fields, "requests_running", 7)
	if _, ok := fields["requests_waiting"]; ok {
		t.Fatalf("unexpected field: %v", fields)
	}
}

func TestDeriveLLMEngineGauges(t *testing.T) {
	prev := map[string]float64{
		"prompt_tokens_total":     100,
		"generation_tokens_total": 200,
		"ttft_seconds_sum":        1.0,
		"ttft_seconds_count":      10,
		"e2e_seconds_sum":         5.0,
		"e2e_seconds_count":       10,
	}
	cur := map[string]float64{
		"prompt_tokens_total":     300,
		"generation_tokens_total": 500,
		"ttft_seconds_sum":        3.0,
		"ttft_seconds_count":      30,
		"e2e_seconds_sum":         9.0,
		"e2e_seconds_count":       30,
	}
	derived := deriveLLMEngineGauges(prev, cur, 10, prev, 10)
	assertField(t, derived, "prompt_tokens_per_second", 20)
	assertField(t, derived, "generation_tokens_per_second", 30)
	assertField(t, derived, "ttft_seconds_avg", 0.1)
	assertField(t, derived, "e2e_seconds_avg", 0.2)
	if _, ok := derived["tpot_seconds_avg"]; ok {
		t.Fatalf("no tpot sample should not yield an average: %v", derived)
	}
}

func TestDeriveLLMEngineGaugesCounterReset(t *testing.T) {
	prev := map[string]float64{"prompt_tokens_total": 1000, "ttft_seconds_sum": 5, "ttft_seconds_count": 10}
	cur := map[string]float64{"prompt_tokens_total": 10, "ttft_seconds_sum": 0.1, "ttft_seconds_count": 1}
	derived := deriveLLMEngineGauges(prev, cur, 60, prev, 60)
	if _, ok := derived["prompt_tokens_per_second"]; ok {
		t.Fatalf("counter reset must not produce negative rates: %v", derived)
	}
	// Lifetime fallback still exposes the post-reset histogram mean.
	assertField(t, derived, "ttft_seconds_avg", 0.1)
}

func TestDeriveLLMEngineGaugesNoPrev(t *testing.T) {
	if derived := deriveLLMEngineGauges(nil, map[string]float64{"prompt_tokens_total": 10}, 60, nil, 60); len(derived) != 0 {
		t.Fatalf("first sample must not produce rates: %v", derived)
	}
	if derived := deriveLLMEngineGauges(map[string]float64{"prompt_tokens_total": 10}, map[string]float64{"prompt_tokens_total": 20}, 0, nil, 0); len(derived) != 0 {
		t.Fatalf("zero elapsed must not produce rates: %v", derived)
	}
}

func TestDeriveLLMEngineGaugesIdleLifetimeFallback(t *testing.T) {
	prev := map[string]float64{"ttft_seconds_sum": 0.9, "ttft_seconds_count": 3}
	cur := map[string]float64{"ttft_seconds_sum": 0.9, "ttft_seconds_count": 3}
	derived := deriveLLMEngineGauges(prev, cur, 15, prev, 15)
	assertField(t, derived, "ttft_seconds_avg", 0.3)
}

func TestDeriveLLMEngineGaugesFirstSampleLifetime(t *testing.T) {
	cur := map[string]float64{"ttft_seconds_sum": 0.9, "ttft_seconds_count": 3, "prompt_tokens_total": 10}
	derived := deriveLLMEngineGauges(nil, cur, 15, nil, 15)
	assertField(t, derived, "ttft_seconds_avg", 0.3)
	if _, ok := derived["prompt_tokens_per_second"]; ok {
		t.Fatalf("first sample must not produce token rates: %v", derived)
	}
}

func TestDeriveLLMEngineGaugesPrefixHitRatePercent(t *testing.T) {
	prev := map[string]float64{
		"prefix_cache_hits_total":    10,
		"prefix_cache_queries_total": 40,
	}
	cur := map[string]float64{
		"prefix_cache_hits_total":    25,
		"prefix_cache_queries_total": 70,
	}
	// (15 hits) / (30 queries) = 0.5 → stored as 50%.
	derived := deriveLLMEngineGauges(prev, cur, 15, prev, 15)
	assertField(t, derived, "prefix_cache_hit_rate", 50)
}

func TestDeriveLLMEngineGaugesSmoothWindow(t *testing.T) {
	// Burst then idle: adjacent scrape sees 0 delta, but the 75s rate window
	// still carries the earlier tokens.
	ratePrev := map[string]float64{
		"generation_tokens_total": 1000,
		"prompt_tokens_total":     500,
	}
	prev := map[string]float64{
		"generation_tokens_total": 1600,
		"prompt_tokens_total":     800,
	}
	cur := map[string]float64{
		"generation_tokens_total": 1600,
		"prompt_tokens_total":     800,
	}
	derived := deriveLLMEngineGauges(prev, cur, 15, ratePrev, 75)
	assertField(t, derived, "generation_tokens_per_second", 8) // (1600-1000)/75
	assertField(t, derived, "prompt_tokens_per_second", 4)     // (800-500)/75
}

func TestPruneLLMRateHistory(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	hist := []llmRateSample{
		{At: now.Add(-6 * time.Minute), Vals: map[string]float64{"generation_tokens_total": 1}},
		{At: now.Add(-4 * time.Minute), Vals: map[string]float64{"generation_tokens_total": 2}},
		{At: now.Add(-1 * time.Minute), Vals: map[string]float64{"generation_tokens_total": 3}},
	}
	got := pruneLLMRateHistory(hist, now, 5*time.Minute)
	if len(got) != 3 {
		// Keep one sample before cutoff (-6m) plus in-window samples.
		t.Fatalf("want 3 samples (1 before cutoff + 2 in window), got %d", len(got))
	}
	if got[0].Vals["generation_tokens_total"] != 1 {
		t.Fatalf("left edge should be pre-cutoff sample, got %#v", got[0])
	}
	got = pruneLLMRateHistory(hist, now, 0)
	if len(got) != 1 || got[0].Vals["generation_tokens_total"] != 3 {
		t.Fatalf("window=0 should keep only latest: %#v", got)
	}
}

func TestLLMTagStringEscaping(t *testing.T) {
	tags := llmTelegrafTags("guest-1", &llmapi.LLMMetricsTarget{
		LLMId:   "llm-1",
		LLMName: "my model, v2",
		Backend: "vllm",
		Role:    "leader",
		Model:   "qwen3-8b",
	}, "host-1")
	got := llmTagString(tags)
	for _, want := range []string{
		"llm_id=llm-1",
		"llm_name=my\\ model\\,\\ v2",
		"res_type=llm",
		"pod_id=guest-1",
		"host_id=host-1",
		"llm_role=leader",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("tag string %q missing %q", got, want)
		}
	}
	// Tags are sorted so the line protocol is deterministic.
	if !strings.HasPrefix(got, "host_id=") {
		t.Fatalf("tags are not sorted: %q", got)
	}
}

func TestLLMResourceFieldsAggregateGpu(t *testing.T) {
	rate := 12.5
	fields := llmResourceFields(&PodMetrics{
		PodCpu:    &PodCpuMetric{CpuUsageSecondsTotal: 100, CpuUsageRate: &rate},
		PodMemory: &PodMemoryMetric{MemoryUsageRate: 40, MemoryUsageBytes: 1024, MemoryWorkingSetBytes: 2048},
		PodNvidiaGpu: []*PodNvidiaGpuMetrics{
			{Mem: 1000, MemTotal: 4000, MemUtil: 25, GpuUtil: 50},
			{Mem: 3000, MemTotal: 4000, MemUtil: 75, GpuUtil: 30},
		},
	})
	want := map[string]float64{
		"cpu_usage_rate":        12.5,
		"mem_usage_rate":        40,
		"mem_usage_bytes":       1024,
		"mem_working_set_bytes": 2048,
		"gpu_count":             2,
		"gpu_mem_used_mb":       4000,
		"gpu_mem_total_mb":      8000,
		"gpu_mem_util":          50,
		"gpu_util":              40,
	}
	for k, v := range want {
		got, ok := fields[k]
		if !ok {
			t.Fatalf("missing %q in %v", k, fields)
		}
		if got != v {
			t.Fatalf("%q = %v, want %v", k, got, v)
		}
	}
}

func TestLLMResourceFieldsSkipsNilCpuRate(t *testing.T) {
	fields := llmResourceFields(&PodMetrics{
		PodCpu: &PodCpuMetric{CpuUsageSecondsTotal: 100},
	})
	if _, ok := fields["cpu_usage_rate"]; ok {
		t.Fatalf("nil cpu usage rate must not be reported as 0: %v", fields)
	}
	if fields["cpu_usage_seconds_total"] != float64(100) {
		t.Fatalf("unexpected cpu total: %v", fields)
	}
}

func TestLLMResourceFieldsIncludesIdleGpuUtil(t *testing.T) {
	fields := llmResourceFields(&PodMetrics{
		PodNvidiaGpu: []*PodNvidiaGpuMetrics{
			{Mem: 0, MemTotal: 4000, MemUtil: 0, GpuUtil: 0},
			{Mem: 2000, MemTotal: 4000, MemUtil: 50, GpuUtil: 80},
		},
	})
	if fields["gpu_util"] != float64(40) {
		t.Fatalf("idle gpu must dilute util mean: got %v want 40", fields["gpu_util"])
	}
	if fields["gpu_mem_util"] != float64(25) {
		t.Fatalf("idle gpu must dilute mem util mean: got %v want 25", fields["gpu_mem_util"])
	}
}

func TestToLLMTelegrafDataSkipsNonLLMPod(t *testing.T) {
	s := &SGuestMonitorCollector{llmTargets: map[string]*llmapi.LLMMetricsTarget{}}
	if got := s.toLLMTelegrafData("guest-1", &GuestMetrics{}, "host-1"); len(got) != 0 {
		t.Fatalf("expected no series, got %v", got)
	}
}

const lmcacheMetricsFixture = `# TYPE lmcache_mp_lookup_requested_tokens_total counter
lmcache_mp_lookup_requested_tokens_total{cache_salt="",model_name="/m"} 12288.0
# TYPE lmcache_mp_lookup_hit_tokens_total counter
lmcache_mp_lookup_hit_tokens_total{cache_salt="",model_name="/m"} 2048.0
# TYPE lmcache_mp_l1_evicted_chunks_total counter
lmcache_mp_l1_evicted_chunks_total 3.0
# TYPE lmcache_mp_l1_memory_usage_bytes gauge
lmcache_mp_l1_memory_usage_bytes{backend="dram",l1_tag="_default"} 1174405120.0
# TYPE lmcache_mp_l1_usage_ratio gauge
lmcache_mp_l1_usage_ratio{backend="dram",l1_tag="_default"} 0.5
# TYPE lmcache_mp_l2_usage_bytes gauge
lmcache_mp_l2_usage_bytes{l2_name="a"} 100.0
lmcache_mp_l2_usage_bytes{l2_name="b"} 200.0
# TYPE lmcache_mp_l0_l1_store_throughput_GB_per_second histogram
lmcache_mp_l0_l1_store_throughput_GB_per_second_bucket{device="cuda:0",le="+Inf"} 10.0
lmcache_mp_l0_l1_store_throughput_GB_per_second_sum{device="cuda:0"} 70.0
lmcache_mp_l0_l1_store_throughput_GB_per_second_count{device="cuda:0"} 10.0
# TYPE lmcache_mp_l0_l1_load_throughput_GB_per_second histogram
lmcache_mp_l0_l1_load_throughput_GB_per_second_bucket{device="cuda:0",le="+Inf"} 5.0
lmcache_mp_l0_l1_load_throughput_GB_per_second_sum{device="cuda:0"} 120.0
lmcache_mp_l0_l1_load_throughput_GB_per_second_count{device="cuda:0"} 5.0
`

func TestParseLLMMetricsTextLMCache(t *testing.T) {
	fields, histograms, err := parseLLMMetricsText(string(llmapi.LLM_CONTAINER_LMCACHE), strings.NewReader(lmcacheMetricsFixture))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	assertField(t, fields, "cache_lookup_requested_tokens_total", 12288)
	assertField(t, fields, "cache_lookup_hit_tokens_total", 2048)
	assertField(t, fields, "cache_l1_evicted_chunks_total", 3)
	assertField(t, fields, "cache_l1_usage_bytes", 1174405120)
	assertField(t, fields, "cache_l1_usage_ratio", 50)
	assertField(t, fields, "cache_l2_usage_bytes", 300)
	assertField(t, fields, "cache_l0_l1_store_throughput_gb_per_second_sum", 70)
	assertField(t, fields, "cache_l0_l1_store_throughput_gb_per_second_count", 10)
	assertField(t, fields, "cache_l0_l1_load_throughput_gb_per_second_sum", 120)
	assertField(t, fields, "cache_l0_l1_load_throughput_gb_per_second_count", 5)
	if _, ok := histograms["cache_l0_l1_store_throughput_gb_per_second"]; !ok {
		t.Fatalf("expected store throughput histogram, got %v", histograms)
	}
}

func TestDeriveLMCacheGaugesAndThroughput(t *testing.T) {
	prev := map[string]float64{
		"cache_lookup_requested_tokens_total":              1000,
		"cache_lookup_hit_tokens_total":                    100,
		"cache_l1_evicted_chunks_total":                    1,
		"cache_l0_l1_store_throughput_gb_per_second_sum":   10,
		"cache_l0_l1_store_throughput_gb_per_second_count": 2,
	}
	cur := map[string]float64{
		"cache_lookup_requested_tokens_total":              2000,
		"cache_lookup_hit_tokens_total":                    200,
		"cache_l1_evicted_chunks_total":                    3,
		"cache_l0_l1_store_throughput_gb_per_second_sum":   70,
		"cache_l0_l1_store_throughput_gb_per_second_count": 10,
	}
	derived := deriveLLMEngineGauges(prev, cur, 10, prev, 10)
	assertField(t, derived, "cache_lookup_requested_tokens_per_second", 100)
	assertField(t, derived, "cache_lookup_hit_tokens_per_second", 10)
	assertField(t, derived, "cache_hit_rate", 10)
	assertField(t, derived, "cache_l1_evicted_chunks_per_second", 0.2)
	assertField(t, derived, "cache_l0_l1_store_throughput_gb_per_second_avg", 7.5)
}

func TestDeriveLLMExternalPrefixCacheHitRate(t *testing.T) {
	prev := map[string]float64{
		"external_prefix_cache_hits_total":    20,
		"external_prefix_cache_queries_total": 50,
	}
	cur := map[string]float64{
		"external_prefix_cache_hits_total":    40,
		"external_prefix_cache_queries_total": 100,
	}
	derived := deriveLLMEngineGauges(prev, cur, 10, prev, 10)
	assertField(t, derived, "external_prefix_cache_hit_rate", 40)
}

func TestLLMTelegrafTagsIncludeCacheService(t *testing.T) {
	tags := llmTelegrafTags("guest-1", &llmapi.LLMMetricsTarget{
		LLMId:            "cache-1",
		LLMName:          "cache-pod",
		Backend:          string(llmapi.LLM_CONTAINER_LMCACHE),
		CacheServiceId:   "svc-1",
		CacheServiceName: "test-kv",
		CacheRole:        "server",
	}, "host-1")
	if tags["llm_cache_service_id"] != "svc-1" || tags["llm_cache_role"] != "server" || tags["llm_backend"] != "lmcache" {
		t.Fatalf("tags = %v", tags)
	}
}
