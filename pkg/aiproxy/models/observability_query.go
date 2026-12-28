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

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

func scopedProjectID(userCred mcclient.TokenCredential, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if userCred == nil {
		return requested, nil
	}
	if userCred.HasSystemAdminPrivilege() {
		return requested, nil
	}
	projectID := strings.TrimSpace(userCred.GetProjectId())
	if projectID == "" {
		if requested != "" {
			return "", errors.Wrap(httperrors.ErrForbidden, "project scope is required")
		}
		return "", nil
	}
	if requested != "" && requested != projectID {
		return "", errors.Wrap(httperrors.ErrForbidden, "cannot query another project's records")
	}
	return projectID, nil
}

func (manager *SAiHealthEventManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.AiHealthEventListInput,
) (*sqlchemy.SQuery, error) {
	var err error
	q, err = manager.SModelBaseManager.ListItemFilter(ctx, q, userCred, input.ModelBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SModelBaseManager.ListItemFilter")
	}
	projectID, err := scopedProjectID(userCred, input.ProjectId)
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		q = q.Equals("project_id", projectID)
	}
	for column, value := range map[string]string{
		"scope_type":   input.ScopeType,
		"scope_id":     input.ScopeId,
		"event_type":   input.EventType,
		"reason_class": input.ReasonClass,
		"request_id":   input.RequestId,
	} {
		if v := strings.TrimSpace(value); v != "" {
			q = q.Equals(column, v)
		}
	}
	if credID := strings.TrimSpace(input.CredentialId); credID != "" {
		q = q.Equals("scope_type", HealthScopeKey).Equals("scope_id", credID)
	}
	if providerID := strings.TrimSpace(input.ProviderId); providerID != "" {
		scopes, err := healthEventScopesByProvider(providerID)
		if err != nil {
			return nil, err
		}
		q = filterHealthEventsByScopes(q, scopes, false)
	}
	if modelID := strings.TrimSpace(input.ModelId); modelID != "" {
		scopes, err := healthEventScopesByModel(modelID)
		if err != nil {
			return nil, err
		}
		q = filterHealthEventsByScopes(q, scopes, false)
	}
	if routeID := strings.TrimSpace(input.RouteId); routeID != "" {
		scopes, err := healthEventScopesByRoute(routeID)
		if err != nil {
			return nil, err
		}
		q = filterHealthEventsByScopes(q, scopes, true)
	}
	if !input.Since.IsZero() {
		q = q.GE("created_at", input.Since)
	}
	if !input.Until.IsZero() {
		q = q.LE("created_at", input.Until)
	}
	return q, nil
}

func (manager *SAiUsageRollupManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.AiUsageRollupListInput,
) (*sqlchemy.SQuery, error) {
	var err error
	q, err = manager.SModelBaseManager.ListItemFilter(ctx, q, userCred, input.ModelBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SModelBaseManager.ListItemFilter")
	}
	projectID, err := scopedProjectID(userCred, input.ProjectId)
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		q = q.Equals("project_id", projectID)
	}
	for column, value := range map[string]string{
		"hour":        input.Hour,
		"api_key_id":  input.ApiKeyId,
		"route_id":    input.RouteId,
		"target_id":   input.TargetId,
		"model_id":    input.ModelId,
		"provider_id": input.ProviderId,
	} {
		if v := strings.TrimSpace(value); v != "" {
			q = q.Equals(column, v)
		}
	}
	if v := strings.TrimSpace(input.SinceHour); v != "" {
		q = q.GE("hour", v)
	}
	if v := strings.TrimSpace(input.UntilHour); v != "" {
		q = q.LT("hour", v)
	}
	return q, nil
}

func (manager *SAiUsageLedgerManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.AiUsageLedgerListInput,
) (*sqlchemy.SQuery, error) {
	var err error
	q, err = manager.SModelBaseManager.ListItemFilter(ctx, q, userCred, input.ModelBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SModelBaseManager.ListItemFilter")
	}
	projectID, err := scopedProjectID(userCred, input.ProjectId)
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		q = q.Equals("project_id", projectID)
	}
	for column, value := range map[string]string{
		"request_id": input.RequestId,
		"api_key_id": input.ApiKeyId,
		"route_id":   input.RouteId,
		"status":     input.Status,
	} {
		if v := strings.TrimSpace(value); v != "" {
			q = q.Equals(column, v)
		}
	}
	if input.IsTest != nil {
		q = q.Equals("is_test", *input.IsTest)
	}
	if !input.SinceStart.IsZero() {
		q = q.GE("started_at", input.SinceStart)
	}
	if !input.UntilStart.IsZero() {
		q = q.LE("started_at", input.UntilStart)
	}
	return q, nil
}

func (manager *SAiUsageLatencyHistManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.AiUsageLatencyHistListInput,
) (*sqlchemy.SQuery, error) {
	var err error
	q, err = manager.SModelBaseManager.ListItemFilter(ctx, q, userCred, input.ModelBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SModelBaseManager.ListItemFilter")
	}
	projectID, err := scopedProjectID(userCred, input.ProjectId)
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		q = q.Equals("project_id", projectID)
	}
	for column, value := range map[string]string{
		"hour":        input.Hour,
		"api_key_id":  input.ApiKeyId,
		"route_id":    input.RouteId,
		"target_id":   input.TargetId,
		"model_id":    input.ModelId,
		"provider_id": input.ProviderId,
		"bucket":      input.Bucket,
	} {
		if v := strings.TrimSpace(value); v != "" {
			q = q.Equals(column, v)
		}
	}
	if v := strings.TrimSpace(input.SinceHour); v != "" {
		q = q.GE("hour", v)
	}
	if v := strings.TrimSpace(input.UntilHour); v != "" {
		q = q.LT("hour", v)
	}
	return q, nil
}

type healthEventScopeIDs struct {
	providerIDs    []string
	modelIDs       []string
	routeIDs       []string
	routeTargetIDs []string
	keyIDs         []string
}

func healthEventScopesByRoute(routeID string) (healthEventScopeIDs, error) {
	routeID = strings.TrimSpace(routeID)
	out := healthEventScopeIDs{routeIDs: []string{routeID}}
	if routeID == "" {
		return out, nil
	}
	routing := &SAiRouting{}
	routeErr := AiRoutingManager.Query("id", "strategy").Equals("id", routeID).First(routing)
	if routeErr != nil && routeErr != sql.ErrNoRows {
		return out, errors.Wrap(routeErr, "load ai_routing for health route filter")
	}
	entries, err := fetchAiRoutingModels(routeID, false)
	if err != nil {
		return out, errors.Wrap(err, "list ai_routing_models for health route filter")
	}
	targetIDs := make([]string, 0, len(entries))
	modelIDs := make([]string, 0, len(entries)+1)
	for i := range entries {
		if id := strings.TrimSpace(entries[i].Id); id != "" {
			targetIDs = append(targetIDs, id)
		}
		if id := strings.TrimSpace(entries[i].AiModelId); id != "" {
			modelIDs = append(modelIDs, id)
		}
	}
	if routeErr == nil {
		strategy := EffectiveRouteStrategy(routing)
		if strategy != nil && strategy.EffectiveType() == api.AiRouteStrategyTypeDecision {
			if id := strings.TrimSpace(strategy.ModelID); id != "" {
				modelIDs = append(modelIDs, id)
			}
		}
	}
	out.routeTargetIDs = uniqueNonEmptyStrings(targetIDs)
	out.modelIDs = uniqueNonEmptyStrings(modelIDs)
	providerIDs, err := aiProviderIDsByModelIDs(out.modelIDs)
	if err != nil {
		return out, err
	}
	out.providerIDs = providerIDs
	keyIDs, err := aiKeyIDsByProviderIDs(providerIDs)
	if err != nil {
		return out, err
	}
	out.keyIDs = keyIDs
	return out, nil
}

func healthEventScopesByProvider(providerID string) (healthEventScopeIDs, error) {
	providerID = strings.TrimSpace(providerID)
	out := healthEventScopeIDs{providerIDs: []string{providerID}}
	if providerID == "" {
		return out, nil
	}
	models := make([]SAiModel, 0, 8)
	if err := AiModelManager.RawQuery("id").Equals("ai_provider_id", providerID).All(&models); err != nil {
		return out, errors.Wrap(err, "list ai_models for health provider filter")
	}
	modelIDs := make([]string, 0, len(models))
	for i := range models {
		if id := strings.TrimSpace(models[i].Id); id != "" {
			modelIDs = append(modelIDs, id)
		}
	}
	out.modelIDs = uniqueNonEmptyStrings(modelIDs)
	targetIDs, err := aiRoutingTargetIDsByModelIDs(out.modelIDs)
	if err != nil {
		return out, err
	}
	out.routeTargetIDs = targetIDs
	keyIDs, err := aiKeyIDsByProviderIDs([]string{providerID})
	if err != nil {
		return out, err
	}
	out.keyIDs = keyIDs
	return out, nil
}

