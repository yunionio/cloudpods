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
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	llmapi "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/hostman/guestman"
	"yunion.io/x/onecloud/pkg/hostman/options"
)

const (
	// llmMetricsBodyLimit caps how much of an engine's /metrics response we
	// read. vLLM/SGLang expose a few hundred kilobytes at most.
	llmMetricsBodyLimit = 1 << 20

	// llmHistMaxAvgSeconds rejects impossible per-request histogram averages
	// when aggregating multi-stage expositions (vLLM Omni has emitted
	// multi-day decode/prefill sums on follower stages).
	llmHistMaxAvgSeconds = 3600.0

	llmEngineMeasurement   = "llm_engine"
	llmCacheMeasurement    = "llm_cache"
	llmResourceMeasurement = "llm_resource"
	llmScrapeMeasurement   = "llm_scrape"

	// llmDefaultRateWindow is the default sliding window for deriving
	// prompt/generation/request rates from cumulative counters.
	llmDefaultRateWindow = 75 * time.Second
)

// llmRateSample is one scrape's cumulative counters used as the left edge of
// a sliding-window rate (aligned with Prometheus rate(counter[window])).
type llmRateSample struct {
	At   time.Time
	Vals map[string]float64
}

// llmRateCounterKeys are counters whose per-second rates are derived over the
// sliding rate window. Histogram averages still use the adjacent scrape.
var llmRateCounterKeys = []string{
	"prompt_tokens_total",
	"generation_tokens_total",
	"request_success_total",
	"request_failed_total",
	"image_count_total",
	"prefix_cache_hits_total",
	"prefix_cache_queries_total",
	"external_prefix_cache_hits_total",
	"external_prefix_cache_queries_total",
	"cache_lookup_requested_tokens_total",
	"cache_lookup_hit_tokens_total",
	"cache_l1_evicted_chunks_total",
}

func llmRateWindow() time.Duration {
	sec := options.HostOptions.LLMMetricsRateWindowSeconds
	if sec < 0 {
		return llmDefaultRateWindow
	}
	if sec == 0 {
		return 0
	}
	return time.Duration(sec) * time.Second
}

func captureLLMRateSample(at time.Time, fields map[string]float64) llmRateSample {
	vals := make(map[string]float64, len(llmRateCounterKeys))
	for _, k := range llmRateCounterKeys {
		if v, ok := fields[k]; ok {
			vals[k] = v
		}
	}
	return llmRateSample{At: at, Vals: vals}
}

// pruneLLMRateHistory drops samples older than the window, but keeps one sample
// at or before the cutoff so the left edge of the rate span is stable.
func pruneLLMRateHistory(hist []llmRateSample, now time.Time, window time.Duration) []llmRateSample {
	if len(hist) == 0 {
		return hist
	}
	if window <= 0 {
		if len(hist) <= 1 {
			return hist
		}
		return hist[len(hist)-1:]
	}
	cutoff := now.Add(-window)
	i := 0
	for i < len(hist) && hist[i].At.Before(cutoff) {
		i++
	}
	if i > 0 {
		i--
	}
	if i == 0 {
		return hist
	}
	out := make([]llmRateSample, len(hist)-i)
	copy(out, hist[i:])
	return out
}

// pickLLMRateBaseline returns the left-edge sample for rate(counter[window]).
func pickLLMRateBaseline(hist []llmRateSample) (llmRateSample, bool) {
	if len(hist) == 0 {
		return llmRateSample{}, false
	}
	return hist[0], true
}

