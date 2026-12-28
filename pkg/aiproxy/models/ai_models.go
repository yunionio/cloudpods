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
	"fmt"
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

// SAiModel stores a model catalog row associated with an SAiProvider.
type SAiModel struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	AiProviderId string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required"`
	// ModelKey is the model id sent to the upstream API (e.g. gpt-4o-mini, qwen-turbo).
	ModelKey string `width:"256" charset:"utf8" nullable:"false" list:"user" create:"required" update:"user"`
	// ContextWindow is the model context size in tokens. 0 means unknown / use catalog fallback in details.
	ContextWindow int `nullable:"true" list:"user" create:"optional" update:"user" json:"context_window"`
	// Config stores typed per-model defaults (category, modalities, limits).
	Config *api.SAiModelConfig `length:"long" charset:"utf8" list:"user" create:"optional" update:"user"`
	// SupportedEndpoints lists protocol-neutral entrypoints this model can serve.
	SupportedEndpoints []string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	// Pricing holds typed per-model unit prices with currency.
	Pricing *api.SAiModelPricing `length:"medium" charset:"utf8" list:"user" create:"optional" update:"user"`
	// CostTier is an explicit low/medium/high override; empty derives from Pricing.
	CostTier string `width:"16" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	// CapabilityTier is the declared capability tier (low/medium/high).
	CapabilityTier string `width:"16" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	// Source records where the model row originated (catalog/upstream/manual).
	Source string `width:"16" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	// LastSyncedAt is set by deployment sync jobs.
	LastSyncedAt time.Time `nullable:"true" list:"user"`
}

// EffectiveContextWindow returns the persisted context window, or catalog lookup when unset.
func (m *SAiModel) EffectiveContextWindow() int {
	if m == nil {
		return 0
	}
	if m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return CatalogContextWindow(m.ModelKey)
}

type SAiModelManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager
}

var AiModelManager *SAiModelManager

func init() {
	AiModelManager = &SAiModelManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiModel{},
			"ai_models_tbl",
			"ai_model",
			"ai_models",
		),
	}
	AiModelManager.SetVirtualObject(AiModelManager)
}

func (manager *SAiModelManager) InitializeData() error {
	if err := backfillEmptyTenantId(manager); err != nil {
		return err
	}
	if err := backfillAiModelTypedFields(); err != nil {
		return err
	}
	manager.reportLegacyVisualConfig()
	return nil
}

// reportLegacyVisualConfig records a non-destructive report for models that still have
// legacy visual proxy columns populated. The columns remain in the database but are no
// longer read or written by the application.
func (manager *SAiModelManager) reportLegacyVisualConfig() {
	table := manager.TableSpec().Name()
	rows, err := sqlchemy.GetDB().Query(
		fmt.Sprintf("select id, name, tenant_id, visual_provider_id, visual_model_key, coalesce(config, '') from %s "+
			"where coalesce(visual_provider_id, '') <> '' or coalesce(visual_model_key, '') <> '' or lower(coalesce(config, '')) like '%%visual%%'", table),
	)
	if err != nil {
		// Fresh databases do not have the removed legacy columns.
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, tenantId, providerId, modelKey, config sql.NullString
		if err := rows.Scan(&id, &name, &tenantId, &providerId, &modelKey, &config); err != nil {
			return
		}
		log.Warningf("ai_model legacy visual migration report: id=%s name=%s project_id=%s visual_provider_id=%s visual_model_key=%s visual_config=%t; legacy columns/config retained and ignored",
			id.String, name.String, tenantId.String, providerId.String, modelKey.String, strings.Contains(strings.ToLower(config.String), "visual"))
	}
}

func aiProviderMissing(providerID, providerName string) bool {
	return strings.TrimSpace(providerID) != "" && strings.TrimSpace(providerName) == ""
}

func withCatalogInputModalities(modelKey string, cfg *api.SAiModelConfig) (*api.SAiModelConfig, bool) {
	category := ""
	var explicit []string
	if cfg != nil {
		category = cfg.NormalizedCategory()
		explicit = cfg.InputModalities
	}
	if category != "" && category != api.ModelCategoryLLM {
		return cfg, false
	}
	seedMods := CatalogSeedInputModalities(modelKey)
	if len(seedMods) == 0 {
		return cfg, false
	}
	normalized := (&api.SAiModelConfig{InputModalities: explicit}).NormalizedInputModalities()
	if len(normalized) > 0 && !(len(normalized) == 1 && normalized[0] == "text") {
		return cfg, false
	}
	next := &api.SAiModelConfig{}
	if cfg != nil {
		*next = *cfg
	}
	if next.Version == 0 {
		next.Version = api.AiModelConfigVersion
	}
	next.InputModalities = seedMods
	return next, true
}

func backfillAiModelTypedFields() error {
	models := make([]SAiModel, 0)
	if err := AiModelManager.Query().All(&models); err != nil {
		return errors.Wrap(err, "list ai_models for typed fields backfill")
	}
	for i := range models {
		m := &models[i]
		category := ""
		if m.Config != nil {
			category = m.Config.NormalizedCategory()
		}
		endpoints := m.SupportedEndpoints
		if len(endpoints) == 0 {
			endpoints, _ = api.NormalizeModelEndpoints(nil, category)
		}
		source := strings.TrimSpace(m.Source)
		if source == "" {
			source = api.AiModelSourceManual
		}
		needTypedFields := len(m.SupportedEndpoints) == 0 || strings.TrimSpace(m.Source) == ""
		nextConfig, modalitiesChanged := withCatalogInputModalities(m.ModelKey, m.Config)
		if !needTypedFields && !modalitiesChanged {
			continue
		}
		m.SetModelManager(AiModelManager, m)
		_, err := db.Update(m, func() error {
			m.SupportedEndpoints = endpoints
			m.Source = source
			if modalitiesChanged {
				m.Config = nextConfig
			}
			return nil
		})
		if err != nil {
			return errors.Wrapf(err, "backfill ai_model %s typed fields", m.Id)
		}
	}
	return nil
}

func (m *SAiModel) PostCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	m.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	if err := remountAiRoutingModelsToModel(ctx, userCred, m); err != nil {
		log.Errorf("ai_model %s remount ai_routing_models: %v", m.Id, err)
	}
}

// ValidateDeleteCondition refuses to delete a model still used as a route target.
// Disable the model (or remove the target) first so routes never silently change.
func (m *SAiModel) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	n, err := AiRoutingModelManager.Query().Equals("ai_model_id", m.Id).CountWithError()
	if err != nil {
		return httperrors.NewInternalServerError("count ai_routing_models for ai_model %s: %s", m.Id, err)
	}
	if n > 0 {
		return httperrors.NewResourceBusyError("ai_model %s is still referred to by %d ai_routing_models", m.Name, n)
	}
	routes := make([]SAiRouting, 0)
	if err := AiRoutingManager.Query().IsNotNull("strategy").All(&routes); err != nil {
		return httperrors.NewInternalServerError("list ai_routings for ai_model %s: %s", m.Id, err)
	}
	for i := range routes {
		strategy := EffectiveRouteStrategy(&routes[i])
		if strategy != nil && strategy.EffectiveType() == api.AiRouteStrategyTypeDecision && strategy.ModelID == m.Id {
			return httperrors.NewResourceBusyError("ai_model %s is still referred to by route %s strategy", m.Name, routes[i].Name)
		}
	}
	return m.SVirtualResourceBase.ValidateDeleteCondition(ctx, info)
}

func (manager *SAiModelManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiModelListInput,
) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	q, err = manager.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, query.EnabledResourceBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}
	if id := strings.TrimSpace(query.AiProviderId); id != "" {
		q = q.Equals("ai_provider_id", id)
	}
	if key := strings.TrimSpace(query.ModelKey); key != "" {
		q = q.Equals("model_key", key)
	}
	if rawCategory := strings.TrimSpace(query.Category); rawCategory != "" {
		pattern, err := aiModelConfigCategoryPattern(rawCategory)
		if err != nil {
			return nil, err
		}
		q = q.Contains("config", pattern)
	}
	if routingRef := strings.TrimSpace(query.AiRoutingId); routingRef != "" {
		routingId, err := resolveAiRoutingIdForListFilter(ctx, userCred, routingRef)
		if err != nil {
			return nil, err
		}
		modelIds, err := aiModelIdsBoundToRouting(routingId)
		if err != nil {
			return nil, err
		}
		if len(modelIds) == 0 {
			q = q.In("id", []string{"__no_such_ai_model__"})
		} else {
			q = q.In("id", modelIds)
		}
	}
	return q, nil
}

// aiModelConfigCategoryPattern builds the LIKE pattern matching config.category
// inside the serialized SAiModelConfig JSON. The column is written by
// SAiModelConfig.String() using json.Marshal, i.e. compact (no spaces), so the
// quoted-key form is stable.
func aiModelConfigCategoryPattern(raw string) (string, error) {
	if err := api.ValidateModelCategory(raw); err != nil {
		return "", errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	return fmt.Sprintf(`"category":%q`, api.NormalizeModelCategory(raw)), nil
}

func (manager *SAiModelManager) OrderByExtraFields(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiModelListInput,
) (*sqlchemy.SQuery, error) {
	return manager.SVirtualResourceBaseManager.OrderByExtraFields(ctx, q, userCred, query.VirtualResourceListInput)
}

func (manager *SAiModelManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	return q, httperrors.ErrNotFound
}

func (m *SAiModel) PerformEnable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformEnableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, m, HealthScopeModel, m.Id, true)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordModelEnabledHealthEvent(m, true, healthActionID("en-model", userCred)); err != nil {
			log.Errorf("record enabled health event for ai_model %s: %v", m.Id, err)
		}
	}
	return nil, nil
}

func (m *SAiModel) PerformDisable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformDisableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, m, HealthScopeModel, m.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordModelEnabledHealthEvent(m, false, healthActionID("dis-model", userCred)); err != nil {
			log.Errorf("record disabled health event for ai_model %s: %v", m.Id, err)
		}
	}
	return nil, nil
}

func (m *SAiModel) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	m.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
	if data != nil && data.Contains("enabled") {
		rememberResourceEnabledBeforeUpdate(HealthScopeModel, m.Id)
	}
}

func (m *SAiModel) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	m.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if data == nil || !data.Contains("enabled") {
		return
	}
	before, ok := takeResourceEnabledBeforeUpdate(HealthScopeModel, m.Id)
	if !ok || before == m.GetEnabled() {
		return
	}
	if err := recordModelEnabledHealthEvent(m, m.GetEnabled(), healthActionID("upd-model", userCred)); err != nil {
		log.Errorf("record updated health event for ai_model %s: %v", m.Id, err)
	}
}

func resolveAiRoutingIdForListFilter(ctx context.Context, userCred mcclient.TokenCredential, idOrName string) (string, error) {
	obj, err := AiRoutingManager.FetchByIdOrName(ctx, userCred, idOrName)
	if err != nil {
		return "", errors.Wrapf(err, "fetch ai_routing %s", idOrName)
	}
	return obj.GetId(), nil
}

func aiModelIdsBoundToRouting(routingId string) ([]string, error) {
	routingId = strings.TrimSpace(routingId)
	if routingId == "" {
		return nil, nil
	}
	bindings := make([]SAiRoutingModel, 0, 8)
	q := AiRoutingModelManager.Query().Equals("ai_routing_id", routingId).Equals("enabled", true)
	if err := q.All(&bindings); err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models")
	}
	ids := make([]string, 0, len(bindings))
	for i := range bindings {
		ids = append(ids, bindings[i].AiModelId)
	}
	return uniqueNonEmptyStrings(ids), nil
}

func (manager *SAiModelManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiModelDetails {
	rows := make([]api.AiModelDetails, len(objs))
	baseRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	providerIds := make([]string, len(objs))
	for i := range objs {
		rows[i].VirtualResourceDetails = baseRows[i]
		m := objs[i].(*SAiModel)
		suggestion := CatalogContextWindow(m.ModelKey)
		rows[i].ContextWindow = m.EffectiveContextWindow()
		rows[i].ContextWindowSuggestion = suggestion
		switch {
		case m.ContextWindow <= 0:
			if suggestion > 0 {
				rows[i].ContextWindowSource = "catalog"
			} else {
				rows[i].ContextWindowSource = "unknown"
			}
		case suggestion > 0 && m.ContextWindow == suggestion:
			rows[i].ContextWindowSource = "catalog"
		default:
			rows[i].ContextWindowSource = "custom"
		}
		rows[i].InputModalities = m.Config.InputModalitiesForCatalog()
		providerIds[i] = m.AiProviderId
	}
	providerNames, err := db.FetchIdNameMap2(AiProviderManager, providerIds)
	if err != nil {
		log.Errorf("FetchIdNameMap2 ai_provider: %v", err)
		return rows
	}
	readiness, readinessErr := buildAiProviderReadinessMap(providerIds)
	if readinessErr != nil {
		log.Errorf("buildAiProviderReadinessMap: %v", readinessErr)
		readiness = map[string]*aiProviderReadiness{}
	}
	now := time.Now().UTC()
	for i := range rows {
		rows[i].AiProviderName, _ = providerNames[providerIds[i]]
		rows[i].AiProviderMissing = aiProviderMissing(providerIds[i], rows[i].AiProviderName)
		m := objs[i].(*SAiModel)
		if r := readiness[m.AiProviderId]; r != nil {
			rows[i].ProviderEnabled = r.Enabled
			rows[i].ProviderHasCredential = providerHasUsableCredentialFromKeys(r.Keys, m.ModelKey, now)
		}
		rows[i].Config = m.Config
		rows[i].SupportedEndpoints = m.SupportedEndpoints
		if len(rows[i].SupportedEndpoints) == 0 {
			category := ""
			if m.Config != nil {
				category = m.Config.NormalizedCategory()
			}
			rows[i].SupportedEndpoints, _ = api.NormalizeModelEndpoints(nil, category)
		}
		rows[i].Pricing = m.Pricing
		rows[i].Unpriced = m.Pricing.Unpriced()
		tier := m.CostTier
		if tier == "" {
			tier = api.DeriveModelCostTier(m.Pricing)
		}
		rows[i].CostTier = tier
		rows[i].CapabilityTier = m.CapabilityTier
		source := strings.TrimSpace(m.Source)
		if source == "" {
			source = api.AiModelSourceManual
		}
		rows[i].Source = source
		rows[i].LastSyncedAt = m.LastSyncedAt
	}
	return rows
}

func (manager *SAiModelManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiModelCreateInput,
) (api.AiModelCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}

	prov, err := fetchEnabledAiProvider(ctx, userCred, input.AiProviderId)
	if err != nil {
		return input, err
	}
	input.AiProviderId = prov.Id

	mk, err := validateAiModelKey(input.ModelKey)
	if err != nil {
		return input, err
	}
	input.ModelKey = mk

	if err := ensureAiModelKeyUniquePerProvider(ctx, prov.Id, mk, ""); err != nil {
		return input, err
	}

	if input.ContextWindow < 0 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "context_window must be >= 0")
	}
	if input.ContextWindow == 0 {
		input.ContextWindow = CatalogContextWindow(mk)
	}

	if strings.TrimSpace(input.Name) == "" {
		input.Name = defaultAiModelName(prov.Name, mk)
	}

	if err := normalizeAiModelConfigCategory(input.Config); err != nil {
		return input, err
	}
	if err := normalizeAiModelTypedFields(prov, &input); err != nil {
		return input, err
	}

	return input, nil
}

func (m *SAiModel) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiModelUpdateInput,
) (*api.AiModelUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = m.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}

	providerId := m.AiProviderId
	if pid := strings.TrimSpace(input.AiProviderId); pid != "" {
		prov, err := fetchEnabledAiProvider(ctx, userCred, pid)
		if err != nil {
			return input, err
		}
		providerId = prov.Id
		input.AiProviderId = prov.Id
	}

	modelKey := m.ModelKey
	if mk := strings.TrimSpace(input.ModelKey); mk != "" {
		modelKey, err = validateAiModelKey(mk)
		if err != nil {
			return input, err
		}
		input.ModelKey = modelKey
	}

	if modelKey != m.ModelKey || providerId != m.AiProviderId {
		if err := ensureAiModelKeyUniquePerProvider(ctx, providerId, modelKey, m.Id); err != nil {
			return input, err
		}
	}

	if input.ContextWindow != nil && *input.ContextWindow < 0 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "context_window must be >= 0")
	}

	if err := normalizeAiModelConfigCategory(input.Config); err != nil {
		return input, err
	}
	if err := normalizeAiModelUpdateTypedFields(providerId, m, input); err != nil {
		return input, err
	}

	return input, nil
}

func currentDeploymentCurrency() string {
	// Deployment currency is configured by options in service wiring; default USD.
	return "USD"
}

func normalizeAiModelTypedFields(prov *SAiProvider, input *api.AiModelCreateInput) error {
	if input.Config != nil {
		if input.Config.Version == 0 {
			input.Config.Version = api.AiModelConfigVersion
		}
		if input.Config.Version != api.AiModelConfigVersion {
			return errors.Wrapf(httperrors.ErrInputParameter, "config.version must be %d, got %d", api.AiModelConfigVersion, input.Config.Version)
		}
	}
	category := ""
	if input.Config != nil {
		category = input.Config.NormalizedCategory()
	}
	endpoints, err := api.NormalizeModelEndpoints(input.SupportedEndpoints, category)
	if err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.SupportedEndpoints = endpoints
	if err := api.NormalizeAiModelPricing(input.Pricing, currentDeploymentCurrency()); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	costTier, err := api.NormalizeModelTier(input.CostTier)
	if err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.CostTier = costTier
	capTier, err := api.NormalizeModelTier(input.CapabilityTier)
	if err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.CapabilityTier = capTier
	source := strings.ToLower(strings.TrimSpace(input.Source))
	if source == "" {
		source = api.AiModelSourceManual
	}
	switch source {
	case api.AiModelSourceCatalog, api.AiModelSourceUpstream, api.AiModelSourceManual:
	default:
		return errors.Wrapf(httperrors.ErrInputParameter, "invalid model source %q", input.Source)
	}
	input.Source = source
	_ = prov
	return nil
}

func normalizeAiModelUpdateTypedFields(providerId string, m *SAiModel, input *api.AiModelUpdateInput) error {
	_ = providerId
	if input.Config != nil {
		if input.Config.Version == 0 {
			input.Config.Version = api.AiModelConfigVersion
		}
		if input.Config.Version != api.AiModelConfigVersion {
			return errors.Wrapf(httperrors.ErrInputParameter, "config.version must be %d, got %d", api.AiModelConfigVersion, input.Config.Version)
		}
	}
	cfg := m.Config
	if input.Config != nil {
		cfg = input.Config
	}
	category := ""
	if cfg != nil {
		category = cfg.NormalizedCategory()
	}
	if input.SupportedEndpoints != nil {
		endpoints, err := api.NormalizeModelEndpoints(input.SupportedEndpoints, category)
		if err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
		input.SupportedEndpoints = endpoints
	}
	if input.Pricing != nil {
		if err := api.NormalizeAiModelPricing(input.Pricing, currentDeploymentCurrency()); err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
	}
	if strings.TrimSpace(input.CostTier) != "" {
		tier, err := api.NormalizeModelTier(input.CostTier)
		if err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
		input.CostTier = tier
	}
	if strings.TrimSpace(input.CapabilityTier) != "" {
		tier, err := api.NormalizeModelTier(input.CapabilityTier)
		if err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
		input.CapabilityTier = tier
	}
	if source := strings.ToLower(strings.TrimSpace(input.Source)); source != "" {
		switch source {
		case api.AiModelSourceCatalog, api.AiModelSourceUpstream, api.AiModelSourceManual:
			input.Source = source
		default:
			return errors.Wrapf(httperrors.ErrInputParameter, "invalid model source %q", input.Source)
		}
	}
	return nil
}

// normalizeAiModelConfigCategory lowercases and validates config.category in place.
func normalizeAiModelConfigCategory(cfg *api.SAiModelConfig) error {
	if cfg == nil {
		return nil
	}
	if err := api.ValidateModelCategory(cfg.Category); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	cfg.Category = api.NormalizeModelCategory(cfg.Category)
	return nil
}
