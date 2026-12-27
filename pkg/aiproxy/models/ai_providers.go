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

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

// SAiProvider stores an LLM provider catalog entry (routing key and OpenAI-compatible config).
type SAiProvider struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	// ProviderKey selects the upstream adapter implementation (e.g. openai, vllm, aliyun).
	// Multiple ai_provider rows may share the same provider_key with different config.
	ProviderKey string `width:"64" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	// Config is a JSON snapshot of provider connectivity (base_url, api_mode).
	Config *api.SAiProviderConfig `length:"long" charset:"utf8" list:"user" create:"optional" update:"user"`
	// LlmDeploymentId and LlmId link this provider to an llm_deployment replica (set by llm sync).
	LlmDeploymentId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user" index:"true"`
	LlmId           string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user" index:"true"`
}

type SAiProviderManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager
}

var AiProviderManager *SAiProviderManager

func init() {
	AiProviderManager = &SAiProviderManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiProvider{},
			"ai_providers_tbl",
			"ai_provider",
			"ai_providers",
		),
	}
	AiProviderManager.SetVirtualObject(AiProviderManager)
}

func (p *SAiProvider) EffectiveConfig() *api.SAiProviderConfig {
	if p == nil {
		return nil
	}
	if p.Config != nil {
		return p.Config
	}
	if spec.Get(p.ProviderKey).DefaultBaseURL() != "" {
		return &api.SAiProviderConfig{}
	}
	return nil
}

func (manager *SAiProviderManager) InitializeData() error {
	return backfillEmptyTenantId(manager)
}

func (manager *SAiProviderManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiProviderListInput,
) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	q, err = manager.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, query.EnabledResourceBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}
	if key := strings.TrimSpace(query.ProviderKey); key != "" {
		q = q.Equals("provider_key", key)
	}
	if v := strings.TrimSpace(query.LlmDeploymentId); v != "" {
		q = q.Equals("llm_deployment_id", v)
	}
	if v := strings.TrimSpace(query.LlmId); v != "" {
		q = q.Equals("llm_id", v)
	}
	return q, nil
}

func (manager *SAiProviderManager) OrderByExtraFields(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiProviderListInput,
) (*sqlchemy.SQuery, error) {
	return manager.SVirtualResourceBaseManager.OrderByExtraFields(ctx, q, userCred, query.VirtualResourceListInput)
}

func (manager *SAiProviderManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	return q, httperrors.ErrNotFound
}

func (p *SAiProvider) PerformEnable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformEnableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, p, HealthScopeProvider, p.Id, true)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordProviderEnabledHealthEvent(p, true, healthActionID("en-provider", userCred)); err != nil {
			log.Errorf("record enabled health event for ai_provider %s: %v", p.Id, err)
		}
	}
	return nil, nil
}

func (p *SAiProvider) PerformDisable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformDisableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, p, HealthScopeProvider, p.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordProviderEnabledHealthEvent(p, false, healthActionID("dis-provider", userCred)); err != nil {
			log.Errorf("record disabled health event for ai_provider %s: %v", p.Id, err)
		}
	}
	return nil, nil
}

func (p *SAiProvider) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	p.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
	if data != nil && data.Contains("enabled") {
		rememberResourceEnabledBeforeUpdate(HealthScopeProvider, p.Id)
	}
}

func (p *SAiProvider) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	p.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if data == nil || !data.Contains("enabled") {
		return
	}
	before, ok := takeResourceEnabledBeforeUpdate(HealthScopeProvider, p.Id)
	if !ok || before == p.GetEnabled() {
		return
	}
	if err := recordProviderEnabledHealthEvent(p, p.GetEnabled(), healthActionID("upd-provider", userCred)); err != nil {
		log.Errorf("record updated health event for ai_provider %s: %v", p.Id, err)
	}
}

// PerformSetModels imports selected models. Existing model_key rows are skipped.
func (p *SAiProvider) PerformSetModels(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiProviderSetModelsInput,
) (jsonutils.JSONObject, error) {
	specs, err := normalizeProviderModelSpecs(input)
	if err != nil {
		return nil, err
	}
	if len(specs) == 0 {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "models is required")
	}
	added, skipped, err := applyProviderModelSpecs(ctx, userCred, p.GetOwnerId(), p, specs)
	if err != nil {
		return nil, err
	}
	out := api.AiProviderSetModelsOutput{
		Added:        added,
		Skipped:      skipped,
		AddedCount:   len(added),
		SkippedCount: len(skipped),
	}
	return jsonutils.Marshal(out), nil
}

