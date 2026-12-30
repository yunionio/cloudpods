package modelweight

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"yunion.io/x/pkg/errors"
)

type modelConfigKV struct {
	NumHiddenLayers   int            `json:"num_hidden_layers"`
	NumLayers         int            `json:"num_layers"`
	NumAttentionHeads int            `json:"num_attention_heads"`
	NumKeyValueHeads  int            `json:"num_key_value_heads"`
	HiddenSize        int            `json:"hidden_size"`
	HeadDim           int            `json:"head_dim"`
	TorchDtype        string         `json:"torch_dtype"`
	DType             string         `json:"dtype"`
	TextConfig        *modelConfigKV `json:"text_config"`
}

func (c *modelConfigKV) kvBytesPerToken() int64 {
	if c == nil {
		return 0
	}
	if c.NumHiddenLayers == 0 && c.NumLayers == 0 && c.TextConfig != nil {
		if value := c.TextConfig.kvBytesPerToken(); value > 0 {
			return value
		}
	}
	layers := c.NumHiddenLayers
	if layers <= 0 {
		layers = c.NumLayers
	}
	kvHeads := c.NumKeyValueHeads
	if kvHeads <= 0 {
		kvHeads = c.NumAttentionHeads
	}
	headDim := c.HeadDim
	if headDim <= 0 && c.HiddenSize > 0 && c.NumAttentionHeads > 0 {
		headDim = c.HiddenSize / c.NumAttentionHeads
	}
	if layers <= 0 || kvHeads <= 0 || headDim <= 0 {
		return 0
	}
	dtypeBytes := int64(2)
	dtype := strings.ToLower(strings.TrimSpace(c.TorchDtype))
	if dtype == "" {
		dtype = strings.ToLower(strings.TrimSpace(c.DType))
	}
	switch dtype {
	case "float32", "fp32":
		dtypeBytes = 4
	case "float8", "fp8", "float8_e4m3fn", "float8_e5m2":
		dtypeBytes = 1
	}
	// K and V cache each hold one tensor per KV head per layer.
	return int64(2) * int64(layers) * int64(kvHeads) * int64(headDim) * dtypeBytes
}

// KVBytesPerToken reads config.json under dir and computes the KV-cache bytes
// required per context token for standard transformer models.
func KVBytesPerToken(dir string) (int64, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return 0, errors.Error("empty model path")
	}
	configPath := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(configPath)
	if err != nil {
		return 0, errors.Wrapf(err, "read %s", configPath)
	}
	var cfg modelConfigKV
	if err := json.Unmarshal(data, &cfg); err != nil {
		return 0, errors.Wrapf(err, "parse %s", configPath)
	}
	value := cfg.kvBytesPerToken()
	if value <= 0 {
		return 0, errors.Errorf("model config %s does not describe KV cache dimensions", configPath)
	}
	return value, nil
}
