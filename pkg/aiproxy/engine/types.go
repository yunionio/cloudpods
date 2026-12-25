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

package engine

import "time"

// Strategy types supported by ai_route.strategy.
const (
	StrategyTypePriority = "priority"
	StrategyTypeDecision = "decision"

	StrategyOnErrorPriority = "priority"
	StrategyOnErrorFail     = "fail"
)

// Strategy is the typed route selection policy.
type Strategy struct {
	Type                  string
	ModelID               string
	Preference            string
	TimeoutSeconds        int
	OnError               string
	MaxAttempts           int
	RequestTimeoutSeconds int
}

// RouteView is the read model of a published route.
type RouteView struct {
	ID        string
	ProjectID string
	Name      string
	Enabled   bool
	Strategy  Strategy
	Health    HealthState
	Targets   []TargetView
}

// TargetView is one route target with its derived model/provider identity.
type TargetView struct {
	ID         string
	RouteID    string
	ModelID    string
	ProviderID string
	ModelKey   string
	Priority   int
	Weight     int
	Enabled    bool
	Endpoints  []string
	Health     HealthState
}

// CredentialView is an upstream credential eligible for a provider/model.
type CredentialView struct {
	ID               string
	ProviderID       string
	Name             string
	Priority         int
	Weight           int
	Enabled          bool
	AllowedModelKeys []string
	BlockedModelKeys []string
	Health           HealthState
}

// HealthState is the derived health of a credential or route strategy.
type HealthState struct {
	Status            string
	CooldownUntil     time.Time
	LastError         string
	LastFailureAt     time.Time
	LastSuccessAt     time.Time
	ConsecutiveFailed int
}

// RequestView is the protocol-neutral description of a client request.
type RequestView struct {
	ProjectID string
	RouteName string
	Endpoint  string
	Stream    bool
}

// Selection is the ordered target list returned by a TargetSelector, plus
// optional decision metadata for observability.
type Selection struct {
	Targets       []TargetView
	DecisionModel string
	Reason        string
	Confidence    *float64
	LatencyMs     int64
	SkippedReason string
}

// AttemptRequest is one upstream HTTP attempt.
type AttemptRequest struct {
	RequestID  string
	Route      RouteView
	Target     TargetView
	Credential CredentialView
	Attempt    int
	Stage      string
	Endpoint   string
	Protocol   string
	Stream     bool
	Body       []byte
}

// AttemptResult is the normalized outcome of one upstream attempt.
type AttemptResult struct {
	StatusCode     int
	ErrorClass     ErrorClass
	Error          string
	Usage          Usage
	FallbackReason string
	LatencyMs      int64
}

// Usage is the normalized token usage of one attempt or request.
type Usage struct {
	Role           string
	UncachedInput  int
	CachedRead     int
	CacheWrite     int
	Output         int
	Reasoning      int
	UsageSource    string
	CostMicro      int64
	Currency       string
	PricingVersion string
}

// DecisionInput is the payload passed to a decision backend.
type DecisionInput struct {
	Route      RouteView
	Request    RequestView
	Candidates []DecisionCandidate
	Preference string
	TimeoutSec int
}

// DecisionCandidate identifies a target by stable ID with a unique label.
type DecisionCandidate struct {
	TargetID       string
	Label          string
	Priority       int
	CostTier       string
	CapabilityTier string
}

// DecisionOutput is the normalized selection result of a decision backend.
type DecisionOutput struct {
	TargetID   string
	Label      string
	Reason     string
	Confidence *float64
	LatencyMs  int64
}

// LedgerEntry is one idempotent settlement record keyed by RequestID.
type LedgerEntry struct {
	RequestID                 string
	ClientRequestID           string
	TraceID                   string
	ProjectID                 string
	APIKeyID                  string
	RouteID                   string
	TargetID                  string
	ModelID                   string
	ProviderID                string
	Hour                      time.Time
	Success                   bool
	Status                    string
	ErrorCode                 string
	IsTest                    bool
	AttemptsCount             int
	DecisionRequests          int
	DecisionOutcome           string
	DecisionFailures          int
	DecisionTimeouts          int
	DecisionPriorityFallbacks int
	DecisionTokens            int
	DecisionCostMicro         int64
	FallbackCount             int
	HealthSkippedCount        int
	InputTokens               int
	UncachedInputTokens       int
	CachedReadTokens          int
	CacheWriteTokens          int
	OutputTokens              int
	ReasoningTokens           int
	CostMicro                 int64
	Currency                  string
	UsageSource               string
	LatencyMs                 int
	TTFTMs                    int
	StartedAt                 time.Time
	SettledAt                 time.Time
}

// RequestRecord is the asynchronous observability record of one request.
type RequestRecord struct {
	RequestID  string
	ProjectID  string
	RouteID    string
	TargetID   string
	ModelID    string
	ProviderID string
	Status     string
	ErrorCode  string
	LatencyMs  int64
	Attempts   []AttemptRequest
}

// HealthEvent describes a credential/strategy health transition.
type HealthEvent struct {
	ScopeType string
	ScopeID   string
	EventType string
	Reason    string
	Until     time.Time
	RequestID string
}

// APIKeyView is the authenticated API key identity needed by the resolver.
type APIKeyView struct {
	ID                 string
	ProjectID          string
	AllowAllRoutes     bool
	AuthorizedRouteIDs []string
}

// RouteAllowed reports whether this key may call routeID.
func (k *APIKeyView) RouteAllowed(routeID string) bool {
	if k == nil {
		return false
	}
	if k.AllowAllRoutes {
		return true
	}
	for _, id := range k.AuthorizedRouteIDs {
		if id == routeID {
			return true
		}
	}
	return false
}

// SkippedTarget explains why a candidate target was filtered out before selection.
type SkippedTarget struct {
	TargetID string
	Reason   string
}

// RequestPlan is the explainable output of Resolver.Resolve.
type RequestPlan struct {
	Route          RouteView
	Targets        []TargetView
	Selection      Selection
	SelectedTarget *TargetView
	Credentials    map[string][]CredentialView
	SkippedTargets []SkippedTarget
}

// AttemptRequest is extended with the business request context passed to adapters.
type AttemptContext struct {
	RequestID string
	Endpoint  string
	Protocol  string
	Stream    bool
	Body      []byte
}
