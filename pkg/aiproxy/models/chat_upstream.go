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
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/rbacscope"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	"yunion.io/x/onecloud/pkg/aiproxy/requestmeta"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// ChatUpstream holds resolved upstream and the model id to send.
type ChatUpstream struct {
	BaseURL       string
	APIKey        string
	UpstreamModel string
	ProviderKey   string
	AiProviderId  string
	AiModelId     string
	AiKeyId       string
	AiKeyName     string
	AiKeyPriority int
	AiKeyWeight   int
	RouteId       string
	TargetId      string
	APIMode       string
	// ClientProtocol records the client API protocol (openai/anthropic/gemini).
	ClientProtocol string
	// SessionID is the stable conversation session id used for session-aware
	// upstream providers such as OpenCode Go.
	SessionID   string
	ModelConfig *api.SAiModelConfig
	// VirtualKeyId and usage/rate snapshots come from the matched ai_virtual_key row.
	VirtualKeyId          string
	ProjectId             string
	DomainId              string
	MaxTokensPerRequest   int
	RequestsPerMinute     int
	Limits                *api.SAiVirtualKeyLimits
	MaxAttempts           int
	RequestTimeoutSeconds int
	StrategyType          string
	RoutingLog            *AiRoutingLog
	// FallbackCount / FallbackReason attribute internal retries for request logs.
	FallbackCount  int
	FallbackReason string
	// RequestKind records the API surface validated by AllowsKind.
	RequestKind string
	// FallbackTargets holds remaining ordered route targets for target-level failover.
	FallbackTargets []ChatUpstreamTarget
	// Attempts records every upstream business attempt and route-resolution skip.
	Attempts []chatlog.AttemptRecord
}

// ChatUpstreamTarget identifies one remaining route target for failover.
type ChatUpstreamTarget struct {
	TargetId     string
	AiProviderId string
	AiModelId    string
}

// NewAttemptRecord snapshots the current target and credential for an attempt.
func (up *ChatUpstream) NewAttemptRecord(stage string) chatlog.AttemptRecord {
	att := chatlog.AttemptRecord{Stage: stage}
	if up == nil {
		return att
	}
	att.TargetId = up.TargetId
	att.ModelId = up.AiModelId
	att.ModelKey = up.UpstreamModel
	att.ProviderId = up.AiProviderId
	att.ProviderKey = up.ProviderKey
	att.CredentialId = up.AiKeyId
	att.CredentialName = up.AiKeyName
	att.CredentialPriority = up.AiKeyPriority
	att.CredentialWeight = up.AiKeyWeight
	return att
}

// AppendAttempt appends an attempt record and assigns its chronological sequence number.
func (up *ChatUpstream) AppendAttempt(att chatlog.AttemptRecord) int {
	if up == nil {
		return -1
	}
	if strings.TrimSpace(att.Stage) == "" {
		att.Stage = "business"
	}
	if att.Seq <= 0 {
		att.Seq = len(up.Attempts) + 1
	}
	up.Attempts = append(up.Attempts, att)
	return len(up.Attempts) - 1
}

// AppendSkippedAttempt records a target resolved away before any upstream call.
func (up *ChatUpstream) AppendSkippedAttempt(targetID, modelID, modelKey, providerID, providerKey, errorClass, message string) int {
	return up.AppendAttempt(chatlog.AttemptRecord{
		Stage:          "resolve",
		Outcome:        "skipped",
		TargetId:       strings.TrimSpace(targetID),
		ModelId:        strings.TrimSpace(modelID),
		ModelKey:       strings.TrimSpace(modelKey),
		ProviderId:     strings.TrimSpace(providerID),
		ProviderKey:    strings.TrimSpace(providerKey),
		ErrorClass:     strings.TrimSpace(errorClass),
		ErrorMessage:   strings.TrimSpace(message),
		FallbackReason: "target_skip",
	})
}

