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

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

// SAiRoutingModel binds a catalog model (and provider) to an ai_routing with per-entry priority.
type SAiRoutingModel struct {
	db.SVirtualResourceBase

	AiRoutingId  string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user" index:"true"`
	AiProviderId string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	AiModelId    string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	// Priority orders models within the same ai_routing (lower value = higher priority).
	Priority int `default:"100" nullable:"false" list:"user" create:"optional" update:"user"`
	// ModelPattern optionally matches the client request "model" (same rules as ai_routing.model_pattern).
	ModelPattern string `width:"256" charset:"utf8" nullable:"true" list:"user" create:"optional" update:"user"`
	// CostTier / CapabilityTier label candidates for decision preference (low|medium|high).
	CostTier       string            `width:"16" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	CapabilityTier string            `width:"16" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	Enabled        tristate.TriState `default:"true" nullable:"false" list:"user" create:"optional" update:"user"`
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
	return backfillEmptyTenantId(manager)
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
	if id := strings.TrimSpace(query.AiProviderId); id != "" {
		q = q.Equals("ai_provider_id", id)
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
		rows[i].AiProviderId = rm.AiProviderId
		rows[i].AiModelId = rm.AiModelId
		rows[i].Priority = rm.Priority
		rows[i].ModelPattern = rm.ModelPattern
		rows[i].CostTier = rm.CostTier
		rows[i].CapabilityTier = rm.CapabilityTier
		rows[i].Enabled = rm.Enabled.IsTrue()
	}
	return rows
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

	providerId, modelId, err := resolveAiRoutingModelRefs(ctx, userCred, strings.TrimSpace(input.AiProviderId), strings.TrimSpace(input.AiModelId))
	if err != nil {
		return input, err
	}
	input.AiProviderId = providerId
	input.AiModelId = modelId
	input.AiRoutingId = routing.Id

	if strings.TrimSpace(input.Name) == "" {
		input.Name = fmt.Sprintf("%s-%s-%d", routing.Name, modelId, input.Priority)
	}
	costTier, err := normalizeAiRoutingRouterTier(input.CostTier)
	if err != nil {
		return input, errors.Wrap(err, "cost_tier")
	}
	capTier, err := normalizeAiRoutingRouterTier(input.CapabilityTier)
	if err != nil {
		return input, errors.Wrap(err, "capability_tier")
	}
	input.CostTier = costTier
	input.CapabilityTier = capTier

	if input.Enabled == nil {
		enabled := true
		input.Enabled = &enabled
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

func routingModelItemPriority(priority, weight int) int {
	if priority != 0 {
		return priority
	}
	if weight != 0 {
		return weight
	}
	return 100
}

func validateAiRoutingModelItems(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	items []api.AiRoutingModelItem,
) ([]api.AiRoutingModelItem, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]api.AiRoutingModelItem, len(items))
	for i := range items {
		item := items[i]
		providerId, modelId, err := resolveAiRoutingModelRefs(ctx, userCred, strings.TrimSpace(item.AiProviderId), strings.TrimSpace(item.AiModelId))
		if err != nil {
			return nil, errors.Wrapf(err, "models[%d]", i)
		}
		item.AiProviderId = providerId
		item.AiModelId = modelId
		item.Priority = routingModelItemPriority(item.Priority, item.Weight)
		item.Weight = 0
		costTier, err := normalizeAiRoutingRouterTier(item.CostTier)
		if err != nil {
			return nil, errors.Wrapf(err, "models[%d].cost_tier", i)
		}
		capTier, err := normalizeAiRoutingRouterTier(item.CapabilityTier)
		if err != nil {
			return nil, errors.Wrapf(err, "models[%d].capability_tier", i)
		}
		item.CostTier = costTier
		item.CapabilityTier = capTier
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
		dataDict := jsonutils.NewDict()
		dataDict.Set("ai_routing_id", jsonutils.NewString(routing.Id))
		dataDict.Set("ai_provider_id", jsonutils.NewString(item.AiProviderId))
		dataDict.Set("ai_model_id", jsonutils.NewString(item.AiModelId))
		dataDict.Set("priority", jsonutils.NewInt(int64(item.Priority)))
		if mp := strings.TrimSpace(item.ModelPattern); mp != "" {
			dataDict.Set("model_pattern", jsonutils.NewString(mp))
		}
		if ct := strings.TrimSpace(item.CostTier); ct != "" {
			dataDict.Set("cost_tier", jsonutils.NewString(ct))
		}
		if ct := strings.TrimSpace(item.CapabilityTier); ct != "" {
			dataDict.Set("capability_tier", jsonutils.NewString(ct))
		}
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
		Equals("ai_provider_id", providerId).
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

// pickAiRoutingModel selects provider/model from ai_routing_models by request model name.
func pickAiRoutingModel(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	ref clientModelRef,
	matchedByModelKey bool,
	body *jsonutils.JSONDict,
) (providerId, modelId string, routingLog *AiRoutingLog, err error) {
	if routing == nil {
		return "", "", nil, errors.Wrap(httperrors.ErrInvalidStatus, "nil ai_routing")
	}
	entries, err := fetchEnabledAiRoutingModels(routing.Id)
	if err != nil {
		return "", "", nil, err
	}
	if len(entries) == 0 {
		return "", "", nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no ai_routing_models")
	}
	var modelsById map[string]*SAiModel
	if routing.RouterEnabled || ref.hierarchical || matchedByModelKey {
		modelIds := make([]string, 0, len(entries))
		for i := range entries {
			modelIds = append(modelIds, entries[i].AiModelId)
		}
		modelsById, err = fetchEnabledAiModelsByIds(modelIds)
		if err != nil {
			return "", "", nil, err
		}
	}
	catalogReq := catalogRequestPart(ref, matchedByModelKey)
	routerModel := routerRequestModel(ref)
	strictCatalog := ref.hierarchical && ref.catalogPart != ""
	selected, routingLog, err := pickAiRoutingModelFromEntriesWithLog(ctx, userCred, routing, catalogReq, routerModel, strictCatalog, body, entries, modelsById)
	if err != nil {
		return "", "", routingLog, err
	}
	return selected.AiProviderId, selected.AiModelId, routingLog, nil
}

func catalogRequestPart(ref clientModelRef, matchedByModelKey bool) string {
	if ref.hierarchical {
		return ref.catalogPart
	}
	if matchedByModelKey {
		return ""
	}
	return ref.raw
}

func routerRequestModel(ref clientModelRef) string {
	if ref.hierarchical && ref.catalogPart != "" {
		return ref.catalogPart
	}
	return ref.raw
}

func catalogPartMatches(entry *SAiRoutingModel, catalogPart string, mdl *SAiModel) bool {
	catalogPart = strings.TrimSpace(catalogPart)
	if catalogPart == "" {
		return false
	}
	if entry != nil {
		if mp := strings.TrimSpace(entry.ModelPattern); mp != "" && !strings.Contains(mp, "*") {
			return strings.EqualFold(mp, catalogPart)
		}
	}
	if mdl != nil {
		return strings.EqualFold(strings.TrimSpace(mdl.ModelKey), catalogPart)
	}
	return false
}

type aiRoutingModelCandidate struct {
	entry     *SAiRoutingModel
	modelName string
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

func pickAiRoutingModelFromEntries(
	ctx context.Context,
	routing *SAiRouting,
	catalogReq string,
	routerModel string,
	strictCatalog bool,
	body *jsonutils.JSONDict,
	entries []SAiRoutingModel,
	modelsById map[string]*SAiModel,
) (*SAiRoutingModel, error) {
	selected, _, err := pickAiRoutingModelFromEntriesWithLog(ctx, nil, routing, catalogReq, routerModel, strictCatalog, body, entries, modelsById)
	return selected, err
}

func pickAiRoutingModelFromEntriesWithLog(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	routing *SAiRouting,
	catalogReq string,
	routerModel string,
	strictCatalog bool,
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
	if routing != nil && routing.RouterEnabled {
		rlog.Enabled = true
		rlog.Method = "router"
		candidates := buildAiRoutingModelCandidates(routing, allEntries, modelsById)
		if len(candidates) == 0 {
			selected, err := routerFallbackPick(routing, firstEntryByPriority(allEntries), errors.Wrap(httperrors.ErrInvalidStatus, "router has no candidate models"))
			rlog.Error = "router has no candidate models"
			if err == nil && selected != nil {
				rlog.Method = "priority_fallback"
				rlog.SelectedModel = clientFacingModelID(routing, selected, modelsById[selected.AiModelId])
			}
			return selected, rlog, err
		}

		candidateNames := make([]string, 0, len(candidates))
		for i := range candidates {
			candidateNames = append(candidateNames, candidates[i].modelName)
		}
		rlog.Candidates = candidateNames
		circuitKey := decisionCircuitKey(routing)
		if open, class, msg, remaining := decisionBreakerCheck(circuitKey); open {
			err := errors.Errorf("decision circuit open (%s, remaining=%s): %s", class, remaining.Round(time.Second), msg)
			selected, ferr := routerFallbackPick(routing, firstEntryByPriority(allEntries), err)
			rlog.Error = err.Error()
			rlog.LatencyMs = 0
			if ferr == nil && selected != nil {
				rlog.Method = "circuit_open"
				rlog.SelectedModel = clientFacingModelID(routing, selected, modelsById[selected.AiModelId])
				rlog.Reason = "circuit_open:" + class
			} else {
				rlog.Reason = "fail_closed:circuit_open:" + class
			}
			return selected, rlog, ferr
		}
		start := time.Now()
		out, err := callAiRoutingRouter(ctx, userCred, routing, routerModel, body, candidates)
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
				rlog.SelectedModel = clientFacingModelID(routing, selected, modelsById[selected.AiModelId])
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
				return candidates[i].entry, rlog, nil
			}
		}
		err = errors.Wrapf(httperrors.ErrInvalidStatus, "router selected model %q outside candidates", selected)
		selectedEntry, ferr := routerFallbackPick(
			routing,
			firstEntryByPriority(allEntries),
			err,
		)
		rlog.Error = err.Error()
		if ferr == nil {
			rlog.Method = "priority_fallback"
			rlog.SelectedModel = clientFacingModelID(routing, selectedEntry, modelsById[selectedEntry.AiModelId])
			rlog.Reason = "priority_fallback:invalid_selection"
			log.Warningf("ai_routing decision selected unknown model %q; priority_fallback model=%s", selected, rlog.SelectedModel)
		} else {
			rlog.Reason = "fail_closed:invalid_selection"
		}
		return selectedEntry, rlog, ferr
	}

	if strings.TrimSpace(catalogReq) == "" {
		selected := firstEntryByPriority(allEntries)
		if selected != nil {
			rlog.SelectedModel = clientFacingModelID(routing, selected, modelsById[selected.AiModelId])
		}
		return selected, rlog, nil
	}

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

	matches := make([]*SAiRoutingModel, 0, len(entries))
	for i := range entries {
		e := &entries[i]
		if catalogPartMatches(e, catalogReq, modelsById[e.AiModelId]) {
			matches = append(matches, e)
			continue
		}
		if strictCatalog {
			continue
		}
		if strings.TrimSpace(e.ModelPattern) == "" {
			matches = append(matches, e)
			continue
		}
		if modelPatternMatches(e.ModelPattern, catalogReq) {
			matches = append(matches, e)
		}
	}
	if len(matches) == 0 {
		return nil, rlog, errors.Wrapf(httperrors.ErrNotFound, "no ai_routing_model matched request model %q", catalogReq)
	}
	selected := firstEntryByPriority(matches)
	rlog.SelectedModel = strings.TrimSpace(selected.ModelPattern)
	if rlog.SelectedModel == "" {
		rlog.SelectedModel = clientFacingModelID(routing, selected, modelsById[selected.AiModelId])
	}
	if rlog.SelectedModel == "" {
		rlog.SelectedModel = strings.TrimSpace(catalogReq)
	}
	return selected, rlog, nil
}

func buildAiRoutingModelCandidates(routing *SAiRouting, entries []*SAiRoutingModel, modelsById map[string]*SAiModel) []aiRoutingModelCandidate {
	candidates := make([]aiRoutingModelCandidate, 0, len(entries))
	for _, entry := range entries {
		if entry == nil {
			continue
		}
		name := clientFacingModelID(routing, entry, modelsById[entry.AiModelId])
		if name == "" {
			continue
		}
		candidates = append(candidates, aiRoutingModelCandidate{
			entry:     entry,
			modelName: name,
		})
	}
	return candidates
}

func routerFallbackPick(routing *SAiRouting, first *SAiRoutingModel, err error) (*SAiRoutingModel, error) {
	if routing == nil || strings.TrimSpace(routing.RouterFallbackPolicy) == "" || strings.EqualFold(routing.RouterFallbackPolicy, api.AiRoutingRouterFallbackPriority) {
		return first, nil
	}
	return nil, err
}

func callAiRoutingRouter(ctx context.Context, userCred mcclient.TokenCredential, routing *SAiRouting, routerModel string, body *jsonutils.JSONDict, candidates []aiRoutingModelCandidate) (*DecisionResult, error) {
	router, err := newDecisionRouterForRouting(ctx, userCred, routing)
	if err != nil {
		return nil, err
	}
	pref := api.AiRoutingRouterPreferenceBalanced
	if routing != nil {
		if p, err := normalizeAiRoutingRouterPreference(routing.RouterPreference); err == nil {
			pref = p
		}
	}
	decisionCands := make([]DecisionCandidate, 0, len(candidates))
	for i := range candidates {
		c := candidates[i]
		dc := DecisionCandidate{Name: c.modelName}
		if c.entry != nil {
			dc.Priority = c.entry.Priority
			dc.CostTier = c.entry.CostTier
			dc.CapabilityTier = c.entry.CapabilityTier
		}
		decisionCands = append(decisionCands, dc)
	}
	fillDecisionCandidateTiers(decisionCands)
	in := DecisionInput{
		Model:      routerModel,
		Candidates: decisionCands,
		Preference: pref,
		TimeoutSec: routing.RouterTimeoutSeconds,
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
