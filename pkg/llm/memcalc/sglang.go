package memcalc

import (
	"math"
	"strings"

	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

type sglangCalculator struct{}

func init() { Register(&sglangCalculator{}) }

func (c *sglangCalculator) Engine() string              { return string(api.LLM_CONTAINER_SGLANG) }
func (c *sglangCalculator) DefaultUtilization() float64 { return 0.88 }

func sglangGraphDefaults(gpuMemoryMB int64, tp int64) (int64, int64) {
	if gpuMemoryMB <= 0 {
		return 4096, 160
	}
	switch {
	case gpuMemoryMB < 20*1024:
		return 2048, 8
	case gpuMemoryMB < 35*1024:
		if tp < 4 {
			return 2048, 24
		}
		return 2048, 80
	case gpuMemoryMB < 60*1024:
		if tp < 4 {
			return 4096, 32
		}
		return 4096, 160
	case gpuMemoryMB < 90*1024:
		if tp < 4 {
			return 8192, 256
		}
		return 8192, 512
	case gpuMemoryMB < 160*1024:
		if tp < 4 {
			return 8192, 256
		}
		return 8192, 512
	default:
		return 16384, 512
	}
}

// sglangReservedMemMB derives SGLang's non-model reservation from the memory
// thresholds used by SGLang's own mem_fraction_static calculation.
func sglangReservedMemMB(in Input, gpuMemoryMB int64, tensorParallelSize int) int64 {
	tp := int64(normalizeTP(tensorParallelSize))
	pp := int64(1)
	if val, ok := paramInt(in, "pp-size", "pipeline-parallel-size"); ok && val > 0 {
		pp = val
	}
	chunkedPrefill, cudaGraphMaxBS := sglangGraphDefaults(gpuMemoryMB, tp)
	if val, ok := paramInt(in, "chunked-prefill-size"); ok && val >= 0 {
		chunkedPrefill = val
	}
	if val, ok := paramInt(in, "cuda-graph-max-bs", "cuda-graph-max-bs-decode"); ok && val > 0 {
		cudaGraphMaxBS = val
	}
	reserved := 512.0
	if chunkedPrefill > 0 {
		reserved += float64(maxInt64(chunkedPrefill, 2048)) * 1.5
	} else {
		reserved += 2048 * 1.5
	}
	reserved += float64(cudaGraphMaxBS) * 2
	reserved += float64(tp*pp) / 8 * 1024
	if paramBool(in, "enable-dp-attention", "enable_dp_attention") {
		dpSize := int64(1)
		if val, ok := paramInt(in, "data-parallel-size", "dp-size"); ok && val > 0 {
			dpSize = val
		}
		reserved += float64(cudaGraphMaxBS*dpSize) * 3
		if cudaGraphMaxBS > 300 {
			reserved += float64(cudaGraphMaxBS*dpSize) * 1.5
		}
	}
	if gpuMemoryMB > 60*1024 && reserved < 10*1024 {
		reserved = 10 * 1024
	}
	if algorithm, ok := paramValue(in, "speculative-algorithm"); ok {
		switch strings.ToUpper(strings.TrimSpace(algorithm)) {
		case "":
		case "STANDALONE":
			reserved += 6 * 1024
		case "NGRAM":
		default:
			reserved += 2 * 1024
		}
	}
	if paramBool(in, "enable-piecewise-cuda-graph") {
		if val, ok := paramInt(in, "piecewise-cuda-graph-max-tokens"); ok && val > 0 {
			reserved += float64(val) / 4
		}
	}
	return int64(reserved)
}

func (c *sglangCalculator) AutoUtilization(in Input) (float64, error) {
	if err := validateInput(in); err != nil {
		return 0, err
	}
	tp := normalizeTP(in.TensorParallelSize)
	claimMB := modelMemoryClaimMB(in.Categories, in.WeightBytes)
	requiredFraction := claimMB / float64(tp) / float64(in.GPUMemoryMB)
	reservedMB := sglangReservedMemMB(in, in.GPUMemoryMB, tp)
	defaultFraction := 0.88
	if in.GPUMemoryMB > 0 {
		defaultFraction = math.Round(((float64(in.GPUMemoryMB)-float64(reservedMB))/float64(in.GPUMemoryMB))*1000) / 1000
	}
	if defaultFraction < 0 {
		defaultFraction = 0
	}
	raw := math.Max(requiredFraction, defaultFraction)
	result, err := finalizeAutoUtilization(raw, in)
	if err != nil {
		return 0, err
	}
	log.Infof("auto sglang mem_fraction_static calc: weightMB=%.2f tp=%d claimMB=%.0f reservedMB=%d gpuMemoryMB=%d defaultFraction=%.3f requiredFraction=%.3f result=%.2f",
		float64(in.WeightBytes)/(1024*1024), tp, claimMB, reservedMB, in.GPUMemoryMB, defaultFraction, requiredFraction, result)
	return result, nil
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
