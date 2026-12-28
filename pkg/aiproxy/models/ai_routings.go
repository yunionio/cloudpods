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

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

// SAiRouting stores a project-private routing rule whose model_key is the
// client-facing model name and whose strategy controls target selection.
type SAiRouting struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	// ModelKey is the client-facing model name (exact, case-insensitive match);
	// it is exposed via /v1/models and used by route connect panels.
	ModelKey string `width:"256" charset:"utf8" nullable:"true" list:"user" create:"optional" update:"user"`

	// Strategy is the typed route selection policy (priority or decision).
	Strategy *api.AiRouteStrategy `length:"medium" charset:"utf8" list:"user" create:"optional" update:"user"`
	// Strategy health columns (cooldown etc.) are updated conditionally by the resolver.
	StrategyConsecutiveFailures int       `default:"0" nullable:"false" list:"user"`
	StrategyCooldownUntil       time.Time `nullable:"true" list:"user"`
	StrategyLastError           string    `width:"512" charset:"utf8" nullable:"true" list:"user"`
	StrategyLastFailureAt       time.Time `nullable:"true" list:"user"`
}

type SAiRoutingManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager
}

var AiRoutingManager *SAiRoutingManager

func init() {
	AiRoutingManager = &SAiRoutingManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiRouting{},
			"ai_routings_tbl",
			"ai_routing",
			"ai_routings",
		),
	}
	AiRoutingManager.SetVirtualObject(AiRoutingManager)
}

// InitializeData performs one-time, idempotent legacy compatibility migration.
// Old database columns are retained but are no longer part of the model struct.
func (manager *SAiRoutingManager) InitializeData() error {
	// Backfill typed strategy from legacy router_* columns when present.
	// On fresh databases these legacy columns do not exist; skip the migration.
	table := manager.TableSpec().Name()
	rows, err := sqlchemy.GetDB().Query(
		"SELECT id, COALESCE(model_key, ''), COALESCE(model_pattern, ''), COALESCE(strategy, ''), " +
			"COALESCE(router_enabled, 0), COALESCE(router_ai_model_id, ''), COALESCE(router_preference, ''), " +
			"COALESCE(router_timeout_seconds, 0), COALESCE(router_fallback_policy, ''), COALESCE(deleted, 0), COALESCE(enabled, 0) " +
			"FROM " + table,
	)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var (
				id, modelKey, modelPattern, strategyJSON string
				routerEnabled                            sql.NullBool
				routerModelID, routerPref, fallback      string
				routerTimeout                            sql.NullInt64
				deleted, enabled                         sql.NullBool
			)
			if scanErr := rows.Scan(&id, &modelKey, &modelPattern, &strategyJSON, &routerEnabled,
				&routerModelID, &routerPref, &routerTimeout, &fallback, &deleted, &enabled); scanErr != nil {
				log.Warningf("ai_routing legacy migration scan skipped: %v", scanErr)
				continue
			}
			if deleted.Valid && deleted.Bool {
				continue
			}
			if legacyRoutePatternOnly(modelKey, modelPattern) {
				if enabled.Valid && enabled.Bool {
					_ = manager.disableLegacyRoute(id, "pattern_only_route_removed")
				}
				continue
			}
			if strings.TrimSpace(strategyJSON) != "" && strings.TrimSpace(strategyJSON) != "{}" {
				continue
			}
			if !routerEnabled.Valid || !routerEnabled.Bool {
				continue
			}
			timeout := int(routerTimeout.Int64)
			strategy, herr := legacyRouteRouterStrategy(routerModelID, routerPref, timeout, fallback)
			if herr != nil {
				if enabled.Valid && enabled.Bool {
					_ = manager.disableLegacyRoute(id, "invalid_legacy_router_strategy: "+herr.Error())
				}
				continue
			}
			routing := &SAiRouting{}
			if ferr := manager.Query().Equals("id", id).First(routing); ferr != nil {
				log.Warningf("ai_routing %s legacy strategy migration load failed: %v", id, ferr)
				continue
			}
			routing.SetModelManager(AiRoutingManager, routing)
			if _, uerr := db.Update(routing, func() error {
				routing.Strategy = strategy
				return nil
			}); uerr != nil {
				log.Warningf("ai_routing %s legacy strategy migration update failed: %v", id, uerr)
			}
		}
		if rerr := rows.Err(); rerr != nil {
			log.Warningf("ai_routing legacy strategy migration rows error: %v", rerr)
		}
	}

	// Legacy shared routes are no longer part of the route model. Report them
	// once and leave the owning project's row intact; other projects must
	// republish their own route.
	sharedRows, serr := sqlchemy.GetDB().Query(
		"SELECT id, COALESCE(name, ''), COALESCE(tenant_id, '') FROM " + table + " WHERE is_public",
	)
	if serr == nil {
		defer sharedRows.Close()
		for sharedRows.Next() {
			var id, name, projectID string
			if scanErr := sharedRows.Scan(&id, &name, &projectID); scanErr == nil {
				log.Warningf("ai_routing migration report: legacy shared route id=%s name=%q project=%s; target projects must republish their own route", id, name, projectID)
			}
		}
	}
	return nil
}

