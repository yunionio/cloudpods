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
	stderrors "errors"
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/tristate"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

// SAiRoutingModel binds a catalog model to an ai_routing with per-entry priority.
type SAiRoutingModel struct {
	db.SVirtualResourceBase

	AiRoutingId string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user" index:"true"`
	// AiProviderId is retained only as a legacy NOT NULL column compatibility placeholder.
	// Business logic derives the provider from AiModelId; this field is never exposed or read.
	AiProviderId string `width:"128" charset:"ascii" nullable:"false"`
	AiModelId    string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	// Priority orders models within the same ai_routing (lower value = higher priority).
	Priority int `default:"100" nullable:"false" list:"user" create:"optional" update:"user"`
	// Weight splits traffic within the same priority tier (1-100, default 1). Disabled via Enabled, not weight=0.
	Weight  int               `default:"1" nullable:"false" list:"user" create:"optional" update:"user"`
	Enabled tristate.TriState `default:"true" nullable:"false" list:"user" create:"optional" update:"user"`
}

type SAiRoutingModelManager struct {
	db.SVirtualResourceBaseManager
}

var AiRoutingModelManager *SAiRoutingModelManager

func init() {
	AiRoutingModelManager = &SAiRoutingModelManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiRoutingModel{},
			"ai_routing_models_tbl",
			"ai_routing_model",
			"ai_routing_models",
		),
	}
	AiRoutingModelManager.SetVirtualObject(AiRoutingModelManager)
}

func (manager *SAiRoutingModelManager) InitializeData() error {
	if err := backfillEmptyTenantId(manager); err != nil {
		return err
	}
	if err := manager.migrateLegacyWeights(); err != nil {
		log.Errorf("ai_routing_models legacy weight migration failed: %v", err)
	}
	return nil
}

// migrateLegacyWeights converts historical weight<=0 rows (formerly meaning "disabled")
// to weight=1 + enabled=false. The migration is idempotent and leaves legacy columns intact.
func (manager *SAiRoutingModelManager) migrateLegacyWeights() error {
	table := AiRoutingModelManager.TableSpec().Name()
	rows, err := sqlchemy.GetDB().Query(
		fmt.Sprintf("select id, ai_routing_id, ai_model_id, weight, enabled from %s where weight <= 0", table),
	)
	if err != nil {
		return errors.Wrap(err, "query legacy ai_routing_models weights")
	}
	defer rows.Close()
	type legacyRow struct {
		id, routingId, modelId string
		weight                 sql.NullInt64
		enabled                sql.NullBool
	}
	legacy := make([]legacyRow, 0, 8)
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.id, &r.routingId, &r.modelId, &r.weight, &r.enabled); err != nil {
			return errors.Wrap(err, "scan legacy ai_routing_model weight")
		}
		legacy = append(legacy, r)
	}
	if err := rows.Err(); err != nil {
		return errors.Wrap(err, "iterate legacy ai_routing_models")
	}
	for _, r := range legacy {
		_, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("update %s set weight = ?, enabled = ? where id = ? and weight <= 0", table),
			1, false, r.id,
		)
		if err != nil {
			return errors.Wrapf(err, "migrate ai_routing_model %s weight", r.id)
		}
		log.Warningf("ai_routing_models migration: id=%s ai_routing_id=%s ai_model_id=%s legacy_weight=%d -> weight=1 enabled=false", r.id, r.routingId, r.modelId, r.weight.Int64)
	}
	return nil
}

func (manager *SAiRoutingModelManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiRoutingModelListInput,
) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	if id := strings.TrimSpace(query.AiRoutingId); id != "" {
		q = q.Equals("ai_routing_id", id)
	}
	if id := strings.TrimSpace(query.AiModelId); id != "" {
		q = q.Equals("ai_model_id", id)
	}
	if query.Enabled != nil {
		q = q.Equals("enabled", *query.Enabled)
	}
	return q, nil
}

func (manager *SAiRoutingModelManager) OrderByExtraFields(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiRoutingModelListInput,
) (*sqlchemy.SQuery, error) {
	return manager.SVirtualResourceBaseManager.OrderByExtraFields(ctx, q, userCred, query.VirtualResourceListInput)
}

func (manager *SAiRoutingModelManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	return q, httperrors.ErrNotFound
}

func (manager *SAiRoutingModelManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiRoutingModelDetails {
	rows := make([]api.AiRoutingModelDetails, len(objs))
	baseRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	for i := range objs {
		rows[i].VirtualResourceDetails = baseRows[i]
		rm := objs[i].(*SAiRoutingModel)
		rows[i].Id = rm.Id
		rows[i].Name = rm.Name
		rows[i].AiRoutingId = rm.AiRoutingId
		rows[i].AiModelId = rm.AiModelId
		rows[i].Priority = rm.Priority
		rows[i].Weight = rm.Weight
		rows[i].Enabled = rm.Enabled.IsTrue()
	}
	return rows
}

// CustomizeCreate fills the legacy NOT NULL ai_provider_id column from the target model
// before insert. The field is never accepted from API input or read by business logic.
func (rm *SAiRoutingModel) CustomizeCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) error {
	if strings.TrimSpace(rm.AiProviderId) == "" {
		mdl, err := resolveAiRoutingTargetModel(rm.AiModelId)
		if err != nil {
			return errors.Wrap(err, "resolve ai_provider_id placeholder")
		}
		rm.AiProviderId = mdl.AiProviderId
	}
	return rm.SVirtualResourceBase.CustomizeCreate(ctx, userCred, ownerId, query, data)
}