// llmEngineMetricAliases maps backend-native Prometheus family names to the
// normalized llm_engine field names. Family names are stored without the
// "_total" suffix; lookups retry with the suffix stripped, because the Go text
// parser keeps whatever name the exposition uses while vLLM/SGLang name
// counters with "_total".
var llmEngineMetricAliases = map[string]map[string]string{
	string(llmapi.LLM_CONTAINER_VLLM): {
		"vllm:num_requests_running":                  "requests_running",
		"vllm:num_requests_waiting":                  "requests_waiting",
		"vllm:kv_cache_usage_perc":                   "kv_cache_usage",
		"vllm:gpu_cache_usage_perc":                  "kv_cache_usage",
		"vllm:prefix_cache_hit_rate":                 "prefix_cache_hit_rate",
		"vllm:prefix_cache_hits":                     "prefix_cache_hits_total",
		"vllm:prefix_cache_queries":                  "prefix_cache_queries_total",
		"vllm:external_prefix_cache_hits":            "external_prefix_cache_hits_total",
		"vllm:external_prefix_cache_queries":         "external_prefix_cache_queries_total",
		"vllm:prompt_tokens":                         "prompt_tokens_total",
		"vllm:generation_tokens":                     "generation_tokens_total",
		"vllm:request_success":                       "request_success_total",
		"vllm:time_to_first_token_seconds":           "ttft_seconds",
		"vllm:request_time_per_output_token_seconds": "tpot_seconds",
		"vllm:time_per_output_token_seconds":         "tpot_seconds",
		"vllm:e2e_request_latency_seconds":           "e2e_seconds",
		"vllm:inter_token_latency_seconds":           "itl_seconds",
		"vllm:request_queue_time_seconds":            "queue_seconds",
		"vllm:request_prefill_time_seconds":          "prefill_seconds",
		"vllm:request_decode_time_seconds":           "decode_seconds",
		// vLLM Omni (image/audio multimodal) uses the vllm_omni: prefix and
		// different suffixes (_s vs _seconds; requests_success plural).
		"vllm_omni:num_requests_running":  "requests_running",
		"vllm_omni:num_requests_waiting":  "requests_waiting",
		"vllm_omni:prompt_tokens":         "prompt_tokens_total",
		"vllm_omni:generation_tokens":     "generation_tokens_total",
		"vllm_omni:requests_success":      "request_success_total",
		"vllm_omni:requests_failed":       "request_failed_total",
		"vllm_omni:e2e_request_latency_s": "e2e_seconds",
		"vllm_omni:request_queue_wait_s":  "queue_seconds",
		"vllm_omni:image_ttfp_s":          "ttft_seconds",
		"vllm_omni:image_count":           "image_count_total",
		"vllm_omni:peak_memory_mb":        "peak_memory_mb",
	},
	string(llmapi.LLM_CONTAINER_SGLANG): {
		"sglang:num_running_reqs":                      "requests_running",
		"sglang:num_queue_reqs":                        "requests_waiting",
		"sglang:token_usage":                           "kv_cache_usage",
		"sglang:cache_hit_rate":                        "prefix_cache_hit_rate",
		"sglang:prompt_tokens":                         "prompt_tokens_total",
		"sglang:generation_tokens":                     "generation_tokens_total",
		"sglang:time_to_first_token_seconds":           "ttft_seconds",
		"sglang:request_time_per_output_token_seconds": "tpot_seconds",
		"sglang:e2e_request_latency_seconds":           "e2e_seconds",
		"sglang:inter_token_latency_seconds":           "itl_seconds",
		"sglang:queue_time_seconds":                    "queue_seconds",
	},
	// LMCache MP server exposition (see gpustack assets/cache-providers.yaml).
	// Counter family names are matched with and without the _total suffix by
	// the parser, so aliases omit it.
	string(llmapi.LLM_CONTAINER_LMCACHE): {
		"lmcache_mp_lookup_requested_tokens":              "cache_lookup_requested_tokens_total",
		"lmcache_mp_lookup_hit_tokens":                    "cache_lookup_hit_tokens_total",
		"lmcache_mp_l1_evicted_chunks":                    "cache_l1_evicted_chunks_total",
		"lmcache_mp_l1_memory_usage_bytes":                "cache_l1_usage_bytes",
		"lmcache_mp_l1_usage_ratio":                       "cache_l1_usage_ratio",
		"lmcache_mp_l2_usage_bytes":                       "cache_l2_usage_bytes",
		"lmcache_mp_l0_l1_store_throughput_GB_per_second": "cache_l0_l1_store_throughput_gb_per_second",
		"lmcache_mp_l0_l1_load_throughput_GB_per_second":  "cache_l0_l1_load_throughput_gb_per_second",
		"lmcache_mp_l2_store_throughput_GB_per_second":    "cache_l2_store_throughput_gb_per_second",
		"lmcache_mp_l2_load_throughput_GB_per_second":     "cache_l2_load_throughput_gb_per_second",
	},
}

// llmCacheHistogramKeys are the throughput histograms of lmcache; only their
// per-window average is written to telegraf.
var llmCacheHistogramKeys = []string{
	"cache_l0_l1_store_throughput_gb_per_second",
	"cache_l0_l1_load_throughput_gb_per_second",
	"cache_l2_store_throughput_gb_per_second",
	"cache_l2_load_throughput_gb_per_second",
}

// llmEngineHistogramKeys are normalized keys whose value is derived from a
// Prometheus histogram (sum/count). Their per-sample "_sum"/"_count" outputs
// feed the rate/average derivations.
var llmEngineHistogramKeys = []string{
	"ttft_seconds",
	"tpot_seconds",
	"e2e_seconds",
	"itl_seconds",
	"queue_seconds",
	"prefill_seconds",
	"decode_seconds",
}

