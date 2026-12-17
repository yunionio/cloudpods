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

package measurements

import "yunion.io/x/onecloud/pkg/apis/monitor"

// llmResource is the pod-level resource usage of one llm instance, aggregated
// from the pod CPU/memory/GPU samples the host agent already collects.
var llmResource = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "llm_resource",
			DisplayName:  "LLM instance resource",
			ResourceType: monitor.METRIC_RES_TYPE_LLM,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{Name: "cpu_usage_rate", DisplayName: "LLM instance cpu usage rate", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "cpu_usage_seconds_total", DisplayName: "LLM instance cpu usage seconds total", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "mem_usage_rate", DisplayName: "LLM instance memory usage rate", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "mem_usage_bytes", DisplayName: "LLM instance memory usage bytes", Unit: monitor.METRIC_UNIT_BYTE},
		{Name: "mem_working_set_bytes", DisplayName: "LLM instance memory working set bytes", Unit: monitor.METRIC_UNIT_BYTE},
		{Name: "gpu_count", DisplayName: "LLM instance gpu count", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "gpu_util", DisplayName: "LLM instance gpu utilization", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "gpu_mem_util", DisplayName: "LLM instance gpu memory utilization", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "gpu_mem_used_mb", DisplayName: "LLM instance gpu memory used", Unit: monitor.METRIC_UNIT_MB},
		{Name: "gpu_mem_total_mb", DisplayName: "LLM instance gpu memory total", Unit: monitor.METRIC_UNIT_MB},
		{Name: "volume_used_percent", DisplayName: "LLM instance volume used percent", Unit: monitor.METRIC_UNIT_PERCENT},
	},
}

// llmEngine is the normalized inference-engine metrics scraped from the
// backend's Prometheus endpoint (vLLM / SGLang).
var llmEngine = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "llm_engine",
			DisplayName:  "LLM inference engine",
			ResourceType: monitor.METRIC_RES_TYPE_LLM,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{Name: "requests_running", DisplayName: "Requests currently running", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "requests_waiting", DisplayName: "Requests waiting in queue", Unit: monitor.METRIC_UNIT_COUNT},
		// kv_cache_usage / prefix_cache_hit_rate are converted to percent (0-100)
		// at scrape time for readable dashboards.
		{Name: "kv_cache_usage", DisplayName: "KV cache usage", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "prefix_cache_hit_rate", DisplayName: "Prefix cache hit rate", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "external_prefix_cache_hits_total", DisplayName: "External shared KV cache hits total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "external_prefix_cache_queries_total", DisplayName: "External shared KV cache queries total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "external_prefix_cache_hit_rate", DisplayName: "External shared KV cache hit rate", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "prompt_tokens_total", DisplayName: "Prompt tokens processed total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "generation_tokens_total", DisplayName: "Generation tokens produced total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "prompt_tokens_per_second", DisplayName: "Prompt tokens per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "generation_tokens_per_second", DisplayName: "Generation tokens per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "request_success_total", DisplayName: "Successful requests total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "request_failed_total", DisplayName: "Failed requests total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "image_count_total", DisplayName: "Images generated total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "peak_memory_mb", DisplayName: "Peak GPU memory during generation", Unit: monitor.METRIC_UNIT_MB},
		{Name: "ttft_seconds_sum", DisplayName: "Time to first token sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "ttft_seconds_count", DisplayName: "Time to first token observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "ttft_seconds_avg", DisplayName: "Time to first token average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "ttft_seconds_p50", DisplayName: "Time to first token p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "ttft_seconds_p95", DisplayName: "Time to first token p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "ttft_seconds_p99", DisplayName: "Time to first token p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "tpot_seconds_sum", DisplayName: "Time per output token sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "tpot_seconds_count", DisplayName: "Time per output token observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "tpot_seconds_avg", DisplayName: "Time per output token average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "tpot_seconds_p50", DisplayName: "Time per output token p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "tpot_seconds_p95", DisplayName: "Time per output token p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "tpot_seconds_p99", DisplayName: "Time per output token p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "e2e_seconds_sum", DisplayName: "End-to-end request latency sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "e2e_seconds_count", DisplayName: "End-to-end request latency observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "e2e_seconds_avg", DisplayName: "End-to-end request latency average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "e2e_seconds_p50", DisplayName: "End-to-end request latency p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "e2e_seconds_p95", DisplayName: "End-to-end request latency p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "e2e_seconds_p99", DisplayName: "End-to-end request latency p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "itl_seconds_sum", DisplayName: "Inter-token latency sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "itl_seconds_count", DisplayName: "Inter-token latency observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "itl_seconds_avg", DisplayName: "Inter-token latency average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "itl_seconds_p50", DisplayName: "Inter-token latency p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "itl_seconds_p95", DisplayName: "Inter-token latency p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "itl_seconds_p99", DisplayName: "Inter-token latency p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "queue_seconds_sum", DisplayName: "Request queue time sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "queue_seconds_count", DisplayName: "Request queue time observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "queue_seconds_avg", DisplayName: "Request queue time average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "queue_seconds_p50", DisplayName: "Request queue time p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "queue_seconds_p95", DisplayName: "Request queue time p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "queue_seconds_p99", DisplayName: "Request queue time p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "prefill_seconds_sum", DisplayName: "Request prefill time sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "prefill_seconds_count", DisplayName: "Request prefill time observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "prefill_seconds_avg", DisplayName: "Request prefill time average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "prefill_seconds_p50", DisplayName: "Request prefill time p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "prefill_seconds_p95", DisplayName: "Request prefill time p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "prefill_seconds_p99", DisplayName: "Request prefill time p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "decode_seconds_sum", DisplayName: "Request decode time sum", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "decode_seconds_count", DisplayName: "Request decode time observations", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "decode_seconds_avg", DisplayName: "Request decode time average", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "decode_seconds_p50", DisplayName: "Request decode time p50", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "decode_seconds_p95", DisplayName: "Request decode time p95", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "decode_seconds_p99", DisplayName: "Request decode time p99", Unit: monitor.METRIC_UNIT_SEC},
		{Name: "request_success_per_second", DisplayName: "Successful requests per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "request_failed_per_second", DisplayName: "Failed requests per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "image_count_per_second", DisplayName: "Images generated per second", Unit: monitor.METRIC_UNIT_COUNT},
	},
}

