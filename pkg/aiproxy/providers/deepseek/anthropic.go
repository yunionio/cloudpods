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
)

var _ providerapi.AnthropicMessagesPatcher = (*Provider)(nil)

const (
	anthropicToolThinkingPlaceholder     = "tool call"
	anthropicRedactedThinkingPlaceholder = "[redacted thinking]"
)

// PatchAnthropicMessagesRequest implements providerapi.AnthropicMessagesPatcher.
func (p *Provider) PatchAnthropicMessagesRequest(_ *providerapi.ChatContext, body *jsonutils.JSONDict) *jsonutils.JSONDict {
	if body == nil {
		return jsonutils.NewDict()
	}
	dup := body.DeepCopy().(*jsonutils.JSONDict)
	normalizeAnthropicMessages(dup)
	return dup
}

// normalizeAnthropicMessages rewrites Anthropic Messages histories unsupported
// by DeepSeek's Anthropic-compatible endpoint. DeepSeek rejects assistant
// tool_use turns without a thinking block in thinking mode with HTTP 400:
// "The `content[].thinking` in the thinking mode must be passed back to the API."
// It also does not support redacted_thinking blocks.
func normalizeAnthropicMessages(body *jsonutils.JSONDict) {
	if body == nil {
		return
	}
	msgs, err := body.GetArray("messages")
	if err != nil || len(msgs) == 0 {
		return
	}
	thinkingEnabled := anthropicThinkingEnabled(body)
	for _, rawMsg := range msgs {
		msg, ok := rawMsg.(*jsonutils.JSONDict)
		if !ok {
			continue
		}
		role, _ := msg.GetString("role")
		if !strings.EqualFold(strings.TrimSpace(role), "assistant") {
			continue
		}
		rawContent, err := msg.Get("content")
		if err != nil {
			continue
		}
		content, ok := rawContent.(*jsonutils.JSONArray)
		if !ok {
			continue
		}
		blocks := content.Value()
		hasToolUse := false
		hasThinking := false
		for i, rawBlock := range blocks {
			block, ok := rawBlock.(*jsonutils.JSONDict)
			if !ok {
				continue
			}
			blockType, _ := block.GetString("type")
			switch strings.TrimSpace(blockType) {
			case "tool_use":
				hasToolUse = true
			case "thinking":
				hasThinking = true
			case "redacted_thinking":
				content.SetAt(i, anthropicThinkingBlock(anthropicRedactedThinkingPlaceholder))
				hasThinking = true
			}
		}
		if !hasToolUse || hasThinking || !thinkingEnabled {
			continue
		}
		next := jsonutils.NewArray(anthropicThinkingBlock(anthropicToolThinkingPlaceholder))
		for _, block := range blocks {
			next.Add(block)
		}
		msg.Set("content", next)
	}
}

func anthropicThinkingEnabled(body *jsonutils.JSONDict) bool {
	if body == nil {
		return false
	}
	if rawThinking, err := body.Get("thinking"); err == nil && rawThinking != nil {
		if thinkingType, err := rawThinking.GetString("type"); err == nil {
			switch strings.ToLower(strings.TrimSpace(thinkingType)) {
			case "disabled":
				return false
			case "enabled", "adaptive":
				return true
			}
		}
	}
	if rawOutputConfig, err := body.Get("output_config"); err == nil && rawOutputConfig != nil {
		if effort, err := rawOutputConfig.GetString("effort"); err == nil && strings.TrimSpace(effort) != "" {
			return strings.ToLower(strings.TrimSpace(effort)) != "none"
		}
	}
	model, _ := body.GetString("model")
	return strings.ToLower(strings.TrimSpace(model)) != "deepseek-chat"
}

func anthropicThinkingBlock(thinking string) *jsonutils.JSONDict {
	block := jsonutils.NewDict()
	block.Set("type", jsonutils.NewString("thinking"))
	block.Set("thinking", jsonutils.NewString(thinking))
	return block
}
