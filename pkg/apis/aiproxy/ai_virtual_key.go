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
	"time"

	"yunion.io/x/pkg/tristate"

	"yunion.io/x/onecloud/pkg/apis"
)

// SAiVirtualKeyLimits constrains which catalog providers a virtual key may route to,
// caps client max_tokens, and configures request rate (approximate per-minute token bucket).
//
// AllowedAiProviderIds: when non-empty, the resolved ai_provider must match one entry by id or name (case-insensitive for name).
// When empty, any provider allowed by routing applies.
//
// MaxTokensPerRequest: when > 0, caps the JSON body max_tokens (missing max_tokens is set to this value).
//
// RequestsPerMinute: when > 0, enforces an approximate per-minute limit per virtual key row (in-process; multi-replica deployments need external limiting).
type SAiVirtualKeyLimits struct {
	AllowedAiProviderIds []string `json:"allowed_ai_provider_ids,omitempty"`
	MaxTokensPerRequest  int      `json:"max_tokens_per_request,omitempty"`
	RequestsPerMinute    int      `json:"requests_per_minute,omitempty"`
	// TokensPerMinute is a soft limit based on settled usage in the current UTC minute.
	TokensPerMinute int `json:"tokens_per_minute,omitempty"`
	// Quota is a soft settled-usage limit (unit cost|tokens, window total|day|month).
	Quota *SAiVirtualKeyQuota `json:"quota,omitempty"`
}

const (
	VirtualKeyQuotaUnitCost   = "cost"
	VirtualKeyQuotaUnitTokens = "tokens"

	VirtualKeyQuotaWindowTotal = "total"
	VirtualKeyQuotaWindowDay   = "day"
	VirtualKeyQuotaWindowMonth = "month"
)

// SAiVirtualKeyQuota is the soft usage quota configuration on an API key.
type SAiVirtualKeyQuota struct {
	Unit   string `json:"unit"`
	Amount int64  `json:"amount"`
	Window string `json:"window"`
}

// NormalizeVirtualKeyQuota validates and canonicalizes a quota config.
func NormalizeVirtualKeyQuota(q *SAiVirtualKeyQuota) (*SAiVirtualKeyQuota, error) {
	if q == nil {
		return nil, nil
	}
	out := *q
	out.Unit = strings.ToLower(strings.TrimSpace(out.Unit))
	out.Window = strings.ToLower(strings.TrimSpace(out.Window))
	if out.Unit == "" {
		out.Unit = VirtualKeyQuotaUnitCost
	}
	if out.Unit != VirtualKeyQuotaUnitCost && out.Unit != VirtualKeyQuotaUnitTokens {
		return nil, fmt.Errorf("limits.quota.unit must be cost or tokens")
	}
	if out.Window == "" {
		out.Window = VirtualKeyQuotaWindowTotal
	}
	switch out.Window {
	case VirtualKeyQuotaWindowTotal, VirtualKeyQuotaWindowDay, VirtualKeyQuotaWindowMonth:
	default:
		return nil, fmt.Errorf("limits.quota.window must be total, day or month")
	}
	if out.Amount < 0 {
		return nil, fmt.Errorf("limits.quota.amount must be >= 0")
	}
	if out.Amount == 0 {
		return nil, nil
	}
	return &out, nil
}

// String implements gotypes.ISerializable for sqlchemy JSON columns.
func (l *SAiVirtualKeyLimits) String() string {
	if l == nil {
		return "{}"
	}
	b, err := json.Marshal(l)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// IsZero implements gotypes.ISerializable.
func (l *SAiVirtualKeyLimits) IsZero() bool {
	if l == nil {
		return true
	}
	return len(l.AllowedAiProviderIds) == 0 && l.MaxTokensPerRequest == 0 &&
		l.RequestsPerMinute == 0 && l.TokensPerMinute == 0 && l.Quota == nil
}

type AiVirtualKeyListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	VirtualKey string `json:"virtual_key"`
	UserId     string `json:"user_id"`
}

