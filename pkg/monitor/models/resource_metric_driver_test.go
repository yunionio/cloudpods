package models

import (
	"testing"

	"github.com/stretchr/testify/require"

	"yunion.io/x/onecloud/pkg/apis/monitor"
)

func TestGuestMetricDriverUsesAgentMetrics(t *testing.T) {
	drv := GetResourceMetricDriver(monitor.METRIC_RES_TYPE_GUEST)
	require.NotNil(t, drv)

	specs := drv.GetMetricSpecs()
	require.Len(t, specs, 5)

	expected := []ResourceMetricSpec{
		{"agent_cpu", []string{"usage_active"}, []string{"cpu_usage"}},
		{"agent_mem", []string{"used_percent"}, []string{"mem_usage"}},
		{"agent_disk", []string{"used_percent"}, []string{"disk_usage"}},
		{"agent_diskio", []string{"read_bps", "write_bps"}, []string{"disk_read_rate", "disk_write_rate"}},
		{"agent_net", []string{"bps_recv", "bps_sent"}, []string{"net_in_rate", "net_out_rate"}},
	}
	require.Equal(t, expected, specs)
	require.Equal(t, "vm_id", drv.GetTagKey())
}

func TestLLMMetricDriver(t *testing.T) {
	drv := GetResourceMetricDriver(monitor.METRIC_RES_TYPE_LLM)
	require.NotNil(t, drv)
	require.Equal(t, "llm_id", drv.GetTagKey())

	specs := drv.GetMetricSpecs()
	require.NotEmpty(t, specs)
	for _, spec := range specs {
		require.Len(t, spec.Fields, len(spec.OutputKeys), "measurement %s", spec.Measurement)
		for _, key := range spec.OutputKeys {
			rv := &monitor.ResourceMetricValues{}
			SetResourceMetricValue(rv, key, 1)
			require.NotNil(t, resourceMetricValueByKey(rv, key), "output key %q is not mapped", key)
		}
	}
}

// resourceMetricValueByKey resolves an output key back to the field
// SetResourceMetricValue filled, so the test fails when a key is added to a
// driver spec without a matching branch.
func resourceMetricValueByKey(rv *monitor.ResourceMetricValues, key string) *float64 {
	switch key {
	case "cpu_usage":
		return rv.CpuUsage
	case "mem_usage":
		return rv.MemUsage
	case "disk_usage":
		return rv.DiskUsage
	case "gpu_util":
		return rv.GpuUtil
	case "gpu_mem_util":
		return rv.GpuMemUtil
	case "gpu_mem_used_mb":
		return rv.GpuMemUsedMb
	case "requests_running":
		return rv.RequestsRunning
	case "requests_waiting":
		return rv.RequestsWaiting
	case "kv_cache_usage":
		return rv.KvCacheUsage
	case "prefix_cache_hit_rate":
		return rv.PrefixCacheHitRate
	case "external_prefix_cache_hit_rate":
		return rv.ExternalPrefixCacheHitRate
	case "cache_hit_rate":
		return rv.CacheHitRate
	case "cache_lookup_requested_tokens_per_second":
		return rv.CacheLookupRequestedTokensPerSecond
	case "cache_lookup_hit_tokens_per_second":
		return rv.CacheLookupHitTokensPerSecond
	case "cache_l1_usage_bytes":
		return rv.CacheL1UsageBytes
	case "cache_l1_usage_ratio":
		return rv.CacheL1UsageRatio
	case "cache_l2_usage_bytes":
		return rv.CacheL2UsageBytes
	case "cache_l1_evicted_chunks_per_second":
		return rv.CacheL1EvictedChunksPerSecond
	case "cache_l0_l1_store_throughput_gb_per_second_avg":
		return rv.CacheL0L1StoreThroughputGbPerSecondAvg
	case "cache_l0_l1_load_throughput_gb_per_second_avg":
		return rv.CacheL0L1LoadThroughputGbPerSecondAvg
	case "cache_l2_store_throughput_gb_per_second_avg":
		return rv.CacheL2StoreThroughputGbPerSecondAvg
	case "cache_l2_load_throughput_gb_per_second_avg":
		return rv.CacheL2LoadThroughputGbPerSecondAvg
	case "prompt_tokens_per_second":
		return rv.PromptTokensPerSecond
	case "generation_tokens_per_second":
		return rv.GenerationTokensPerSecond
	case "request_success_per_second":
		return rv.RequestSuccessPerSecond
	case "ttft_seconds_avg":
		return rv.TtftSecondsAvg
	case "ttft_seconds_p95":
		return rv.TtftSecondsP95
	case "tpot_seconds_avg":
		return rv.TpotSecondsAvg
	case "tpot_seconds_p95":
		return rv.TpotSecondsP95
	case "e2e_seconds_avg":
		return rv.E2eSecondsAvg
	case "e2e_seconds_p95":
		return rv.E2eSecondsP95
	case "itl_seconds_avg":
		return rv.ItlSecondsAvg
	case "queue_seconds_avg":
		return rv.QueueSecondsAvg
	case "queue_seconds_p95":
		return rv.QueueSecondsP95
	case "prefill_seconds_avg":
		return rv.PrefillSecondsAvg
	case "decode_seconds_avg":
		return rv.DecodeSecondsAvg
	case "scrape_status":
		return rv.ScrapeStatus
	case "scrape_duration_ms":
		return rv.ScrapeDurationMs
	}
	return nil
}
