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

package messages

import (
	"fmt"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

var (
	passthrough = passthroughAdapter{}
)

// GetAdapter returns the MessagesAdapter for a resolved catalog provider_key and api_mode.
func GetAdapter(providerKey, apiMode string) (providerapi.MessagesAdapter, error) {
	providerSpec := spec.Get(providerKey)
	switch providerSpec.MessagesAdapterMode(apiMode) {
	case spec.MessagesAdapterPassthrough:
		return passthrough, nil
	case spec.MessagesAdapterTranslate:
		return translationAdapter{providerKey: providerKey}, nil
	default:
		return nil, fmt.Errorf("provider %q does not support anthropic messages API", providerKey)
	}
}

// ForwardAdapterName identifies the translation adapter for an Anthropic messages request.
// It returns an empty string for passthrough adapters.
func ForwardAdapterName(adapter providerapi.MessagesAdapter) string {
	if adapter == nil || adapter.AnthropicStreamPassthrough() {
		return ""
	}
	return "messages_to_openai_chat"
}
