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

package openai

import (
	"encoding/json"
	"testing"
)

type testUsageDetails struct {
	CachedTokens        int `json:"cached_tokens"`
	CacheCreationTokens int `json:"cache_creation_tokens"`
}

type testUsage struct {
	PromptTokens             int               `json:"prompt_tokens"`
	CompletionTokens         int               `json:"completion_tokens"`
	TotalTokens              int               `json:"total_tokens"`
	InputTokens              int               `json:"input_tokens"`
	OutputTokens             int               `json:"output_tokens"`
	CacheReadInputTokens     int               `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int               `json:"cache_creation_input_tokens"`
	PromptTokensDetails      *testUsageDetails `json:"prompt_tokens_details"`
	InputTokensDetails       *testUsageDetails `json:"input_tokens_details"`
}

func TestChatCompletionToAnthropicPreservesCacheUsage(t *testing.T) {
	raw := []byte(`{
		"id":"chatcmpl-1",
		"model":"gpt-test",
		"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":70,"cache_creation_tokens":10}}
	}`)
	out, err := ChatCompletionToAnthropic(raw)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Usage testUsage `json:"usage"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 20 || resp.Usage.OutputTokens != 20 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.Usage.CacheReadInputTokens != 70 || resp.Usage.CacheCreationInputTokens != 10 {
		t.Fatalf("cache usage lost: %+v", resp.Usage)
	}
}

func TestChatCompletionToResponsesPreservesCacheUsage(t *testing.T) {
	raw := []byte(`{
		"id":"chatcmpl-1",
		"model":"gpt-test",
		"choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":70,"cache_creation_tokens":10}}
	}`)
	out, err := ChatCompletionToResponses(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Usage testUsage `json:"usage"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 20 || resp.Usage.TotalTokens != 120 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.Usage.InputTokensDetails == nil ||
		resp.Usage.InputTokensDetails.CachedTokens != 70 ||
		resp.Usage.InputTokensDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", resp.Usage.InputTokensDetails)
	}
}

func TestAnthropicMessagesToResponsesPreservesCacheUsage(t *testing.T) {
	raw := []byte(`{
		"id":"msg-1",
		"model":"claude-test",
		"content":[{"type":"text","text":"hi"}],
		"stop_reason":"end_turn",
		"usage":{"input_tokens":20,"output_tokens":30,"cache_read_input_tokens":70,"cache_creation_input_tokens":10}
	}`)
	out, err := AnthropicMessagesToResponses(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Usage testUsage `json:"usage"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 30 || resp.Usage.TotalTokens != 130 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.Usage.InputTokensDetails == nil ||
		resp.Usage.InputTokensDetails.CachedTokens != 70 ||
		resp.Usage.InputTokensDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", resp.Usage.InputTokensDetails)
	}
}

func TestAnthropicStreamConverterPreservesCacheUsage(t *testing.T) {
	conv := NewAnthropicStreamConverter("gpt-test")
	if _, err := conv.Feed([]byte(`{"id":"c1","model":"gpt-test","choices":[{"delta":{"content":"hi"}}]}`), false); err != nil {
		t.Fatal(err)
	}
	events, err := conv.Feed([]byte(`{"id":"c1","model":"gpt-test","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":70,"cache_creation_tokens":10}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	var deltaUsage *testUsage
	for _, evt := range events {
		if evt.Event != "message_delta" {
			continue
		}
		var wrap struct {
			Usage testUsage `json:"usage"`
		}
		if err := json.Unmarshal(evt.Data, &wrap); err != nil {
			t.Fatal(err)
		}
		u := wrap.Usage
		deltaUsage = &u
	}
	if deltaUsage == nil {
		t.Fatal("missing message_delta usage")
	}
	if deltaUsage.InputTokens != 20 || deltaUsage.OutputTokens != 20 {
		t.Fatalf("unexpected usage: %+v", *deltaUsage)
	}
	if deltaUsage.CacheReadInputTokens != 70 || deltaUsage.CacheCreationInputTokens != 10 {
		t.Fatalf("cache usage lost: %+v", *deltaUsage)
	}
}

func TestResponsesStreamConverterPreservesCacheUsage(t *testing.T) {
	conv := NewResponsesStreamConverter("gpt-test", nil)
	if _, err := conv.Feed([]byte(`{"id":"c1","model":"gpt-test","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":70,"cache_creation_tokens":10}}}`), false); err != nil {
		t.Fatal(err)
	}
	events, err := conv.Feed([]byte("[DONE]"), false)
	if err != nil {
		t.Fatal(err)
	}
	var usage *testUsage
	for _, evt := range events {
		if evt.Event != "response.completed" {
			continue
		}
		var wrap struct {
			Response struct {
				Usage testUsage `json:"usage"`
			} `json:"response"`
		}
		if err := json.Unmarshal(evt.Data, &wrap); err != nil {
			t.Fatal(err)
		}
		u := wrap.Response.Usage
		usage = &u
	}
	if usage == nil {
		t.Fatal("missing response.completed usage")
	}
	if usage.InputTokens != 100 || usage.OutputTokens != 20 || usage.TotalTokens != 120 {
		t.Fatalf("unexpected usage: %+v", *usage)
	}
	if usage.InputTokensDetails == nil ||
		usage.InputTokensDetails.CachedTokens != 70 ||
		usage.InputTokensDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", usage.InputTokensDetails)
	}
}

func TestResponsesAnthropicStreamConverterPreservesCacheUsage(t *testing.T) {
	conv := NewResponsesAnthropicStreamConverter("claude-test", nil)
	if _, err := conv.Feed("message_start", []byte(`{"type":"message_start","message":{"id":"msg-1","model":"claude-test","usage":{"input_tokens":20,"output_tokens":1,"cache_read_input_tokens":70,"cache_creation_input_tokens":10}}}`), false); err != nil {
		t.Fatal(err)
	}
	if _, err := conv.Feed("message_delta", []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":30}}`), false); err != nil {
		t.Fatal(err)
	}
	events, err := conv.Feed("message_stop", []byte(`{"type":"message_stop"}`), false)
	if err != nil {
		t.Fatal(err)
	}
	var usage *testUsage
	for _, evt := range events {
		if evt.Event != "response.completed" {
			continue
		}
		var wrap struct {
			Response struct {
				Usage testUsage `json:"usage"`
			} `json:"response"`
		}
		if err := json.Unmarshal(evt.Data, &wrap); err != nil {
			t.Fatal(err)
		}
		u := wrap.Response.Usage
		usage = &u
	}
	if usage == nil {
		t.Fatal("missing response.completed usage")
	}
	if usage.InputTokens != 100 || usage.OutputTokens != 30 || usage.TotalTokens != 130 {
		t.Fatalf("unexpected usage: %+v", *usage)
	}
	if usage.InputTokensDetails == nil ||
		usage.InputTokensDetails.CachedTokens != 70 ||
		usage.InputTokensDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", usage.InputTokensDetails)
	}
}
