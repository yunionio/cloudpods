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
	"fmt"
	"strings"
)

const (
	AiModelPricingVersion = 1
	AiModelConfigVersion  = 1

	AiModelSourceCatalog  = "catalog"
	AiModelSourceUpstream = "upstream"
	AiModelSourceManual   = "manual"

	ModelTierLow    = "low"
	ModelTierMedium = "medium"
	ModelTierHigh   = "high"

	ModelEndpointChat        = "chat"
	ModelEndpointCompletions = "completions"
	ModelEndpointResponses   = "responses"
	ModelEndpointMessages    = "messages"
	ModelEndpointEmbeddings  = "embeddings"
	ModelEndpointImages      = "images"
	ModelEndpointAudio       = "audio"
	ModelEndpointRerank      = "rerank"
)

// ModelEndpoints lists every endpoint key accepted in supported_endpoints.
var ModelEndpoints = []string{
	ModelEndpointChat,
	ModelEndpointCompletions,
	ModelEndpointResponses,
	ModelEndpointMessages,
	ModelEndpointEmbeddings,
	ModelEndpointImages,
	ModelEndpointAudio,
	ModelEndpointRerank,
}

// ModelTiers lists the allowed cost/capability tier values.
var ModelTiers = []string{ModelTierLow, ModelTierMedium, ModelTierHigh}

// SAiModelPricing stores typed model pricing. Unit prices are integer micros
// of Currency per one million tokens; PerRequestMicros is per call.
type SAiModelPricing struct {
	Version                    int    `json:"version,omitempty"`
	Currency                   string `json:"currency,omitempty"`
	InputPerMillionMicros      int64  `json:"input_per_million_micros,omitempty"`
	OutputPerMillionMicros     int64  `json:"output_per_million_micros,omitempty"`
	CacheReadPerMillionMicros  int64  `json:"cache_read_per_million_micros,omitempty"`
	CacheWritePerMillionMicros int64  `json:"cache_write_per_million_micros,omitempty"`
	ReasoningPerMillionMicros  int64  `json:"reasoning_per_million_micros,omitempty"`
	PerRequestMicros           int64  `json:"per_request_micros,omitempty"`
}

// String implements gotypes.ISerializable for sqlchemy JSON/compound columns.
func (p *SAiModelPricing) String() string {
	if p == nil {
		return "{}"
	}
	b, err := json.Marshal(p)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// IsZero implements gotypes.ISerializable.
func (p *SAiModelPricing) IsZero() bool {
	if p == nil {
		return true
	}
	return strings.TrimSpace(p.Currency) == "" &&
		p.InputPerMillionMicros == 0 &&
		p.OutputPerMillionMicros == 0 &&
		p.CacheReadPerMillionMicros == 0 &&
		p.CacheWritePerMillionMicros == 0 &&
		p.ReasoningPerMillionMicros == 0 &&
		p.PerRequestMicros == 0
}

// Unpriced reports whether no billable unit is configured.
func (p *SAiModelPricing) Unpriced() bool {
	if p == nil {
		return true
	}
	return p.InputPerMillionMicros == 0 &&
		p.OutputPerMillionMicros == 0 &&
		p.CacheReadPerMillionMicros == 0 &&
		p.CacheWritePerMillionMicros == 0 &&
		p.ReasoningPerMillionMicros == 0 &&
		p.PerRequestMicros == 0
}

// NormalizeAiModelPricing trims currency, defaults version and validates values.
func NormalizeAiModelPricing(p *SAiModelPricing, deploymentCurrency string) error {
	if p == nil {
		return nil
	}
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	if p.Version == 0 {
		p.Version = AiModelPricingVersion
	}
	if p.Version != AiModelPricingVersion {
		return fmt.Errorf("pricing.version must be %d, got %d", AiModelPricingVersion, p.Version)
	}
	if p.IsZero() {
		*p = SAiModelPricing{Version: AiModelPricingVersion}
		return nil
	}
	if p.Currency == "" {
		return fmt.Errorf("pricing.currency is required when prices are configured")
	}
	if dep := strings.ToUpper(strings.TrimSpace(deploymentCurrency)); dep != "" && p.Currency != dep {
		return fmt.Errorf("pricing.currency %q does not match deployment currency %q", p.Currency, dep)
	}
	for name, value := range map[string]int64{
		"input_per_million_micros":       p.InputPerMillionMicros,
		"output_per_million_micros":      p.OutputPerMillionMicros,
		"cache_read_per_million_micros":  p.CacheReadPerMillionMicros,
		"cache_write_per_million_micros": p.CacheWritePerMillionMicros,
		"reasoning_per_million_micros":   p.ReasoningPerMillionMicros,
		"per_request_micros":             p.PerRequestMicros,
	} {
		if value < 0 {
			return fmt.Errorf("pricing.%s must be >= 0", name)
		}
	}
	return nil
}

// DeriveModelCostTier derives a coarse tier from the model price.
func DeriveModelCostTier(p *SAiModelPricing) string {
	if p == nil || p.Unpriced() {
		return ""
	}
	score := p.InputPerMillionMicros + p.OutputPerMillionMicros
	switch {
	case score >= 10_000_000:
		return ModelTierHigh
	case score >= 1_000_000:
		return ModelTierMedium
	default:
		return ModelTierLow
	}
}

// NormalizeModelTier lowercases and validates an explicit tier.
func NormalizeModelTier(value string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return "", nil
	}
	for _, tier := range ModelTiers {
		if v == tier {
			return v, nil
		}
	}
	return "", fmt.Errorf("invalid tier %q, must be one of %s", value, strings.Join(ModelTiers, ","))
}

