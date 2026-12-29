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

package deepseek

import (
	"strings"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/openai"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

// patchBackfillReasoningContent fills missing assistant.reasoning_content when the
// conversation already used DeepSeek thinking mode. Harness / auto-routing clients
// sometimes drop the field on later tool-call turns; upstream then returns 400:
// "The reasoning_content in the thinking mode must be passed back to the API."
func patchBackfillReasoningContent(body *jsonutils.JSONDict, _ bool) {
	if body == nil {
		return
	}
	msgs, err := body.GetArray("messages")
	if err != nil || len(msgs) == 0 {
		return
	}

	thinkingHistory := false
	for _, raw := range msgs {
		dict, ok := raw.(*jsonutils.JSONDict)
		if !ok {
			continue
		}
		role, _ := dict.GetString("role")
		if !strings.EqualFold(strings.TrimSpace(role), "assistant") {
			continue
		}
		if _, err := dict.Get("reasoning_content"); err == nil {
			thinkingHistory = true
			break
		}
	}
	if !thinkingHistory {
		return
	}

	changed := false
	for _, raw := range msgs {
		dict, ok := raw.(*jsonutils.JSONDict)
		if !ok {
			continue
		}
		role, _ := dict.GetString("role")
		if !strings.EqualFold(strings.TrimSpace(role), "assistant") {
			continue
		}
		if _, err := dict.Get("reasoning_content"); err == nil {
			continue
		}
		dict.Set("reasoning_content", jsonutils.NewString(""))
		changed = true
	}
	if changed {
		body.Set("messages", jsonutils.NewArray(msgs...))
	}
}

// Provider wraps the OpenAI-compatible provider with DeepSeek-specific protocol fixes.
type Provider struct {
	*openai.Compat
}

// New returns the DeepSeek provider with thinking-mode fixes.
func New() providerapi.Provider {
	return &Provider{
		Compat: openai.NewCompat(api.ProviderKeyDeepseek, patchBackfillReasoningContent),
	}
}
