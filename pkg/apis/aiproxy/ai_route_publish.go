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

type AiRoutingPreviewInput struct {
	Endpoint string `json:"endpoint,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Model    string `json:"model,omitempty"`
}

type AiRoutePreviewTarget struct {
	TargetId   string `json:"target_id"`
	ModelId    string `json:"model_id"`
	ModelKey   string `json:"model_key"`
	ProviderId string `json:"provider_id"`
	Priority   int    `json:"priority"`
	Weight     int    `json:"weight"`
}

type AiRoutePreviewCredential struct {
	CredentialId string `json:"credential_id"`
	Name         string `json:"name"`
	Priority     int    `json:"priority"`
	Weight       int    `json:"weight"`
	HealthStatus string `json:"health_status"`
}

type AiRoutePreviewSkipped struct {
	TargetId string `json:"target_id"`
	Reason   string `json:"reason"`
}

type AiRoutingPreviewOutput struct {
	RouteId          string                     `json:"route_id"`
	RouteName        string                     `json:"route_name"`
	Strategy         *AiRouteStrategy           `json:"strategy"`
	EffectiveStatus  string                     `json:"effective_status"`
	EffectiveReasons []string                   `json:"effective_reasons,omitempty"`
	SelectedTarget   *AiRoutePreviewTarget      `json:"selected_target,omitempty"`
	Targets          []AiRoutePreviewTarget     `json:"targets"`
	Credentials      []AiRoutePreviewCredential `json:"credentials"`
	SkippedTargets   []AiRoutePreviewSkipped    `json:"skipped_targets,omitempty"`
	DecisionModel    string                     `json:"decision_model,omitempty"`
	DecisionReason   string                     `json:"decision_reason,omitempty"`
	DecisionFallback string                     `json:"decision_fallback,omitempty"`
}

type AiRouteTestInput struct {
	Prompt    string `json:"prompt,omitempty"`
	MaxTokens int    `json:"max_tokens,omitempty"`
}

type AiRouteTestOutput struct {
	Ok           bool   `json:"ok"`
	HttpStatus   int    `json:"http_status"`
	LatencyMs    int64  `json:"latency_ms"`
	Content      string `json:"content,omitempty"`
	Error        string `json:"error,omitempty"`
	RequestId    string `json:"request_id,omitempty"`
	RouteId      string `json:"route_id"`
	TargetId     string `json:"target_id,omitempty"`
	ModelId      string `json:"model_id,omitempty"`
	ProviderId   string `json:"provider_id,omitempty"`
	InputTokens  int    `json:"input_tokens,omitempty"`
	OutputTokens int    `json:"output_tokens,omitempty"`
	CostMicro    int64  `json:"cost_micro,omitempty"`
	Currency     string `json:"currency,omitempty"`
}
