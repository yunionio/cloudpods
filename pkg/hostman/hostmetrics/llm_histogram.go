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
	"sort"
)

// llmHistVector is one cumulative Prometheus histogram (les ascending, last +Inf).
type llmHistVector struct {
	Les    []float64
	Counts []float64
}

var llmEngineQuantiles = []struct {
	q   float64
	suf string
}{
	{0.5, "_p50"},
	{0.95, "_p95"},
	{0.99, "_p99"},
}

// mergeHistogramBuckets sums cumulative bucket counts across labeled series
// that share the same upper bounds. Divergent bucket shapes are skipped.
func mergeHistogramBuckets(vectors []llmHistVector) (llmHistVector, bool) {
	if len(vectors) == 0 {
		return llmHistVector{}, false
	}
	base := vectors[0]
	if len(base.Les) == 0 || len(base.Les) != len(base.Counts) {
		return llmHistVector{}, false
	}
	if !math.IsInf(base.Les[len(base.Les)-1], 1) {
		return llmHistVector{}, false
	}
	out := llmHistVector{
		Les:    append([]float64(nil), base.Les...),
		Counts: append([]float64(nil), base.Counts...),
	}
	for _, v := range vectors[1:] {
		if len(v.Les) != len(out.Les) || len(v.Counts) != len(out.Counts) {
			continue
		}
		same := true
		for i := range out.Les {
			if v.Les[i] != out.Les[i] {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		for i := range out.Counts {
			out.Counts[i] += v.Counts[i]
		}
	}
	return out, true
}

// deriveLLMHistogramQuantiles folds adjacent cumulative bucket vectors into
// p50/p95/p99 gauges (Prometheus histogram_quantile interpolation on the
// delta). Raw buckets are not written to telegraf.
func deriveLLMHistogramQuantiles(prev, cur map[string]llmHistVector) map[string]float64 {
	out := make(map[string]float64)
	if len(cur) == 0 {
		return out
	}
	emit := func(key string, les, counts []float64) {
		ensureMonotonicCounts(counts)
		total := counts[len(counts)-1]
		if total <= 0 {
			return
		}
		for _, item := range llmEngineQuantiles {
			v := histogramQuantile(item.q, les, counts)
			if math.IsNaN(v) {
				continue
			}
			out[key+item.suf] = v
		}
	}
	for key, curVec := range cur {
		if len(curVec.Les) == 0 || len(curVec.Counts) == 0 {
			continue
		}
		prevVec, ok := prev[key]
		if ok && len(prevVec.Les) == len(curVec.Les) && len(prevVec.Counts) == len(curVec.Counts) {
			fresh := false
			deltas := make([]float64, len(curVec.Les))
			for i := range curVec.Les {
				if prevVec.Les[i] != curVec.Les[i] {
					fresh = true
					break
				}
				d := curVec.Counts[i] - prevVec.Counts[i]
				if d < 0 {
					fresh = true
					break
				}
				deltas[i] = d
			}
			if !fresh && deltas[len(deltas)-1] > 0 {
				emit(key, curVec.Les, deltas)
				continue
			}
		}
		// Idle / first-sample / reset fallback: lifetime quantiles on cumulative buckets.
		cum := append([]float64(nil), curVec.Counts...)
		if cum[len(cum)-1] > 0 {
			emit(key, curVec.Les, cum)
			continue
		}
	}
	return out
}

func ensureMonotonicCounts(counts []float64) {
	max := math.Inf(-1)
	for i := range counts {
		switch {
		case counts[i] > max:
			max = counts[i]
		case counts[i] < max:
			counts[i] = max
		}
	}
}

// histogramQuantile is Prometheus' bucketQuantile: linear interpolation within
// the bucket that contains rank q*total; a rank in +Inf resolves to the last
// finite upper bound.
func histogramQuantile(q float64, les, counts []float64) float64 {
	n := len(les)
	if n < 2 {
		return math.NaN()
	}
	total := counts[n-1]
	if total <= 0 {
		return math.NaN()
	}
	rank := q * total
	idx := sort.Search(n-1, func(i int) bool { return counts[i] >= rank })
	if idx == n-1 {
		return les[n-2]
	}
	bucketEnd := les[idx]
	count := counts[idx]
	var bucketStart float64
	if idx > 0 {
		bucketStart = les[idx-1]
		count -= counts[idx-1]
		rank -= counts[idx-1]
	}
	if count <= 0 {
		return bucketEnd
	}
	return bucketStart + (bucketEnd-bucketStart)*(rank/count)
}
