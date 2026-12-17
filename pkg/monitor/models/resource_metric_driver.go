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
	"yunion.io/x/onecloud/pkg/apis/monitor"
)

// IResourceMetricDriver 定义资源监控指标的驱动接口
type IResourceMetricDriver interface {
	// GetResType 返回资源类型标识
	GetResType() string
	// GetTagKey 返回 InfluxDB 中用于标识资源 ID 的 tag key
	GetTagKey() string
	// GetMetricSpecs 返回该资源类型的所有指标查询规格
	GetMetricSpecs() []ResourceMetricSpec
}

// ResourceMetricSpec 描述一个 measurement 下需要查询的字段及其输出映射
type ResourceMetricSpec struct {
	Measurement string
	Fields      []string
	OutputKeys  []string
}

var resourceMetricDrivers = make(map[string]IResourceMetricDriver)

// RegisterResourceMetricDriver 注册资源监控指标驱动
func RegisterResourceMetricDriver(drv IResourceMetricDriver) {
	resourceMetricDrivers[drv.GetResType()] = drv
}

// GetResourceMetricDriver 根据资源类型获取对应驱动
func GetResourceMetricDriver(resType string) IResourceMetricDriver {
	return resourceMetricDrivers[resType]
}

// SetResourceMetricValue 将查询结果赋值到 ResourceMetricValues 对应字段
func SetResourceMetricValue(rv *monitor.ResourceMetricValues, key string, val float64) {
	switch key {
	case "cpu_usage":
		rv.CpuUsage = &val
	case "mem_usage":
		rv.MemUsage = &val
	case "disk_usage":
		rv.DiskUsage = &val
	case "disk_read_rate":
		rv.DiskReadRate = &val
	case "disk_write_rate":
		rv.DiskWriteRate = &val
	case "net_in_rate":
		rv.NetInRate = &val
	case "net_out_rate":
		rv.NetOutRate = &val
	case "gpu_util":
		rv.GpuUtil = &val
	case "gpu_mem_util":
		rv.GpuMemUtil = &val
	case "gpu_mem_used_mb":
		rv.GpuMemUsedMb = &val
	case "requests_running":
		rv.RequestsRunning = &val
	case "requests_waiting":
		rv.RequestsWaiting = &val
	case "kv_cache_usage":
		rv.KvCacheUsage = &val
	case "prefix_cache_hit_rate":
		rv.PrefixCacheHitRate = &val
	case "external_prefix_cache_hit_rate":
		rv.ExternalPrefixCacheHitRate = &val
	case "cache_hit_rate":
		rv.CacheHitRate = &val
	case "cache_lookup_requested_tokens_per_second":
		rv.CacheLookupRequestedTokensPerSecond = &val
	case "cache_lookup_hit_tokens_per_second":
		rv.CacheLookupHitTokensPerSecond = &val
	case "cache_l1_usage_bytes":
		rv.CacheL1UsageBytes = &val
	case "cache_l1_usage_ratio":
		rv.CacheL1UsageRatio = &val
	case "cache_l2_usage_bytes":
		rv.CacheL2UsageBytes = &val
	case "cache_l1_evicted_chunks_per_second":
		rv.CacheL1EvictedChunksPerSecond = &val
	case "cache_l0_l1_store_throughput_gb_per_second_avg":
		rv.CacheL0L1StoreThroughputGbPerSecondAvg = &val
	case "cache_l0_l1_load_throughput_gb_per_second_avg":
		rv.CacheL0L1LoadThroughputGbPerSecondAvg = &val
	case "cache_l2_store_throughput_gb_per_second_avg":
		rv.CacheL2StoreThroughputGbPerSecondAvg = &val
	case "cache_l2_load_throughput_gb_per_second_avg":
		rv.CacheL2LoadThroughputGbPerSecondAvg = &val
	case "prompt_tokens_per_second":
		rv.PromptTokensPerSecond = &val
	case "generation_tokens_per_second":
		rv.GenerationTokensPerSecond = &val
	case "request_success_per_second":
		rv.RequestSuccessPerSecond = &val
	case "ttft_seconds_avg":
		rv.TtftSecondsAvg = &val
	case "ttft_seconds_p95":
		rv.TtftSecondsP95 = &val
	case "tpot_seconds_avg":
		rv.TpotSecondsAvg = &val
	case "tpot_seconds_p95":
		rv.TpotSecondsP95 = &val
	case "e2e_seconds_avg":
		rv.E2eSecondsAvg = &val
	case "e2e_seconds_p95":
		rv.E2eSecondsP95 = &val
	case "itl_seconds_avg":
		rv.ItlSecondsAvg = &val
	case "queue_seconds_avg":
		rv.QueueSecondsAvg = &val
	case "queue_seconds_p95":
		rv.QueueSecondsP95 = &val
	case "prefill_seconds_avg":
		rv.PrefillSecondsAvg = &val
	case "decode_seconds_avg":
		rv.DecodeSecondsAvg = &val
	case "scrape_status":
		rv.ScrapeStatus = &val
	case "scrape_duration_ms":
		rv.ScrapeDurationMs = &val
	}
}