// llmEngineRatioGaugeFields are gauges whose multi-series values must be
// averaged (engine ratios in [0, 1], then scaled to percent), not summed.
var llmEngineRatioGaugeFields = map[string]struct{}{
	"kv_cache_usage":        {},
	"prefix_cache_hit_rate": {},
	"cache_l1_usage_ratio":  {},
}

type llmEngineScrapeResult struct {
	Fields     map[string]float64
	Histograms map[string]llmHistVector
	DurationMs float64
	Err        error
}

// parseLLMMetricsText parses one Prometheus text exposition of an inference
// engine and returns normalized field values plus cumulative histogram vectors
// used to derive p50/p95/p99 (vectors themselves are not written to telegraf).
//
// When a family has multiple labeled series (e.g. request_success_total split
// by finished_reason), counters and histograms are summed across series.
// Additive gauges (queue depth) are also summed; ratio gauges such as
// kv_cache_usage are averaged then scaled to percent (0-100).
func parseLLMMetricsText(backend string, body io.Reader) (map[string]float64, map[string]llmHistVector, error) {
	aliases, ok := llmEngineMetricAliases[strings.ToLower(strings.TrimSpace(backend))]
	if !ok {
		return nil, nil, errors.Errorf("unsupported llm metrics backend %q", backend)
	}
	parser := expfmt.TextParser{}
	families, err := parser.TextToMetricFamilies(body)
	if err != nil {
		return nil, nil, errors.Wrap(err, "parse prometheus text")
	}

	out := make(map[string]float64)
	histograms := make(map[string]llmHistVector)
	keys := make([]string, 0, len(families))
	for name := range families {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		field, ok := aliases[name]
		if !ok {
			field, ok = aliases[strings.TrimSuffix(name, "_total")]
		}
		if !ok {
			continue
		}
		family := families[name]
		if family == nil || len(family.Metric) == 0 {
			continue
		}
		switch family.GetType() {
		case io_prometheus_client.MetricType_GAUGE, io_prometheus_client.MetricType_UNTYPED:
			sum, count := 0.0, 0
			for _, sample := range family.Metric {
				if sample == nil {
					continue
				}
				var val float64
				switch {
				case sample.Gauge != nil:
					val = sample.Gauge.GetValue()
				case sample.Untyped != nil:
					val = sample.Untyped.GetValue()
				default:
					continue
				}
				sum += val
				count++
			}
			if count == 0 {
				continue
			}
			if _, isRatio := llmEngineRatioGaugeFields[field]; isRatio {
				out[field] = sum / float64(count)
			} else {
				out[field] = sum
			}
			// Engine gauges are ratios in [0, 1]; store as percent (0-100).
			if field == "prefix_cache_hit_rate" || field == "kv_cache_usage" || field == "cache_l1_usage_ratio" {
				out[field] = out[field] * 100
			}
		case io_prometheus_client.MetricType_COUNTER:
			sum := 0.0
			found := false
			for _, sample := range family.Metric {
				if sample == nil || sample.Counter == nil {
					continue
				}
				sum += sample.Counter.GetValue()
				found = true
			}
			if found {
				out[field] = sum
			}
		case io_prometheus_client.MetricType_HISTOGRAM:
			sum, count := 0.0, 0.0
			found := false
			vectors := make([]llmHistVector, 0, len(family.Metric))
			for _, sample := range family.Metric {
				if sample == nil || sample.Histogram == nil {
					continue
				}
				sampleSum := sample.Histogram.GetSampleSum()
				sampleCount := float64(sample.Histogram.GetSampleCount())
				// vLLM Omni multi-stage expositions have been observed to emit
				// negative sums or multi-day per-request averages on follower
				// stages; those corrupt the cross-stage aggregate.
				if sampleSum < 0 || math.IsNaN(sampleSum) || math.IsInf(sampleSum, 0) {
					continue
				}
				if sampleCount > 0 && sampleSum/sampleCount > llmHistMaxAvgSeconds {
					continue
				}
				sum += sampleSum
				count += sampleCount
				found = true
				buckets := sample.Histogram.GetBucket()
				if len(buckets) == 0 {
					continue
				}
				les := make([]float64, 0, len(buckets)+1)
				counts := make([]float64, 0, len(buckets)+1)
				for _, b := range buckets {
					if b == nil {
						continue
					}
					les = append(les, b.GetUpperBound())
					counts = append(counts, float64(b.GetCumulativeCount()))
				}
				// Prometheus client_model may omit an explicit +Inf bucket when
				// sample_count already covers it; ensure the vector ends in +Inf.
				if len(les) == 0 || !math.IsInf(les[len(les)-1], 1) {
					les = append(les, math.Inf(1))
					counts = append(counts, sampleCount)
				}
				vectors = append(vectors, llmHistVector{Les: les, Counts: counts})
			}
			if found {
				out[field+"_sum"] = sum
				out[field+"_count"] = count
			}
			if merged, ok := mergeHistogramBuckets(vectors); ok {
				histograms[field] = merged
			}
		}
	}
	return out, histograms, nil
}