func (manager *SAiRoutingModelManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiRoutingModelCreateInput,
) (api.AiRoutingModelCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}

	routingId := strings.TrimSpace(input.AiRoutingId)
	if routingId == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "ai_routing_id is required")
	}
	rObj, err := AiRoutingManager.FetchById(routingId)
	if err != nil {
		return input, errors.Wrap(err, "fetch ai_routing")
	}
	routing := rObj.(*SAiRouting)

	_, modelId, err := resolveAiRoutingModelRefs(ctx, userCred, "", strings.TrimSpace(input.AiModelId))
	if err != nil {
		return input, err
	}
	if err := validateAiRoutingTargetModelProject(ctx, modelId, routing.ProjectId); err != nil {
		return input, err
	}
	input.AiModelId = modelId
	input.AiRoutingId = routing.Id
	dup, derr := AiRoutingModelManager.Query().
		Equals("ai_routing_id", routing.Id).
		Equals("ai_model_id", modelId).
		IsFalse("deleted").
		CountWithError()
	if derr != nil {
		return input, errors.Wrap(derr, "check duplicate ai_routing_model")
	}
	if dup > 0 {
		return input, errors.Wrapf(httperrors.ErrConflict, "ai_model %s is already bound to this route", modelId)
	}
	input.Priority = normalizeAiRoutingModelPriority(input.Priority)
	weight, err := normalizeAiRoutingModelWeight(input.Weight)
	if err != nil {
		return input, err
	}
	input.Weight = &weight

	if strings.TrimSpace(input.Name) == "" {
		input.Name = fmt.Sprintf("%s-%s-%d", routing.Name, modelId, input.Priority)
	}

	if input.Enabled == nil {
		enabled := true
		input.Enabled = &enabled
	}
	return input, nil
}

// GetEnabled implements db.IEnabledBaseInterface for route target enable/disable actions.
func (rm *SAiRoutingModel) GetEnabled() bool {
	if rm == nil {
		return false
	}
	return rm.Enabled.IsTrue()
}

// SetEnabled implements db.IEnabledBaseInterface for route target enable/disable actions.
func (rm *SAiRoutingModel) SetEnabled(enabled bool) {
	if rm == nil {
		return
	}
	if enabled {
		rm.Enabled = tristate.True
	} else {
		rm.Enabled = tristate.False
	}
}

func (rm *SAiRoutingModel) PerformEnable(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input apis.PerformEnableInput,
) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, rm, HealthScopeRouteTarget, rm.Id, true)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordRoutingTargetEnabledHealthEvent(rm, true, healthActionID("en-target", userCred)); err != nil {
			log.Errorf("record enabled health event for ai_routing_model %s: %v", rm.Id, err)
		}
	}
	return nil, nil
}

func (rm *SAiRoutingModel) PerformDisable(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input apis.PerformDisableInput,
) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, rm, HealthScopeRouteTarget, rm.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordRoutingTargetEnabledHealthEvent(rm, false, healthActionID("dis-target", userCred)); err != nil {
			log.Errorf("record disabled health event for ai_routing_model %s: %v", rm.Id, err)
		}
	}
	return nil, nil
}

func (rm *SAiRoutingModel) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	rm.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
	if data != nil && data.Contains("enabled") {
		rememberResourceEnabledBeforeUpdate(HealthScopeRouteTarget, rm.Id)
	}
}

func (rm *SAiRoutingModel) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	rm.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if data == nil || !data.Contains("enabled") {
		return
	}
	before, ok := takeResourceEnabledBeforeUpdate(HealthScopeRouteTarget, rm.Id)
	if !ok || before == rm.GetEnabled() {
		return
	}
	if err := recordRoutingTargetEnabledHealthEvent(rm, rm.GetEnabled(), healthActionID("upd-target", userCred)); err != nil {
		log.Errorf("record updated health event for ai_routing_model %s: %v", rm.Id, err)
	}
}

func (rm *SAiRoutingModel) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiRoutingModelUpdateInput,
) (*api.AiRoutingModelUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = rm.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}
	if input.Weight != nil {
		if *input.Weight < 1 || *input.Weight > 100 {
			return input, errors.Wrapf(httperrors.ErrInputParameter, "weight must be between 1 and 100, got %d", *input.Weight)
		}
	}
	return input, nil
}

func fetchAiModelRef(ctx context.Context, userCred mcclient.TokenCredential, providerIdOrName, modelIdOrName string) (*SAiModel, error) {
	modelIdOrName = strings.TrimSpace(modelIdOrName)
	if modelIdOrName == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "ai_model_id is required")
	}
	mObj, err := AiModelManager.FetchByIdOrName(ctx, userCred, modelIdOrName)
	if err == nil {
		return mObj.(*SAiModel), nil
	}
	if !stderrors.Is(err, sql.ErrNoRows) {
		return nil, errors.Wrap(err, "fetch ai_model")
	}
	if pk := strings.TrimSpace(providerIdOrName); pk != "" {
		if mObj2, err2 := AiModelManager.FetchByIdOrName(ctx, userCred, catalogModelId(pk, modelIdOrName)); err2 == nil {
			return mObj2.(*SAiModel), nil
		}
	}
	providerIdOrName = strings.TrimSpace(providerIdOrName)
	if providerIdOrName == "" {
		return nil, errors.Wrap(err, "fetch ai_model")
	}
	prov, err := fetchEnabledAiProvider(ctx, userCred, providerIdOrName)
	if err != nil {
		return nil, errors.Wrap(err, "fetch ai_model by model_key")
	}
	mdl := SAiModel{}
	q := AiModelManager.Query().Equals("ai_provider_id", prov.Id).Equals("model_key", modelIdOrName)
	if err := q.First(&mdl); err != nil {
		return nil, errors.Wrap(err, "fetch ai_model")
	}
	return &mdl, nil
}

