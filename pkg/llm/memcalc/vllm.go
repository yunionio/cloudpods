package memcalc

import (
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	vllmFullGraphReserveMB      = 4300
	vllmPiecewiseReserveMB      = 1330
	vllmFullGraphEagerReserveMB = 1540
	vllmPiecewiseEagerReserveMB = 410
)

type vllmCalculator struct{}

func init() { Register(&vllmCalculator{}) }

func (c *vllmCalculator) Engine() string              { return string(api.LLM_CONTAINER_VLLM) }
func (c *vllmCalculator) DefaultUtilization() float64 { return 0.9 }

func deviceArchFamily(model string) string {
	model = strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(model, "gb10"), strings.Contains(model, "dgx spark"):
		return "blackwell"
	case strings.Contains(model, "b100"), strings.Contains(model, "b200"), strings.Contains(model, "gb200"),
		strings.Contains(model, "h100"), strings.Contains(model, "h200"), strings.Contains(model, "h800"),
		strings.Contains(model, "h20"), strings.Contains(model, "hopper"), strings.Contains(model, "blackwell"):
		return "hopper"
	case strings.Contains(model, "a100"), strings.Contains(model, "a800"), strings.Contains(model, "a10"),
		strings.Contains(model, "a16"), strings.Contains(model, "a30"), strings.Contains(model, "a40"),
		strings.Contains(model, "a200"), strings.Contains(model, "a5000"), strings.Contains(model, "a6000"),
		strings.Contains(model, "rtx 30"), strings.Contains(model, "rtx30"), strings.Contains(model, "ampere"):
		return "ampere"
	case strings.Contains(model, "l4"), strings.Contains(model, "l40"), strings.Contains(model, "l20"),
		strings.Contains(model, "rtx 40"), strings.Contains(model, "rtx40"), strings.Contains(model, "ada"):
		return "ada"
	case strings.Contains(model, "t4"), strings.Contains(model, "turing"):
		return "turing"
	case strings.Contains(model, "v100"), strings.Contains(model, "volta"):
		return "volta"
	case strings.Contains(model, "p100"), strings.Contains(model, "pascal"):
		return "pascal"
	default:
		return ""
	}
}

func capturesAttention(family string) bool {
	switch strings.ToLower(strings.TrimSpace(family)) {
	case "turing", "ampere", "ada", "volta", "pascal", "maxwell":
		return false
	default:
		return true
	}
}

func inputArchFamily(in Input) string {
	for _, device := range in.Devices {
		if family := deviceArchFamily(device.Model); family != "" {
			return family
		}
	}
	return ""
}

func vllmReserveBaseMB(in Input) int64 {
	captures := capturesAttention(inputArchFamily(in))
	if paramBool(in, "enforce-eager") {
		if captures {
			return vllmFullGraphEagerReserveMB
		}
		return vllmPiecewiseEagerReserveMB
	}
	if captures {
		return vllmFullGraphReserveMB
	}
	return vllmPiecewiseReserveMB
}

func (c *vllmCalculator) hamiAutoUtilization(in Input) (float64, error) {
	tp := normalizeTP(in.TensorParallelSize)
	modelClaimMB := modelMemoryClaimMB(in.Categories, in.WeightBytes)
	kvMB := kvCacheReserveMB(in)
	claimMB := modelClaimMB + kvMB
	raw := claimMB / float64(tp) / float64(in.GPUMemoryMB)
	result, err := finalizeAutoUtilization(raw, in)
	if err != nil {
		return 0, err
	}
	log.Infof("auto gpu_memory_utilization calc (partitioned slice): weightMB=%.2f tp=%d modelClaimMB=%.0f maxModelLen=%d kvReserveMB=%.0f claimMB=%.0f gpuMemoryMB=%d raw=%.4f result=%.2f",
		float64(in.WeightBytes)/(1024*1024), tp, modelClaimMB, in.MaxModelLen, kvMB, claimMB, in.GPUMemoryMB, raw, result)
	return result, nil
}

func (c *vllmCalculator) AutoUtilization(in Input) (float64, error) {
	if err := validateInput(in); err != nil {
		return 0, err
	}
	if in.hamiSlice() {
		return c.hamiAutoUtilization(in)
	}
	tp := normalizeTP(in.TensorParallelSize)
	reserveBaseMB := vllmReserveBaseMB(in)
	shortfallMB := float64(driverShortfallBytes) / (1024 * 1024)
	denominator := float64(in.GPUMemoryMB) - shortfallMB
	if denominator <= 0 {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "gpu memory is too small for the engine reserve")
	}
	weightMB := float64(in.WeightBytes) / (1024 * 1024)
	kvMB := kvCacheReserveMB(in)
	requiredBaseMB := weightMB/float64(tp) + float64(reserveBaseMB) + kvMB/float64(tp)
	raw := requiredBaseMB / denominator
	result, err := finalizeAutoUtilization(raw, in)
	if err != nil {
		return 0, err
	}
	log.Infof("auto gpu_memory_utilization calc: weightMB=%.2f tp=%d reserveBaseMB=%d maxModelLen=%d kvReserveMB=%.0f gpuMemoryMB=%d shortfallMB=%.0f raw=%.4f result=%.2f",
		weightMB, tp, reserveBaseMB, in.MaxModelLen, kvMB, in.GPUMemoryMB, shortfallMB, raw, result)
	return result, nil
}
