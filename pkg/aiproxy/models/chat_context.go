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

import "yunion.io/x/onecloud/pkg/aiproxy/providers"

// ProviderContext builds the provider-facing chat context including the
// resolved upstream fields and request-level session metadata.
func (up *ChatUpstream) ProviderContext() *providers.ChatContext {
	if up == nil {
		return &providers.ChatContext{}
	}
	return &providers.ChatContext{
		ProviderKey:   up.ProviderKey,
		BaseURL:       up.BaseURL,
		APIKey:        up.APIKey,
		UpstreamModel: up.UpstreamModel,
		APIMode:       up.APIMode,
		SessionID:     up.SessionID,
	}
}
