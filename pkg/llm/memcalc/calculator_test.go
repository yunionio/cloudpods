package memcalc

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

type mapParameterReader map[string]string

func (m mapParameterReader) Value(keys ...string) (string, bool) {
	for _, key := range keys {
		if value, ok := m[key]; ok {
			return value, true
		}
	}
	return "", false
}

func (m mapParameterReader) IntValue(keys ...string) (int64, bool) {
	raw, ok := m.Value(keys...)
	if !ok {
		return 0, false
	}
	value, ok := parseTestInt(raw)
	return value, ok
}

func (m mapParameterReader) BoolValue(keys ...string) bool {
	raw, ok := m.Value(keys...)
	if !ok {
		return false
	}
	return raw == "" || raw == "true" || raw == "1" || raw == "yes"
}

func parseTestInt(raw string) (int64, bool) {
	var value int64
	for _, ch := range raw {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		value = value*10 + int64(ch-'0')
	}
	return value, true
}

func TestVLLMReserveSelection(t *testing.T) {
	cases := []struct {
		name   string
		model  string
		params mapParameterReader
		want   int64
	}{
		{"hopper", "NVIDIA H100", nil, vllmFullGraphReserveMB},
		{"ampere", "NVIDIA A100", nil, vllmPiecewiseReserveMB},
		{"ampere eager", "NVIDIA A100", mapParameterReader{"enforce-eager": ""}, vllmPiecewiseEagerReserveMB},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := Input{
				Engine:  string(api.LLM_CONTAINER_VLLM),
				Devices: []DeviceProfile{{Model: tc.model}},
			}
			if tc.params != nil {
				in.Parameters = tc.params
			}
			if got := vllmReserveBaseMB(in); got != tc.want {
				t.Fatalf("reserve = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestAutoGpuMemoryUtilizationHAMI(t *testing.T) {
	weightBytes := int64(4096) * 1024 * 1024
	vllm := Input{
		Engine:      string(api.LLM_CONTAINER_VLLM),
		Devices:     []DeviceProfile{{Model: "NVIDIA A100", HAMISlice: true}},
		GPUMemoryMB: 4096,
		WeightBytes: weightBytes,
	}
	got, err := AutoUtilization(vllm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != MaxUtilization {
		t.Fatalf("HAMI util when required exceeds slice = %v, want %v", got, MaxUtilization)
	}

	vllm.GPUMemoryMB = 16384
	got, err = AutoUtilization(vllm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.43 {
		t.Fatalf("HAMI util with larger slice = %v, want 0.43", got)
	}

	sglang := Input{
		Engine:      string(api.LLM_CONTAINER_SGLANG),
		Devices:     []DeviceProfile{{Model: "NVIDIA A100", HAMISlice: true}},
		GPUMemoryMB: 4096,
		WeightBytes: weightBytes,
	}
	got, err = AutoUtilization(sglang)
	if err != nil {
		t.Fatalf("unexpected sglang error: %v", err)
	}
	if got != MaxUtilization {
		t.Fatalf("HAMI sglang util = %v, want %v", got, MaxUtilization)
	}
}

func TestVLLMHamaiRerankerSmallSlice(t *testing.T) {
	in := Input{
		Engine:      string(api.LLM_CONTAINER_VLLM),
		Devices:     []DeviceProfile{{Model: "GeForce RTX 5060 Ti", HAMISlice: true}},
		Categories:  []string{api.LLM_MODEL_CATEGORY_RERANKER},
		GPUMemoryMB: 5459,
		WeightBytes: int64(1136) * 1024 * 1024,
	}
	got, err := AutoUtilization(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.35 {
		t.Fatalf("HAMI reranker util = %v, want 0.35", got)
	}
	if got >= 1 {
		t.Fatalf("auto utilization must never be 1, got %v", got)
	}
}

func TestVLLMHamaiRerankerSmallSliceWithContextReserve(t *testing.T) {
	in := Input{
		Engine:      string(api.LLM_CONTAINER_VLLM),
		Devices:     []DeviceProfile{{Model: "GeForce RTX 5060 Ti", HAMISlice: true}},
		Categories:  []string{api.LLM_MODEL_CATEGORY_RERANKER},
		GPUMemoryMB: 5459,
		WeightBytes: int64(1136) * 1024 * 1024,
		MaxModelLen: 8192,
	}
	got, err := AutoUtilization(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.72 {
		t.Fatalf("HAMI reranker util with context reserve = %v, want 0.72", got)
	}

	// Exact model metadata: 28 layers, 8 KV heads, head_dim 128, bf16 ->
	// 112 KiB/token, 896 MiB for 8192 tokens.
	exact := in
	exact.KVBytesPerToken = 2 * 28 * 8 * 128 * 2
	got, err = AutoUtilization(exact)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.51 {
		t.Fatalf("HAMI reranker util with exact KV metadata = %v, want 0.51", got)
	}
}

func TestSGLangAutoMemFraction(t *testing.T) {
	in := Input{
		Engine:      string(api.LLM_CONTAINER_SGLANG),
		Devices:     []DeviceProfile{{Model: "NVIDIA H100"}},
		GPUMemoryMB: 80 * 1024,
		WeightBytes: int64(4096) * 1024 * 1024,
	}
	got, err := AutoUtilization(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.84 {
		t.Fatalf("sglang mem fraction = %v, want 0.84", got)
	}
}

func TestAutoGpuMemoryUtilizationExclusive(t *testing.T) {
	in := Input{
		Engine:      string(api.LLM_CONTAINER_VLLM),
		Devices:     []DeviceProfile{{Model: "NVIDIA A100"}},
		GPUMemoryMB: 80 * 1024,
		WeightBytes: int64(4096) * 1024 * 1024,
	}
	got, err := AutoUtilization(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != 0.07 {
		t.Fatalf("exclusive util = %v, want 0.07", got)
	}
	if got >= MaxUtilization {
		t.Fatalf("exclusive util on large GPU should be below max, got %v", got)
	}
}

func TestMaxUtilizationForCard(t *testing.T) {
	got, ok := MaxUtilizationForCard(12*1024, false, 0.01)
	if !ok || got != 0.83 {
		t.Fatalf("12GiB cap = %v ok=%v, want 0.83", got, ok)
	}
	got, ok = MaxUtilizationForCard(80*1024, false, 0.01)
	if !ok || got != 0.97 {
		t.Fatalf("80GiB cap = %v ok=%v, want 0.97", got, ok)
	}
	got, ok = MaxUtilizationForCard(80*1024, true, 0.01)
	if !ok || got != 0.8 {
		t.Fatalf("unified cap = %v ok=%v, want 0.8", got, ok)
	}
}
