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
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	RouteStatusAvailable   = "available"
	RouteStatusDegraded    = "degraded"
	RouteStatusUnavailable = "unavailable"
)

// PerformRecoverStrategy manually clears a route's decision strategy cooldown.
func (routing *SAiRouting) PerformRecoverStrategy(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiRoutingRecoverStrategyInput,
) (jsonutils.JSONObject, error) {
	actor := "recover-strategy-" + db.DefaultUUIDGenerator()
	if userCred != nil && strings.TrimSpace(userCred.GetUserId()) != "" {
		actor = "recover-strategy-" + userCred.GetUserId() + "-" + db.DefaultUUIDGenerator()
	}
	if err := RecoverRouteStrategy(routing.Id, actor); err != nil {
		return nil, errors.Wrap(err, "RecoverRouteStrategy")
	}
	return jsonutils.Marshal(api.AiRoutingRecoverStrategyOutput{
		Id:             routing.Id,
		StrategyStatus: HealthStatusActive,
	}), nil
}

// RouteEffectiveStatus derives route availability from config and persisted health.
func RouteEffectiveStatus(ctx context.Context, routing *SAiRouting) (string, []string) {
	_ = ctx
	reasons := make([]string, 0, 4)
	if routing == nil {
		return RouteStatusUnavailable, []string{"route_not_found"}
	}
	if !routing.GetEnabled() {
		return RouteStatusUnavailable, []string{"route_disabled"}
	}
	targets := make([]SAiRoutingModel, 0, 8)
	if err := AiRoutingModelManager.Query().Equals("ai_routing_id", routing.Id).All(&targets); err != nil {
		return RouteStatusUnavailable, []string{"target_query_failed"}
	}
	enabledTargets := 0
	usableTargets := 0
	for i := range targets {
		t := &targets[i]
		if !t.Enabled.IsTrue() {
			continue
		}
		enabledTargets++
		modelObj, err := AiModelManager.FetchById(t.AiModelId)
		if err != nil {
			reasons = append(reasons, "target_model_missing")
			continue
		}
		mdl := modelObj.(*SAiModel)
		if !mdl.GetEnabled() {
			reasons = append(reasons, "target_model_disabled")
			continue
		}
		providerObj, err := AiProviderManager.FetchById(mdl.AiProviderId)
		if err != nil {
			reasons = append(reasons, "target_provider_missing")
			continue
		}
		prov := providerObj.(*SAiProvider)
		if !prov.GetEnabled() {
			reasons = append(reasons, "target_provider_disabled")
			continue
		}
		if !providerHasUsableCredential(prov.Id, mdl.ModelKey, time.Now().UTC()) {
			reasons = append(reasons, "no_enabled_credential")
			continue
		}
		usableTargets++
	}
	if enabledTargets == 0 {
		return RouteStatusUnavailable, []string{"no_enabled_target"}
	}
	if usableTargets == 0 {
		return RouteStatusUnavailable, uniqueStrings(reasons)
	}
	strategy := EffectiveRouteStrategy(routing)
	now := time.Now().UTC()
	if strategy.EffectiveType() == api.AiRouteStrategyTypeDecision {
		cooldownActive := !routing.StrategyCooldownUntil.IsZero() && routing.StrategyCooldownUntil.After(now)
		if cooldownActive || strategy.OnError == api.AiRouteStrategyOnErrorFail {
			backendUnavailable := cooldownActive || !decisionModelAvailable(ctx, strategy.ModelID)
			if backendUnavailable {
				if strategy.OnError == api.AiRouteStrategyOnErrorFail {
					reasons = append(reasons, "decision_unavailable")
					return RouteStatusUnavailable, uniqueStrings(reasons)
				}
				reasons = append(reasons, "decision_skipped")
			}
		}
	}
	if usableTargets < enabledTargets || len(reasons) > 0 {
		return RouteStatusDegraded, uniqueStrings(reasons)
	}
	return RouteStatusAvailable, nil
}

func providerHasUsableCredential(providerID, modelKey string, now time.Time) bool {
	keys := make([]SAiKey, 0, 8)
	if err := AiKeyManager.Query().Equals("ai_provider_id", providerID).Equals("enabled", true).All(&keys); err != nil {
		return false
	}
	for i := range keys {
		k := &keys[i]
		if strings.TrimSpace(k.GetSecret()) == "" || k.Weight <= 0 {
			continue
		}
		if !aiKeyAcceptsModel(k, modelKey) {
			continue
		}
		h := deriveAiKeyHealth(k)
		if h.Status == HealthStatusInvalid || h.Status == HealthStatusQuotaExhausted {
			continue
		}
		if h.Status == HealthStatusCooldown && h.CooldownUntil.After(now) {
			continue
		}
		return true
	}
	return false
}

func decisionModelAvailable(ctx context.Context, modelID string) bool {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return false
	}
	mdlObj, err := AiModelManager.FetchById(modelID)
	if err != nil {
		return false
	}
	mdl := mdlObj.(*SAiModel)
	if !mdl.GetEnabled() {
		return false
	}
	provObj, err := AiProviderManager.FetchById(mdl.AiProviderId)
	if err != nil {
		return false
	}
	prov := provObj.(*SAiProvider)
	if !prov.GetEnabled() {
		return false
	}
	return providerHasUsableCredential(prov.Id, mdl.ModelKey, time.Now().UTC())
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// ensure httperrors import stays used if future validation added.
var _ = httperrors.ErrInputParameter
