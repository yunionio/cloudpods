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

package models

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

// DBAPIKeyStore implements engine.APIKeyStore against ai_virtual_key rows.
type DBAPIKeyStore struct{}

func (DBAPIKeyStore) Authenticate(ctx context.Context, secret string) (*engine.APIKeyView, error) {
	_ = ctx
	vk, err := loadEnabledVirtualKey(secret)
	if err != nil {
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "revoked"):
			return nil, engine.NewPublicError(engine.ErrCodeAPIKeyRevoked, "api key revoked")
		case strings.Contains(msg, "expired"):
			return nil, engine.NewPublicError(engine.ErrCodeAPIKeyExpired, "api key expired")
		default:
			return nil, engine.NewPublicError(engine.ErrCodeInvalidAPIKey, "invalid api key")
		}
	}
	view := &engine.APIKeyView{
		ID:             vk.Id,
		ProjectID:      vk.ProjectId,
		AllowAllRoutes: vk.AllowAllRoutes,
	}
	if !vk.AllowAllRoutes {
		ids, err := ApiKeyAuthorizedRouteIds(context.Background(), vk.Id)
		if err != nil {
			return nil, errors.Wrap(err, "DBAPIKeyStore.Authenticate list routes")
		}
		view.AuthorizedRouteIDs = ids
	}
	return view, nil
}

// DBRouteStore implements engine.RouteStore against route/model/provider/key tables.
type DBRouteStore struct{}

func (DBRouteStore) FindRoute(ctx context.Context, projectID, name string) (*engine.RouteView, error) {
	_ = ctx
	projectID = strings.TrimSpace(projectID)
	name = strings.TrimSpace(name)
	if projectID == "" || name == "" {
		return nil, nil
	}
	routing := &SAiRouting{}
	q := AiRoutingManager.Query().Equals("tenant_id", projectID).Equals("model_key", name)
	if err := q.First(routing); err != nil {
		if err != sql.ErrNoRows {
			return nil, errors.Wrap(err, "DBRouteStore.FindRoute")
		}
		// model_key matching is exact and case-insensitive.
		rows := make([]SAiRouting, 0, 8)
		if err2 := AiRoutingManager.Query().Equals("tenant_id", projectID).All(&rows); err2 != nil {
			return nil, errors.Wrap(err2, "DBRouteStore.FindRoute case-insensitive")
		}
		found := false
		for i := range rows {
			if strings.EqualFold(strings.TrimSpace(rows[i].ModelKey), name) {
				routing = &rows[i]
				found = true
				break
			}
		}
		if !found {
			return nil, nil
		}
	}
	strategy := EffectiveRouteStrategy(routing)
	health := engine.HealthState{
		Status:            HealthStatusActive,
		CooldownUntil:     routing.StrategyCooldownUntil,
		LastError:         routing.StrategyLastError,
		LastFailureAt:     routing.StrategyLastFailureAt,
		ConsecutiveFailed: routing.StrategyConsecutiveFailures,
	}
	if !routing.StrategyCooldownUntil.IsZero() && routing.StrategyCooldownUntil.After(time.Now().UTC()) {
		health.Status = HealthStatusCooldown
	}
	return &engine.RouteView{
		ID:        routing.Id,
		ProjectID: routing.ProjectId,
		Name:      routing.Name,
		Enabled:   routing.GetEnabled(),
		Strategy: engine.Strategy{
			Type:                  strategy.EffectiveType(),
			ModelID:               strategy.ModelID,
			Preference:            strategy.Preference,
			TimeoutSeconds:        strategy.TimeoutSeconds,
			OnError:               strategy.OnError,
			MaxAttempts:           strategy.MaxAttempts,
			RequestTimeoutSeconds: strategy.RequestTimeoutSeconds,
		},
		Health: health,
	}, nil
}