func classifyCredentialSkipClass(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "cooldown"):
		return "credential_cooldown"
	case strings.Contains(lower, "invalid credentials"):
		return "credential_invalid"
	case strings.Contains(lower, "quota"):
		return "credential_quota_exhausted"
	case strings.Contains(lower, "disabled"):
		return "credential_disabled"
	case strings.Contains(lower, "model not allowed"):
		return "credential_model_restricted"
	default:
		return "credential_unavailable"
	}
}

type AiRoutingLog struct {
	Enabled       bool
	Candidates    []string
	SelectedModel string
	Method        string
	Scores        map[string]interface{}
	Confidence    *float64
	Reason        string
	LatencyMs     int64
	Error         string
	// Decision* captures the router-backend call for Langfuse / chatlog.
	DecisionModel    string
	DecisionRequest  string
	DecisionResponse string
}

// Model kind constants used by ChatUpstream.AllowsKind.
const (
	UpstreamKindChat          = "chat"
	UpstreamKindCompletions   = "completions"
	UpstreamKindResponses     = "responses"
	UpstreamKindMessages      = "messages"
	UpstreamKindEmbeddings    = "embeddings"
	UpstreamKindRerank        = "rerank"
	UpstreamKindImages        = "images"
	UpstreamKindSpeech        = "speech"
	UpstreamKindTranscription = "transcription"
)

// AllowsKind reports whether the resolved catalog model can serve the given API
// surface. Only explicit, known-incompatible combinations are rejected:
//   - chat-like endpoints reject embedding / reranker models;
//   - /v1/embeddings rejects reranker models;
//   - /v1/rerank rejects embedding models.
//
// Legacy rows with an empty category, and llm-category models, are always
// allowed so existing deployments keep working unchanged (an llm-categorized
// upstream may still legitimately serve embeddings, e.g. Ollama).
func (up *ChatUpstream) AllowsKind(kind string) error {
	if up != nil {
		up.RequestKind = kind
	}
	reject := func(category, expected string) error {
		model := ""
		if up != nil {
			model = up.UpstreamModel
			if model == "" {
				model = up.AiModelId
			}
		}
		return errors.Wrapf(httperrors.ErrInputParameter,
			"model %s has category %q and cannot serve this API; use %s instead", model, category, expected)
	}
	if kind == UpstreamKindTranscription {
		if up == nil || up.ModelConfig == nil {
			return reject("", api.EndpointPathForCategory(api.ModelCategorySpeechToText))
		}
		category := up.ModelConfig.NormalizedCategory()
		if category == api.ModelCategorySpeechToText {
			return nil
		}
		return reject(category, api.EndpointPathForCategory(api.ModelCategorySpeechToText))
	}
	if up == nil || up.ModelConfig == nil {
		return nil
	}
	category := up.ModelConfig.NormalizedCategory()
	if category == "" || category == api.ModelCategoryLLM {
		return nil
	}
	switch kind {
	case UpstreamKindChat, UpstreamKindCompletions, UpstreamKindResponses, UpstreamKindMessages:
		switch category {
		case api.ModelCategoryEmbedding, api.ModelCategoryReranker,
			api.ModelCategoryTextToSpeech, api.ModelCategorySpeechToText:
			return reject(category, api.EndpointPathForCategory(category))
		}
	case UpstreamKindEmbeddings:
		switch category {
		case api.ModelCategoryReranker, api.ModelCategoryTextToSpeech, api.ModelCategorySpeechToText:
			return reject(category, api.EndpointPathForCategory(category))
		}
	case UpstreamKindRerank:
		switch category {
		case api.ModelCategoryEmbedding, api.ModelCategoryTextToSpeech, api.ModelCategorySpeechToText:
			return reject(category, api.EndpointPathForCategory(category))
		}
	case UpstreamKindImages:
		switch category {
		case api.ModelCategoryEmbedding, api.ModelCategoryReranker,
			api.ModelCategoryTextToSpeech, api.ModelCategorySpeechToText:
			return reject(category, api.EndpointPathForCategory(category))
		}
	case UpstreamKindSpeech:
		switch category {
		case api.ModelCategoryEmbedding, api.ModelCategoryReranker, api.ModelCategorySpeechToText:
			return reject(category, api.EndpointPathForCategory(category))
		}
	}
	return nil
}