// deriveLLMEngineGauges turns raw counters into rates and histogram averages.
// It returns only the derived fields, so the stored series keep the raw
// counters for later re-aggregation.
//
// Token/request rates use ratePrev/rateElapsed (default 75s sliding window).
// Histogram averages still use the adjacent scrape (prev/elapsed). When the
// engine is idle between scrapes (delta count == 0) but cumulative samples
// exist, fall back to the lifetime mean so dashboards still show TTFT/E2E/etc.
func deriveLLMEngineGauges(prev, cur map[string]float64, elapsedSeconds float64, ratePrev map[string]float64, rateElapsedSeconds float64) map[string]float64 {
	out := make(map[string]float64)
	if len(cur) == 0 {
		return out
	}
	counterDelta := func(base map[string]float64, baseElapsed float64, key string) (float64, bool) {
		if len(base) == 0 || baseElapsed <= 0 {
			return 0, false
		}
		curVal, ok := cur[key]
		if !ok {
			return 0, false
		}
		prevVal, ok := base[key]
		if !ok || curVal < prevVal {
			// Counter reset (engine restart) or first sample: no rate.
			return 0, false
		}
		return curVal - prevVal, true
	}
	delta := func(key string) (float64, bool) {
		return counterDelta(prev, elapsedSeconds, key)
	}
	rateBase := ratePrev
	rateElapsed := rateElapsedSeconds
	if len(rateBase) == 0 || rateElapsed <= 0 {
		rateBase = prev
		rateElapsed = elapsedSeconds
	}
	if len(rateBase) > 0 && rateElapsed > 0 {
		for _, pair := range []struct{ counter, rate string }{
			{"prompt_tokens_total", "prompt_tokens_per_second"},
			{"generation_tokens_total", "generation_tokens_per_second"},
			{"request_success_total", "request_success_per_second"},
			{"request_failed_total", "request_failed_per_second"},
			{"image_count_total", "image_count_per_second"},
		} {
			if d, ok := counterDelta(rateBase, rateElapsed, pair.counter); ok {
				out[pair.rate] = d / rateElapsed
			}
		}
		// Newer vLLM builds expose hits/queries counters instead of a hit-rate gauge.
		// Store as percent (0-100), same as the native gauge path above.
		if _, hasRate := cur["prefix_cache_hit_rate"]; !hasRate {
			if dHits, okHits := counterDelta(rateBase, rateElapsed, "prefix_cache_hits_total"); okHits {
				if dQueries, okQueries := counterDelta(rateBase, rateElapsed, "prefix_cache_queries_total"); okQueries && dQueries > 0 {
					out["prefix_cache_hit_rate"] = (dHits / dQueries) * 100
				} else if okQueries && dQueries == 0 {
					out["prefix_cache_hit_rate"] = 0
				}
			}
		}
		// Engine-side external KV cache (shared LMCache) hit accounting.
		if dHits, okHits := counterDelta(rateBase, rateElapsed, "external_prefix_cache_hits_total"); okHits {
			if dQueries, okQueries := counterDelta(rateBase, rateElapsed, "external_prefix_cache_queries_total"); okQueries {
				if dQueries > 0 {
					out["external_prefix_cache_hit_rate"] = (dHits / dQueries) * 100
				} else {
					out["external_prefix_cache_hit_rate"] = 0
				}
			}
		}
		// LMCache MP server lookup throughput and hit rate (percent 0-100).
		if _, ok := cur["cache_lookup_requested_tokens_total"]; ok {
			if dReq, okReq := counterDelta(rateBase, rateElapsed, "cache_lookup_requested_tokens_total"); okReq {
				out["cache_lookup_requested_tokens_per_second"] = dReq / rateElapsed
				if dHit, okHit := counterDelta(rateBase, rateElapsed, "cache_lookup_hit_tokens_total"); okHit {
					out["cache_lookup_hit_tokens_per_second"] = dHit / rateElapsed
					if dReq > 0 {
						out["cache_hit_rate"] = (dHit / dReq) * 100
					} else {
						out["cache_hit_rate"] = 0
					}
				}
			}
		}
		if _, ok := cur["cache_l1_evicted_chunks_total"]; ok {
			if d, ok := counterDelta(rateBase, rateElapsed, "cache_l1_evicted_chunks_total"); ok {
				out["cache_l1_evicted_chunks_per_second"] = d / rateElapsed
			}
		}
	}
	histogramKeys := make([]string, 0, len(llmEngineHistogramKeys)+len(llmCacheHistogramKeys))
	histogramKeys = append(histogramKeys, llmEngineHistogramKeys...)
	histogramKeys = append(histogramKeys, llmCacheHistogramKeys...)
	for _, key := range histogramKeys {
		dSum, okSum := delta(key + "_sum")
		dCount, okCount := delta(key + "_count")
		if okSum && okCount && dCount > 0 {
			avg := dSum / dCount
			if avg >= 0 && avg <= llmHistMaxAvgSeconds {
				out[key+"_avg"] = avg
				continue
			}
		}
		// Idle / first-sample fallback: lifetime mean from cumulative histogram.
		if curCount, ok := cur[key+"_count"]; ok && curCount > 0 {
			if curSum, okSum := cur[key+"_sum"]; okSum {
				avg := curSum / curCount
				if avg >= 0 && avg <= llmHistMaxAvgSeconds {
					out[key+"_avg"] = avg
					continue
				}
			}
		}
	}
	return out
}