func (DBRouteStore) ListTargets(ctx context.Context, routeID string) ([]engine.TargetView, error) {
	_ = ctx
	rows := make([]SAiRoutingModel, 0, 8)
	if err := AiRoutingModelManager.Query().Equals("ai_routing_id", routeID).All(&rows); err != nil {
		return nil, errors.Wrap(err, "DBRouteStore.ListTargets")
	}
	out := make([]engine.TargetView, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		tv := engine.TargetView{
			ID:       row.Id,
			RouteID:  row.AiRoutingId,
			ModelID:  row.AiModelId,
			Priority: row.Priority,
			Weight:   row.Weight,
			Enabled:  row.Enabled.IsTrue(),
		}
		modelObj, err := AiModelManager.FetchById(row.AiModelId)
		if err != nil {
			tv.Enabled = false
			out = append(out, tv)
			continue
		}
		mdl := modelObj.(*SAiModel)
		tv.ProviderID = mdl.AiProviderId
		tv.ModelKey = mdl.ModelKey
		category := ""
		if mdl.Config != nil {
			category = mdl.Config.NormalizedCategory()
		}
		tv.Endpoints = mdl.SupportedEndpoints
		if len(tv.Endpoints) == 0 {
			tv.Endpoints, _ = api.NormalizeModelEndpoints(nil, category)
		}
		if !mdl.GetEnabled() {
			tv.Enabled = false
		}
		if provObj, err := AiProviderManager.FetchById(mdl.AiProviderId); err != nil {
			tv.Enabled = false
		} else if !provObj.(*SAiProvider).GetEnabled() {
			tv.Enabled = false
		}
		out = append(out, tv)
	}
	return out, nil
}

func (DBRouteStore) ListCredentials(ctx context.Context, providerID, modelKey string) ([]engine.CredentialView, error) {
	_ = ctx
	keys := make([]SAiKey, 0, 16)
	if err := AiKeyManager.Query().Equals("ai_provider_id", providerID).Equals("enabled", true).All(&keys); err != nil {
		return nil, errors.Wrap(err, "DBRouteStore.ListCredentials")
	}
	out := make([]engine.CredentialView, 0, len(keys))
	for i := range keys {
		k := &keys[i]
		if strings.TrimSpace(k.GetSecret()) == "" {
			continue
		}
		if k.Weight <= 0 {
			continue
		}
		if !aiKeyAcceptsModel(k, modelKey) {
			continue
		}
		h := deriveAiKeyHealth(k)
		out = append(out, engine.CredentialView{
			ID:               k.Id,
			ProviderID:       k.AiProviderId,
			Name:             k.Name,
			Priority:         baseAiKeyPriority(k),
			Weight:           effectiveAiKeyWeight(k),
			Enabled:          k.GetEnabled(),
			AllowedModelKeys: k.AllowedModelKeys,
			BlockedModelKeys: k.BlockedModelKeys,
			Health: engine.HealthState{
				Status:            h.Status,
				CooldownUntil:     h.CooldownUntil,
				LastError:         h.LastError,
				LastFailureAt:     h.LastFailureAt,
				LastSuccessAt:     h.LastSuccessAt,
				ConsecutiveFailed: h.ConsecutiveFailed,
			},
		})
	}
	return out, nil
}

// DBRouteHealthStore implements engine.RouteHealthStore.
type DBRouteHealthStore struct{}

func (DBRouteHealthStore) MarkSuccess(ctx context.Context, routeID string, attemptStartedAt time.Time) error {
	return markRouteStrategySuccessDB(ctx, routeID, attemptStartedAt)
}

func (DBRouteHealthStore) MarkFailure(ctx context.Context, routeID, reason, requestID string) error {
	return markRouteStrategyFailureDB(ctx, routeID, reason, requestID)
}

// DBUsageSettler implements engine.UsageSettler.
type DBUsageSettler struct{}

func (DBUsageSettler) Settle(ctx context.Context, entry engine.LedgerEntry) error {
	return SettleUsageLedger(ctx, entry)
}