func resolveAiRoutingModelRefs(ctx context.Context, userCred mcclient.TokenCredential, providerIdOrName, modelIdOrName string) (string, string, error) {
	mdl, err := fetchAiModelRef(ctx, userCred, providerIdOrName, modelIdOrName)
	if err != nil {
		return "", "", err
	}
	if !mdl.GetEnabled() {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_model disabled")
	}

	providerId := strings.TrimSpace(providerIdOrName)
	if providerId == "" {
		providerId = mdl.AiProviderId
	}
	pObj, err := AiProviderManager.FetchByIdOrName(ctx, userCred, providerId)
	if err != nil {
		return "", "", errors.Wrap(err, "fetch ai_provider")
	}
	prov := pObj.(*SAiProvider)
	if !prov.GetEnabled() {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider disabled")
	}
	if mdl.AiProviderId != prov.Id {
		return "", "", errors.Wrap(httperrors.ErrInputParameter, "ai_model does not belong to ai_provider")
	}
	return prov.Id, mdl.Id, nil
}

func resolveAiRoutingTargetModel(modelId string) (*SAiModel, error) {
	obj, err := AiModelManager.FetchById(strings.TrimSpace(modelId))
	if err != nil {
		return nil, errors.Wrap(err, "fetch ai_model")
	}
	return obj.(*SAiModel), nil
}

func normalizeAiRoutingModelPriority(priority int) int {
	if priority != 0 {
		return priority
	}
	return 100
}

// normalizeAiRoutingModelWeight defaults an omitted weight to 1 and rejects out-of-range values.
// Disabling a target is expressed with enabled=false, not weight=0.
func normalizeAiRoutingModelWeight(weight *int) (int, error) {
	if weight == nil {
		return 1, nil
	}
	if *weight < 1 || *weight > 100 {
		return 0, errors.Wrapf(httperrors.ErrInputParameter, "weight must be between 1 and 100, got %d", *weight)
	}
	return *weight, nil
}

func validateAiRoutingTargetModelProject(ctx context.Context, modelID, projectID string) error {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return nil
	}
	mdl, err := resolveAiRoutingTargetModel(modelID)
	if err != nil {
		return err
	}
	if p := strings.TrimSpace(mdl.ProjectId); p != "" && p != projectID {
		return errors.Wrap(httperrors.ErrForbidden, "ai_model must belong to the same project")
	}
	provObj, err := AiProviderManager.FetchById(mdl.AiProviderId)
	if err != nil {
		return errors.Wrap(err, "fetch ai_provider for route target")
	}
	prov := provObj.(*SAiProvider)
	if p := strings.TrimSpace(prov.ProjectId); p != "" && p != projectID {
		return errors.Wrap(httperrors.ErrForbidden, "ai_model provider must belong to the same project")
	}
	return nil
}

func validateAiRoutingModelItems(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	projectID string,
	items []api.AiRoutingModelItem,
) ([]api.AiRoutingModelItem, error) {
	if len(items) == 0 {
		return nil, nil
	}
	if len(items) > 32 {
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "models count %d exceeds limit 32", len(items))
	}
	out := make([]api.AiRoutingModelItem, len(items))
	seenModels := make(map[string]struct{}, len(items))
	for i := range items {
		item := items[i]
		_, modelId, err := resolveAiRoutingModelRefs(ctx, userCred, "", strings.TrimSpace(item.AiModelId))
		if err != nil {
			return nil, errors.Wrapf(err, "models[%d]", i)
		}
		if err := validateAiRoutingTargetModelProject(ctx, modelId, projectID); err != nil {
			return nil, errors.Wrapf(err, "models[%d]", i)
		}
		item.AiModelId = modelId
		if _, dup := seenModels[item.AiModelId]; dup {
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "models[%d] duplicates ai_model %s in the same route", i, item.AiModelId)
		}
		seenModels[item.AiModelId] = struct{}{}
		item.Priority = normalizeAiRoutingModelPriority(item.Priority)
		weight, err := normalizeAiRoutingModelWeight(item.Weight)
		if err != nil {
			return nil, errors.Wrapf(err, "models[%d]", i)
		}
		item.Weight = &weight
		if item.Enabled == nil {
			enabled := true
			item.Enabled = &enabled
		}
		out[i] = item
	}
	return out, nil
}

func deleteAiRoutingModels(ctx context.Context, routingId string) error {
	routingId = strings.TrimSpace(routingId)
	if routingId == "" {
		return errors.Wrap(httperrors.ErrInputParameter, "ai_routing_id is required")
	}
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("delete from %s where ai_routing_id = ?", AiRoutingModelManager.TableSpec().Name()),
		routingId,
	)
	if err != nil {
		return errors.Wrap(err, "delete ai_routing_models")
	}
	return nil
}

