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
		keyIDs, kerr := aiKeyIdsByProvider(providerID)
		if kerr != nil {
			return nil, kerr
		}
		if len(keyIDs) == 0 {
			keyIDs = []string{"__no_such_ai_key__"}
		}
		q = q.In("scope_id", keyIDs)
		if strings.TrimSpace(input.CredentialId) == "" && strings.TrimSpace(input.ScopeType) == "" {
			q = q.Equals("scope_type", HealthScopeKey)
		}
	}
	if routeID := strings.TrimSpace(input.RouteId); routeID != "" {
		keyIDs, kerr := aiKeyIdsByRoute(routeID)
		if kerr != nil {
			return nil, kerr
		}
		if len(keyIDs) == 0 {
			keyIDs = []string{"__no_such_ai_key__"}
		}
		q = q.Filter(sqlchemy.OR(
			sqlchemy.AND(
				sqlchemy.Equals(q.Field("scope_type"), HealthScopeRouteStrategy),
				sqlchemy.Equals(q.Field("scope_id"), routeID),
			),
			sqlchemy.AND(
				sqlchemy.Equals(q.Field("scope_type"), HealthScopeKey),
				sqlchemy.In(q.Field("scope_id"), keyIDs),
			),
		))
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

func aiKeyIdsByRoute(routeID string) ([]string, error) {
	routeID = strings.TrimSpace(routeID)
	if routeID == "" {
		return nil, nil
	}
	entries, err := fetchAiRoutingModels(routeID, false)
	if err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models for health route filter")
	}
	modelIDs := make([]string, 0, len(entries))
	for i := range entries {
		if id := strings.TrimSpace(entries[i].AiModelId); id != "" {
			modelIDs = append(modelIDs, id)
		}
	}
	modelIDs = uniqueNonEmptyStrings(modelIDs)
	if len(modelIDs) == 0 {
		return nil, nil
	}
	models := make([]SAiModel, 0, len(modelIDs))
	if err := AiModelManager.RawQuery("id", "ai_provider_id").In("id", modelIDs).All(&models); err != nil {
		return nil, errors.Wrap(err, "list ai_models for health route filter")
	}
	providerIDs := make([]string, 0, len(models))
	for i := range models {
		if id := strings.TrimSpace(models[i].AiProviderId); id != "" {
			providerIDs = append(providerIDs, id)
		}
	}
	providerIDs = uniqueNonEmptyStrings(providerIDs)
	if len(providerIDs) == 0 {
		return nil, nil
	}
	keys := make([]SAiKey, 0, 16)
	if err := AiKeyManager.RawQuery("id", "ai_provider_id").In("ai_provider_id", providerIDs).All(&keys); err != nil {
		return nil, errors.Wrap(err, "list ai_keys for health route filter")
	}
	keyIDs := make([]string, 0, len(keys))
	for i := range keys {
		if id := strings.TrimSpace(keys[i].Id); id != "" {
			keyIDs = append(keyIDs, id)
		}
	}
	return uniqueNonEmptyStrings(keyIDs), nil
}

func aiKeyIdsByProvider(providerID string) ([]string, error) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return nil, nil
	}
	keys := make([]SAiKey, 0, 8)
	if err := AiKeyManager.Query().Equals("ai_provider_id", providerID).All(&keys); err != nil {
		return nil, errors.Wrap(err, "list ai_keys for health event provider filter")
	}
	ids := make([]string, 0, len(keys))
	for i := range keys {
		if id := strings.TrimSpace(keys[i].Id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