func modelKeyMatches(key, requestedModel string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	return strings.EqualFold(key, strings.TrimSpace(requestedModel))
}

func virtualKeyAllowsProvider(vk *SAiVirtualKey, prov *SAiProvider) bool {
	if vk == nil || prov == nil {
		return false
	}
	if vk.Limits == nil || len(vk.Limits.AllowedAiProviderIds) == 0 {
		return true
	}
	for _, idOrName := range vk.Limits.AllowedAiProviderIds {
		idOrName = strings.TrimSpace(idOrName)
		if idOrName == "" {
			continue
		}
		if idOrName == prov.Id || strings.EqualFold(idOrName, prov.Name) {
			return true
		}
	}
	return false
}

// virtualKeyUsageIdentity is the usage-log fragment for a key that authenticated
// but did not finish upstream resolution.
func virtualKeyUsageIdentity(vk *SAiVirtualKey) *ChatUpstream {
	if vk == nil {
		return nil
	}
	return &ChatUpstream{
		VirtualKeyId: vk.Id,
		ProjectId:    vk.ProjectId,
		DomainId:     vk.DomainId,
	}
}

func loadEnabledVirtualKey(virtualKey string) (*SAiVirtualKey, error) {
	virtualKey = strings.TrimSpace(virtualKey)
	if virtualKey == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "missing virtual key (Authorization: Bearer <vk> or X-Ai-Virtual-Key)")
	}
	vk := SAiVirtualKey{}
	digest := virtualKeyDigest(virtualKey)
	now := time.Now().UTC()
	err := AiVirtualKeyManager.Query().Equals("virtual_key_hash", digest).Equals("enabled", true).First(&vk)
	if err != nil {
		if !stderrors.Is(err, sql.ErrNoRows) {
			return nil, errors.Wrap(err, "query ai_virtual_key")
		}
		// Rotation grace: accept the previous hash until previous_expires_at.
		err2 := AiVirtualKeyManager.Query().Equals("previous_hash", digest).Equals("enabled", true).GT("previous_expires_at", now).First(&vk)
		if err2 != nil {
			if stderrors.Is(err2, sql.ErrNoRows) {
				return nil, errors.Wrap(httperrors.ErrInvalidStatus, "virtual key not found or disabled")
			}
			return nil, errors.Wrap(err2, "query rotated ai_virtual_key")
		}
	}
	if err := validateVirtualKeyUsable(&vk, now); err != nil {
		return nil, err
	}
	touchVirtualKeyLastUsed(vk.Id, now)
	return &vk, nil
}

func touchVirtualKeyLastUsed(keyID string, now time.Time) {
	if !healthDBReady() || strings.TrimSpace(keyID) == "" {
		return
	}
	cutoff := now.Add(-time.Minute)
	_, _ = sqlchemy.GetDB().Exec(
		"UPDATE "+AiVirtualKeyManager.TableSpec().Name()+" SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)",
		now, keyID, cutoff,
	)
}

// LoadEnabledVirtualKeyById loads an enabled virtual key by database id.
func LoadEnabledVirtualKeyById(id string) (*SAiVirtualKey, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "empty virtual key id")
	}
	vk := SAiVirtualKey{}
	qvk := AiVirtualKeyManager.Query().Equals("id", id).Equals("enabled", true)
	err := qvk.First(&vk)
	if err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return nil, errors.Wrap(httperrors.ErrInvalidStatus, "virtual key not found or disabled")
		}
		return nil, errors.Wrap(err, "query ai_virtual_key by id")
	}
	return &vk, nil
}

