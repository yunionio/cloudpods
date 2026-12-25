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
	"fmt"
	"sort"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	HealthReasonClassModelDisabled    = "model_disabled"
	HealthReasonClassProviderDisabled = "provider_disabled"
	HealthReasonClassRouteDisabled    = "route_disabled"
)

var (
	writeRouteDisabledHealthEvent = WriteAiHealthEvent
	routeIDsAffectedByModelIDs    = findRouteIDsAffectedByModelIDs
	modelIDsForAiProvider         = listModelIDsByProvider
)

func disabledHealthActionID(prefix string, userCred mcclient.TokenCredential) string {
	if userCred != nil {
		if actor := strings.TrimSpace(userCred.GetUserId()); actor != "" {
			return prefix + "-" + actor + "-" + db.DefaultUUIDGenerator()
		}
	}
	return prefix + "-" + db.DefaultUUIDGenerator()
}

// collectAffectedRouteIDsForModels selects enabled routes that either bind one
// of the disabled models as an enabled target or use one as their decision model.
// Callers pass already filtered bindings/routings from DB queries; this pure
// helper keeps the selection rules testable.
func collectAffectedRouteIDsForModels(
	modelIDSet map[string]bool,
	bindings []SAiRoutingModel,
	routings []SAiRouting,
) []string {
	if len(modelIDSet) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	for i := range bindings {
		routeID := strings.TrimSpace(bindings[i].AiRoutingId)
		if routeID == "" || !modelIDSet[bindings[i].AiModelId] {
			continue
		}
		seen[routeID] = true
	}
	for i := range routings {
		routing := &routings[i]
		routeID := strings.TrimSpace(routing.Id)
		if routeID == "" {
			continue
		}
		strategy := EffectiveRouteStrategy(routing)
		if strategy == nil || strategy.EffectiveType() != api.AiRouteStrategyTypeDecision {
			continue
		}
		if modelIDSet[strings.TrimSpace(strategy.ModelID)] {
			seen[routeID] = true
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func listModelIDsByProvider(providerID string) ([]string, error) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return nil, nil
	}
	models := make([]SAiModel, 0, 8)
	if err := AiModelManager.Query("id").Equals("ai_provider_id", providerID).All(&models); err != nil {
		return nil, errors.Wrap(err, "list ai_models for disabled provider health")
	}
	ids := make([]string, 0, len(models))
	for i := range models {
		if id := strings.TrimSpace(models[i].Id); id != "" {
			ids = append(ids, id)
		}
	}
	return uniqueNonEmptyStrings(ids), nil
}

func findRouteIDsAffectedByModelIDs(modelIDs []string) ([]string, error) {
	ids := uniqueNonEmptyStrings(modelIDs)
	if len(ids) == 0 {
		return nil, nil
	}
	modelSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		modelSet[id] = true
	}
	bindings := make([]SAiRoutingModel, 0, 8)
	if err := AiRoutingModelManager.Query("ai_routing_id", "ai_model_id").In("ai_model_id", ids).Equals("enabled", true).All(&bindings); err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models for disabled target health")
	}
	routings := make([]SAiRouting, 0, 8)
	if err := AiRoutingManager.Query("id", "strategy").Equals("enabled", true).IsFalse("deleted").IsNotNull("strategy").All(&routings); err != nil {
		return nil, errors.Wrap(err, "list ai_routings for disabled strategy model health")
	}
	return collectAffectedRouteIDsForModels(modelSet, bindings, routings), nil
}

func recordRouteDisabledHealthEvents(routeIDs []string, reasonClass, reason, actionID string) {
	actionID = strings.TrimSpace(actionID)
	reasonClass = strings.TrimSpace(reasonClass)
	reason = strings.TrimSpace(reason)
	for _, routeID := range uniqueNonEmptyStrings(routeIDs) {
		_ = writeRouteDisabledHealthEvent(
			HealthScopeRouteStrategy,
			routeID,
			HealthEventDisabled,
			reasonClass,
			reason,
			time.Time{},
			actionID,
		)
	}
}

func recordModelDisabledHealthEvents(model *SAiModel, actionID string) error {
	if model == nil || strings.TrimSpace(model.Id) == "" {
		return nil
	}
	routeIDs, err := routeIDsAffectedByModelIDs([]string{model.Id})
	if err != nil {
		return err
	}
	if len(routeIDs) == 0 {
		return nil
	}
	label := strings.TrimSpace(model.ModelKey)
	if label == "" {
		label = strings.TrimSpace(model.Name)
	}
	if label == "" {
		label = strings.TrimSpace(model.Id)
	}
	reason := fmt.Sprintf("ai_model %s (%s) disabled", label, model.Id)
	recordRouteDisabledHealthEvents(routeIDs, HealthReasonClassModelDisabled, reason, actionID)
	return nil
}

func recordProviderDisabledHealthEvents(provider *SAiProvider, actionID string) error {
	if provider == nil || strings.TrimSpace(provider.Id) == "" {
		return nil
	}
	modelIDs, err := modelIDsForAiProvider(provider.Id)
	if err != nil {
		return err
	}
	if len(modelIDs) == 0 {
		return nil
	}
	routeIDs, err := routeIDsAffectedByModelIDs(modelIDs)
	if err != nil {
		return err
	}
	if len(routeIDs) == 0 {
		return nil
	}
	label := strings.TrimSpace(provider.Name)
	if label == "" {
		label = strings.TrimSpace(provider.ProviderKey)
	}
	if label == "" {
		label = strings.TrimSpace(provider.Id)
	}
	reason := fmt.Sprintf("ai_provider %s (%s) disabled", label, provider.Id)
	recordRouteDisabledHealthEvents(routeIDs, HealthReasonClassProviderDisabled, reason, actionID)
	return nil
}

func recordRoutingTargetDisabledHealthEvent(target *SAiRoutingModel, actionID string) {
	if target == nil || strings.TrimSpace(target.AiRoutingId) == "" {
		return
	}
	label := strings.TrimSpace(target.Name)
	if label == "" {
		label = strings.TrimSpace(target.AiModelId)
	}
	if label == "" {
		label = strings.TrimSpace(target.Id)
	}
	reason := fmt.Sprintf("ai_routing_model %s (%s) for ai_model %s disabled", label, target.Id, target.AiModelId)
	recordRouteDisabledHealthEvents([]string{target.AiRoutingId}, HealthReasonClassModelDisabled, reason, actionID)
}

func recordRoutingDisabledHealthEvent(routing *SAiRouting, actionID string) {
	if routing == nil || strings.TrimSpace(routing.Id) == "" {
		return
	}
	label := strings.TrimSpace(routing.Name)
	if label == "" {
		label = strings.TrimSpace(routing.ModelKey)
	}
	if label == "" {
		label = strings.TrimSpace(routing.Id)
	}
	reason := fmt.Sprintf("ai_routing %s (%s) disabled", label, routing.Id)
	recordRouteDisabledHealthEvents([]string{routing.Id}, HealthReasonClassRouteDisabled, reason, actionID)
}
