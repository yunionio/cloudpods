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
	"sync"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

// CatalogModel describes one built-in catalog model for a provider.
type CatalogModel struct {
	ModelKey        string
	Description     string
	ContextWindow   int
	InputModalities []string
}

// ChatAdapterMode selects the concrete chat/completions provider adapter.
type ChatAdapterMode int

const (
	ChatAdapterDefault ChatAdapterMode = iota
	ChatAdapterGemini
	ChatAdapterAnthropicBridge
)

// MessagesAdapterMode selects the Anthropic Messages adapter.
type MessagesAdapterMode int

const (
	MessagesAdapterTranslate MessagesAdapterMode = iota
	MessagesAdapterPassthrough
	MessagesAdapterUnsupported
)

// ResponsesAdapterMode selects the OpenAI Responses adapter.
type ResponsesAdapterMode int

const (
	ResponsesAdapterChatTranslation ResponsesAdapterMode = iota
	ResponsesAdapterAnthropicTranslation
	ResponsesAdapterGeminiTranslation
	ResponsesAdapterPassthrough
	ResponsesAdapterAzurePassthrough
)

// ProviderSpec describes provider-specific catalog, configuration, protocol
// and adapter-selection behavior. Callers should not branch on provider_key.
type ProviderSpec interface {
	Key() string
	DefaultBaseURL() string
	DefaultModelKey() string
	DefaultPrompt() string
	CatalogModels() []CatalogModel

	IsCustom() bool
	SupportsDualAPIMode() bool
	AutoSelectProtocol() bool
	SupportsGeminiAPIMode() bool
	SupportsAnthropicMessages() bool
	IsAnthropicNative() bool
	APIKeyEnvNames() []string
	NeedsSessionID() bool
	UpstreamHeaders(sessionID string) map[string]string

	ResolveUpstream(cfg *api.SAiProviderConfig, protocol string) (baseURL string, apiMode string, err error)
	ResolveUpstreamMode(cfg *api.SAiProviderConfig) string
	EffectiveBaseURL(cfg *api.SAiProviderConfig) string
	EffectiveAnthropicBaseURL(cfg *api.SAiProviderConfig) string
	EffectiveResponsesBaseURL(cfg *api.SAiProviderConfig) string
	AnthropicBaseURL(baseURL string) string
	ResponsesBaseURL(baseURL string) string
	ModelsListBaseURL(cfg *api.SAiProviderConfig) string

	AcceptModelEntry(id, entryType string) bool
	AnthropicAuthHeaders(apiKey string) map[string]string

	ChatAdapterMode(apiMode string) ChatAdapterMode
	ChatForwardAdapter(apiMode string) string
	MessagesAdapterMode(apiMode string) MessagesAdapterMode
	ResponsesAdapterMode(apiMode string) ResponsesAdapterMode
	ResponsesRequestURL(baseURL string) string
	ResponsesSubResourceURL(baseURL, responseID, action string) string
	SupportsResponsesSubResource() bool
	DecisionBackend() string
}

var (
	registryMu sync.RWMutex
	registry   = map[string]ProviderSpec{}
)

// Register registers a provider implementation by key.
func Register(s ProviderSpec) {
	if s == nil {
		return
	}
	key := normalize(s.Key())
	if key == "" {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[key] = s
}

// Get returns the implementation registered for providerKey, or a generic
// OpenAI-compatible fallback for an unknown key.
func Get(providerKey string) ProviderSpec {
	key := normalize(providerKey)
	registryMu.RLock()
	s, ok := registry[key]
	registryMu.RUnlock()
	if ok && s != nil {
		return s
	}
	return &CompatSpec{KeyValue: key}
}

// All returns all registered provider implementations.
func All() []ProviderSpec {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]ProviderSpec, 0, len(registry))
	for _, s := range registry {
		out = append(out, s)
	}
	return out
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
