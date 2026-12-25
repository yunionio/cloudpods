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

package spec

import (
	"strings"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/openai"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	DecisionBackendChat      = "chat"
	DecisionBackendSystemOne = "systemone"
	DecisionBackendDecisions = "decisions"
)

// CompatSpec is the reusable provider implementation for OpenAI-compatible
// and dual-protocol providers. Provider-specific differences are configured
// on the implementation instance or overridden by concrete spec types.
type CompatSpec struct {
	KeyValue     string
	DefaultBase  string
	DefaultModel string
	Prompt       string
	Catalog      func() []CatalogModel

	SupportsDual        bool
	AutoDual            bool
	SupportsGem         bool
	AnthropicNative     bool
	NoAnthropicMessages bool
	Custom              bool
	APIKeyEnvs          []string
	SessionRequired     bool

	NormalizeBaseFn        func(base string) string
	AnthropicBaseFn        func(base string) string
	ResponsesBaseFn        func(base string) string
	ResponsesRequestURLFn  func(base string) string
	ModelsListBaseURLFn    func(cfg *api.SAiProviderConfig) string
	AcceptModelEntryFn     func(id, entryType string) bool
	AnthropicAuthHeadersFn func(apiKey string) map[string]string
	ChatAdapterModeFn      func(apiMode string) ChatAdapterMode
	ChatForwardAdapterFn   func(apiMode string) string
	ChatForwardAdapterName string
	MessagesAdapterModeFn  func(apiMode string) MessagesAdapterMode
	ResponsesAdapterModeFn func(apiMode string) ResponsesAdapterMode
	NativeResponses        bool
	NativeResponsesMode    ResponsesAdapterMode
	ResponsesDefaultMode   ResponsesAdapterMode
	NoResponsesSubResource bool
	DecisionBackendName    string
	UpstreamHeadersFn      func(sessionID string) map[string]string
}

func (s *CompatSpec) Key() string { return s.KeyValue }

func (s *CompatSpec) DefaultBaseURL() string { return s.DefaultBase }

func (s *CompatSpec) DefaultModelKey() string { return s.DefaultModel }

func (s *CompatSpec) DefaultPrompt() string { return s.Prompt }

func (s *CompatSpec) CatalogModels() []CatalogModel {
	if s.Catalog == nil {
		return nil
	}
	return s.Catalog()
}

func (s *CompatSpec) IsCustom() bool { return s.Custom }

func (s *CompatSpec) SupportsDualAPIMode() bool { return s.SupportsDual }

func (s *CompatSpec) AutoSelectProtocol() bool { return s.AutoDual }

func (s *CompatSpec) SupportsGeminiAPIMode() bool { return s.SupportsGem }

func (s *CompatSpec) SupportsAnthropicMessages() bool { return !s.NoAnthropicMessages }

func (s *CompatSpec) IsAnthropicNative() bool { return s.AnthropicNative }

func (s *CompatSpec) APIKeyEnvNames() []string {
	return append([]string(nil), s.APIKeyEnvs...)
}

func (s *CompatSpec) NeedsSessionID() bool { return s.SessionRequired }

func (s *CompatSpec) UpstreamHeaders(sessionID string) map[string]string {
	if s.UpstreamHeadersFn == nil {
		return nil
	}
	return s.UpstreamHeadersFn(sessionID)
}

func (s *CompatSpec) EffectiveBaseURL(cfg *api.SAiProviderConfig) string {
	base := ""
	if cfg != nil {
		base = strings.TrimRight(strings.TrimSpace(cfg.ResolvedBaseURL()), "/")
	}
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(s.DefaultBase), "/")
	}
	if base == "" {
		return ""
	}
	if s.NormalizeBaseFn != nil {
		base = s.NormalizeBaseFn(base)
	}
	return strings.TrimRight(base, "/")
}

func (s *CompatSpec) AnthropicBaseURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if s.AnthropicBaseFn != nil {
		return s.AnthropicBaseFn(base)
	}
	return base
}

func (s *CompatSpec) EffectiveAnthropicBaseURL(cfg *api.SAiProviderConfig) string {
	base := s.EffectiveBaseURL(cfg)
	if s.AutoDual {
		return s.AnthropicBaseURL(base)
	}
	return base
}

func (s *CompatSpec) ResponsesBaseURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if s.ResponsesBaseFn != nil {
		return s.ResponsesBaseFn(base)
	}
	return base
}

func (s *CompatSpec) EffectiveResponsesBaseURL(cfg *api.SAiProviderConfig) string {
	return s.ResponsesBaseURL(s.EffectiveBaseURL(cfg))
}

func (s *CompatSpec) ModelsListBaseURL(cfg *api.SAiProviderConfig) string {
	if s.ModelsListBaseURLFn != nil {
		return s.ModelsListBaseURLFn(cfg)
	}
	return s.EffectiveBaseURL(cfg)
}

func (s *CompatSpec) AcceptModelEntry(id, entryType string) bool {
	if s.AcceptModelEntryFn != nil {
		return s.AcceptModelEntryFn(id, entryType)
	}
	return true
}

