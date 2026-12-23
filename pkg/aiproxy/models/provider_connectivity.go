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
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/ft"
	"yunion.io/x/onecloud/pkg/aiproxy/providers"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	providerDefaultConnectivityTimeout = 15 * time.Second
	providerTestConnectivityTimeout    = 60 * time.Second
)

func catalogModelKeysForConnectivity(providerKey string) []string {
	entries := catalogSeedModelsForProvider(providerKey)
	if len(entries) == 0 {
		return []string{placeholderCatalogModelKey}
	}
	keys := make([]string, len(entries))
	for i := range entries {
		keys[i] = entries[i].ModelKey
	}
	return keys
}

func probeModelForConnectivity(providerKey string) string {
	entries := catalogSeedModelsForProvider(providerKey)
	if len(entries) > 0 && strings.TrimSpace(entries[0].ModelKey) != "" {
		return entries[0].ModelKey
	}
	if model := strings.TrimSpace(ft.DefaultModelForProvider(providerKey)); model != "" {
		return model
	}
	return placeholderCatalogModelKey
}

func filterProviderModelEntries(providerKey string, entries []upstream.ModelListEntry) []upstream.ModelListEntry {
	providerSpec := spec.Get(providerKey)
	out := make([]upstream.ModelListEntry, 0, len(entries))
	for _, entry := range entries {
		if !providerSpec.AcceptModelEntry(entry.ID, entry.Type) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func providerModelCategoryFromType(rawType string) string {
	switch strings.ToLower(strings.TrimSpace(rawType)) {
	case "chat":
		return api.ModelCategoryLLM
	case "embedding":
		return api.ModelCategoryEmbedding
	case "rerank", "reranker":
		return api.ModelCategoryReranker
	case "image":
		return api.ModelCategoryImage
	case "transcription", "speech_to_text", "speech-to-text":
		return api.ModelCategorySpeechToText
	case "speech", "text_to_speech", "text-to-speech":
		return api.ModelCategoryTextToSpeech
	default:
		return ""
	}
}

func shouldFallbackToChatFromListModels(uerr *upstream.Error) bool {
	if uerr == nil {
		return true
	}
	switch uerr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return false
	default:
		return true
	}
}

func probeChatConnectivity(ctx context.Context, providerKey, secret string, cfg *api.SAiProviderConfig) error {
	if cfg == nil {
		cfg = &api.SAiProviderConfig{}
	}
	effectiveURL := spec.Get(providerKey).EffectiveBaseURL(cfg)
	if effectiveURL == "" {
		return errors.Wrap(httperrors.ErrInputParameter, "config.base_url is required (no default for this provider_key)")
	}
	apiMode := spec.Get(providerKey).ResolveUpstreamMode(cfg)
	return probeChatConnectivityWith(ctx, providerKey, secret, effectiveURL, apiMode)
}

func probeChatConnectivityWith(ctx context.Context, providerKey, secret, baseURL, apiMode string) error {
	probeModel := probeModelForConnectivity(providerKey)

	userMsg := jsonutils.NewDict()
	userMsg.Set("role", jsonutils.NewString("user"))
	userMsg.Set("content", jsonutils.NewString("ping"))
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString(probeModel))
	body.Set("max_tokens", jsonutils.NewInt(1))
	body.Set("messages", jsonutils.NewArray(userMsg))

	chatCtx := providers.ChatContextFromUpstream(providerKey, baseURL, secret, probeModel, apiMode)
	if spec.Get(providerKey).NeedsSessionID() {
		chatCtx.SessionID = "aiproxy-connectivity-probe"
	}
	prov := providers.ChatProviderForUpstream(providerKey, apiMode)
	httpReq, err := prov.BuildUpstreamRequest(chatCtx, body, false)
	if err != nil {
		return httperrors.NewInputParameterError("failed to build chat probe request: %s", err.Error())
	}
	_, uerr := upstream.ChatCompletion(ctx, providers.ToUpstreamRequest(httpReq, secret))
	if uerr != nil {
		return connectivityErrorFromUpstream(uerr)
	}
	return nil
}

func probeGeminiConnectivity(ctx context.Context, providerKey, secret, baseURL string) error {
	probeModel := probeModelForConnectivity(providerKey)
	url := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/models/" + probeModel + ":generateContent"
	body := jsonutils.NewDict()
	part := jsonutils.NewDict()
	part.Set("text", jsonutils.NewString("ping"))
	content := jsonutils.NewDict()
	content.Set("parts", jsonutils.NewArray(part))
	body.Set("contents", jsonutils.NewArray(content))
	_, uerr := upstream.HTTPDo(ctx, http.MethodPost, &upstream.Request{
		URL:     url,
		APIKey:  secret,
		Headers: map[string]string{"x-goog-api-key": secret},
		Body:    []byte(body.String()),
	})
	if uerr != nil {
		return connectivityErrorFromUpstream(uerr)
	}
	return nil
}