func deleteAiRoutingModelsByModelId(ctx context.Context, modelId string) error {
	_ = ctx
	modelId = strings.TrimSpace(modelId)
	if modelId == "" {
		return errors.Wrap(httperrors.ErrInputParameter, "ai_model_id is required")
	}
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("delete from %s where ai_model_id = ?", AiRoutingModelManager.TableSpec().Name()),
		modelId,
	)
	if err != nil {
		return errors.Wrap(err, "delete ai_routing_models by ai_model_id")
	}
	return nil
}

// syncAiRoutingModels updates existing targets in place (preserving their ids for
// traffic stats), creates new targets and removes targets no longer selected.
func syncAiRoutingModels(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	routing *SAiRouting,
	items []api.AiRoutingModelItem,
) error {
	if routing == nil {
		return nil
	}
	existing, err := fetchAiRoutingModels(routing.Id, false)
	if err != nil {
		return errors.Wrap(err, "fetch existing ai_routing_models")
	}
	existingByModel := make(map[string]*SAiRoutingModel, len(existing))
	for i := range existing {
		existingByModel[existing[i].AiModelId] = &existing[i]
	}
	desired := make(map[string]bool, len(items))
	for i := range items {
		item := items[i]
		desired[item.AiModelId] = true
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		weight := 1
		if item.Weight != nil {
			weight = *item.Weight
		}
		if entry, ok := existingByModel[item.AiModelId]; ok {
			entry.SetModelManager(AiRoutingModelManager, entry)
			wasEnabled := entry.GetEnabled()
			name := fmt.Sprintf("%s-%s-%d", routing.Name, item.AiModelId, item.Priority)
			if _, err := db.Update(entry, func() error {
				entry.Priority = item.Priority
				entry.Weight = weight
				entry.SetEnabled(enabled)
				entry.Name = name
				return nil
			}); err != nil {
				return errors.Wrapf(err, "update ai_routing_model[%d]", i)
			}
			if wasEnabled != enabled {
				if err := recordRoutingTargetEnabledHealthEvent(entry, enabled, healthActionID("set-target", userCred)); err != nil {
					log.Errorf("record set-models health event for ai_routing_model %s: %v", entry.Id, err)
				}
			}
			continue
		}
		mdl, err := resolveAiRoutingTargetModel(item.AiModelId)
		if err != nil {
			return errors.Wrapf(err, "resolve ai_routing_model[%d]", i)
		}
		dataDict := jsonutils.NewDict()
		dataDict.Set("ai_routing_id", jsonutils.NewString(routing.Id))
		// Legacy NOT NULL compatibility placeholder; provider is always derived from ai_model.
		dataDict.Set("ai_provider_id", jsonutils.NewString(mdl.AiProviderId))
		dataDict.Set("ai_model_id", jsonutils.NewString(item.AiModelId))
		dataDict.Set("priority", jsonutils.NewInt(int64(item.Priority)))
		dataDict.Set("weight", jsonutils.NewInt(int64(weight)))
		dataDict.Set("enabled", jsonutils.JSONTrue)
		if !enabled {
			dataDict.Set("enabled", jsonutils.JSONFalse)
		}
		dataDict.Set("name", jsonutils.NewString(fmt.Sprintf("%s-%s-%d", routing.Name, item.AiModelId, item.Priority)))
		if _, err := db.DoCreate(AiRoutingModelManager, ctx, userCred, nil, dataDict, ownerId); err != nil {
			return errors.Wrapf(err, "create ai_routing_model[%d]", i)
		}
	}
	for i := range existing {
		if desired[existing[i].AiModelId] {
			continue
		}
		if _, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("delete from %s where id = ?", AiRoutingModelManager.TableSpec().Name()),
			existing[i].Id,
		); err != nil {
			return errors.Wrapf(err, "delete removed ai_routing_model %s", existing[i].Id)
		}
	}
	return nil
}

func createAiRoutingModels(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	routing *SAiRouting,
	items []api.AiRoutingModelItem,
) error {
	if routing == nil || len(items) == 0 {
		return nil
	}
	for i := range items {
		item := items[i]
		enabled := true
		if item.Enabled != nil {
			enabled = *item.Enabled
		}
		mdl, err := resolveAiRoutingTargetModel(item.AiModelId)
		if err != nil {
			return errors.Wrapf(err, "resolve ai_routing_model[%d]", i)
		}
		weight := 1
		if item.Weight != nil {
			weight = *item.Weight
		}
		dataDict := jsonutils.NewDict()
		dataDict.Set("ai_routing_id", jsonutils.NewString(routing.Id))
		// Legacy NOT NULL compatibility placeholder; provider is always derived from ai_model.
		dataDict.Set("ai_provider_id", jsonutils.NewString(mdl.AiProviderId))
		dataDict.Set("ai_model_id", jsonutils.NewString(item.AiModelId))
		dataDict.Set("priority", jsonutils.NewInt(int64(item.Priority)))
		dataDict.Set("weight", jsonutils.NewInt(int64(weight)))
		dataDict.Set("enabled", jsonutils.JSONTrue)
		if !enabled {
			dataDict.Set("enabled", jsonutils.JSONFalse)
		}
		dataDict.Set("name", jsonutils.NewString(fmt.Sprintf("%s-%s-%d", routing.Name, item.AiModelId, item.Priority)))
		if _, err := db.DoCreate(AiRoutingModelManager, ctx, userCred, nil, dataDict, ownerId); err != nil {
			return errors.Wrapf(err, "create ai_routing_model[%d]", i)
		}
	}
	return nil
}

