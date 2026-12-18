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
	"yunion.io/x/onecloud/pkg/apis"
)

const (
	AiRoutingRouterDefaultRoutePath      = "/v1/route"
	AiRoutingRouterDefaultTimeoutSeconds = 3

	AiRoutingRouterFallbackPriority   = "priority"
	AiRoutingRouterFallbackFailClosed = "fail_closed"

	AiRoutingRouterBackendSystemOne = "systemone"
	AiRoutingRouterBackendDecisions = "decisions"
	AiRoutingRouterBackendChat      = "chat"
	AiRoutingRouterBackendHTTP      = "http"

	// Router preference guides decision-model instructions/criteria.
	AiRoutingRouterPreferenceBalanced   = "balanced"
	AiRoutingRouterPreferenceCapability = "capability"
	AiRoutingRouterPreferenceCost       = "cost"

	AiRoutingRouterTierLow    = "low"
	AiRoutingRouterTierMedium = "medium"
	AiRoutingRouterTierHigh   = "high"
)

type AiRoutingListInput struct {
	apis.SharableVirtualResourceListInput
	apis.EnabledResourceBaseListInput

	ModelPattern       string `json:"model_pattern"`
	ModelKey           string `json:"model_key"`
	AiProxyNodeId      string `json:"ai_proxy_node_id"`
	RouterEnabled      *bool  `json:"router_enabled"`
	RouterOnUnmatched  *bool  `json:"router_on_unmatched"`
	RouterBackend      string `json:"router_backend"`
	RouterAiProviderId string `json:"router_ai_provider_id"`
	RouterAiModelId    string `json:"router_ai_model_id"`
}

// AiRoutingModelItem is one catalog model binding when creating ai_routing.
// Priority orders models within the routing (lower = higher priority). Weight is an alias for Priority.
type AiRoutingModelItem struct {
	AiProviderId   string `json:"ai_provider_id"`
	AiModelId      string `json:"ai_model_id"`
	Priority       int    `json:"priority,omitempty"`
	Weight         int    `json:"weight,omitempty"`
	ModelPattern   string `json:"model_pattern,omitempty"`
	CostTier       string `json:"cost_tier,omitempty"`
	CapabilityTier string `json:"capability_tier,omitempty"`
	Enabled        *bool  `json:"enabled,omitempty"`
}

type AiRoutingCreateInput struct {
	apis.SharableVirtualResourceCreateInput
	apis.EnabledBaseResourceCreateInput

	Priority             int                  `json:"priority"`
	ModelKey             string               `json:"model_key"`
	ModelPattern         string               `json:"model_pattern"`
	AiProxyNodeId        string               `json:"ai_proxy_node_id"`
	RouterEnabled        bool                 `json:"router_enabled"`
	RouterBackend        string               `json:"router_backend"`
	RouterAiProviderId   string               `json:"router_ai_provider_id"`
	RouterAiModelId      string               `json:"router_ai_model_id"`
	RouterOnUnmatched    bool                 `json:"router_on_unmatched"`
	RouterUrl            string               `json:"router_url"`
	RouterRoutePath      string               `json:"router_route_path"`
	RouterTimeoutSeconds int                  `json:"router_timeout_seconds"`
	RouterFallbackPolicy string               `json:"router_fallback_policy"`
	RouterPreference     string               `json:"router_preference"`
	Models               []AiRoutingModelItem `json:"models"`
}

type AiRoutingUpdateInput struct {
	apis.SharableVirtualResourceBaseUpdateInput

	Priority      int    `json:"priority"`
	ModelKey      string `json:"model_key"`
	ModelPattern  string `json:"model_pattern"`
	AiProxyNodeId string `json:"ai_proxy_node_id"`
	RouterEnabled *bool  `json:"router_enabled,omitempty"`
	// Router fields are pointers so ValidateUpdateData can tell an omitted field
	// (nil, keep the stored value) from an explicit empty value (clear it).
	RouterBackend        *string `json:"router_backend,omitempty"`
	RouterAiProviderId   *string `json:"router_ai_provider_id,omitempty"`
	RouterAiModelId      *string `json:"router_ai_model_id,omitempty"`
	RouterOnUnmatched    *bool   `json:"router_on_unmatched,omitempty"`
	RouterUrl            *string `json:"router_url,omitempty"`
	RouterRoutePath      *string `json:"router_route_path,omitempty"`
	RouterTimeoutSeconds *int    `json:"router_timeout_seconds,omitempty"`
	RouterFallbackPolicy *string `json:"router_fallback_policy,omitempty"`
	RouterPreference     *string `json:"router_preference,omitempty"`
	Enabled              *bool   `json:"enabled"`
}

type AiRoutingDetails struct {
	apis.SharableVirtualResourceDetails

	Priority             int                     `json:"priority"`
	ModelKey             string                  `json:"model_key"`
	ModelPattern         string                  `json:"model_pattern"`
	AiProxyNodeId        string                  `json:"ai_proxy_node_id"`
	RouterEnabled        bool                    `json:"router_enabled"`
	RouterBackend        string                  `json:"router_backend"`
	RouterAiProviderId   string                  `json:"router_ai_provider_id"`
	RouterAiModelId      string                  `json:"router_ai_model_id"`
	RouterOnUnmatched    bool                    `json:"router_on_unmatched"`
	RouterUrl            string                  `json:"router_url"`
	RouterRoutePath      string                  `json:"router_route_path"`
	RouterTimeoutSeconds int                     `json:"router_timeout_seconds"`
	RouterFallbackPolicy string                  `json:"router_fallback_policy"`
	RouterPreference     string                  `json:"router_preference"`
	Enabled              bool                    `json:"enabled"`
	RoutingModels        []AiRoutingModelDetails `json:"routing_models,omitempty"`
	// Categories is the de-duplicated union of enabled routing_models' ai_model
	// config.category values (derived; not stored on ai_routings).
	Categories []string `json:"categories"`
}

// AiRoutingSetModelsInput replaces all ai_routing_models for an ai_routing.
type AiRoutingSetModelsInput struct {
	Models []AiRoutingModelItem `json:"models"`
}