func customCatalogModels(providerKey string) []api.AiProviderUpstreamModel {
	entries := catalogSeedModelsForProvider(providerKey)
	if len(entries) == 0 {
		return providerUpstreamModels(catalogModelKeysForConnectivity(providerKey))
	}
	models := make([]api.AiProviderUpstreamModel, 0, len(entries))
	for _, entry := range entries {
		models = append(models, enrichProviderUpstreamModel(api.AiProviderUpstreamModel{
			ModelKey:        entry.ModelKey,
			Description:     entry.Description,
			ContextWindow:   entry.ContextWindow,
			InputModalities: entry.InputModalities,
		}))
	}
	return models
}

func probeCustomProtocolConnectivity(ctx context.Context, providerKey, secret, protocol, baseURL string) ([]api.AiProviderUpstreamModel, bool, error) {
	switch protocol {
	case api.ProviderAPIModeOpenAI:
		resp, uerr := upstream.ListModels(ctx, baseURL, secret)
		if uerr == nil {
			if entries, err := upstream.ParseModelsListEntries(resp.Body); err == nil && len(entries) > 0 {
				return providerUpstreamModelsFromEntries(entries), false, nil
			}
		} else if !shouldFallbackToChatFromListModels(uerr) {
			return nil, false, connectivityErrorFromUpstream(uerr)
		}
		if err := probeChatConnectivityWith(ctx, providerKey, secret, baseURL, api.ProviderAPIModeOpenAI); err != nil {
			return nil, false, err
		}
		return customCatalogModels(providerKey), true, nil
	case api.ProviderAPIModeAnthropic:
		if err := probeChatConnectivityWith(ctx, providerKey, secret, baseURL, api.ProviderAPIModeAnthropic); err != nil {
			return nil, false, err
		}
		return customCatalogModels(providerKey), true, nil
	case api.ProviderAPIModeGemini:
		resp, uerr := upstream.ListModelsWithHeaders(ctx, baseURL, secret, map[string]string{"x-goog-api-key": secret})
		if uerr == nil {
			if entries, err := upstream.ParseModelsListEntries(resp.Body); err == nil && len(entries) > 0 {
				return providerUpstreamModelsFromEntries(entries), false, nil
			}
		} else if !shouldFallbackToChatFromListModels(uerr) {
			return nil, false, connectivityErrorFromUpstream(uerr)
		}
		if err := probeGeminiConnectivity(ctx, providerKey, secret, baseURL); err != nil {
			return nil, false, err
		}
		return customCatalogModels(providerKey), true, nil
	default:
		return nil, false, errors.Wrapf(httperrors.ErrInputParameter, "unsupported custom protocol %q", protocol)
	}
}