// llmCache is the LMCache MP server metrics scraped from the lmcache server's
// /metrics endpoint (measurement: llm_cache).
var llmCache = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "llm_cache",
			DisplayName:  "LMCache KV cache",
			ResourceType: monitor.METRIC_RES_TYPE_LLM,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{Name: "cache_hit_rate", DisplayName: "KV cache lookup token hit rate", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "cache_lookup_requested_tokens_total", DisplayName: "KV cache lookup requested tokens total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_lookup_hit_tokens_total", DisplayName: "KV cache lookup hit tokens total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_lookup_requested_tokens_per_second", DisplayName: "KV cache lookup requested tokens per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_lookup_hit_tokens_per_second", DisplayName: "KV cache lookup hit tokens per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l1_usage_bytes", DisplayName: "L1 cache memory usage bytes", Unit: monitor.METRIC_UNIT_BYTE},
		{Name: "cache_l1_usage_ratio", DisplayName: "L1 cache usage ratio", Unit: monitor.METRIC_UNIT_PERCENT},
		{Name: "cache_l2_usage_bytes", DisplayName: "L2 cache usage bytes", Unit: monitor.METRIC_UNIT_BYTE},
		{Name: "cache_l1_evicted_chunks_total", DisplayName: "L1 evicted chunks total", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l1_evicted_chunks_per_second", DisplayName: "L1 evicted chunks per second", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l0_l1_store_throughput_gb_per_second_sum", DisplayName: "L0 to L1 store throughput sum", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l0_l1_store_throughput_gb_per_second_count", DisplayName: "L0 to L1 store throughput count", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l0_l1_store_throughput_gb_per_second_avg", DisplayName: "L0 to L1 store throughput average", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l0_l1_load_throughput_gb_per_second_sum", DisplayName: "L0 to L1 load throughput sum", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l0_l1_load_throughput_gb_per_second_count", DisplayName: "L0 to L1 load throughput count", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l0_l1_load_throughput_gb_per_second_avg", DisplayName: "L0 to L1 load throughput average", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l2_store_throughput_gb_per_second_sum", DisplayName: "L2 store throughput sum", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l2_store_throughput_gb_per_second_count", DisplayName: "L2 store throughput count", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l2_store_throughput_gb_per_second_avg", DisplayName: "L2 store throughput average", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l2_load_throughput_gb_per_second_sum", DisplayName: "L2 load throughput sum", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "cache_l2_load_throughput_gb_per_second_count", DisplayName: "L2 load throughput count", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "cache_l2_load_throughput_gb_per_second_avg", DisplayName: "L2 load throughput average", Unit: monitor.METRIC_UNIT_NULL},
	},
}

// llmScrape reports the health of the engine metrics scrape itself.
var llmScrape = SMeasurement{
	Context: []SMonitorContext{
		{
			Name:         "llm_scrape",
			DisplayName:  "LLM metrics scrape",
			ResourceType: monitor.METRIC_RES_TYPE_LLM,
			Database:     monitor.METRIC_DATABASE_TELE,
		},
	},
	Metrics: []SMetric{
		{Name: "status", DisplayName: "Metrics scrape status (1 success, 0 failure)", Unit: monitor.METRIC_UNIT_NULL},
		{Name: "series_count", DisplayName: "Normalized metric fields scraped", Unit: monitor.METRIC_UNIT_COUNT},
		{Name: "duration_ms", DisplayName: "Metrics scrape duration", Unit: monitor.METRIC_UNIT_MS},
	},
}