// llmMetricsTarget reads the metrics target the llm service injected into the
// pod's guest metadata. Returns nil when the pod is not an llm pod.
func (m *SGuestMonitor) llmMetricsTarget() *llmapi.LLMMetricsTarget {
	if m == nil || m.instance == nil {
		return nil
	}
	desc := m.instance.GetDesc()
	if desc == nil || len(desc.Metadata) == 0 {
		return nil
	}
	raw := desc.Metadata[llmapi.LLMPodMetadataMetrics]
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	target, err := llmapi.DecodeLLMMetricsTarget(raw)
	if err != nil {
		log.Warningf("llm metrics: decode target of pod %s(%s): %v", m.Name, m.Id, err)
		return nil
	}
	return target
}

// scrapeLLMEngineMetrics fetches the engine's /metrics endpoint through the pod
// network namespace. The dialer must be created for the pod, because
// http.Transport dials on its own goroutine.
func scrapeLLMEngineMetrics(dialer func(ctx context.Context, network, addr string) (net.Conn, error), backend string, port int, path string, timeout time.Duration) llmEngineScrapeResult {
	if port <= 0 {
		port = llmapi.DefaultLLMMetricsPort(backend)
	}
	if port <= 0 {
		return llmEngineScrapeResult{Err: errors.Errorf("no metrics port for backend %q", backend)}
	}
	if strings.TrimSpace(path) == "" {
		path = llmapi.DefaultLLMMetricsPath
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:       dialer,
			DisableKeepAlives: true,
			Proxy:             nil,
		},
	}
	url := fmt.Sprintf("http://127.0.0.1:%d%s", port, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return llmEngineScrapeResult{Err: errors.Wrap(err, "new request")}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return llmEngineScrapeResult{Err: errors.Wrapf(err, "GET %s", url)}
	}
	defer resp.Body.Close()
	elapsed := time.Since(start)
	if resp.StatusCode != http.StatusOK {
		return llmEngineScrapeResult{
			DurationMs: float64(elapsed.Milliseconds()),
			Err:        errors.Errorf("GET %s returned %d", url, resp.StatusCode),
		}
	}
	fields, histograms, err := parseLLMMetricsText(backend, io.LimitReader(resp.Body, llmMetricsBodyLimit))
	if err != nil {
		return llmEngineScrapeResult{DurationMs: float64(elapsed.Milliseconds()), Err: err}
	}
	return llmEngineScrapeResult{
		Fields:     fields,
		Histograms: histograms,
		DurationMs: float64(elapsed.Milliseconds()),
	}
}

// refreshLLMTargets refreshes the per-pod metrics target map from the current
// guest set. Engine scrapes run on an independent ticker and only read this map.
func (s *SGuestMonitorCollector) refreshLLMTargets(gms map[string]*SGuestMonitor) {
	targets := make(map[string]*llmapi.LLMMetricsTarget)
	for id, gm := range gms {
		// Followers still report llm_resource, so keep every target that has
		// pod stats; only the engine scrape loop filters by Scrape.
		if !gm.HasPodMetrics() {
			continue
		}
		target := gm.llmMetricsTarget()
		if target == nil {
			continue
		}
		targets[id] = target
	}
	s.llmMu.Lock()
	s.llmTargets = targets
	if !options.HostOptions.EnableLLMMetricsScrape || !options.HostOptions.EnableTelegraf {
		s.llmEngines = nil
		s.prevLLMEngine = nil
		s.prevLLMEngineAt = nil
		s.prevLLMEngineHist = nil
		s.llmRateHistory = nil
	}
	s.llmMu.Unlock()
}