func fetchAiRoutingModels(routingId string, enabledOnly bool) ([]SAiRoutingModel, error) {
	entries := make([]SAiRoutingModel, 0, 8)
	q := AiRoutingModelManager.Query().Equals("ai_routing_id", routingId)
	if enabledOnly {
		q = q.Equals("enabled", true)
	}
	err := q.Asc("priority").Asc("id").All(&entries)
	if err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models")
	}
	return entries, nil
}

func fetchLiveAiModelByProviderAndKey(providerId, modelKey string) (*SAiModel, error) {
	providerId = strings.TrimSpace(providerId)
	modelKey = strings.TrimSpace(modelKey)
	if providerId == "" || modelKey == "" {
		return nil, nil
	}
	obj := SAiModel{}
	err := AiModelManager.Query().
		Equals("ai_provider_id", providerId).
		Equals("model_key", modelKey).
		First(&obj)
	if err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, errors.Wrap(err, "fetch live ai_model")
	}
	return &obj, nil
}

// remountAiRoutingModelsToModel rewrites ai_routing_models that still reference soft-deleted
// ai_model rows with the same provider_id + model_key, so delete+set-models keeps routings working.
func remountAiRoutingModelsToModel(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	mdl *SAiModel,
) error {
	_ = ctx
	_ = userCred
	if mdl == nil {
		return nil
	}
	providerId := strings.TrimSpace(mdl.AiProviderId)
	modelKey := strings.TrimSpace(mdl.ModelKey)
	liveId := strings.TrimSpace(mdl.Id)
	if providerId == "" || modelKey == "" || liveId == "" {
		return nil
	}

	staleIds := make([]string, 0, 8)
	q := AiModelManager.RawQuery("id").
		Equals("ai_provider_id", providerId).
		Equals("model_key", modelKey).
		NotEquals("id", liveId).
		IsTrue("deleted")
	rows, err := q.Rows()
	if err != nil {
		return errors.Wrap(err, "list soft-deleted ai_models")
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return errors.Wrap(err, "scan soft-deleted ai_model id")
		}
		id = strings.TrimSpace(id)
		if id != "" {
			staleIds = append(staleIds, id)
		}
	}
	if err := rows.Err(); err != nil {
		return errors.Wrap(err, "iterate soft-deleted ai_models")
	}
	if len(staleIds) == 0 {
		return nil
	}

	bindings := make([]SAiRoutingModel, 0, 8)
	bq := AiRoutingModelManager.Query().
		In("ai_model_id", staleIds)
	if err := bq.All(&bindings); err != nil {
		return errors.Wrap(err, "list stale ai_routing_models")
	}
	pending := selectAiRoutingModelsPendingRemount(bindings, liveId)
	for _, binding := range pending {
		binding.SetModelManager(AiRoutingModelManager, binding)
		_, err := db.Update(binding, func() error {
			binding.AiModelId = liveId
			return nil
		})
		if err != nil {
			return errors.Wrapf(err, "update ai_routing_model %s ai_model_id", binding.Id)
		}
	}
	return nil
}

// selectAiRoutingModelsPendingRemount returns bindings whose ai_model_id is not already liveId.
func selectAiRoutingModelsPendingRemount(bindings []SAiRoutingModel, liveId string) []*SAiRoutingModel {
	liveId = strings.TrimSpace(liveId)
	out := make([]*SAiRoutingModel, 0, len(bindings))
	for i := range bindings {
		if strings.TrimSpace(bindings[i].AiModelId) == liveId {
			continue
		}
		out = append(out, &bindings[i])
	}
	return out
}

func fetchEnabledAiRoutingModels(routingId string) ([]SAiRoutingModel, error) {
	return fetchAiRoutingModels(routingId, true)
}

