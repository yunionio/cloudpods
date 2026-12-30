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
	AiKeySourceManual         = "manual"
	AiKeySourceProviderCreate = "provider_create"
)

type AiKeyListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	AiProviderId string `json:"ai_provider_id"`
	Priority     int    `json:"priority"`
	Weight       int    `json:"weight"`
}

type AiKeyCreateInput struct {
	apis.VirtualResourceCreateInput
	apis.EnabledBaseResourceCreateInput

	AiProviderId     string   `json:"ai_provider_id"`
	Secret           string   `json:"secret"`
	Weight           int      `json:"weight"`
	Priority         int      `json:"priority,omitzero"`
	AllowedModelKeys []string `json:"allowed_model_keys,omitempty"`
	BlockedModelKeys []string `json:"blocked_model_keys,omitempty"`
	// Source records how the credential was created (manual/provider_create).
	Source string `json:"source,omitempty"`
}

type AiKeyUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	AiProviderId     string   `json:"ai_provider_id"`
	Secret           string   `json:"secret"`
	Weight           *int     `json:"weight,omitempty"`
	Priority         *int     `json:"priority,omitempty"`
	AllowedModelKeys []string `json:"allowed_model_keys,omitempty"`
	BlockedModelKeys []string `json:"blocked_model_keys,omitempty"`
	Enabled          *bool    `json:"enabled"`
}

type AiKeyDetails struct {
	apis.VirtualResourceDetails

	AiProviderId     string   `json:"ai_provider_id"`
	AiProviderName   string   `json:"ai_provider_name"`
	Weight           int      `json:"weight"`
	Priority         int      `json:"priority"`
	Source           string   `json:"source"`
	AllowedModelKeys []string `json:"allowed_model_keys"`
	BlockedModelKeys []string `json:"blocked_model_keys"`

	HealthStatus      string    `json:"health_status"`
	HealthReasonClass string    `json:"health_reason_class,omitempty"`
	CooldownUntil     time.Time `json:"cooldown_until,omitempty"`
	LastStatusCode    int       `json:"last_status_code,omitempty"`
	LastError         string    `json:"last_error,omitempty"`
	LastSuccessAt     time.Time `json:"last_success_at,omitempty"`
	LastFailureAt     time.Time `json:"last_failure_at,omitempty"`
	ConsecutiveFailed int       `json:"consecutive_failures"`
}

type AiKeyRecoverInput struct{}

type AiKeyRecoverOutput struct {
	Id           string `json:"id"`
	HealthStatus string `json:"health_status"`
}

// AiKeyRevealInput is the empty body for the audited credential secret reveal action.
type AiKeyRevealInput struct{}

// AiKeyRevealOutput returns the decrypted upstream credential secret for an
// authorized reveal request. list/get never return this field.
type AiKeyRevealOutput struct {
	Id           string `json:"id"`
	Name         string `json:"name"`
	AiProviderId string `json:"ai_provider_id,omitempty"`
	Secret       string `json:"secret"`
}
