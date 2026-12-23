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
	AiRouteStrategyVersion = 1

	AiRouteStrategyTypePriority = "priority"
	AiRouteStrategyTypeDecision = "decision"

	AiRouteStrategyOnErrorPriority = "priority"
	AiRouteStrategyOnErrorFail     = "fail"

	AiRouteStrategyDefaultMaxAttempts    = 3
	AiRouteStrategyMinMaxAttempts        = 1
	AiRouteStrategyMaxMaxAttempts        = 8
	AiRouteStrategyDefaultTimeoutSeconds = 3
	AiRouteStrategyMinTimeoutSeconds     = 1
	AiRouteStrategyMaxTimeoutSeconds     = 30
	AiRouteStrategyMaxRequestTimeoutSecs = 3600
)

// AiRouteStrategy is the typed route selection policy stored on ai_routing.strategy.
type AiRouteStrategy struct {
	Version               int    `json:"version,omitempty"`
	Type                  string `json:"type,omitempty"`
	ModelID               string `json:"model_id,omitempty"`
	Preference            string `json:"preference,omitempty"`
	TimeoutSeconds        int    `json:"timeout_seconds,omitempty"`
	OnError               string `json:"on_error,omitempty"`
	MaxAttempts           int    `json:"max_attempts,omitempty"`
	RequestTimeoutSeconds int    `json:"request_timeout_seconds,omitempty"`
}

// String implements gotypes.ISerializable for sqlchemy JSON/compound columns.
func (s *AiRouteStrategy) String() string {
	if s == nil {
		return "{}"
	}
	b, err := json.Marshal(s)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// IsZero implements gotypes.ISerializable.
func (s *AiRouteStrategy) IsZero() bool {
	if s == nil {
		return true
	}
	return s.Version == 0 && strings.TrimSpace(s.Type) == "" &&
		strings.TrimSpace(s.ModelID) == "" && strings.TrimSpace(s.Preference) == "" &&
		s.TimeoutSeconds == 0 && strings.TrimSpace(s.OnError) == "" &&
		s.MaxAttempts == 0 && s.RequestTimeoutSeconds == 0
}

// EffectiveType returns the normalized strategy type (default priority).
func (s *AiRouteStrategy) EffectiveType() string {
	if s == nil || strings.TrimSpace(s.Type) == "" {
		return AiRouteStrategyTypePriority
	}
	return strings.ToLower(strings.TrimSpace(s.Type))
}

// NormalizeAiRouteStrategy validates and fills defaults for a strategy.
func NormalizeAiRouteStrategy(in *AiRouteStrategy) (*AiRouteStrategy, error) {
	if in == nil {
		return &AiRouteStrategy{
			Version:     AiRouteStrategyVersion,
			Type:        AiRouteStrategyTypePriority,
			MaxAttempts: AiRouteStrategyDefaultMaxAttempts,
		}, nil
	}
	out := *in
	if out.Version == 0 {
		out.Version = AiRouteStrategyVersion
	}
	if out.Version != AiRouteStrategyVersion {
		return nil, fmt.Errorf("strategy.version must be %d, got %d", AiRouteStrategyVersion, out.Version)
	}
	out.Type = strings.ToLower(strings.TrimSpace(out.Type))
	if out.Type == "" {
		out.Type = AiRouteStrategyTypePriority
	}
	if out.MaxAttempts == 0 {
		out.MaxAttempts = AiRouteStrategyDefaultMaxAttempts
	}
	if out.MaxAttempts < AiRouteStrategyMinMaxAttempts || out.MaxAttempts > AiRouteStrategyMaxMaxAttempts {
		return nil, fmt.Errorf("strategy.max_attempts must be between %d and %d", AiRouteStrategyMinMaxAttempts, AiRouteStrategyMaxMaxAttempts)
	}
	if out.RequestTimeoutSeconds < 0 || out.RequestTimeoutSeconds > AiRouteStrategyMaxRequestTimeoutSecs {
		return nil, fmt.Errorf("strategy.request_timeout_seconds must be between 0 and %d", AiRouteStrategyMaxRequestTimeoutSecs)
	}
	switch out.Type {
	case AiRouteStrategyTypePriority:
		out.ModelID = ""
		out.Preference = ""
		out.TimeoutSeconds = 0
		out.OnError = ""
		return &out, nil
	case AiRouteStrategyTypeDecision:
		out.ModelID = strings.TrimSpace(out.ModelID)
		if out.ModelID == "" {
			return nil, fmt.Errorf("strategy.model_id is required for decision strategy")
		}
		out.Preference = strings.ToLower(strings.TrimSpace(out.Preference))
		if out.Preference == "" {
			out.Preference = AiRoutingRouterPreferenceBalanced
		}
		switch out.Preference {
		case AiRoutingRouterPreferenceBalanced, AiRoutingRouterPreferenceCapability, AiRoutingRouterPreferenceCost:
		default:
			return nil, fmt.Errorf("invalid strategy.preference %q", in.Preference)
		}
		if out.TimeoutSeconds == 0 {
			out.TimeoutSeconds = AiRouteStrategyDefaultTimeoutSeconds
		}
		if out.TimeoutSeconds < AiRouteStrategyMinTimeoutSeconds || out.TimeoutSeconds > AiRouteStrategyMaxTimeoutSeconds {
			return nil, fmt.Errorf("strategy.timeout_seconds must be between %d and %d", AiRouteStrategyMinTimeoutSeconds, AiRouteStrategyMaxTimeoutSeconds)
		}
		out.OnError = strings.ToLower(strings.TrimSpace(out.OnError))
		if out.OnError == "" {
			out.OnError = AiRouteStrategyOnErrorPriority
		}
		switch out.OnError {
		case AiRouteStrategyOnErrorPriority, AiRouteStrategyOnErrorFail:
		default:
			return nil, fmt.Errorf("invalid strategy.on_error %q", in.OnError)
		}
		return &out, nil
	default:
		return nil, fmt.Errorf("invalid strategy.type %q, must be %s or %s", in.Type, AiRouteStrategyTypePriority, AiRouteStrategyTypeDecision)
	}
}
