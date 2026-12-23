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
	"strings"
	"time"

	"yunion.io/x/onecloud/pkg/apis"
)

type AiModelListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	AiProviderId string `json:"ai_provider_id"`
	AiRoutingId  string `json:"ai_routing_id"`
	ModelKey     string `json:"model_key"`
	// Category filters by config.category (llm/embedding/reranker/...).
	Category string `json:"category"`
}

type AiModelCreateInput struct {
	apis.VirtualResourceCreateInput
	apis.EnabledBaseResourceCreateInput

	AiProviderId       string           `json:"ai_provider_id"`
	ModelKey           string           `json:"model_key"`
	ContextWindow      int              `json:"context_window"`
	Config             *SAiModelConfig  `json:"config"`
	SupportedEndpoints []string         `json:"supported_endpoints,omitempty"`
	Pricing            *SAiModelPricing `json:"pricing,omitempty"`
	CostTier           string           `json:"cost_tier,omitempty"`
	CapabilityTier     string           `json:"capability_tier,omitempty"`
	Source             string           `json:"source,omitempty"`
}

type AiModelUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	AiProviderId       string           `json:"ai_provider_id"`
	ModelKey           string           `json:"model_key"`
	ContextWindow      *int             `json:"context_window"`
	Enabled            *bool            `json:"enabled"`
	Config             *SAiModelConfig  `json:"config"`
	SupportedEndpoints []string         `json:"supported_endpoints,omitempty"`
	Pricing            *SAiModelPricing `json:"pricing,omitempty"`
	CostTier           string           `json:"cost_tier,omitempty"`
	CapabilityTier     string           `json:"capability_tier,omitempty"`
	Source             string           `json:"source,omitempty"`
}

type AiModelDetails struct {
	apis.VirtualResourceDetails

	AiProviderId            string           `json:"ai_provider_id"`
	AiProviderName          string           `json:"ai_provider_name"`
	AiProviderMissing       bool             `json:"ai_provider_missing,omitempty"`
	ProviderEnabled         bool             `json:"provider_enabled"`
	ProviderHasCredential   bool             `json:"provider_has_usable_credential"`
	ModelKey                string           `json:"model_key"`
	Config                  *SAiModelConfig  `json:"config"`
	ContextWindow           int              `json:"context_window,omitempty"`
	ContextWindowSuggestion int              `json:"context_window_suggestion,omitempty"`
	ContextWindowSource     string           `json:"context_window_source,omitempty"`
	InputModalities         []string         `json:"input_modalities,omitempty"`
	SupportedEndpoints      []string         `json:"supported_endpoints,omitempty"`
	Pricing                 *SAiModelPricing `json:"pricing,omitempty"`
	Unpriced                bool             `json:"unpriced"`
	CostTier                string           `json:"cost_tier,omitempty"`
	CapabilityTier          string           `json:"capability_tier,omitempty"`
	Source                  string           `json:"source,omitempty"`
	LastSyncedAt            time.Time        `json:"last_synced_at,omitempty"`
}

// SAiModelConfig stores per-model capability and extension settings.
type SAiModelConfig struct {
	// Version is the config schema version (0/1 accepted; stored as 1).
	Version int `json:"version,omitempty"`
	// Category is the model's serving task (llm, embedding, reranker, image, ...).
	// Empty means chat-like, preserving behavior for legacy rows.
	Category string `json:"category,omitempty"`
	// InputModalities declares native model modalities (e.g. text, image).
	InputModalities []string `json:"input_modalities,omitempty"`
}

// String implements gotypes.ISerializable for sqlchemy JSON/compound columns.
func (c *SAiModelConfig) String() string {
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
func (c *SAiModelConfig) IsZero() bool {
	if c == nil {
		return true
	}
	if c.Version != 0 || NormalizeModelCategory(c.Category) != "" || len(c.InputModalities) > 0 {
		return false
	}
	return true
}

// NormalizedCategory returns the trimmed lowercase category ("" for legacy rows).
func (cfg *SAiModelConfig) NormalizedCategory() string {
	if cfg == nil {
		return ""
	}
	return NormalizeModelCategory(cfg.Category)
}

// CategoryOrLLM returns the model category, defaulting empty to "llm".
func (cfg *SAiModelConfig) CategoryOrLLM() string {
	if c := cfg.NormalizedCategory(); c != "" {
		return c
	}
	return ModelCategoryLLM
}

// HasImageInput reports whether stored input_modalities includes image.
func (cfg *SAiModelConfig) HasImageInput() bool {
	for _, m := range cfg.NormalizedInputModalities() {
		if m == "image" {
			return true
		}
	}
	return false
}

// NormalizedInputModalities returns trimmed lowercase modality ids.
func (cfg *SAiModelConfig) NormalizedInputModalities() []string {
	if cfg == nil || len(cfg.InputModalities) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(cfg.InputModalities))
	out := make([]string, 0, len(cfg.InputModalities))
	for _, raw := range cfg.InputModalities {
		m := strings.ToLower(strings.TrimSpace(raw))
		if m == "" {
			continue
		}
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out
}

// InputModalitiesForCatalog returns Codex/OpenAI input_modalities for this model config.
// It uses explicit input_modalities, falling back to text-only for embedding/reranker models.
func (cfg *SAiModelConfig) InputModalitiesForCatalog() []string {
	if mods := cfg.NormalizedInputModalities(); len(mods) > 0 {
		return mods
	}
	switch cfg.NormalizedCategory() {
	case ModelCategoryEmbedding, ModelCategoryReranker:
		return []string{"text"}
	}
	return nil
}