// sHostMetricDriver 宿主机监控指标驱动
type sHostMetricDriver struct{}

func (d *sHostMetricDriver) GetResType() string {
	return monitor.METRIC_RES_TYPE_HOST
}

func (d *sHostMetricDriver) GetTagKey() string {
	return monitor.MEASUREMENT_TAG_ID[monitor.METRIC_RES_TYPE_HOST]
}

func (d *sHostMetricDriver) GetMetricSpecs() []ResourceMetricSpec {
	return []ResourceMetricSpec{
		{"cpu", []string{"usage_active"}, []string{"cpu_usage"}},
		{"mem", []string{"used_percent"}, []string{"mem_usage"}},
		{"disk", []string{"used_percent"}, []string{"disk_usage"}},
		{"diskio", []string{"read_bps", "write_bps"}, []string{"disk_read_rate", "disk_write_rate"}},
		{"net", []string{"bps_recv", "bps_sent"}, []string{"net_in_rate", "net_out_rate"}},
	}
}

// sGuestMetricDriver 虚拟机监控指标驱动
type sGuestMetricDriver struct{}

func (d *sGuestMetricDriver) GetResType() string {
	return monitor.METRIC_RES_TYPE_GUEST
}

func (d *sGuestMetricDriver) GetTagKey() string {
	return monitor.MEASUREMENT_TAG_ID[monitor.METRIC_RES_TYPE_GUEST]
}

func (d *sGuestMetricDriver) GetMetricSpecs() []ResourceMetricSpec {
	// Use agent metrics so guest list usage matches Agent monitoring in the console.
	// Basic vm_* metrics from the hypervisor are less accurate, especially for memory.
	return []ResourceMetricSpec{
		{"agent_cpu", []string{"usage_active"}, []string{"cpu_usage"}},
		{"agent_mem", []string{"used_percent"}, []string{"mem_usage"}},
		{"agent_disk", []string{"used_percent"}, []string{"disk_usage"}},
		{"agent_diskio", []string{"read_bps", "write_bps"}, []string{"disk_read_rate", "disk_write_rate"}},
		{"agent_net", []string{"bps_recv", "bps_sent"}, []string{"net_in_rate", "net_out_rate"}},
	}
}

// sLLMMetricDriver 大模型推理实例（SLLM）监控指标驱动。
//
// llm_resource / llm_engine / llm_scrape 由宿主机 agent 采集（见
// pkg/hostman/hostmetrics/llm_metrics.go），以 llm_id 为 tag 写入 telegraf。
type sLLMMetricDriver struct{}

func (d *sLLMMetricDriver) GetResType() string {
	return monitor.METRIC_RES_TYPE_LLM
}

func (d *sLLMMetricDriver) GetTagKey() string {
	return monitor.MEASUREMENT_TAG_ID[monitor.METRIC_RES_TYPE_LLM]
}