func legacyRoutePatternOnly(modelKey, modelPattern string) bool {
	return strings.TrimSpace(modelPattern) != "" && strings.TrimSpace(modelKey) == ""
}

// legacyRouteRouterStrategy converts legacy router_* columns into the typed strategy.
func legacyRouteRouterStrategy(routerModelID, routerPreference string, timeoutSeconds int, fallbackPolicy string) (*api.AiRouteStrategy, error) {
	if timeoutSeconds <= 0 {
		timeoutSeconds = api.AiRouteStrategyDefaultTimeoutSeconds
	}
	onError := api.AiRouteStrategyOnErrorPriority
	if strings.EqualFold(strings.TrimSpace(fallbackPolicy), api.AiRoutingRouterFallbackFailClosed) {
		onError = api.AiRouteStrategyOnErrorFail
	}
	pref := strings.ToLower(strings.TrimSpace(routerPreference))
	if pref == "" {
		pref = api.AiRoutingRouterPreferenceBalanced
	}
	return api.NormalizeAiRouteStrategy(&api.AiRouteStrategy{
		Version:        api.AiRouteStrategyVersion,
		Type:           api.AiRouteStrategyTypeDecision,
		ModelID:        strings.TrimSpace(routerModelID),
		Preference:     pref,
		TimeoutSeconds: timeoutSeconds,
		OnError:        onError,
		MaxAttempts:    api.AiRouteStrategyDefaultMaxAttempts,
	})
}

func (manager *SAiRoutingManager) disableLegacyRoute(id, reason string) error {
	routing := &SAiRouting{}
	if err := manager.Query().Equals("id", id).First(routing); err != nil {
		return err
	}
	routing.SetModelManager(AiRoutingManager, routing)
	if _, err := db.Update(routing, func() error {
		routing.SetEnabled(false)
		return nil
	}); err != nil {
		return err
	}
	// Legacy route migration intentionally does not emit resource health events:
	// existing disabled resources are not backfilled on upgrade.
	log.Warningf("ai_routing migration report: disabled route id=%s reason=%s", id, reason)
	return nil
}

// EffectiveRouteStrategy returns the normalized strategy for a routing.
func EffectiveRouteStrategy(routing *SAiRouting) *api.AiRouteStrategy {
	if routing == nil {
		return &api.AiRouteStrategy{Version: api.AiRouteStrategyVersion, Type: api.AiRouteStrategyTypePriority, MaxAttempts: api.AiRouteStrategyDefaultMaxAttempts}
	}
	if routing.Strategy != nil && !routing.Strategy.IsZero() {
		if s, err := api.NormalizeAiRouteStrategy(routing.Strategy); err == nil {
			return s
		}
		return routing.Strategy
	}
	return &api.AiRouteStrategy{
		Version:     api.AiRouteStrategyVersion,
		Type:        api.AiRouteStrategyTypePriority,
		MaxAttempts: api.AiRouteStrategyDefaultMaxAttempts,
	}
}