// listProjectRoutingsForVirtualKey returns enabled ai_routing rows owned by or shared with the virtual key's project.
func listProjectRoutingsForVirtualKey(ctx context.Context, userCred mcclient.TokenCredential, vk *SAiVirtualKey) ([]SAiRouting, error) {
	if vk == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "nil virtual key")
	}
	routings := make([]SAiRouting, 0, 16)
	qr := AiRoutingManager.Query().Equals("enabled", true)
	qr = AiRoutingManager.FilterByOwner(ctx, qr, AiRoutingManager, userCred, vk.GetOwnerId(), rbacscope.ScopeProject)
	qr = qr.Asc("created_at").Asc("id")
	if err := qr.All(&routings); err != nil {
		return nil, errors.Wrap(err, "list ai_routings for virtual key project")
	}
	return routings, nil
}

// pickRoutingForRequest selects the route whose model_key matches the client model.
// Matching is exact and case-insensitive; route.model_key is the public client-facing model name.
func pickRoutingForRequest(routings []SAiRouting, reqModel string) (*SAiRouting, error) {
	for i := range routings {
		if modelKeyMatches(routings[i].ModelKey, reqModel) {
			return &routings[i], nil
		}
	}
	return nil, nil
}

func pickRoutingById(routings []SAiRouting, routingId string) (*SAiRouting, error) {
	routingId = strings.TrimSpace(routingId)
	if routingId == "" {
		return nil, nil
	}
	for i := range routings {
		if routings[i].Id == routingId {
			return &routings[i], nil
		}
	}
	return nil, nil
}

type resolvedCatalogModel struct {
	provider   *SAiProvider
	model      *SAiModel
	routingLog *AiRoutingLog
	targetId   string
}

// resolveCatalogModelsFromRouting resolves route targets in priority/weight order.
func resolveCatalogModelsFromRouting(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	vk *SAiVirtualKey,
	routing *SAiRouting,
	reqModel string,
	body *jsonutils.JSONDict,
) ([]*resolvedCatalogModel, []chatlog.AttemptRecord, *AiRoutingLog, error) {
	if routing == nil {
		return nil, nil, nil, errors.Wrap(httperrors.ErrInvalidStatus, "nil ai_routing")
	}
	allowed, err := virtualKeyAllowsRoute(vk, routing.Id)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "check ai_api_key route authorization")
	}
	if !allowed {
		return nil, nil, nil, errors.Wrap(httperrors.ErrForbidden, "ai_routing not allowed for this virtual key")
	}
	selected, rest, modelsById, routingLog, err := pickAiRoutingModelTargets(ctx, userCred, routing, body)
	if err != nil {
		return nil, nil, routingLog, err
	}
	ordered := make([]*SAiRoutingModel, 0, 1+len(rest))
	ordered = append(ordered, selected)
	ordered = append(ordered, rest...)
	out := make([]*resolvedCatalogModel, 0, len(ordered))
	skipped := make([]chatlog.AttemptRecord, 0, 4)
	var lastErr error
	seen := map[string]bool{}
	appendSkip := func(entry *SAiRoutingModel, mdl *SAiModel, providerID, providerKey, class, msg string) {
		att := chatlog.AttemptRecord{
			Stage:          "resolve",
			Outcome:        "skipped",
			TargetId:       strings.TrimSpace(entry.Id),
			ModelId:        strings.TrimSpace(entry.AiModelId),
			ProviderId:     strings.TrimSpace(providerID),
			ProviderKey:    strings.TrimSpace(providerKey),
			ErrorClass:     class,
			ErrorMessage:   strings.TrimSpace(msg),
			FallbackReason: "target_skip",
		}
		if mdl != nil {
			att.ModelKey = strings.TrimSpace(mdl.ModelKey)
		}
		skipped = append(skipped, att)
	}
	for _, entry := range ordered {
		if entry == nil || (entry.Id != "" && seen[entry.Id]) {
			continue
		}
		if entry.Id != "" {
			seen[entry.Id] = true
		}
		mdl := modelsById[entry.AiModelId]
		if mdl == nil || !mdl.GetEnabled() {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_model disabled")
			appendSkip(entry, mdl, "", "", "model_disabled", lastErr.Error())
			continue
		}
		pObj, err := AiProviderManager.FetchByIdOrName(ctx, userCred, mdl.AiProviderId)
		if err != nil {
			lastErr = errors.Wrap(err, "fetch ai_provider")
			appendSkip(entry, mdl, mdl.AiProviderId, "", "provider_unavailable", lastErr.Error())
			continue
		}
		prov := pObj.(*SAiProvider)
		if !prov.GetEnabled() {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider disabled")
			appendSkip(entry, mdl, prov.Id, prov.ProviderKey, "provider_disabled", lastErr.Error())
			continue
		}
		if !virtualKeyAllowsProvider(vk, prov) {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider not allowed for this virtual key")
			appendSkip(entry, mdl, prov.Id, prov.ProviderKey, "provider_not_allowed", lastErr.Error())
			continue
		}
		if strings.TrimSpace(mdl.AiProviderId) != "" && mdl.AiProviderId != prov.Id {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_model does not belong to resolved ai_provider")
			appendSkip(entry, mdl, prov.Id, prov.ProviderKey, "model_provider_mismatch", lastErr.Error())
			continue
		}
		out = append(out, &resolvedCatalogModel{
			provider:   prov,
			model:      mdl,
			routingLog: routingLog,
			targetId:   entry.Id,
		})
	}
	if len(out) == 0 {
		if lastErr != nil {
			return nil, skipped, routingLog, lastErr
		}
		return nil, skipped, routingLog, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no enabled target model")
	}
	return out, skipped, routingLog, nil
}