func listCustomProviderModels(ctx context.Context, providerKey, secret string, cfg *api.SAiProviderConfig, timeout time.Duration) ([]api.AiProviderUpstreamModel, bool, error) {
	urls := cfg.CustomProtocolBaseURLs()
	if len(urls) == 0 {
		return nil, false, errors.Wrap(httperrors.ErrInputParameter, "config.base_url or protocol base urls are required for provider_key custom")
	}
	if timeout <= 0 {
		timeout = providerDefaultConnectivityTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, protocol := range []string{api.ProviderAPIModeOpenAI, api.ProviderAPIModeAnthropic, api.ProviderAPIModeGemini} {
		baseURL := strings.TrimSpace(urls[protocol])
		if baseURL == "" {
			continue
		}
		models, fromCatalog, err := probeCustomProtocolConnectivity(ctx, providerKey, secret, protocol, baseURL)
		if err != nil {
			return nil, false, errors.Wrapf(err, "%s connectivity", protocol)
		}
		if len(models) == 0 {
			models = customCatalogModels(providerKey)
			fromCatalog = true
		}
		return models, fromCatalog, nil
	}
	return customCatalogModels(providerKey), true, nil
}

func listProviderModels(ctx context.Context, providerKey, secret string, cfg *api.SAiProviderConfig, timeout time.Duration) ([]api.AiProviderUpstreamModel, bool, error) {
	pk, err := validateAiCatalogIdentifier("provider_key", providerKey, maxAiProviderKeyLen)
	if err != nil {
		return nil, false, err
	}
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, false, errors.Wrap(httperrors.ErrInputParameter, "secret is required for connectivity test")
	}
	cfg = normalizeAiProviderConfig(cfg)
	if err := validateAiProviderConfig(cfg, pk); err != nil {
		return nil, false, err
	}
	if cfg == nil {
		cfg = &api.SAiProviderConfig{}
	}
	if spec.Get(pk).IsCustom() {
		return listCustomProviderModels(ctx, pk, secret, cfg, timeout)
	}
	effectiveURL := spec.Get(pk).EffectiveBaseURL(cfg)
	if effectiveURL == "" {
		return nil, false, errors.Wrap(httperrors.ErrInputParameter, "config.base_url is required (no default for this provider_key)")
	}
	if timeout <= 0 {
		timeout = providerDefaultConnectivityTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resp, uerr := upstream.ListModels(ctx, spec.Get(pk).ModelsListBaseURL(cfg), secret)
	if uerr == nil {
		entries, err := upstream.ParseModelsListEntries(resp.Body)
		if err == nil && len(entries) > 0 {
			entries = filterProviderModelEntries(pk, entries)
			if len(entries) > 0 {
				return providerUpstreamModelsFromEntries(entries), false, nil
			}
		}
	} else if !shouldFallbackToChatFromListModels(uerr) {
		return nil, false, connectivityErrorFromUpstream(uerr)
	}

	if err := probeChatConnectivity(ctx, pk, secret, cfg); err != nil {
		return nil, false, err
	}
	return customCatalogModels(pk), true, nil
}

func connectivityErrorFromUpstream(uerr *upstream.Error) error {
	if uerr == nil {
		return nil
	}
	msg := strings.TrimSpace(uerr.Message)
	if msg == "" {
		msg = uerr.Error()
	}
	switch uerr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return httperrors.NewInputParameterError("invalid API key: %s", msg)
	case http.StatusNotFound:
		return httperrors.NewInputParameterError("API URL not found (check config.base_url): %s", msg)
	default:
		return httperrors.NewInputParameterError("upstream connectivity test failed: %s", msg)
	}
}

func inferUpstreamModelCategory(modelKey, description string) string {
	text := strings.ToLower(strings.TrimSpace(modelKey + " " + description))
	switch {
	case strings.Contains(text, "embed"):
		return api.ModelCategoryEmbedding
	case strings.Contains(text, "rerank"):
		return api.ModelCategoryReranker
	case strings.Contains(text, "whisper"), strings.Contains(text, "transcribe"),
		strings.Contains(text, "speech-to-text"), strings.Contains(text, "speech_to_text"),
		strings.Contains(text, "automatic-speech-recognition"):
		return api.ModelCategorySpeechToText
	case strings.Contains(text, "text-to-speech"), strings.Contains(text, "text_to_speech"),
		strings.Contains(text, "elevenlabs"), strings.Contains(text, "tts"):
		return api.ModelCategoryTextToSpeech
	case strings.Contains(text, "dall-e"), strings.Contains(text, "imagen"),
		strings.Contains(text, "stable-diffusion"), strings.Contains(text, "flux"),
		strings.Contains(text, "text-to-image"), strings.Contains(text, "image-generation"):
		return api.ModelCategoryImage
	default:
		return api.ModelCategoryLLM
	}
}

func inferUpstreamModelModalities(category, modelKey, description string) []string {
	switch category {
	case api.ModelCategoryEmbedding, api.ModelCategoryReranker:
		return []string{"text"}
	}
	text := strings.ToLower(strings.TrimSpace(modelKey + " " + description))
	if strings.Contains(text, "vision") || strings.Contains(text, "multimodal") ||
		strings.Contains(text, "omni") || strings.Contains(text, "-vl") ||
		strings.Contains(text, "pixtral") || strings.Contains(text, "gemini") {
		return []string{"text", "image"}
	}
	return []string{"text"}
}

func enrichProviderUpstreamModel(m api.AiProviderUpstreamModel) api.AiProviderUpstreamModel {
	m.ModelKey = strings.TrimSpace(m.ModelKey)
	if m.Description == "" {
		m.Description = CatalogSeedDescription(m.ModelKey)
	}
	if m.ContextWindow <= 0 {
		m.ContextWindow = CatalogContextWindow(m.ModelKey)
	}
	if strings.TrimSpace(m.Category) == "" {
		m.Category = inferUpstreamModelCategory(m.ModelKey, m.Description)
	}
	if len(m.InputModalities) == 0 {
		if m.Category == api.ModelCategoryLLM {
			if mods := CatalogSeedInputModalities(m.ModelKey); len(mods) > 0 {
				m.InputModalities = mods
				return m
			}
		}
		m.InputModalities = inferUpstreamModelModalities(m.Category, m.ModelKey, m.Description)
	}
	return m
}

