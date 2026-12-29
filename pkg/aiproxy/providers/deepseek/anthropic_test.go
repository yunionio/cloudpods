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
	"encoding/json"
	"testing"

	"yunion.io/x/jsonutils"
)

type anthropicTestMessage struct {
	Role    string                   `json:"role"`
	Content []map[string]interface{} `json:"content"`
}

func parseAnthropicTestBody(t *testing.T, raw string) *jsonutils.JSONDict {
	t.Helper()
	obj, err := jsonutils.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	body, ok := obj.(*jsonutils.JSONDict)
	if !ok {
		t.Fatalf("expected JSON object, got %T", obj)
	}
	return body
}

func decodeAnthropicTestMessages(t *testing.T, body *jsonutils.JSONDict) []anthropicTestMessage {
	t.Helper()
	var wire struct {
		Messages []anthropicTestMessage `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body.String()), &wire); err != nil {
		t.Fatal(err)
	}
	return wire.Messages
}

func TestNormalizeAnthropicMessagesInjectsThinkingForToolUse(t *testing.T) {
	body := parseAnthropicTestBody(t, `{
		"model": "deepseek-flash",
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "run ls"}]},
			{"role": "assistant", "content": [
				{"type": "text", "text": "Running ls."},
				{"type": "tool_use", "id": "call_1", "name": "bash", "input": {"cmd": "ls"}}
			]},
			{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "call_1", "content": "a.txt"}]}
		]
	}`)

	normalizeAnthropicMessages(body)

	messages := decodeAnthropicTestMessages(t, body)
	if len(messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(messages))
	}
	assistant := messages[1].Content
	if len(assistant) != 3 {
		t.Fatalf("assistant content blocks = %d, want 3: %#v", len(assistant), assistant)
	}
	if assistant[0]["type"] != "thinking" || assistant[0]["thinking"] != anthropicToolThinkingPlaceholder {
		t.Fatalf("missing injected thinking block: %#v", assistant[0])
	}
	if assistant[1]["type"] != "text" || assistant[2]["type"] != "tool_use" {
		t.Fatalf("original blocks were not preserved: %#v", assistant)
	}
}

func TestNormalizeAnthropicMessagesPreservesExistingThinking(t *testing.T) {
	body := parseAnthropicTestBody(t, `{
		"model": "deepseek-flash",
		"messages": [
			{"role": "assistant", "content": [
				{"type": "thinking", "thinking": "Need to inspect.", "signature": "sig-1"},
				{"type": "tool_use", "id": "call_1", "name": "bash", "input": {}}
			]}
		]
	}`)

	normalizeAnthropicMessages(body)

	assistant := decodeAnthropicTestMessages(t, body)[0].Content
	if len(assistant) != 2 {
		t.Fatalf("assistant content blocks = %d, want 2: %#v", len(assistant), assistant)
	}
	if assistant[0]["type"] != "thinking" || assistant[0]["thinking"] != "Need to inspect." || assistant[0]["signature"] != "sig-1" {
		t.Fatalf("existing thinking block mutated: %#v", assistant[0])
	}
}

func TestNormalizeAnthropicMessagesRewritesRedactedThinking(t *testing.T) {
	body := parseAnthropicTestBody(t, `{
		"model": "deepseek-flash",
		"messages": [
			{"role": "assistant", "content": [
				{"type": "redacted_thinking", "data": "opaque"},
				{"type": "tool_use", "id": "call_1", "name": "bash", "input": {}}
			]}
		]
	}`)

	normalizeAnthropicMessages(body)

	assistant := decodeAnthropicTestMessages(t, body)[0].Content
	if len(assistant) != 2 {
		t.Fatalf("assistant content blocks = %d, want 2: %#v", len(assistant), assistant)
	}
	if assistant[0]["type"] != "thinking" || assistant[0]["thinking"] != anthropicRedactedThinkingPlaceholder {
		t.Fatalf("redacted_thinking block not rewritten: %#v", assistant[0])
	}
	if _, ok := assistant[0]["data"]; ok {
		t.Fatalf("redacted data should be removed: %#v", assistant[0])
	}
}

func TestNormalizeAnthropicMessagesSkipsPlainAssistantText(t *testing.T) {
	body := parseAnthropicTestBody(t, `{
		"model": "deepseek-flash",
		"messages": [
			{"role": "assistant", "content": [{"type": "text", "text": "hello"}]}
		]
	}`)

	normalizeAnthropicMessages(body)

	assistant := decodeAnthropicTestMessages(t, body)[0].Content
	if len(assistant) != 1 || assistant[0]["type"] != "text" {
		t.Fatalf("plain assistant text should stay unchanged: %#v", assistant)
	}
}

func TestNormalizeAnthropicMessagesSkipsStringContent(t *testing.T) {
	body := parseAnthropicTestBody(t, `{
		"model": "deepseek-flash",
		"messages": [
			{"role": "assistant", "content": "plain string content"}
		]
	}`)
	before := body.String()

	normalizeAnthropicMessages(body)

	if got := body.String(); got != before {
		t.Fatalf("string content request was mutated:\n got: %s\nwant: %s", got, before)
	}
}

func TestNormalizeAnthropicMessagesThinkingModeGate(t *testing.T) {
	tests := []struct {
		name         string
		extra        string
		model        string
		wantThinking bool
	}{
		{name: "default flash enabled", model: "deepseek-flash", wantThinking: true},
		{name: "explicit disabled", model: "deepseek-flash", extra: `"thinking": {"type": "disabled"},`, wantThinking: false},
		{name: "explicit enabled", model: "deepseek-chat", extra: `"thinking": {"type": "enabled"},`, wantThinking: true},
		{name: "adaptive enabled", model: "deepseek-v4-pro", extra: `"thinking": {"type": "adaptive"},`, wantThinking: true},
		{name: "effort none disables", model: "deepseek-flash", extra: `"output_config": {"effort": "none"},`, wantThinking: false},
		{name: "effort high enables", model: "deepseek-flash", extra: `"output_config": {"effort": "high"},`, wantThinking: true},
		{name: "disabled overrides effort", model: "deepseek-flash", extra: `"thinking": {"type": "disabled"}, "output_config": {"effort": "high"},`, wantThinking: false},
		{name: "chat model defaults off", model: "deepseek-chat", wantThinking: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			body := parseAnthropicTestBody(t, `{
				"model": "`+tc.model+`",
				`+tc.extra+`
				"messages": [
					{"role": "assistant", "content": [
						{"type": "tool_use", "id": "call_1", "name": "bash", "input": {}}
					]}
				]
			}`)

			normalizeAnthropicMessages(body)

			assistant := decodeAnthropicTestMessages(t, body)[0].Content
			gotThinking := len(assistant) > 1 && assistant[0]["type"] == "thinking"
			if gotThinking != tc.wantThinking {
				t.Fatalf("hasThinking = %v, want %v: %#v", gotThinking, tc.wantThinking, assistant)
			}
			if gotThinking {
				if _, ok := assistant[0]["signature"]; ok {
					t.Fatalf("injected thinking block should not carry a signature: %#v", assistant[0])
				}
			}
		})
	}
}
