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
	"time"

	"yunion.io/x/onecloud/pkg/apis"
)

const (
	AiRoutingRouterFallbackPriority   = "priority"
	AiRoutingRouterFallbackFailClosed = "fail_closed"

	// Router preference guides decision-model instructions/criteria.
	AiRoutingRouterPreferenceBalanced   = "balanced"
	AiRoutingRouterPreferenceCapability = "capability"
	AiRoutingRouterPreferenceCost       = "cost"

	AiRoutingRouterTierLow    = "low"
	AiRoutingRouterTierMedium = "medium"
	AiRoutingRouterTierHigh   = "high"
)

type AiRoutingListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	ModelKey string `json:"model_key"`
}

// AiRoutingModelItem is one catalog model binding when creating ai_routing.
// Priority groups fallback tiers (lower = higher priority); Weight splits traffic within a tier (1-100, default 1).
// Weight is a pointer so omitted values default to 1 while explicit 0/negative values are rejected.
type AiRoutingModelItem struct {
	AiModelId string `json:"ai_model_id"`
	Priority  int    `json:"priority,omitempty"`
	Weight    *int   `json:"weight,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

type AiRoutingCreateInput struct {
	apis.VirtualResourceCreateInput
	apis.EnabledBaseResourceCreateInput

	ModelKey string               `json:"model_key"`
	Strategy *AiRouteStrategy     `json:"strategy,omitempty"`
	Models   []AiRoutingModelItem `json:"models"`
}

type AiRoutingUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	ModelKey string           `json:"model_key"`
	Strategy *AiRouteStrategy `json:"strategy,omitempty"`
	Enabled  *bool            `json:"enabled"`
}

type AiRoutingDetails struct {
	apis.VirtualResourceDetails

	ModelKey                    string                  `json:"model_key"`
	Strategy                    *AiRouteStrategy        `json:"strategy,omitempty"`
	StrategyConsecutiveFailures int                     `json:"strategy_consecutive_failures"`
	StrategyCooldownUntil       time.Time               `json:"strategy_cooldown_until,omitempty"`
	StrategyLastError           string                  `json:"strategy_last_error,omitempty"`
	StrategyLastFailureAt       time.Time               `json:"strategy_last_failure_at,omitempty"`
	EffectiveStatus             string                  `json:"effective_status,omitempty"`
	EffectiveReasons            []string                `json:"effective_reasons,omitempty"`
	Enabled                     bool                    `json:"enabled"`
	RoutingModels               []AiRoutingModelDetails `json:"routing_models,omitempty"`
	// Categories is the de-duplicated union of enabled routing_models' ai_model
	// config.category values (derived; not stored on ai_routings).
	Categories []string `json:"categories"`
}

// AiRoutingSetModelsInput replaces all ai_routing_models for an ai_routing.
type AiRoutingSetModelsInput struct {
	Models []AiRoutingModelItem `json:"models"`
}

type AiRoutingRecoverStrategyInput struct{}

type AiRoutingRecoverStrategyOutput struct {
	Id             string `json:"id"`
	StrategyStatus string `json:"strategy_status"`
}