func (s *CompatSpec) AnthropicAuthHeaders(apiKey string) map[string]string {
	if s.AnthropicAuthHeadersFn != nil {
		return s.AnthropicAuthHeadersFn(apiKey)
	}
	return map[string]string{"x-api-key": strings.TrimSpace(apiKey)}
}

func (s *CompatSpec) ChatAdapterMode(apiMode string) ChatAdapterMode {
	if s.ChatAdapterModeFn != nil {
		return s.ChatAdapterModeFn(apiMode)
	}
	return ChatAdapterDefault
}

func (s *CompatSpec) ChatForwardAdapter(apiMode string) string {
	if s.ChatForwardAdapterFn != nil {
		return s.ChatForwardAdapterFn(apiMode)
	}
	return s.ChatForwardAdapterName
}

func (s *CompatSpec) MessagesAdapterMode(apiMode string) MessagesAdapterMode {
	if s.MessagesAdapterModeFn != nil {
		return s.MessagesAdapterModeFn(apiMode)
	}
	if s.AutoDual || s.AnthropicNative {
		return MessagesAdapterPassthrough
	}
	if s.NoAnthropicMessages {
		return MessagesAdapterUnsupported
	}
	mode := normalize(apiMode)
	if mode == api.ProviderAPIModeAnthropic && s.SupportsDual {
		return MessagesAdapterPassthrough
	}
	return MessagesAdapterTranslate
}

func (s *CompatSpec) ResponsesAdapterMode(apiMode string) ResponsesAdapterMode {
	if s.ResponsesAdapterModeFn != nil {
		return s.ResponsesAdapterModeFn(apiMode)
	}
	if s.NativeResponses {
		return s.NativeResponsesMode
	}
	mode := normalize(apiMode)
	if s.AutoDual {
		return ResponsesAdapterChatTranslation
	}
	if s.SupportsDual && mode == api.ProviderAPIModeAnthropic {
		return ResponsesAdapterAnthropicTranslation
	}
	return s.ResponsesDefaultMode
}

func (s *CompatSpec) ResponsesRequestURL(baseURL string) string {
	if s.ResponsesRequestURLFn != nil {
		return s.ResponsesRequestURLFn(baseURL)
	}
	return openai.ResponsesURL(s.ResponsesBaseURL(baseURL))
}

func (s *CompatSpec) ResponsesSubResourceURL(baseURL, responseID, action string) string {
	return openai.ResponsesSubResourceURL(s.ResponsesBaseURL(baseURL), responseID, action)
}

func (s *CompatSpec) SupportsResponsesSubResource() bool {
	return !s.NoResponsesSubResource
}

func (s *CompatSpec) DecisionBackend() string {
	if s.DecisionBackendName != "" {
		return s.DecisionBackendName
	}
	key := normalize(s.KeyValue)
	switch {
	case strings.Contains(key, DecisionBackendSystemOne):
		return DecisionBackendSystemOne
	case strings.Contains(key, DecisionBackendDecisions):
		return DecisionBackendDecisions
	default:
		return DecisionBackendChat
	}
}

func (s *CompatSpec) resolvedConfigMode(cfg *api.SAiProviderConfig) string {
	if s.AutoDual {
		return api.ProviderAPIModeOpenAI
	}
	if cfg != nil {
		if mode := normalize(cfg.ResolvedAPIMode()); mode != "" {
			return mode
		}
	}
	return api.ProviderAPIModeOpenAI
}

func (s *CompatSpec) ResolveUpstreamMode(cfg *api.SAiProviderConfig) string {
	return s.resolvedConfigMode(cfg)
}

func (s *CompatSpec) ResolveUpstream(cfg *api.SAiProviderConfig, protocol string) (string, string, error) {
	if cfg == nil {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config is empty")
	}
	proto := normalize(protocol)
	if proto == "" {
		proto = api.ProviderAPIModeOpenAI
	}
	switch proto {
	case api.ProviderAPIModeGemini:
		if !s.SupportsGeminiAPIMode() {
			return "", "", errors.Wrapf(httperrors.ErrInvalidStatus, "provider %s does not support gemini API", s.KeyValue)
		}
		base := s.EffectiveBaseURL(cfg)
		if base == "" {
			return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config must include base_url")
		}
		return base, api.ProviderAPIModeGemini, nil
	case api.ProviderAPIModeAnthropic:
		if !s.SupportsAnthropicMessages() {
			return "", "", errors.Wrapf(httperrors.ErrInvalidStatus, "provider %s does not support anthropic messages API", s.KeyValue)
		}
		if s.AutoDual {
			base := s.EffectiveAnthropicBaseURL(cfg)
			if base == "" {
				return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config must include base_url")
			}
			return base, api.ProviderAPIModeAnthropic, nil
		}
		base := s.EffectiveBaseURL(cfg)
		if base == "" {
			return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config must include base_url")
		}
		mode := s.resolvedConfigMode(cfg)
		if s.AnthropicNative {
			mode = api.ProviderAPIModeAnthropic
		}
		return base, mode, nil
	default:
		base := s.EffectiveBaseURL(cfg)
		if base == "" {
			return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config must include base_url")
		}
		mode := s.resolvedConfigMode(cfg)
		if s.AutoDual {
			mode = api.ProviderAPIModeOpenAI
		}
		return base, mode, nil
	}
}