// pickAiRoutingModel selects a target model from ai_routing_models for the matched route.
// Route matching already happened on route.model_key; provider is derived from ai_model.
func pickAiRoutingModelTargets(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	body *jsonutils.JSONDict,
) (selected *SAiRoutingModel, rest []*SAiRoutingModel, modelsById map[string]*SAiModel, routingLog *AiRoutingLog, err error) {
	if routing == nil {
		return nil, nil, nil, nil, errors.Wrap(httperrors.ErrInvalidStatus, "nil ai_routing")
	}
	entries, err := fetchEnabledAiRoutingModels(routing.Id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if len(entries) == 0 {
		return nil, nil, nil, nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no ai_routing_models")
	}
	entryPtrs := make([]*SAiRoutingModel, 0, len(entries))
	modelIds := make([]string, 0, len(entries))
	for i := range entries {
		entryPtrs = append(entryPtrs, &entries[i])
		modelIds = append(modelIds, entries[i].AiModelId)
	}
	modelsById, err = fetchEnabledAiModelsByIds(modelIds)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	selected, rest, routingLog, err = pickAiRoutingModelCandidates(ctx, userCred, routing, body, entryPtrs, modelsById)
	if err != nil {
		return nil, nil, modelsById, routingLog, err
	}
	if selected == nil {
		return nil, nil, modelsById, routingLog, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no enabled target model")
	}
	if modelsById[selected.AiModelId] == nil {
		return nil, nil, modelsById, routingLog, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing target ai_model is disabled or missing")
	}
	return selected, rest, modelsById, routingLog, nil
}

func pickAiRoutingModel(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	body *jsonutils.JSONDict,
) (providerId, modelId, targetId string, routingLog *AiRoutingLog, err error) {
	selected, _, modelsById, routingLog, err := pickAiRoutingModelTargets(ctx, userCred, routing, body)
	if err != nil {
		return "", "", "", routingLog, err
	}
	mdl := modelsById[selected.AiModelId]
	return strings.TrimSpace(mdl.AiProviderId), selected.AiModelId, selected.Id, routingLog, nil
}

type aiRoutingModelCandidate struct {
	entry     *SAiRoutingModel
	model     *SAiModel
	modelName string // unique label offered to the decision backend
	targetID  string // stable route-target identity
}

// aiRoutingRandSource is injectable for deterministic target selection tests.
var aiRoutingRandSource engine.RandSource = engine.DefaultRandSource{}

// orderAiRoutingEntriesByPriority orders enabled targets by priority tier and
// weighted random within each tier (without replacement).
func orderAiRoutingEntriesByPriority(
	entries []*SAiRoutingModel,
	modelsById map[string]*SAiModel,
	excludeIDs map[string]bool,
	excludeModelIDs map[string]bool,
) []*SAiRoutingModel {
	targets := make([]engine.TargetView, 0, len(entries))
	byTargetID := make(map[string]*SAiRoutingModel, len(entries))
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if excludeIDs != nil && excludeIDs[entry.Id] {
			continue
		}
		if excludeModelIDs != nil && excludeModelIDs[entry.AiModelId] {
			continue
		}
		mdl := modelsById[entry.AiModelId]
		if mdl == nil || !mdl.GetEnabled() {
			continue
		}
		weight := entry.Weight
		if weight <= 0 {
			weight = 1
		}
		targets = append(targets, engine.TargetView{
			ID:         entry.Id,
			ModelID:    entry.AiModelId,
			ProviderID: mdl.AiProviderId,
			ModelKey:   mdl.ModelKey,
			Priority:   entry.Priority,
			Weight:     weight,
			Enabled:    true,
		})
		byTargetID[entry.Id] = entry
	}
	if len(targets) == 0 {
		return nil
	}
	selector := engine.PrioritySelector{Rand: aiRoutingRandSource}
	selection, err := selector.Select(context.Background(), engine.RouteView{}, engine.RequestView{}, targets)
	if err == nil && len(selection.Targets) > 0 {
		out := make([]*SAiRoutingModel, 0, len(selection.Targets))
		seen := make(map[string]bool, len(selection.Targets))
		for _, target := range selection.Targets {
			if entry := byTargetID[target.ID]; entry != nil {
				out = append(out, entry)
				seen[entry.Id] = true
			}
		}
		for _, entry := range entries {
			if entry != nil && byTargetID[entry.Id] != nil && !seen[entry.Id] {
				out = append(out, entry)
			}
		}
		return out
	}
	// Deterministic fallback if selector fails (should not happen).
	out := make([]*SAiRoutingModel, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if _, ok := byTargetID[entry.Id]; ok && !seen[entry.Id] {
			out = append(out, entry)
			seen[entry.Id] = true
		}
	}
	return out
}

func firstEntryByPriority(entries []*SAiRoutingModel) *SAiRoutingModel {
	if len(entries) == 0 {
		return nil
	}
	best := entries[0]
	for _, e := range entries[1:] {
		if e == nil {
			continue
		}
		if e.Priority < best.Priority {
			best = e
		}
	}
	return best
}

func routingTargetLabel(entry *SAiRoutingModel, mdl *SAiModel) string {
	if mdl != nil {
		if key := strings.TrimSpace(mdl.ModelKey); key != "" {
			return key
		}
		if id := strings.TrimSpace(mdl.Id); id != "" {
			return id
		}
	}
	if entry != nil {
		if id := strings.TrimSpace(entry.AiModelId); id != "" {
			return id
		}
		return strings.TrimSpace(entry.Id)
	}
	return ""
}