// ResolveChatUpstream resolves upstream URL, API key, and catalog model_key for a chat request:
//  1. ai_virtual_key (auth + project scope)
//  2. optional preferredRoutingId (X-Ai-Routing-Id) pins the ai_routing; otherwise exact route.model_key match
//  3. ai_routing_model -> ai_provider + ai_model
//  4. ai_key rows for that provider matching the catalog model_key (weight)
func ResolveChatUpstream(ctx context.Context, userCred mcclient.TokenCredential, virtualKey string, body *jsonutils.JSONDict, preferredRoutingId string) (*ChatUpstream, error) {
	return ResolveChatUpstreamForProtocol(ctx, userCred, virtualKey, body, preferredRoutingId, api.ProviderAPIModeOpenAI)
}

// ResolveChatUpstreamForProtocol resolves upstream for a specific client API protocol.
func ResolveChatUpstreamForProtocol(ctx context.Context, userCred mcclient.TokenCredential, virtualKey string, body *jsonutils.JSONDict, preferredRoutingId, clientProtocol string) (*ChatUpstream, error) {
	vk, err := loadEnabledVirtualKey(virtualKey)
	if err != nil {
		return nil, err
	}
	return resolveChatUpstreamForVirtualKey(ctx, userCred, vk, body, preferredRoutingId, clientProtocol)
}

func normalizeClientProtocol(clientProtocol string) string {
	switch strings.ToLower(strings.TrimSpace(clientProtocol)) {
	case api.ProviderAPIModeAnthropic:
		return api.ProviderAPIModeAnthropic
	case api.ProviderAPIModeGemini:
		return api.ProviderAPIModeGemini
	default:
		return api.ProviderAPIModeOpenAI
	}
}

func resolveProviderUpstream(prov *SAiProvider, clientProtocol string) (string, string, error) {
	if prov == nil {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider is empty")
	}
	cfg := prov.EffectiveConfig()
	if cfg == nil {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config is empty")
	}
	profile := spec.Get(prov.ProviderKey)
	return profile.ResolveUpstream(cfg, normalizeClientProtocol(clientProtocol))
}

