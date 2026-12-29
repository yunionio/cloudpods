package memcalc

import (
	"strings"
	"sync"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	MinUtilization = 0.05
	MaxUtilization = 0.98
)

// DeviceProfile is the hardware fact one GPU contributes to memory sizing.
type DeviceProfile struct {
	Model         string
	MemoryMB      int64
	HAMISlice     bool
	UnifiedMemory bool
}

// ParameterReader exposes configured engine parameters without coupling the
// calculators to a database-backed model type.
type ParameterReader interface {
	Value(keys ...string) (string, bool)
	IntValue(keys ...string) (int64, bool)
	BoolValue(keys ...string) bool
}

// Input is the driver-neutral input shared by vLLM and SGLang sizing.
type Input struct {
	Engine             string
	Devices            []DeviceProfile
	Categories         []string
	GPUMemoryMB        int64
	TensorParallelSize int
	WeightBytes        int64
	MaxModelLen        int
	// KVBytesPerToken is the exact KV-cache bytes per token derived from model
	// config when available. 0 falls back to a conservative per-token estimate.
	KVBytesPerToken int64
	Parameters      ParameterReader
}

func (in Input) hamiSlice() bool {
	for _, device := range in.Devices {
		if device.HAMISlice {
			return true
		}
	}
	return false
}

func (in Input) unifiedMemory() bool {
	for _, device := range in.Devices {
		if device.UnifiedMemory {
			return true
		}
	}
	return false
}

type Calculator interface {
	Engine() string
	DefaultUtilization() float64
	AutoUtilization(Input) (float64, error)
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Calculator{}
)

func normalizeEngine(engine string) string {
	return strings.ToLower(strings.TrimSpace(engine))
}

func Register(calculator Calculator) {
	if calculator == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[normalizeEngine(calculator.Engine())] = calculator
}

func Get(engine string) (Calculator, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	calculator, ok := registry[normalizeEngine(engine)]
	return calculator, ok
}

func DefaultUtilization(engine string) float64 {
	calculator, ok := Get(engine)
	if !ok {
		return 0
	}
	return calculator.DefaultUtilization()
}

// AutoUtilization resolves the minimum utilization for the configured engine.
func AutoUtilization(in Input) (float64, error) {
	calculator, ok := Get(in.Engine)
	if !ok {
		return 0, errors.Wrapf(httperrors.ErrInputParameter,
			"auto gpu_memory_utilization is not supported for llm_type %q", in.Engine)
	}
	if strings.TrimSpace(in.Engine) == "" {
		return 0, errors.Wrap(httperrors.ErrInputParameter, "engine is required")
	}
	return calculator.AutoUtilization(in)
}

func validateInput(in Input) error {
	if in.WeightBytes <= 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "model weight size is empty")
	}
	if in.GPUMemoryMB <= 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "gpu memory_mb is empty")
	}
	return nil
}

func normalizeTP(tp int) int {
	if tp <= 0 {
		return 1
	}
	return tp
}

func paramValue(in Input, keys ...string) (string, bool) {
	if in.Parameters == nil {
		return "", false
	}
	return in.Parameters.Value(keys...)
}

func paramInt(in Input, keys ...string) (int64, bool) {
	if in.Parameters == nil {
		return 0, false
	}
	return in.Parameters.IntValue(keys...)
}

func paramBool(in Input, keys ...string) bool {
	if in.Parameters == nil {
		return false
	}
	return in.Parameters.BoolValue(keys...)
}

const fallbackKVBytesPerToken = 256 << 10 // 256 KiB/token

func kvCacheReserveMB(in Input) float64 {
	if in.MaxModelLen <= 0 {
		return 0
	}
	bytesPerToken := in.KVBytesPerToken
	if bytesPerToken <= 0 {
		bytesPerToken = fallbackKVBytesPerToken
	}
	return float64(in.MaxModelLen) * float64(bytesPerToken) / (1024 * 1024)
}

func modelMemoryClaimMB(categories []string, weightBytes int64) float64 {
	weightMB := float64(weightBytes) / (1024 * 1024)
	factor := 1.2
	if api.HasLLMModelCategory(categories, api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH) {
		factor = 3
	}
	overhead := 512.0
	if len(categories) == 0 || api.HasLLMModelCategory(categories, api.LLM_MODEL_CATEGORY_LLM) {
		overhead = 2 * 1024
	}
	return weightMB*factor + overhead
}