func pickAiRoutingModelFromEntriesWithLog(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	body *jsonutils.JSONDict,
	entries []SAiRoutingModel,
	modelsById map[string]*SAiModel,
) (*SAiRoutingModel, *AiRoutingLog, error) {
	allEntries := make([]*SAiRoutingModel, 0, len(entries))
	for i := range entries {
		allEntries = append(allEntries, &entries[i])
	}
	if len(allEntries) == 0 {
		return nil, nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no ai_routing_models")
	}

	rlog := &AiRoutingLog{Method: "priority"}
	if routing != nil && routeStrategyIsDecision(routing) {
		rlog.Enabled = true
		rlog.Method = "router"
		if modelsById == nil {
			modelIds := make([]string, 0, len(entries))
			for i := range entries {
				modelIds = append(modelIds, entries[i].AiModelId)
			}
			var err error
			modelsById, err = fetchEnabledAiModelsByIds(modelIds)
			if err != nil {
				return nil, rlog, err
			}
		}
		candidates := buildAiRoutingModelCandidates(routing, allEntries, modelsById)
		if len(candidates) == 0 {
			selected, err := routerFallbackPick(routing, firstEntryByPriority(allEntries), errors.Wrap(httperrors.ErrInvalidStatus, "router has no candidate models"))
			rlog.Error = "router has no candidate models"
			if err == nil && selected != nil {
				rlog.Method = "priority_fallback"
				rlog.SelectedModel = routingTargetLabel(selected, modelsById[selected.AiModelId])
			}
			return selected, rlog, err
		}

		candidateNames := make([]string, 0, len(candidates))
		for i := range candidates {
			candidateNames = append(candidateNames, candidates[i].modelName)
		}
		rlog.Candidates = candidateNames
		fallbackLabel := func() string {
			selected := firstEntryByPriority(allEntries)
			if selected == nil {
				return ""
			}
			return routingTargetLabel(selected, modelsById[selected.AiModelId])
		}
		if !routing.StrategyCooldownUntil.IsZero() && routing.StrategyCooldownUntil.After(time.Now().UTC()) {
			err := errors.Wrapf(httperrors.ErrResourceBusy, "route strategy cooldown until %s: %s", routing.StrategyCooldownUntil.UTC().Format(time.RFC3339), routing.StrategyLastError)
			selected, ferr := routerFallbackPick(routing, firstEntryByPriority(allEntries), err)
			rlog.Error = err.Error()
			if ferr == nil && selected != nil {
				rlog.Method = "circuit_open"
				rlog.SelectedModel = fallbackLabel()
				rlog.Reason = "strategy_cooldown"
			} else {
				rlog.Reason = "fail_closed:strategy_cooldown"
			}
			return selected, rlog, ferr
		}
		circuitKey := decisionCircuitKey(routing)
		if open, class, msg, remaining := decisionBreakerCheck(circuitKey); open {
			err := errors.Errorf("decision circuit open (%s, remaining=%s): %s", class, remaining.Round(time.Second), msg)
			selected, ferr := routerFallbackPick(routing, firstEntryByPriority(allEntries), err)
			rlog.Error = err.Error()
			rlog.LatencyMs = 0
			if ferr == nil && selected != nil {
				rlog.Method = "circuit_open"
				rlog.SelectedModel = fallbackLabel()
				rlog.Reason = "circuit_open:" + class
			} else {
				rlog.Reason = "fail_closed:circuit_open:" + class
			}
			return selected, rlog, ferr
		}
		start := time.Now()
		out, err := callAiRoutingRouter(ctx, userCred, routing, strings.TrimSpace(routing.ModelKey), body, candidates)
		rlog.LatencyMs = time.Since(start).Milliseconds()
		if out == nil {
			out = decisionResultFromError(err)
		}
		if out != nil {
			rlog.DecisionModel = out.DecisionModel
			rlog.DecisionRequest = out.RequestBody
			rlog.DecisionResponse = out.ResponseBody
			if strings.TrimSpace(rlog.Reason) == "" {
				rlog.Reason = out.Reason
			}
			if rlog.Scores == nil {
				rlog.Scores = out.Scores
			}
			if rlog.Confidence == nil {
				rlog.Confidence = out.Confidence
			}
		}
		if err != nil {
			errClass := classifyDecisionError(err)
			decisionBreakerTrip(circuitKey, errClass, err.Error())
			selected, ferr := routerFallbackPick(routing, firstEntryByPriority(allEntries), err)
			rlog.Error = err.Error()
			if ferr == nil && selected != nil {
				rlog.Method = "priority_fallback"
				rlog.SelectedModel = fallbackLabel()
				rlog.Reason = "priority_fallback:" + errClass
				log.Warningf("ai_routing decision failed; priority_fallback model=%s class=%s err=%v", rlog.SelectedModel, errClass, err)
			} else {
				rlog.Reason = "fail_closed:" + errClass
				log.Errorf("ai_routing decision failed; fail_closed class=%s err=%v", errClass, err)
			}
			return selected, rlog, ferr
		}
		decisionBreakerReset(circuitKey)
		selected := strings.TrimSpace(out.Model)
		rlog.SelectedModel = selected
		rlog.Scores = out.Scores
		rlog.Confidence = out.Confidence
		rlog.Reason = out.Reason
		rlog.DecisionModel = out.DecisionModel
		rlog.DecisionRequest = out.RequestBody
		rlog.DecisionResponse = out.ResponseBody
		for i := range candidates {
			if strings.EqualFold(candidates[i].modelName, selected) {
				_ = markRouteStrategySuccessDB(context.Background(), routing.Id, start)
				return candidates[i].entry, rlog, nil
			}
		}
		err = errors.Wrapf(httperrors.ErrInvalidStatus, "router selected model %q outside candidates", selected)
		_ = markRouteStrategyFailureDB(context.Background(), routing.Id, err.Error(), fmt.Sprintf("decision-%d", start.UnixNano()))
		selectedEntry, ferr := routerFallbackPick(
			routing,
			firstEntryByPriority(allEntries),
			err,
		)
		rlog.Error = err.Error()
		if ferr == nil {
			rlog.Method = "priority_fallback"
			rlog.SelectedModel = fallbackLabel()
			rlog.Reason = "priority_fallback:invalid_selection"
			log.Warningf("ai_routing decision selected unknown model %q; priority_fallback model=%s", selected, rlog.SelectedModel)
		} else {
			rlog.Reason = "fail_closed:invalid_selection"
		}
		return selectedEntry, rlog, ferr
	}

	var selected *SAiRoutingModel
	if ordered := orderAiRoutingEntriesByPriority(allEntries, modelsById, nil, nil); len(ordered) > 0 {
		selected = ordered[0]
	}
	if selected == nil {
		selected = firstEntryByPriority(allEntries)
	}
	if selected != nil {
		rlog.SelectedModel = routingTargetLabel(selected, modelsById[selected.AiModelId])
	}
	return selected, rlog, nil
}