func (manager *SAiProviderManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiProviderDetails {
	rows := make([]api.AiProviderDetails, len(objs))
	baseRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	providerIds := make([]string, len(objs))
	for i := range objs {
		rows[i].VirtualResourceDetails = baseRows[i]
		prov := objs[i].(*SAiProvider)
		rows[i].ProviderKey = prov.ProviderKey
		rows[i].Config = prov.Config
		rows[i].LlmDeploymentId = prov.LlmDeploymentId
		rows[i].LlmId = prov.LlmId
		providerIds[i] = prov.Id
	}
	summaries, err := buildAiProviderSummaries(providerIds)
	if err != nil {
		log.Errorf("buildAiProviderSummaries: %v", err)
		return rows
	}
	for i := range objs {
		prov := objs[i].(*SAiProvider)
		summary := summaries[prov.Id]
		rows[i].ModelCount = summary.ModelCount
		rows[i].EnabledModelCount = summary.EnabledModelCount
		rows[i].KeyCount = summary.KeyCount
		rows[i].UsableKeyCount = summary.UsableKeyCount
		rows[i].Incomplete = summary.UsableKeyCount == 0 || summary.EnabledModelCount == 0
	}
	return rows
}

func (manager *SAiProviderManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiProviderCreateInput,
) (api.AiProviderCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}

	pk, err := validateAiCatalogIdentifier("provider_key", input.ProviderKey, maxAiProviderKeyLen)
	if err != nil {
		return input, err
	}
	input.ProviderKey = pk

	input.Config = normalizeAiProviderConfig(input.Config)
	if err := validateAiProviderConfig(input.Config, input.ProviderKey); err != nil {
		return input, err
	}

	if input.Enabled == nil && input.Disabled == nil {
		input.SetEnabled()
	}

	if strings.TrimSpace(input.Name) == "" {
		input.Name = pk
	}

	input.LlmDeploymentId = strings.TrimSpace(input.LlmDeploymentId)
	input.LlmId = strings.TrimSpace(input.LlmId)
	if err := ensureUniqueAiProviderLlmId(ctx, input.LlmId, ""); err != nil {
		return input, err
	}

	normalized, nerr := normalizeProviderCreateBundleInput(&input)
	if nerr != nil {
		return input, nerr
	}
	return *normalized, nil
}

func (p *SAiProvider) CustomizeCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) error {
	if err := rejectProviderConfigAPIKeyInJSON(data); err != nil {
		return err
	}
	return p.SVirtualResourceBase.CustomizeCreate(ctx, userCred, ownerId, query, data)
}

func (p *SAiProvider) PostCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	p.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	input, err := parseProviderCreateBundleInput(data)
	if err != nil {
		log.Errorf("ai_provider %s PostCreate parse bundle: %v", p.Id, err)
		cleanupFailedProviderCreate(ctx, userCred, p)
		return
	}
	if input.Key == nil && len(input.Models) == 0 {
		return
	}
	if err := createProviderBundleResources(ctx, userCred, ownerId, p, input); err != nil {
		log.Errorf("ai_provider %s PostCreate create bundle: %v", p.Id, err)
		cleanupFailedProviderCreate(ctx, userCred, p)
	}
}

func (p *SAiProvider) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiProviderUpdateInput,
) (*api.AiProviderUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = p.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}

	if pk := strings.TrimSpace(input.ProviderKey); pk != "" {
		pk, err = validateAiCatalogIdentifier("provider_key", pk, maxAiProviderKeyLen)
		if err != nil {
			return input, err
		}
		input.ProviderKey = pk
	}

	if input.Config != nil {
		input.Config = normalizeAiProviderConfig(input.Config)
		pk := strings.TrimSpace(input.ProviderKey)
		if pk == "" {
			pk = p.ProviderKey
		}
		if err := validateAiProviderConfig(input.Config, pk); err != nil {
			return input, err
		}
	}

	if query.Contains("llm_deployment_id") {
		input.LlmDeploymentId = strings.TrimSpace(input.LlmDeploymentId)
	}
	if query.Contains("llm_id") {
		input.LlmId = strings.TrimSpace(input.LlmId)
		if err := ensureUniqueAiProviderLlmId(ctx, input.LlmId, p.Id); err != nil {
			return input, err
		}
	}

	return input, nil
}

func aiProviderReferrerManagers() []db.IModelManager {
	return []db.IModelManager{AiModelManager, AiKeyManager}
}

func countAiProviderReferences(ctx context.Context, providerId string) (map[db.IModelManager]int, error) {
	ret := make(map[db.IModelManager]int)
	for _, man := range aiProviderReferrerManagers() {
		n, err := man.Query().Equals("ai_provider_id", providerId).CountWithError()
		if err != nil {
			return nil, httperrors.NewInternalServerError(
				"count %s references for ai_provider %s: %s",
				man.KeywordPlural(), providerId, err,
			)
		}
		if n > 0 {
			ret[man] = n
		}
	}
	return ret, nil
}

func aiProviderDeleteBusyErrors(p *SAiProvider, refCnts map[db.IModelManager]int) []error {
	errs := make([]error, 0, len(refCnts))
	for man, cnt := range refCnts {
		errs = append(errs, httperrors.NewResourceBusyError(
			"ai_provider %s is still referred to by %d %s",
			p.Name, cnt, man.KeywordPlural(),
		))
	}
	return errs
}

func (p *SAiProvider) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	refCnts, err := countAiProviderReferences(ctx, p.Id)
	if err != nil {
		return err
	}
	if len(refCnts) > 0 {
		errs := aiProviderDeleteBusyErrors(p, refCnts)
		if len(errs) == 1 {
			return errs[0]
		}
		return errors.NewAggregate(errs)
	}
	return p.SVirtualResourceBase.ValidateDeleteCondition(ctx, info)
}
