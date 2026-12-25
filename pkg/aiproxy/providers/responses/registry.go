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

package responses

import (
	"fmt"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

// UsesAnthropicTranslation reports whether Responses requests are translated to Anthropic Messages upstream.
func UsesAnthropicTranslation(providerKey, apiMode string) bool {
	return spec.Get(providerKey).ResponsesAdapterMode(apiMode) == spec.ResponsesAdapterAnthropicTranslation
}

// GetAdapter returns the ResponsesAdapter for a resolved catalog provider_key and api_mode.
func GetAdapter(providerKey, apiMode string) (providerapi.ResponsesAdapter, error) {
	providerSpec := spec.Get(providerKey)
	switch providerSpec.ResponsesAdapterMode(apiMode) {
	case spec.ResponsesAdapterAnthropicTranslation:
		return anthropicTranslationAdapter{}, nil
	case spec.ResponsesAdapterGeminiTranslation:
		return geminiTranslationAdapter{}, nil
	case spec.ResponsesAdapterAzurePassthrough:
		return azurePassthrough{}, nil
	case spec.ResponsesAdapterPassthrough:
		return newPassthroughAdapter(providerSpec), nil
	default:
		return chatTranslationAdapter{providerKey: providerKey, apiMode: apiMode}, nil
	}
}

// ForwardAdapterName identifies the translation adapter for a Responses request.
// It returns an empty string for native passthrough adapters.
func ForwardAdapterName(adapter providerapi.ResponsesAdapter) string {
	if adapter == nil || adapter.ResponsesStreamPassthrough() {
		return ""
	}
	switch adapter.(type) {
	case anthropicTranslationAdapter:
		return "responses_to_anthropic"
	case geminiTranslationAdapter:
		return "responses_to_gemini"
	case chatTranslationAdapter:
		return "responses_to_chat"
	default:
		return "responses_translation"
	}
}

// GetAdapterOrError rejects unknown native-only providers explicitly.
func GetAdapterOrError(providerKey, apiMode string) (providerapi.ResponsesAdapter, error) {
	if providerKey == "" {
		return nil, fmt.Errorf("empty provider_key")
	}
	return GetAdapter(providerKey, apiMode)
}