func routeStrategyIsDecision(routing *SAiRouting) bool {
	return EffectiveRouteStrategy(routing).EffectiveType() == api.AiRouteStrategyTypeDecision
}

func routeStrategyOnError(routing *SAiRouting) string {
	s := EffectiveRouteStrategy(routing)
	if s.OnError == "" {
		return api.AiRouteStrategyOnErrorPriority
	}
	return s.OnError
}

func (manager *SAiRoutingManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiRoutingListInput,
) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	if v := strings.TrimSpace(query.ModelKey); v != "" {
		q = q.Equals("model_key", v)
	}
	q, err = manager.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, query.EnabledResourceBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}
	return q, nil
}

func (manager *SAiRoutingManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiRoutingDetails {
	rows := make([]api.AiRoutingDetails, len(objs))
	baseRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	routingIds := make([]string, len(objs))
	for i := range objs {
		routing := objs[i].(*SAiRouting)
		rows[i].VirtualResourceDetails = baseRows[i]
		rows[i].ModelKey = routing.ModelKey
		rows[i].Strategy = EffectiveRouteStrategy(routing)
		rows[i].StrategyConsecutiveFailures = routing.StrategyConsecutiveFailures
		rows[i].StrategyCooldownUntil = routing.StrategyCooldownUntil
		rows[i].StrategyLastError = routing.StrategyLastError
		rows[i].StrategyLastFailureAt = routing.StrategyLastFailureAt
		rows[i].EffectiveStatus, rows[i].EffectiveReasons = RouteEffectiveStatus(ctx, routing)
		rows[i].Enabled = routing.GetEnabled()
		routingIds[i] = routing.Id
	}
	needRoutingModels := fields == nil || fields.Contains("routing_models")
	needCategories := fields == nil || fields.Contains("categories") || needRoutingModels
	routingEntries := make([][]SAiRoutingModel, len(objs))
	if needRoutingModels || needCategories {
		for i, rid := range routingIds {
			if rid == "" {
				continue
			}
			entries, err := fetchAiRoutingModels(rid, false)
			if err != nil {
				continue
			}
			routingEntries[i] = entries
			if needRoutingModels {
				rows[i].RoutingModels = make([]api.AiRoutingModelDetails, len(entries))
				for j := range entries {
					e := entries[j]
					rows[i].RoutingModels[j] = api.AiRoutingModelDetails{
						Id:          e.Id,
						Name:        e.Name,
						AiRoutingId: e.AiRoutingId,
						AiModelId:   e.AiModelId,
						Priority:    e.Priority,
						Weight:      e.Weight,
						Enabled:     e.Enabled.IsTrue(),
					}
				}
			}
		}
	}
	if needCategories {
		modelIds := make([]string, 0, 16)
		for _, entries := range routingEntries {
			for j := range entries {
				if !entries[j].Enabled.IsTrue() {
					continue
				}
				if id := strings.TrimSpace(entries[j].AiModelId); id != "" {
					modelIds = append(modelIds, id)
				}
			}
		}
		categoryByModelId, err := fetchAiModelCategoriesByIds(modelIds)
		if err != nil {
			log.Errorf("ai_routing FetchCustomizeColumns categories: %v", err)
			categoryByModelId = map[string]string{}
		}
		for i, entries := range routingEntries {
			rows[i].Categories = collectRoutingCategoriesFromEntries(entries, categoryByModelId)
		}
	}
	return rows
}

// fetchAiModelCategoriesByIds returns ai_model id → category (empty config → llm).
func fetchAiModelCategoriesByIds(ids []string) (map[string]string, error) {
	ids = uniqueNonEmptyStrings(ids)
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows := make([]SAiModel, 0, len(ids))
	if err := AiModelManager.Query().In("id", ids).All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_models for categories")
	}
	for i := range rows {
		out[rows[i].Id] = rows[i].Config.CategoryOrLLM()
	}
	return out, nil
}