// pickAiRoutingModelCandidates returns the selected target first and the
// remaining enabled targets in priority/weight order for fallback.
func pickAiRoutingModelCandidates(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	body *jsonutils.JSONDict,
	entries []*SAiRoutingModel,
	modelsById map[string]*SAiModel,
) (*SAiRoutingModel, []*SAiRoutingModel, *AiRoutingLog, error) {
	valueEntries := make([]SAiRoutingModel, 0, len(entries))
	for _, entry := range entries {
		if entry != nil {
			valueEntries = append(valueEntries, *entry)
		}
	}
	selected, rlog, err := pickAiRoutingModelFromEntriesWithLog(ctx, userCred, routing, body, valueEntries, modelsById)
	if err != nil || selected == nil {
		return selected, nil, rlog, err
	}
	// Map the selected entry back to the caller-owned pointer slice when possible.
	for _, entry := range entries {
		if entry != nil && ((selected.Id != "" && entry.Id == selected.Id) || (selected.Id == "" && entry.AiModelId == selected.AiModelId)) {
			selected = entry
			break
		}
	}
	excludeIDs := map[string]bool{}
	if selected.Id != "" {
		excludeIDs[selected.Id] = true
	}
	excludeModelIDs := map[string]bool{}
	if strategy := EffectiveRouteStrategy(routing); strategy != nil && strategy.EffectiveType() == api.AiRouteStrategyTypeDecision {
		if modelID := strings.TrimSpace(strategy.ModelID); modelID != "" {
			excludeModelIDs[modelID] = true
		}
	}
	rest := orderAiRoutingEntriesByPriority(entries, modelsById, excludeIDs, excludeModelIDs)
	if selected.Id == "" {
		filtered := make([]*SAiRoutingModel, 0, len(rest))
		for _, entry := range rest {
			if entry != nil && entry.AiModelId != selected.AiModelId {
				filtered = append(filtered, entry)
			}
		}
		rest = filtered
	}
	return selected, rest, rlog, nil
}

func buildAiRoutingModelCandidates(routing *SAiRouting, entries []*SAiRoutingModel, modelsById map[string]*SAiModel) []aiRoutingModelCandidate {
	candidates := make([]aiRoutingModelCandidate, 0, len(entries))
	strategyModelID := ""
	if strategy := EffectiveRouteStrategy(routing); strategy != nil {
		strategyModelID = strings.TrimSpace(strategy.ModelID)
	}
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		if strategyModelID != "" && entry.AiModelId == strategyModelID {
			continue
		}
		mdl := modelsById[entry.AiModelId]
		if mdl == nil {
			continue
		}
		name := routingTargetLabel(entry, mdl)
		if name == "" {
			continue
		}
		candidates = append(candidates, aiRoutingModelCandidate{
			entry:     entry,
			model:     mdl,
			modelName: name,
			targetID:  entry.Id,
		})
	}
	disambiguateCandidateLabels(candidates)
	return candidates
}

// disambiguateCandidateLabels ensures same model_key served by multiple providers
// remains selectable by giving duplicates a target-id suffixed label.
func disambiguateCandidateLabels(candidates []aiRoutingModelCandidate) {
	seen := make(map[string]int, len(candidates))
	for i := range candidates {
		base := strings.TrimSpace(candidates[i].modelName)
		key := strings.ToLower(base)
		if seen[key] == 0 {
			seen[key] = 1
			continue
		}
		suffix := strings.TrimSpace(candidates[i].targetID)
		if len(suffix) > 8 {
			suffix = suffix[:8]
		}
		label := base
		if suffix != "" {
			label = base + "#" + suffix
		}
		for seen[strings.ToLower(label)] > 0 {
			label += "x"
		}
		candidates[i].modelName = label
		seen[strings.ToLower(label)] = 1
		seen[key]++
	}
}

func routerFallbackPick(routing *SAiRouting, first *SAiRoutingModel, err error) (*SAiRoutingModel, error) {
	if routing == nil || routeStrategyOnError(routing) == api.AiRouteStrategyOnErrorPriority {
		return first, nil
	}
	return nil, err
}

func callAiRoutingRouter(ctx context.Context, userCred mcclient.TokenCredential, routing *SAiRouting, routerModel string, body *jsonutils.JSONDict, candidates []aiRoutingModelCandidate) (*DecisionResult, error) {
	router, err := newDecisionRouterForRouting(ctx, userCred, routing)
	if err != nil {
		return nil, err
	}
	strategy := EffectiveRouteStrategy(routing)
	pref := api.AiRoutingRouterPreferenceBalanced
	if strategy != nil && strings.TrimSpace(strategy.Preference) != "" {
		pref = strategy.Preference
	}
	decisionCands := make([]DecisionCandidate, 0, len(candidates))
	for i := range candidates {
		c := candidates[i]
		dc := DecisionCandidate{Name: c.modelName, TargetID: c.targetID}
		if c.entry != nil {
			dc.TargetID = c.entry.Id
			dc.Priority = c.entry.Priority
		}
		if c.model != nil {
			dc.CostTier = c.model.CostTier
			if dc.CostTier == "" {
				dc.CostTier = api.DeriveModelCostTier(c.model.Pricing)
			}
			dc.CapabilityTier = c.model.CapabilityTier
		}
		decisionCands = append(decisionCands, dc)
	}
	in := DecisionInput{
		Model:      routerModel,
		Candidates: decisionCands,
		Preference: pref,
		TimeoutSec: strategy.TimeoutSeconds,
	}
	if body != nil {
		if strings.TrimSpace(in.Model) == "" {
			if model, _ := body.GetString("model"); model != "" {
				in.Model = model
			}
		}
		if messages, err := body.Get("messages"); err == nil {
			in.Messages = messages
		}
	}
	return router.Select(ctx, in)
}