func resolveChatUpstreamForVirtualKey(ctx context.Context, userCred mcclient.TokenCredential, vk *SAiVirtualKey, body *jsonutils.JSONDict, preferredRoutingId, clientProtocol string) (*ChatUpstream, error) {
	clientProtocol = normalizeClientProtocol(clientProtocol)
	scopeID := ""
	if vk != nil {
		scopeID = vk.Id
	}
	sessionID := requestmeta.ResolveSessionID(ctx, scopeID, body)
	var resolveAttempts []chatlog.AttemptRecord
	attachResolveAttempts := func(up *ChatUpstream) *ChatUpstream {
		if up == nil {
			return nil
		}
		for i := range resolveAttempts {
			up.AppendAttempt(resolveAttempts[i])
		}
		return up
	}
	// Later failures still identify the caller so usage does not bucket them as unknown.
	fail := func(err error) (*ChatUpstream, error) {
		return attachResolveAttempts(virtualKeyUsageIdentity(vk)), err
	}

	reqModel, _ := body.GetString("model")
	if strings.TrimSpace(reqModel) == "" {
		return fail(errors.Wrap(httperrors.ErrInputParameter, "missing model in JSON body"))
	}

	routings, err := listProjectRoutingsForVirtualKey(ctx, userCred, vk)
	if err != nil {
		return fail(err)
	}
	var routing *SAiRouting
	if strings.TrimSpace(preferredRoutingId) != "" {
		routing, err = pickRoutingById(routings, preferredRoutingId)
	} else {
		routing, err = pickRoutingForRequest(routings, reqModel)
	}
	if err != nil {
		return fail(err)
	}
	if routing == nil {
		return fail(errors.Wrap(httperrors.ErrNotFound, "no ai_routing matched for virtual key project on this aiproxy node"))
	}

	resolvedList, catalogSkipped, routingLog, err := resolveCatalogModelsFromRouting(ctx, userCred, vk, routing, reqModel, body)
	resolveAttempts = append(resolveAttempts, catalogSkipped...)
	if err != nil {
		return fail(err)
	}
	var lastErr error
	for idx, resolved := range resolvedList {
		prov := resolved.provider
		mdl := resolved.model
		appendSkip := func(class string, msg string) {
			resolveAttempts = append(resolveAttempts, chatlog.AttemptRecord{
				Stage:          "resolve",
				Outcome:        "skipped",
				TargetId:       strings.TrimSpace(resolved.targetId),
				ModelId:        strings.TrimSpace(mdl.Id),
				ModelKey:       strings.TrimSpace(mdl.ModelKey),
				ProviderId:     strings.TrimSpace(prov.Id),
				ProviderKey:    strings.TrimSpace(prov.ProviderKey),
				ErrorClass:     class,
				ErrorMessage:   strings.TrimSpace(msg),
				FallbackReason: "target_skip",
			})
		}
		if prov.EffectiveConfig() == nil {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config is empty")
			appendSkip("provider_config_invalid", lastErr.Error())
			continue
		}
		baseURL, apiMode, uerr := resolveProviderUpstream(prov, clientProtocol)
		if uerr != nil {
			lastErr = uerr
			appendSkip("provider_config_invalid", uerr.Error())
			continue
		}
		upstreamModel := strings.TrimSpace(mdl.ModelKey)
		if upstreamModel == "" {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "ai_model.model_key is empty")
			appendSkip("model_key_missing", lastErr.Error())
			continue
		}
		// Keys are scoped to ai_provider; routing on each ai_key matches the resolved catalog model_key.
		keyRes, kerr := resolveUpstreamAPIKey(prov, upstreamModel)
		if kerr != nil {
			lastErr = kerr
			appendSkip(classifyCredentialSkipClass(kerr.Error()), kerr.Error())
			continue
		}
		if keyRes == nil || keyRes.Secret == "" {
			lastErr = errors.Wrap(httperrors.ErrInvalidStatus, "add an enabled ai_key with secret for this provider")
			appendSkip("credential_unavailable", lastErr.Error())
			continue
		}
		up := attachResolveAttempts(&ChatUpstream{
			BaseURL:        baseURL,
			APIKey:         keyRes.Secret,
			UpstreamModel:  upstreamModel,
			ProviderKey:    prov.ProviderKey,
			AiProviderId:   prov.Id,
			AiModelId:      mdl.Id,
			AiKeyId:        keyRes.AiKeyId,
			AiKeyName:      keyRes.AiKeyName,
			AiKeyPriority:  keyRes.Priority,
			AiKeyWeight:    keyRes.Weight,
			RouteId:        routing.Id,
			TargetId:       resolved.targetId,
			VirtualKeyId:   vk.Id,
			APIMode:        apiMode,
			ClientProtocol: clientProtocol,
			SessionID:      sessionID,
			ModelConfig:    mdl.Config,
			ProjectId:      vk.ProjectId,
			DomainId:       vk.DomainId,
			RoutingLog:     routingLog,
		})
		if vk.Limits != nil {
			up.MaxTokensPerRequest = vk.Limits.MaxTokensPerRequest
			up.RequestsPerMinute = vk.Limits.RequestsPerMinute
			up.Limits = vk.Limits
		}
		if routing != nil {
			strategy := EffectiveRouteStrategy(routing)
			up.MaxAttempts = strategy.MaxAttempts
			up.RequestTimeoutSeconds = strategy.RequestTimeoutSeconds
			up.StrategyType = strategy.EffectiveType()
		}
		for _, fallback := range resolvedList[idx+1:] {
			up.FallbackTargets = append(up.FallbackTargets, ChatUpstreamTarget{
				TargetId:     fallback.targetId,
				AiProviderId: fallback.provider.Id,
				AiModelId:    fallback.model.Id,
			})
		}
		return up, nil
	}
	if lastErr != nil {
		return fail(lastErr)
	}
	return fail(errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no enabled target model"))
}