func collectRoutingCategoriesFromEntries(entries []SAiRoutingModel, categoryByModelId map[string]string) []string {
	out := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	for i := range entries {
		if !entries[i].Enabled.IsTrue() {
			continue
		}
		id := strings.TrimSpace(entries[i].AiModelId)
		cat, ok := categoryByModelId[id]
		if !ok {
			continue
		}
		cat = api.NormalizeModelCategory(cat)
		if cat == "" {
			continue
		}
		if _, exists := seen[cat]; exists {
			continue
		}
		seen[cat] = struct{}{}
		out = append(out, cat)
	}
	return out
}

func (routing *SAiRouting) PerformEnable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformEnableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, routing, HealthScopeRoute, routing.Id, true)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordRoutingEnabledHealthEvent(routing, true, healthActionID("en-route", userCred)); err != nil {
			log.Errorf("record enabled health event for ai_routing %s: %v", routing.Id, err)
		}
	}
	return nil, nil
}

func normalizeAiRoutingRouterPreference(pref string) (string, error) {
	pref = strings.ToLower(strings.TrimSpace(pref))
	switch pref {
	case "":
		return api.AiRoutingRouterPreferenceBalanced, nil
	case api.AiRoutingRouterPreferenceBalanced, api.AiRoutingRouterPreferenceCapability, api.AiRoutingRouterPreferenceCost:
		return pref, nil
	default:
		return "", errors.Wrapf(httperrors.ErrInputParameter, "unsupported strategy preference %q", pref)
	}
}

func normalizeAiRoutingModelKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", nil
	}
	if strings.Contains(key, "*") {
		return "", errors.Wrap(httperrors.ErrInputParameter, "model_key must not contain '*'")
	}
	if strings.Contains(key, "/") {
		return "", errors.Wrap(httperrors.ErrInputParameter, "model_key must not contain '/'")
	}
	if len(key) > 256 {
		return "", errors.Wrap(httperrors.ErrInputParameter, "model_key too long")
	}
	return key, nil
}

func ensureUniqueAiRoutingModelKey(projectID, modelKey, excludeID string) error {
	modelKey = strings.TrimSpace(modelKey)
	if modelKey == "" {
		return nil
	}
	rows := make([]SAiRouting, 0, 4)
	q := AiRoutingManager.Query().IsFalse("deleted")
	if strings.TrimSpace(projectID) != "" {
		q = q.Equals("tenant_id", strings.TrimSpace(projectID))
	}
	if err := q.All(&rows); err != nil {
		return errors.Wrap(err, "check duplicate ai_routing model_key")
	}
	for i := range rows {
		if excludeID != "" && rows[i].Id == excludeID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rows[i].ModelKey), modelKey) {
			return errors.Wrapf(httperrors.ErrConflict, "model_key %q already exists in project", modelKey)
		}
	}
	return nil
}

func (routing *SAiRouting) PerformDisable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformDisableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, routing, HealthScopeRoute, routing.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordRoutingEnabledHealthEvent(routing, false, healthActionID("dis-route", userCred)); err != nil {
			log.Errorf("record disabled health event for ai_routing %s: %v", routing.Id, err)
		}
	}
	return nil, nil
}

func (routing *SAiRouting) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	routing.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
	if data != nil && data.Contains("enabled") {
		rememberResourceEnabledBeforeUpdate(HealthScopeRoute, routing.Id)
	}
}

func (routing *SAiRouting) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	routing.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if data == nil || !data.Contains("enabled") {
		return
	}
	before, ok := takeResourceEnabledBeforeUpdate(HealthScopeRoute, routing.Id)
	if !ok || before == routing.GetEnabled() {
		return
	}
	if err := recordRoutingEnabledHealthEvent(routing, routing.GetEnabled(), healthActionID("upd-route", userCred)); err != nil {
		log.Errorf("record updated health event for ai_routing %s: %v", routing.Id, err)
	}
}