func (s *SGuestMonitorCollector) startLLMEngineScrapeLoop() {
	s.llmMu.Lock()
	if s.llmScrapeStop != nil {
		s.llmMu.Unlock()
		return
	}
	s.llmScrapeStop = make(chan struct{})
	stop := s.llmScrapeStop
	s.llmMu.Unlock()

	go func() {
		interval := time.Duration(options.HostOptions.LLMMetricsScrapeIntervalSeconds) * time.Second
		if interval <= 0 {
			interval = 15 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// First scrape immediately so the next guest report cycle already has data.
		s.scrapeLLMEngineMetricsOnce()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				s.scrapeLLMEngineMetricsOnce()
			}
		}
	}()
}

func (s *SGuestMonitorCollector) stopLLMEngineScrapeLoop() {
	s.llmMu.Lock()
	stop := s.llmScrapeStop
	s.llmScrapeStop = nil
	s.llmMu.Unlock()
	if stop != nil {
		close(stop)
	}
}

// scrapeLLMEngineMetricsOnce scrapes every llm pod that asks for it and
// refreshes the per-pod engine samples. Failures are recorded (not fatal) so
// the llm_scrape series still reports the outage. Runs off the guest report
// loop so a slow /metrics cannot stall pod_* collection.
func (s *SGuestMonitorCollector) scrapeLLMEngineMetricsOnce() {
	if !options.HostOptions.EnableLLMMetricsScrape || !options.HostOptions.EnableTelegraf {
		return
	}

	s.llmMu.RLock()
	targets := make(map[string]*llmapi.LLMMetricsTarget, len(s.llmTargets))
	for id, target := range s.llmTargets {
		if target == nil || !target.Scrape {
			continue
		}
		cp := *target
		targets[id] = &cp
	}
	s.llmMu.RUnlock()
	if len(targets) == 0 {
		return
	}

	timeout := time.Duration(options.HostOptions.LLMMetricsScrapeTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	limit := options.HostOptions.LLMMetricsScrapeMaxConcurrent
	if limit <= 0 {
		limit = 8
	}

	engines := make(map[string]*llmEngineScrapeResult, len(targets))
	var wg sync.WaitGroup
	sem := make(chan struct{}, limit)
	var mu sync.Mutex
	for id, target := range targets {
		wg.Add(1)
		go func(id string, target *llmapi.LLMMetricsTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// Resolving the netns path hits the CRI, so keep it inside the
			// worker instead of serializing every pod in the collect loop.
			dialer, err := guestman.GetGuestManager().PodNetNSDialer(id)
			var res llmEngineScrapeResult
			if err != nil {
				res = llmEngineScrapeResult{Err: errors.Wrap(err, "pod netns dialer")}
			} else {
				res = scrapeLLMEngineMetrics(dialer, target.Backend, target.MetricsPort, target.MetricsPath, timeout)
			}
			if res.Err != nil {
				log.Warningf("llm metrics: scrape pod %s(%s) %s: %v", target.LLMName, id, target.Backend, res.Err)
			}
			mu.Lock()
			engines[id] = &res
			mu.Unlock()
		}(id, target)
	}
	wg.Wait()

	s.llmMu.Lock()
	defer s.llmMu.Unlock()
	prev := s.prevLLMEngine
	if prev == nil {
		prev = make(map[string]map[string]float64)
	}
	prevHist := s.prevLLMEngineHist
	if prevHist == nil {
		prevHist = make(map[string]map[string]llmHistVector)
	}
	if s.prevLLMEngineAt == nil {
		s.prevLLMEngineAt = make(map[string]time.Time)
	}
	if s.llmRateHistory == nil {
		s.llmRateHistory = make(map[string][]llmRateSample)
	}
	now := time.Now()
	rateWindow := llmRateWindow()
	next := make(map[string]map[string]float64, len(engines))
	nextHist := make(map[string]map[string]llmHistVector, len(engines))
	for id, res := range engines {
		if res == nil || res.Err != nil || len(res.Fields) == 0 {
			// Keep the last good sample so a single failed scrape does not wipe
			// the counters needed to derive rates on the next cycle.
			if last, ok := prev[id]; ok {
				next[id] = last
			}
			if lastHist, ok := prevHist[id]; ok {
				nextHist[id] = lastHist
			}
			continue
		}
		elapsed := float64(0)
		if t, ok := s.prevLLMEngineAt[id]; ok {
			elapsed = now.Sub(t).Seconds()
		}
		hist := pruneLLMRateHistory(s.llmRateHistory[id], now, rateWindow)
		ratePrev := map[string]float64(nil)
		rateElapsed := float64(0)
		if baseline, ok := pickLLMRateBaseline(hist); ok {
			ratePrev = baseline.Vals
			rateElapsed = now.Sub(baseline.At).Seconds()
		}
		if derived := deriveLLMEngineGauges(prev[id], res.Fields, elapsed, ratePrev, rateElapsed); len(derived) > 0 {
			for k, v := range derived {
				res.Fields[k] = v
			}
		}
		if quantiles := deriveLLMHistogramQuantiles(prevHist[id], res.Histograms); len(quantiles) > 0 {
			for k, v := range quantiles {
				res.Fields[k] = v
			}
		}
		next[id] = res.Fields
		if len(res.Histograms) > 0 {
			nextHist[id] = res.Histograms
		}
		s.prevLLMEngineAt[id] = now
		// Append current counters after deriving so this sample becomes the
		// next cycle's history without being its own baseline.
		hist = append(hist, captureLLMRateSample(now, res.Fields))
		s.llmRateHistory[id] = pruneLLMRateHistory(hist, now, rateWindow)
	}
	// Drop history of pods that no longer ask for scraping (deleted, or turned
	// into a follower by a re-plan).
	for id := range s.prevLLMEngineAt {
		if _, keep := next[id]; !keep {
			delete(s.prevLLMEngineAt, id)
			delete(s.llmRateHistory, id)
		}
	}
	s.prevLLMEngine = next
	s.prevLLMEngineHist = nextHist
	s.llmEngines = engines
}

// llmResourceFields aggregates the pod's CPU/memory/GPU samples into the fields
// of the llm_resource series.
func llmResourceFields(pm *PodMetrics) map[string]interface{} {
	fields := make(map[string]interface{})
	if pm == nil {
		return fields
	}
	if pm.PodCpu != nil {
		fields["cpu_usage_seconds_total"] = pm.PodCpu.CpuUsageSecondsTotal
		if pm.PodCpu.CpuUsageRate != nil {
			fields["cpu_usage_rate"] = *pm.PodCpu.CpuUsageRate
		}
	}
	if pm.PodMemory != nil {
		fields["mem_usage_rate"] = pm.PodMemory.MemoryUsageRate
		fields["mem_usage_bytes"] = pm.PodMemory.MemoryUsageBytes
		fields["mem_working_set_bytes"] = pm.PodMemory.MemoryWorkingSetBytes
	}
	for _, vol := range pm.PodVolumes {
		if vol == nil {
			continue
		}
		fields["volume_used_percent"] = vol.UsedPercent
		break
	}

	// Idle GPUs with a real util reading must contribute 0 to the mean.
	// Vendors that do not expose core util pass hasUtil=false so they do not
	// dilute the average; mem util still always includes every card (zeros ok).
	gpuCount, utilCount, memUsed, memTotal, memUtilSum, gpuUtilSum := 0, 0, 0.0, 0.0, 0.0, 0.0
	addGpu := func(mem, total, memUtil, util float64, hasUtil bool) {
		gpuCount++
		memUsed += mem
		memTotal += total
		memUtilSum += memUtil
		if hasUtil {
			gpuUtilSum += util
			utilCount++
		}
	}
	for _, g := range pm.PodNvidiaGpu {
		if g == nil {
			continue
		}
		addGpu(float64(g.Mem), float64(g.MemTotal), g.MemUtil, g.GpuUtil, true)
	}
	for _, g := range pm.PodAmdGpu {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, 0, false)
	}
	for _, g := range pm.PodMthreadsGpu {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, g.GpuUtil, true)
	}
	for _, g := range pm.PodIluvatarGpu {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, g.SmUtil, true)
	}
	for _, g := range pm.PodAscendGPU {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, 0, false)
	}
	for _, g := range pm.PodKunlunxinGPU {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, 0, false)
	}
	for _, g := range pm.PodVastaitechGpu {
		if g == nil {
			continue
		}
		addGpu(g.Mem, 0, g.MemUtil, g.Gfx, true)
	}
	if gpuCount > 0 {
		// Keep every field float64 so telegraf never sees a conflicting
		// integer/float type for the same field.
		fields["gpu_count"] = float64(gpuCount)
		fields["gpu_mem_used_mb"] = memUsed
		if memTotal > 0 {
			fields["gpu_mem_total_mb"] = memTotal
		}
		fields["gpu_mem_util"] = memUtilSum / float64(gpuCount)
		if utilCount > 0 {
			fields["gpu_util"] = gpuUtilSum / float64(utilCount)
		}
	}
	return fields
}

