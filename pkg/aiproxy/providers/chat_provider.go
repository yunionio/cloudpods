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

package providers

import (
	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/anthropic"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/gemini"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

type sessionHeaderProvider struct {
	Provider
	providerKey string
}

func (p sessionHeaderProvider) BuildUpstreamRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error) {
	req, err := p.Provider.BuildUpstreamRequest(ctx, body, stream)
	if err == nil {
		ApplyHTTPRequestHeaders(p.providerKey, ctx, req)
	}
	return req, err
}

func (p sessionHeaderProvider) OpenAIStreamPassthroughForContext(ctx *ChatContext) bool {
	if c, ok := p.Provider.(ContextualStreamPassthrough); ok {
		return c.OpenAIStreamPassthroughForContext(ctx)
	}
	return p.Provider.OpenAIStreamPassthrough()
}

// ChatProviderForUpstream returns the provider adapter for chat/completions upstream calls.
func ChatProviderForUpstream(providerKey, apiMode string) Provider {
	providerSpec := spec.Get(providerKey)
	var prov Provider
	switch providerSpec.ChatAdapterMode(apiMode) {
	case spec.ChatAdapterGemini:
		prov = gemini.New()
	case spec.ChatAdapterAnthropicBridge:
		prov = anthropic.OpenAINativeBridge()
	default:
		prov = Get(providerKey)
	}
	if providerSpec.NeedsSessionID() {
		return sessionHeaderProvider{Provider: prov, providerKey: providerKey}
	}
	return prov
}

// ChatForwardAdapter identifies the translation adapter used for an OpenAI chat request.
// It returns an empty string when the provider forwards the request directly.
func ChatForwardAdapter(providerKey, apiMode string) string {
	return spec.Get(providerKey).ChatForwardAdapter(apiMode)
}

// ChatContextFromUpstream builds a provider ChatContext from resolved upstream fields.
func ChatContextFromUpstream(providerKey, baseURL, apiKey, upstreamModel, apiMode string) *ChatContext {
	return &ChatContext{
		ProviderKey:   providerKey,
		BaseURL:       baseURL,
		APIKey:        apiKey,
		UpstreamModel: upstreamModel,
		APIMode:       apiMode,
	}
}