// SwitchToNextTarget moves the ChatUpstream to the next fallback route target.
// It returns false when no further usable target exists.
func (up *ChatUpstream) SwitchToNextTarget(tried map[string]bool) (bool, error) {
	if up == nil {
		return false, nil
	}
	for len(up.FallbackTargets) > 0 {
		next := up.FallbackTargets[0]
		up.FallbackTargets = up.FallbackTargets[1:]
		skip := func(modelID, modelKey, providerID, providerKey, class, msg string) {
			up.AppendSkippedAttempt(next.TargetId, modelID, modelKey, providerID, providerKey, class, msg)
		}
		if next.AiProviderId == "" || next.AiModelId == "" {
			skip(next.AiModelId, "", next.AiProviderId, "", "target_invalid", "fallback target is missing ai_provider_id or ai_model_id")
			continue
		}
		provObj, err := AiProviderManager.FetchById(next.AiProviderId)
		if err != nil {
			skip(next.AiModelId, "", next.AiProviderId, "", "provider_unavailable", err.Error())
			continue
		}
		prov := provObj.(*SAiProvider)
		if !prov.GetEnabled() || prov.EffectiveConfig() == nil {
			skip(next.AiModelId, "", prov.Id, prov.ProviderKey, "provider_disabled", "ai_provider disabled or config is empty")
			continue
		}
		if !upstreamProviderAllowed(up, prov) {
			skip(next.AiModelId, "", prov.Id, prov.ProviderKey, "provider_not_allowed", "ai_provider not allowed for this virtual key")
			continue
		}
		protocol := normalizeClientProtocol(up.ClientProtocol)
		baseURL, apiMode, uerr := resolveProviderUpstream(prov, protocol)
		if uerr != nil {
			skip(next.AiModelId, "", prov.Id, prov.ProviderKey, "endpoint_not_supported", uerr.Error())
			continue
		}
		mdlObj, err := AiModelManager.FetchById(next.AiModelId)
		if err != nil {
			skip(next.AiModelId, "", prov.Id, prov.ProviderKey, "model_unavailable", err.Error())
			continue
		}
		mdl := mdlObj.(*SAiModel)
		modelKey := strings.TrimSpace(mdl.ModelKey)
		if !mdl.GetEnabled() {
			skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, "model_disabled", "ai_model disabled")
			continue
		}
		if strings.TrimSpace(mdl.AiProviderId) != "" && mdl.AiProviderId != prov.Id {
			skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, "model_provider_mismatch", "ai_model does not belong to resolved ai_provider")
			continue
		}
		upstreamModel := modelKey
		if upstreamModel == "" {
			skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, "model_key_missing", "ai_model.model_key is empty")
			continue
		}
		if up.RequestKind != "" {
			probe := &ChatUpstream{ModelConfig: mdl.Config}
			if err := probe.AllowsKind(up.RequestKind); err != nil {
				skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, "endpoint_not_supported", err.Error())
				continue
			}
		}
		// Switching to a new target allows the same provider key to be reused for
		// the new model; credential health checks still filter unhealthy keys.
		for keyID := range tried {
			delete(tried, keyID)
		}
		keyRes, err := resolveUpstreamAPIKeyExcluding(prov, upstreamModel, tried)
		if err != nil {
			skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, classifyCredentialSkipClass(err.Error()), err.Error())
			continue
		}
		if keyRes == nil || keyRes.Secret == "" {
			skip(mdl.Id, modelKey, prov.Id, prov.ProviderKey, "credential_unavailable", "no available ai_key with secret")
			continue
		}
		up.BaseURL = baseURL
		up.APIKey = keyRes.Secret
		up.UpstreamModel = upstreamModel
		up.ProviderKey = prov.ProviderKey
		up.AiProviderId = prov.Id
		up.AiModelId = mdl.Id
		up.AiKeyId = keyRes.AiKeyId
		up.AiKeyName = keyRes.AiKeyName
		up.AiKeyPriority = keyRes.Priority
		up.AiKeyWeight = keyRes.Weight
		up.TargetId = next.TargetId
		up.APIMode = apiMode
		up.ClientProtocol = protocol
		up.ModelConfig = mdl.Config
		up.FallbackCount++
		up.FallbackReason = "target_failover"
		return true, nil
	}
	return false, nil
}

func upstreamProviderAllowed(up *ChatUpstream, prov *SAiProvider) bool {
	if up == nil || prov == nil {
		return false
	}
	if up.Limits == nil || len(up.Limits.AllowedAiProviderIds) == 0 {
		return true
	}
	for _, idOrName := range up.Limits.AllowedAiProviderIds {
		idOrName = strings.TrimSpace(idOrName)
		if idOrName == "" {
			continue
		}
		if idOrName == prov.Id || strings.EqualFold(idOrName, prov.Name) {
			return true
		}
	}
	return false
}

// MaxAttemptsOr returns the route strategy max_attempts (1-8) or the legacy cap.
func (up *ChatUpstream) MaxAttemptsOr() int {
	if up != nil && up.MaxAttempts >= 1 && up.MaxAttempts <= 8 {
		return up.MaxAttempts
	}
	return MaxAiKeyFailoverAttempts
}

// RequestTimeout returns the configured total request timeout or defaultTimeout.
func (up *ChatUpstream) RequestTimeout(defaultTimeout time.Duration) time.Duration {
	if up != nil && up.RequestTimeoutSeconds > 0 {
		return time.Duration(up.RequestTimeoutSeconds) * time.Second
	}
	return defaultTimeout
}