// llmTelegrafTags returns the tag set shared by all llm_* series of one pod.
func llmTelegrafTags(guestId string, target *llmapi.LLMMetricsTarget, hostId string) map[string]string {
	tags := map[string]string{
		"llm_id":   target.LLMId,
		"llm_name": target.LLMName,
		"pod_id":   guestId,
		"res_type": "llm",
	}
	if target.DeploymentId != "" {
		tags["llm_deployment_id"] = target.DeploymentId
	}
	if target.DeploymentName != "" {
		tags["llm_deployment_name"] = target.DeploymentName
	}
	if target.CacheServiceId != "" {
		tags["llm_cache_service_id"] = target.CacheServiceId
	}
	if target.CacheServiceName != "" {
		tags["llm_cache_service_name"] = target.CacheServiceName
	}
	if target.CacheRole != "" {
		tags["llm_cache_role"] = target.CacheRole
	}
	if target.Backend != "" {
		tags["llm_backend"] = target.Backend
	}
	if target.Role != "" {
		tags["llm_role"] = target.Role
	}
	if target.Model != "" {
		tags["llm_model"] = target.Model
	}
	if target.DistGroup > 0 || target.Role != "" {
		tags["llm_group"] = fmt.Sprintf("%d", target.DistGroup)
		tags["llm_rank"] = fmt.Sprintf("%d", target.DistRank)
	}
	if hostId != "" {
		tags["host_id"] = hostId
	}
	return tags
}

