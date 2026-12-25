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

package aiproxy

import (
	"encoding/json"
	"errors"
	"strings"

	"yunion.io/x/onecloud/pkg/apis"
)

// SAiProviderConfig holds JSON-serialized provider connectivity settings for an ai_provider row.
const AiProviderConfigVersion = 1

type SAiProviderConfig struct {
	Version int    `json:"version,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	APIMode string `json:"api_mode,omitempty"`
	// Protocol-specific base URLs for custom providers supporting multiple upstream APIs.
	OpenAIBaseURL    string `json:"openai_base_url,omitempty"`
	AnthropicBaseURL string `json:"anthropic_base_url,omitempty"`
	GeminiBaseURL    string `json:"gemini_base_url,omitempty"`
	// ProxyURL optionally routes upstream calls through an outbound proxy.
	ProxyURL string `json:"proxy_url,omitempty"`
}

// UnmarshalJSON rejects legacy config.api_key and decodes supported fields only.
func (c *SAiProviderConfig) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if msg, ok := raw["api_key"]; ok {
		var key string
		_ = json.Unmarshal(msg, &key)
		if strings.TrimSpace(key) != "" {
			return errors.New("config.api_key is not supported, use secret and ai_keys")
		}
	}
	type cfgAlias SAiProviderConfig
	var alias cfgAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*c = SAiProviderConfig(alias)
	return nil
}

// ResolvedBaseURL returns config.base_url.
func (c *SAiProviderConfig) ResolvedBaseURL() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.BaseURL)
}

// ResolvedAPIMode returns config.api_mode (default openai).
func (c *SAiProviderConfig) ResolvedAPIMode() string {
	if c == nil {
		return ProviderAPIModeOpenAI
	}
	mode := strings.ToLower(strings.TrimSpace(c.APIMode))
	if mode == "" {
		return ProviderAPIModeOpenAI
	}
	return mode
}

// CustomProtocolBaseURLs returns configured protocol base URLs for a custom provider.
// Legacy base_url + api_mode is mapped to the corresponding protocol when no new fields exist.
func (c *SAiProviderConfig) CustomProtocolBaseURLs() map[string]string {
	out := make(map[string]string, 3)
	if c == nil {
		return out
	}
	if v := strings.TrimRight(strings.TrimSpace(c.OpenAIBaseURL), "/"); v != "" {
		out[ProviderAPIModeOpenAI] = v
	}
	if v := strings.TrimRight(strings.TrimSpace(c.AnthropicBaseURL), "/"); v != "" {
		out[ProviderAPIModeAnthropic] = v
	}
	if v := strings.TrimRight(strings.TrimSpace(c.GeminiBaseURL), "/"); v != "" {
		out[ProviderAPIModeGemini] = v
	}
	if len(out) > 0 {
		return out
	}
	if base := strings.TrimRight(strings.TrimSpace(c.ResolvedBaseURL()), "/"); base != "" {
		mode := c.ResolvedAPIMode()
		switch mode {
		case ProviderAPIModeAnthropic:
			out[ProviderAPIModeAnthropic] = base
		case ProviderAPIModeGemini:
			out[ProviderAPIModeGemini] = base
		default:
			out[ProviderAPIModeOpenAI] = base
		}
	}
	return out
}

// CustomProtocolBaseURL returns the configured base URL for one custom provider protocol.
func (c *SAiProviderConfig) CustomProtocolBaseURL(protocol string) string {
	return c.CustomProtocolBaseURLs()[strings.ToLower(strings.TrimSpace(protocol))]
}

// String implements gotypes.ISerializable for sqlchemy JSON/compound columns.
func (c *SAiProviderConfig) String() string {
	if c == nil {
		return "{}"
	}
	b, err := json.Marshal(c)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// IsZero implements gotypes.ISerializable.
func (c *SAiProviderConfig) IsZero() bool {
	if c == nil {
		return true
	}
	return c.Version == 0 &&
		c.ResolvedBaseURL() == "" &&
		strings.TrimSpace(c.APIMode) == "" &&
		strings.TrimSpace(c.OpenAIBaseURL) == "" &&
		strings.TrimSpace(c.AnthropicBaseURL) == "" &&
		strings.TrimSpace(c.GeminiBaseURL) == "" &&
		strings.TrimSpace(c.ProxyURL) == ""
}

type AiProviderListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	ProviderKey     string `json:"provider_key"`
	LlmDeploymentId string `json:"llm_deployment_id"`
	LlmId           string `json:"llm_id"`
}

// AiProviderCreateKeyInput is the optional initial upstream credential accepted
// in the provider creation wizard.
type AiProviderCreateKeyInput struct {
	Name             string   `json:"name,omitempty"`
	Secret           string   `json:"secret"`
	Priority         int      `json:"priority,omitempty"`
	Weight           int      `json:"weight,omitempty"`
	AllowedModelKeys []string `json:"allowed_model_keys,omitempty"`
	BlockedModelKeys []string `json:"blocked_model_keys,omitempty"`
}

type AiProviderCreateInput struct {
	apis.VirtualResourceCreateInput
	apis.EnabledBaseResourceCreateInput

	ProviderKey     string             `json:"provider_key"`
	Config          *SAiProviderConfig `json:"config"`
	LlmDeploymentId string             `json:"llm_deployment_id"`
	LlmId           string             `json:"llm_id"`

	// Key is the optional initial credential created together with the provider.
	Key *AiProviderCreateKeyInput `json:"key,omitempty"`
	// Secret is a shorthand for Key.Secret; the other key fields live on Key.
	Secret string `json:"secret,omitempty"`
	// Models is the explicitly selected model list. No catalog models are auto-imported.
	Models []AiProviderSetModelSpec `json:"models,omitempty"`
	// ModelKeys is a shorthand list of upstream model keys; it is merged into Models.
	ModelKeys []string `json:"model_keys,omitempty"`
}

type AiProviderUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	ProviderKey     string             `json:"provider_key"`
	Config          *SAiProviderConfig `json:"config"`
	LlmDeploymentId string             `json:"llm_deployment_id"`
	LlmId           string             `json:"llm_id"`
	Enabled         *bool              `json:"enabled"`
}

type AiProviderDetails struct {
	apis.VirtualResourceDetails

	ProviderKey     string             `json:"provider_key"`
	Config          *SAiProviderConfig `json:"config"`
	LlmDeploymentId string             `json:"llm_deployment_id"`
	LlmId           string             `json:"llm_id"`

	ModelCount        int  `json:"model_count"`
	EnabledModelCount int  `json:"enabled_model_count"`
	KeyCount          int  `json:"key_count"`
	UsableKeyCount    int  `json:"usable_key_count"`
	Incomplete        bool `json:"incomplete"`
}

type AiProviderTestConnectivityInput struct {
	ProviderKey string             `json:"provider_key"`
	Secret      string             `json:"secret"`
	Config      *SAiProviderConfig `json:"config"`
}

const (
	AiProviderModelsSourceUpstream = "upstream"
	AiProviderModelsSourceCatalog  = "catalog"
)

type AiProviderUpstreamModel struct {
	ModelKey        string   `json:"model_key"`
	Description     string   `json:"description,omitempty"`
	Category        string   `json:"category,omitempty"`
	ContextWindow   int      `json:"context_window,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
}