func (routing *SAiRouting) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiRoutingUpdateInput,
) (*api.AiRoutingUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = routing.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}
	if input.ModelKey != "" || query.Contains("model_key") {
		input.ModelKey, err = normalizeAiRoutingModelKey(input.ModelKey)
		if err != nil {
			return input, err
		}
		if input.ModelKey == "" {
			return input, errors.Wrap(httperrors.ErrInputParameter, "model_key is required")
		}
		if !strings.EqualFold(strings.TrimSpace(input.ModelKey), strings.TrimSpace(routing.ModelKey)) {
			if err := ensureUniqueAiRoutingModelKey(routing.ProjectId, input.ModelKey, routing.Id); err != nil {
				return input, err
			}
		}
	}
	if input.Strategy != nil {
		targets, err := storedTargetModelIDs(routing.Id)
		if err != nil {
			return input, err
		}
		strategy, _, err := normalizeRouteStrategy(ctx, userCred, routing.ProjectId, routing.Id, input.Strategy, targets)
		if err != nil {
			return input, err
		}
		input.Strategy = strategy
	}
	return input, nil
}

func (manager *SAiRoutingManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiRoutingCreateInput,
) (api.AiRoutingCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}
	validatedModels, err := validateAiRoutingModelItems(ctx, userCred, ownerId.GetProjectId(), input.Models)
	if err != nil {
		return input, err
	}
	input.Models = validatedModels
	input.ModelKey, err = normalizeAiRoutingModelKey(input.ModelKey)
	if err != nil {
		return input, err
	}
	if input.ModelKey == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "model_key is required")
	}
	if err := ensureUniqueAiRoutingModelKey(ownerId.GetProjectId(), input.ModelKey, ""); err != nil {
		return input, err
	}
	if input.Strategy == nil {
		input.Strategy = &api.AiRouteStrategy{Type: api.AiRouteStrategyTypePriority}
	}
	strategy, _, err := normalizeRouteStrategy(ctx, userCred, ownerId.GetProjectId(), "", input.Strategy, targetModelIDsFromItems(input.Models))
	if err != nil {
		return input, err
	}
	input.Strategy = strategy
	if input.Enabled == nil && input.Disabled == nil {
		input.SetEnabled()
	}
	return input, nil
}

func (routing *SAiRouting) PostCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	routing.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	input := api.AiRoutingCreateInput{}
	if err := data.Unmarshal(&input); err != nil {
		log.Errorf("ai_routing PostCreate unmarshal models: %v", err)
		return
	}
	if len(input.Models) == 0 {
		return
	}
	if err := createAiRoutingModels(ctx, userCred, ownerId, routing, input.Models); err != nil {
		log.Errorf("ai_routing %s create routing_models: %v", routing.Id, err)
	}
}

// PerformSetModels replaces all ai_routing_models bound to this routing.
func (routing *SAiRouting) PerformSetModels(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiRoutingSetModelsInput,
) (jsonutils.JSONObject, error) {
	items, err := validateAiRoutingModelItems(ctx, userCred, routing.ProjectId, input.Models)
	if err != nil {
		return nil, err
	}
	if strategy := EffectiveRouteStrategy(routing); strategy != nil && strategy.EffectiveType() == api.AiRouteStrategyTypeDecision {
		for _, id := range targetModelIDsFromItems(items) {
			if id == strategy.ModelID {
				return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id cannot also be a target of the same route")
			}
		}
	}
	if err := syncAiRoutingModels(ctx, userCred, routing.GetOwnerId(), routing, items); err != nil {
		return nil, err
	}
	return nil, nil
}

func (routing *SAiRouting) CustomizeDelete(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) error {
	if err := deleteAiRoutingModels(ctx, routing.Id); err != nil {
		return errors.Wrap(err, "delete ai_routing_models")
	}
	if err := deleteApiKeyRoutesByRoute(routing.Id); err != nil {
		return errors.Wrap(err, "delete ai_api_key_routes")
	}
	return nil
}