// GetMetricSpecs groups fields that are written together, because the query
// engine keeps only the last point where every selected field is present.
// Grouping avoids one backend-missing field voiding a whole measurement.
func (d *sLLMMetricDriver) GetMetricSpecs() []ResourceMetricSpec {
	return []ResourceMetricSpec{
		{"llm_resource", []string{"cpu_usage_rate", "mem_usage_rate"}, []string{"cpu_usage", "mem_usage"}},
		{"llm_resource", []string{"gpu_util", "gpu_mem_util", "gpu_mem_used_mb"}, []string{"gpu_util", "gpu_mem_util", "gpu_mem_used_mb"}},
		{"llm_engine", []string{"requests_running", "requests_waiting", "kv_cache_usage"}, []string{"requests_running", "requests_waiting", "kv_cache_usage"}},
		{"llm_engine", []string{"prefix_cache_hit_rate"}, []string{"prefix_cache_hit_rate"}},
		{"llm_engine", []string{"external_prefix_cache_hit_rate"}, []string{"external_prefix_cache_hit_rate"}},
		// LMCache MP server metrics (measurement llm_cache). Optional fields
		// are queried in separate specs so a missing L2 / histogram cannot
		// void the whole point.
		{"llm_cache", []string{"cache_hit_rate", "cache_lookup_requested_tokens_per_second", "cache_lookup_hit_tokens_per_second"}, []string{"cache_hit_rate", "cache_lookup_requested_tokens_per_second", "cache_lookup_hit_tokens_per_second"}},
		{"llm_cache", []string{"cache_l1_usage_bytes", "cache_l1_usage_ratio"}, []string{"cache_l1_usage_bytes", "cache_l1_usage_ratio"}},
		{"llm_cache", []string{"cache_l2_usage_bytes"}, []string{"cache_l2_usage_bytes"}},
		{"llm_cache", []string{"cache_l1_evicted_chunks_per_second"}, []string{"cache_l1_evicted_chunks_per_second"}},
		{"llm_cache", []string{"cache_l0_l1_store_throughput_gb_per_second_avg"}, []string{"cache_l0_l1_store_throughput_gb_per_second_avg"}},
		{"llm_cache", []string{"cache_l0_l1_load_throughput_gb_per_second_avg"}, []string{"cache_l0_l1_load_throughput_gb_per_second_avg"}},
		{"llm_cache", []string{"cache_l2_store_throughput_gb_per_second_avg"}, []string{"cache_l2_store_throughput_gb_per_second_avg"}},
		{"llm_cache", []string{"cache_l2_load_throughput_gb_per_second_avg"}, []string{"cache_l2_load_throughput_gb_per_second_avg"}},
		{"llm_engine", []string{"prompt_tokens_per_second", "generation_tokens_per_second"}, []string{"prompt_tokens_per_second", "generation_tokens_per_second"}},
		{"llm_engine", []string{"request_success_per_second"}, []string{"request_success_per_second"}},
		// Keep latency families in separate specs: a missing field voids the
		// whole point, and not every backend exposes every histogram.
		{"llm_engine", []string{"ttft_seconds_avg", "e2e_seconds_avg"}, []string{"ttft_seconds_avg", "e2e_seconds_avg"}},
		{"llm_engine", []string{"ttft_seconds_p95"}, []string{"ttft_seconds_p95"}},
		{"llm_engine", []string{"e2e_seconds_p95"}, []string{"e2e_seconds_p95"}},
		{"llm_engine", []string{"tpot_seconds_avg"}, []string{"tpot_seconds_avg"}},
		{"llm_engine", []string{"tpot_seconds_p95"}, []string{"tpot_seconds_p95"}},
		{"llm_engine", []string{"itl_seconds_avg"}, []string{"itl_seconds_avg"}},
		{"llm_engine", []string{"queue_seconds_avg"}, []string{"queue_seconds_avg"}},
		{"llm_engine", []string{"queue_seconds_p95"}, []string{"queue_seconds_p95"}},
		{"llm_engine", []string{"prefill_seconds_avg"}, []string{"prefill_seconds_avg"}},
		{"llm_engine", []string{"decode_seconds_avg"}, []string{"decode_seconds_avg"}},
		{"llm_scrape", []string{"status", "duration_ms"}, []string{"scrape_status", "scrape_duration_ms"}},
	}
}

func init() {
	RegisterResourceMetricDriver(&sHostMetricDriver{})
	RegisterResourceMetricDriver(&sGuestMetricDriver{})
	RegisterResourceMetricDriver(&sLLMMetricDriver{})
}