func healthEventScopesByModel(modelID string) (healthEventScopeIDs, error) {
	modelID = strings.TrimSpace(modelID)
	out := healthEventScopeIDs{modelIDs: []string{modelID}}
	if modelID == "" {
		return out, nil
	}
	mdl := &SAiModel{}
	err := AiModelManager.Query("id", "ai_provider_id").Equals("id", modelID).First(mdl)
	if err != nil && err != sql.ErrNoRows {
		return out, errors.Wrap(err, "load ai_model for health model filter")
	}
	if err == nil && strings.TrimSpace(mdl.AiProviderId) != "" {
		out.providerIDs = []string{strings.TrimSpace(mdl.AiProviderId)}
	}
	targetIDs, err := aiRoutingTargetIDsByModelIDs(out.modelIDs)
	if err != nil {
		return out, err
	}
	out.routeTargetIDs = targetIDs
	return out, nil
}

func aiProviderIDsByModelIDs(modelIDs []string) ([]string, error) {
	modelIDs = uniqueNonEmptyStrings(modelIDs)
	if len(modelIDs) == 0 {
		return nil, nil
	}
	models := make([]SAiModel, 0, len(modelIDs))
	if err := AiModelManager.RawQuery("id", "ai_provider_id").In("id", modelIDs).All(&models); err != nil {
		return nil, errors.Wrap(err, "list ai_models for health scope filter")
	}
	providerIDs := make([]string, 0, len(models))
	for i := range models {
		if id := strings.TrimSpace(models[i].AiProviderId); id != "" {
			providerIDs = append(providerIDs, id)
		}
	}
	return uniqueNonEmptyStrings(providerIDs), nil
}

func aiRoutingTargetIDsByModelIDs(modelIDs []string) ([]string, error) {
	modelIDs = uniqueNonEmptyStrings(modelIDs)
	if len(modelIDs) == 0 {
		return nil, nil
	}
	entries := make([]SAiRoutingModel, 0, 8)
	if err := AiRoutingModelManager.RawQuery("id").In("ai_model_id", modelIDs).All(&entries); err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models for health scope filter")
	}
	targetIDs := make([]string, 0, len(entries))
	for i := range entries {
		if id := strings.TrimSpace(entries[i].Id); id != "" {
			targetIDs = append(targetIDs, id)
		}
	}
	return uniqueNonEmptyStrings(targetIDs), nil
}

func aiKeyIDsByProviderIDs(providerIDs []string) ([]string, error) {
	providerIDs = uniqueNonEmptyStrings(providerIDs)
	if len(providerIDs) == 0 {
		return nil, nil
	}
	keys := make([]SAiKey, 0, 16)
	if err := AiKeyManager.RawQuery("id", "ai_provider_id").In("ai_provider_id", providerIDs).All(&keys); err != nil {
		return nil, errors.Wrap(err, "list ai_keys for health scope filter")
	}
	keyIDs := make([]string, 0, len(keys))
	for i := range keys {
		if id := strings.TrimSpace(keys[i].Id); id != "" {
			keyIDs = append(keyIDs, id)
		}
	}
	return uniqueNonEmptyStrings(keyIDs), nil
}

func appendHealthScopeCondition(
	conds []sqlchemy.ICondition,
	q *sqlchemy.SQuery,
	scopeType string,
	ids []string,
) []sqlchemy.ICondition {
	ids = uniqueNonEmptyStrings(ids)
	if len(ids) == 0 {
		return conds
	}
	return append(conds, sqlchemy.AND(
		sqlchemy.Equals(q.Field("scope_type"), scopeType),
		sqlchemy.In(q.Field("scope_id"), ids),
	))
}

func filterHealthEventsByScopes(q *sqlchemy.SQuery, scopes healthEventScopeIDs, includeRouteStrategy bool) *sqlchemy.SQuery {
	conds := make([]sqlchemy.ICondition, 0, 7)
	conds = appendHealthScopeCondition(conds, q, HealthScopeProvider, scopes.providerIDs)
	conds = appendHealthScopeCondition(conds, q, HealthScopeModel, scopes.modelIDs)
	conds = appendHealthScopeCondition(conds, q, HealthScopeRoute, scopes.routeIDs)
	conds = appendHealthScopeCondition(conds, q, HealthScopeRouteTarget, scopes.routeTargetIDs)
	conds = appendHealthScopeCondition(conds, q, HealthScopeKey, scopes.keyIDs)
	if includeRouteStrategy {
		conds = appendHealthScopeCondition(conds, q, HealthScopeRouteStrategy, scopes.routeIDs)
	}
	if len(conds) == 0 {
		return q
	}
	if len(conds) == 1 {
		return q.Filter(conds[0])
	}
	return q.Filter(sqlchemy.OR(conds...))
}