type AiProviderTestConnectivityOutput struct {
	Ok           bool                      `json:"ok"`
	Message      string                    `json:"message"`
	ModelsSource string                    `json:"models_source"`
	Models       []AiProviderUpstreamModel `json:"models"`
}

// AiProviderSetModelSpec describes one model to import via set-models.
type AiProviderSetModelSpec struct {
	ModelKey        string   `json:"model_key"`
	Description     string   `json:"description,omitempty"`
	ContextWindow   int      `json:"context_window,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
	// Category is the model serving task (llm, embedding, reranker, ...).
	Category string `json:"category,omitempty"`
	// Source records where the model came from (catalog/upstream/manual).
	Source string `json:"source,omitempty"`
}

// AiProviderSetModelsInput imports selected catalog models for an existing provider.
// Existing model_key rows are skipped; nothing is deleted.
type AiProviderSetModelsInput struct {
	Models []AiProviderSetModelSpec `json:"models"`
}

// AiProviderSetModelsOutput reports which selected models were newly added or skipped.
type AiProviderSetModelsOutput struct {
	Added        []string `json:"added"`
	Skipped      []string `json:"skipped"`
	AddedCount   int      `json:"added_count"`
	SkippedCount int      `json:"skipped_count"`
}

// AiProviderInstanceTestConnectivityInput is the empty body for instance test-connectivity.
type AiProviderInstanceTestConnectivityInput struct{}

// AiKeyTestConnectivityInput is the empty body for credential test-connectivity.
type AiKeyTestConnectivityInput struct{}