// CustomSpec is the user-defined multi-protocol provider implementation.
type CustomSpec struct {
	CompatSpec
}

func (s *CustomSpec) IsCustom() bool { return true }

func (s *CustomSpec) SupportsGeminiAPIMode() bool { return true }

func (s *CustomSpec) EffectiveBaseURL(cfg *api.SAiProviderConfig) string {
	if cfg == nil {
		return ""
	}
	urls := cfg.CustomProtocolBaseURLs()
	for _, protocol := range []string{api.ProviderAPIModeOpenAI, api.ProviderAPIModeAnthropic, api.ProviderAPIModeGemini} {
		if u := strings.TrimSpace(urls[protocol]); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	return ""
}

func (s *CustomSpec) EffectiveAnthropicBaseURL(cfg *api.SAiProviderConfig) string {
	if cfg != nil {
		if u := strings.TrimSpace(cfg.CustomProtocolBaseURL(api.ProviderAPIModeAnthropic)); u != "" {
			return strings.TrimRight(u, "/")
		}
	}
	return s.EffectiveBaseURL(cfg)
}

func (s *CustomSpec) EffectiveResponsesBaseURL(cfg *api.SAiProviderConfig) string {
	return s.ResponsesBaseURL(s.EffectiveBaseURL(cfg))
}

func (s *CustomSpec) ModelsListBaseURL(cfg *api.SAiProviderConfig) string {
	return s.EffectiveBaseURL(cfg)
}

func (s *CustomSpec) ResolveUpstream(cfg *api.SAiProviderConfig, protocol string) (string, string, error) {
	if cfg == nil {
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config is empty")
	}
	urls := cfg.CustomProtocolBaseURLs()
	proto := normalize(protocol)
	if proto == "" {
		proto = api.ProviderAPIModeOpenAI
	}
	switch proto {
	case api.ProviderAPIModeGemini:
		if u := strings.TrimSpace(urls[api.ProviderAPIModeGemini]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeGemini, nil
		}
		return "", "", errors.Wrapf(httperrors.ErrInvalidStatus, "provider %s does not support gemini API", s.KeyValue)
	case api.ProviderAPIModeAnthropic:
		if u := strings.TrimSpace(urls[api.ProviderAPIModeAnthropic]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeAnthropic, nil
		}
		if u := strings.TrimSpace(urls[api.ProviderAPIModeOpenAI]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeOpenAI, nil
		}
		return "", "", errors.Wrapf(httperrors.ErrInvalidStatus, "provider %s does not support anthropic messages API", s.KeyValue)
	default:
		if u := strings.TrimSpace(urls[api.ProviderAPIModeOpenAI]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeOpenAI, nil
		}
		if u := strings.TrimSpace(urls[api.ProviderAPIModeAnthropic]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeAnthropic, nil
		}
		if u := strings.TrimSpace(urls[api.ProviderAPIModeGemini]); u != "" {
			return strings.TrimRight(u, "/"), api.ProviderAPIModeGemini, nil
		}
		return "", "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider.config must include base_url")
	}
}

const (
	openCodeGoDefaultBase = "https://opencode.ai/inference/go/openai"
	openCodeGoUserAgent   = "cloudpods-aiproxy/1.0"
)

func openCodeGoUpstreamHeaders(sessionID string) map[string]string {
	headers := map[string]string{"User-Agent": openCodeGoUserAgent}
	if v := strings.TrimSpace(sessionID); v != "" {
		headers["x-opencode-session"] = v
	}
	return headers
}

func openCodeGoNormalizeBase(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	lower := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lower, "/anthropic"):
		return strings.TrimRight(base[:len(base)-len("/anthropic")], "/") + "/openai"
	case lower == "https://opencode.ai/inference/go":
		return base + "/openai"
	default:
		return base
	}
}

func openCodeGoAnthropicBase(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	lower := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lower, "/anthropic"):
		return base
	case strings.HasSuffix(lower, "/openai"):
		return strings.TrimRight(base[:len(base)-len("/openai")], "/") + "/anthropic"
	case lower == "https://opencode.ai/inference/go":
		return base + "/anthropic"
	default:
		return base
	}
}

func openCodeGoModelsListBase(cfg *api.SAiProviderConfig) string {
	base := ""
	if cfg != nil {
		base = cfg.ResolvedBaseURL()
	}
	if base == "" {
		base = openCodeGoDefaultBase
	}
	base = openCodeGoNormalizeBase(base)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "/openai") {
		return strings.TrimRight(base[:len(base)-len("/openai")], "/")
	}
	if strings.HasSuffix(lower, "/anthropic") {
		return strings.TrimRight(base[:len(base)-len("/anthropic")], "/")
	}
	return base
}

func acceptOpenCodeGoModel(id, entryType string) bool {
	key := normalize(id)
	if key == "" || strings.HasSuffix(key, "-free") {
		return false
	}
	return normalize(entryType) != "decision"
}

func openCodeGoAuthHeaders(apiKey string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + strings.TrimSpace(apiKey)}
}
