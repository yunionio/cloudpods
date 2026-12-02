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