// DefaultModelEndpoints derives endpoint support from model category.
func DefaultModelEndpoints(category string) []string {
	switch NormalizeModelCategory(category) {
	case ModelCategoryEmbedding:
		return []string{ModelEndpointEmbeddings}
	case ModelCategoryReranker:
		return []string{ModelEndpointRerank}
	case ModelCategoryImage:
		return []string{ModelEndpointImages}
	case ModelCategorySpeechToText, ModelCategoryTextToSpeech:
		return []string{ModelEndpointAudio}
	default:
		return []string{
			ModelEndpointChat,
			ModelEndpointCompletions,
			ModelEndpointResponses,
			ModelEndpointMessages,
		}
	}
}

// NormalizeModelEndpoints canonicalizes endpoint names, deduplicates them and
// applies category defaults when empty.
func NormalizeModelEndpoints(in []string, category string) ([]string, error) {
	if len(in) == 0 {
		return DefaultModelEndpoints(category), nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		valid := false
		for _, allowed := range ModelEndpoints {
			if v == allowed {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("invalid model endpoint %q, must be one of %s", raw, strings.Join(ModelEndpoints, ","))
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	if len(out) == 0 {
		return DefaultModelEndpoints(category), nil
	}
	return out, nil
}

// SupportsEndpoint reports whether endpoints contains endpoint.
func SupportsEndpoint(endpoints []string, endpoint string) bool {
	if len(endpoints) == 0 {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(endpoint))
	for _, v := range endpoints {
		if strings.ToLower(strings.TrimSpace(v)) == want {
			return true
		}
	}
	return false
}

// SupportsProtocol reports whether protocols contains protocol.
func SupportsProtocol(protocols []string, protocol string) bool {
	if len(protocols) == 0 {
		return true
	}
	want := strings.ToLower(strings.TrimSpace(protocol))
	for _, v := range protocols {
		if strings.ToLower(strings.TrimSpace(v)) == want {
			return true
		}
	}
	return false
}

func perMillionCostMicro(tokens int64, pricePerMillionMicros int64) int64 {
	if tokens <= 0 || pricePerMillionMicros <= 0 {
		return 0
	}
	// Half-up rounding to one micro unit.
	return (tokens*pricePerMillionMicros + 500_000) / 1_000_000
}

// CostMicro computes the request cost in integer micros using half-up per component.
// reasoning tokens are a subset of output tokens; when a reasoning price is set it
// replaces the output price for that subset.
func (p *SAiModelPricing) CostMicro(uncachedInput, cachedRead, cacheWrite, output, reasoning int) int64 {
	if p == nil || p.Unpriced() {
		return 0
	}
	if reasoning > output {
		reasoning = output
	}
	cost := p.PerRequestMicros
	cost += perMillionCostMicro(int64(uncachedInput), p.InputPerMillionMicros)
	cost += perMillionCostMicro(int64(cachedRead), p.CacheReadPerMillionMicros)
	cost += perMillionCostMicro(int64(cacheWrite), p.CacheWritePerMillionMicros)
	if p.ReasoningPerMillionMicros > 0 {
		cost += perMillionCostMicro(int64(reasoning), p.ReasoningPerMillionMicros)
		cost += perMillionCostMicro(int64(output-reasoning), p.OutputPerMillionMicros)
	} else {
		cost += perMillionCostMicro(int64(output), p.OutputPerMillionMicros)
	}
	return cost
}