type AiVirtualKeyCreateInput struct {
	apis.VirtualResourceCreateInput

	// OwnerId is the owning user; defaults to the creating user when empty.
	OwnerId string `json:"owner_id"`
	// VirtualKey is optional; when empty a unique sk- prefixed key is generated.
	VirtualKey     string               `json:"virtual_key"`
	Limits         *SAiVirtualKeyLimits `json:"limits"`
	Enabled        tristate.TriState    `json:"enabled"`
	AllowAllRoutes *bool                `json:"allow_all_routes,omitempty"`
	ExpiresAt      time.Time            `json:"expires_at,omitempty"`
}

type AiVirtualKeyUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	OwnerId        string               `json:"owner_id"`
	VirtualKey     string               `json:"virtual_key"`
	Limits         *SAiVirtualKeyLimits `json:"limits"`
	Enabled        tristate.TriState    `json:"enabled"`
	AllowAllRoutes *bool                `json:"allow_all_routes,omitempty"`
	ExpiresAt      time.Time            `json:"expires_at,omitempty"`
}

type AiVirtualKeyDetails struct {
	apis.VirtualResourceDetails

	OwnerId   string `json:"owner_id"`
	OwnerName string `json:"owner_name"`
	// VirtualKey is returned only once in the create response; list/get omit it.
	VirtualKey         string               `json:"virtual_key,omitempty"`
	SecretPrefix       string               `json:"secret_prefix"`
	AllowAllRoutes     bool                 `json:"allow_all_routes"`
	ExpiresAt          time.Time            `json:"expires_at,omitempty"`
	RevokedAt          time.Time            `json:"revoked_at,omitempty"`
	LastUsedAt         time.Time            `json:"last_used_at,omitempty"`
	Limits             *SAiVirtualKeyLimits `json:"limits"`
	AuthorizedRouteIds []string             `json:"authorized_route_ids,omitempty"`
	QuotaUsed          int64                `json:"quota_used,omitempty"`
	QuotaAmount        int64                `json:"quota_amount,omitempty"`
	QuotaRemaining     int64                `json:"quota_remaining,omitempty"`
	QuotaResetAt       time.Time            `json:"quota_reset_at,omitempty"`
	Enabled            bool                 `json:"enabled"`
}

type AiVirtualKeyRotateInput struct {
	// GracePeriodSeconds keeps the previous secret valid (0-86400, default 3600 when omitted).
	GracePeriodSeconds *int `json:"grace_period_seconds,omitempty"`
}

type AiVirtualKeyRotateOutput struct {
	Id                string    `json:"id"`
	Name              string    `json:"name"`
	VirtualKey        string    `json:"virtual_key"`
	SecretPrefix      string    `json:"secret_prefix"`
	PreviousExpiresAt time.Time `json:"previous_expires_at,omitempty"`
	ExpiresAt         time.Time `json:"expires_at,omitempty"`
}

type AiVirtualKeyRevokeInput struct{}

type AiVirtualKeyRevokeOutput struct {
	Id        string    `json:"id"`
	RevokedAt time.Time `json:"revoked_at"`
}

// AiVirtualKeyRevealInput is the empty body for the audited reveal action.
type AiVirtualKeyRevealInput struct{}

// AiVirtualKeyRevealOutput returns the current plaintext secret for an
// authorized reveal request. list/get never return this field.
type AiVirtualKeyRevealOutput struct {
	Id           string    `json:"id"`
	Name         string    `json:"name"`
	VirtualKey   string    `json:"virtual_key"`
	SecretPrefix string    `json:"secret_prefix"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
}

type AiVirtualKeySetRoutesInput struct {
	// Routes accepts ai_routing ids or names in the key's project; replaces the explicit authorization set.
	Routes []string `json:"routes"`
}

type AiVirtualKeySetRoutesOutput struct {
	Id       string   `json:"id"`
	RouteIds []string `json:"route_ids"`
}