func llmTagString(tags map[string]string) string {
	pairs := make([]string, 0, len(tags))
	for k, v := range tags {
		if v == "" {
			continue
		}
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, escapeLLMTagValue(v)))
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

// escapeLLMTagValue escapes the characters Influx line protocol treats
// specially. Existing pod_* tags only replace spaces; llm names can also carry
// commas and equals signs.
func escapeLLMTagValue(v string) string {
	r := strings.NewReplacer("\\", "\\\\", ",", "\\,", "=", "\\=", " ", "\\ ")
	return r.Replace(strings.TrimSpace(v))
}

func (s *SGuestMonitorCollector) toLLMTelegrafData(guestId string, report *GuestMetrics, hostId string) []string {
	s.llmMu.RLock()
	target, ok := s.llmTargets[guestId]
	var engine *llmEngineScrapeResult
	if ok && target != nil {
		if e, found := s.llmEngines[guestId]; found {
			engine = e
		}
		// Copy target fields we need so we can unlock before formatting.
		targetCopy := *target
		target = &targetCopy
	}
	s.llmMu.RUnlock()
	if !ok || target == nil || report == nil {
		return nil
	}
	tagStr := llmTagString(llmTelegrafTags(guestId, target, hostId))
	if tagStr == "" {
		return nil
	}
	ret := make([]string, 0, 3)
	if fields := llmResourceFields(report.PodMetrics); len(fields) > 0 {
		ret = append(ret, fmt.Sprintf("%s,%s %s", llmResourceMeasurement, tagStr, report.mapToStatStr(fields)))
	}
	if engine != nil {
		status := llmapi.LLMMetricsScrapeStatusFailure
		fields := make(map[string]interface{}, len(engine.Fields))
		for k, v := range engine.Fields {
			fields[k] = v
		}
		if engine.Err == nil && len(engine.Fields) > 0 {
			status = llmapi.LLMMetricsScrapeStatusSuccess
			measurement := llmEngineMeasurement
			if strings.EqualFold(strings.TrimSpace(target.Backend), string(llmapi.LLM_CONTAINER_LMCACHE)) {
				measurement = llmCacheMeasurement
			}
			ret = append(ret, fmt.Sprintf("%s,%s %s", measurement, tagStr, report.mapToStatStr(fields)))
		}
		ret = append(ret, fmt.Sprintf("%s,%s %s", llmScrapeMeasurement, tagStr,
			report.mapToStatStr(map[string]interface{}{
				"status":       float64(status),
				"series_count": float64(len(engine.Fields)),
				"duration_ms":  engine.DurationMs,
			})))
	}
	return ret
}