func providerUpstreamModels(modelKeys []string) []api.AiProviderUpstreamModel {
	out := make([]api.AiProviderUpstreamModel, 0, len(modelKeys))
	for _, mk := range modelKeys {
		mk = strings.TrimSpace(mk)
		if mk == "" {
			continue
		}
		out = append(out, enrichProviderUpstreamModel(api.AiProviderUpstreamModel{
			ModelKey:      mk,
			Description:   CatalogSeedDescription(mk),
			ContextWindow: CatalogContextWindow(mk),
		}))
	}
	return out
}

func providerUpstreamModelsFromEntries(entries []upstream.ModelListEntry) []api.AiProviderUpstreamModel {
	out := make([]api.AiProviderUpstreamModel, 0, len(entries))
	for _, e := range entries {
		mk := strings.TrimSpace(e.ID)
		if mk == "" {
			continue
		}
		cw := e.ContextWindow
		if cw <= 0 {
			cw = CatalogContextWindow(mk)
		}
		modalities := e.InputModalities
		out = append(out, enrichProviderUpstreamModel(api.AiProviderUpstreamModel{
			ModelKey:        mk,
			Description:     strings.TrimSpace(e.Description),
			Category:        providerModelCategoryFromType(e.Type),
			ContextWindow:   cw,
			InputModalities: modalities,
		}))
	}
	return out
}

func connectivityTestOutput(models []api.AiProviderUpstreamModel, fromCatalog bool) api.AiProviderTestConnectivityOutput {
	out := api.AiProviderTestConnectivityOutput{Ok: true}
	if fromCatalog {
		out.Message = "connectivity test passed (catalog models)"
		out.ModelsSource = api.AiProviderModelsSourceCatalog
	} else {
		out.Message = "connectivity test passed"
		out.ModelsSource = api.AiProviderModelsSourceUpstream
	}
	out.Models = models
	return out
}

// resolveProviderSecretForConnectivity picks an enabled ai_key secret without model-key filtering.
func resolveProviderSecretForConnectivity(prov *SAiProvider) (string, error) {
	if prov == nil {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider is nil")
	}
	pid := strings.TrimSpace(prov.Id)
	if pid == "" {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider id is empty")
	}
	keys := make([]SAiKey, 0, 32)
	q := AiKeyManager.Query().Equals("ai_provider_id", pid).Equals("enabled", true)
	if err := q.All(&keys); err != nil {
		return "", errors.Wrap(err, "list ai_key for provider")
	}
	candidates := make([]*SAiKey, 0, len(keys))
	for i := range keys {
		k := &keys[i]
		if strings.TrimSpace(k.GetSecret()) == "" {
			continue
		}
		if k.Weight <= 0 {
			continue
		}
		candidates = append(candidates, k)
	}
	if len(candidates) == 0 {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "add an enabled ai_key with secret for this provider")
	}
	chosen := pickAiKeyByPriority(candidates, aiKeyRandIntn)
	if chosen == nil {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "failed to pick ai_key")
	}
	return strings.TrimSpace(chosen.GetSecret()), nil
}

// PerformTestConnectivity probes upstream list-models without persisting an ai_provider row.
func (manager *SAiProviderManager) PerformTestConnectivity(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiProviderTestConnectivityInput,
) (api.AiProviderTestConnectivityOutput, error) {
	out := api.AiProviderTestConnectivityOutput{}
	models, fromCatalog, err := listProviderModels(ctx, input.ProviderKey, input.Secret, input.Config, providerTestConnectivityTimeout)
	if err != nil {
		return out, err
	}
	return connectivityTestOutput(models, fromCatalog), nil
}

// PerformTestConnectivity lists upstream models using a stored enabled ai_key.
func (p *SAiProvider) PerformTestConnectivity(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiProviderInstanceTestConnectivityInput,
) (api.AiProviderTestConnectivityOutput, error) {
	out := api.AiProviderTestConnectivityOutput{}
	secret, err := resolveProviderSecretForConnectivity(p)
	if err != nil {
		return out, err
	}
	models, fromCatalog, err := listProviderModels(ctx, p.ProviderKey, secret, p.Config, providerTestConnectivityTimeout)
	if err != nil {
		return out, err
	}
	return connectivityTestOutput(models, fromCatalog), nil
}
