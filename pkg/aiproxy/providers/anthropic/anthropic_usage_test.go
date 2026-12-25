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

package anthropic

import (
	"encoding/json"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

type anthropicTestUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    *struct {
		CachedTokens        int `json:"cached_tokens"`
		CacheCreationTokens int `json:"cache_creation_tokens"`
	} `json:"prompt_tokens_details"`
}

func TestNormalizeResponsePreservesCacheUsage(t *testing.T) {
	body := []byte(`{
		"id":"msg-1",
		"model":"claude-test",
		"content":[{"type":"text","text":"hi"}],
		"stop_reason":"end_turn",
		"usage":{"input_tokens":20,"output_tokens":30,"cache_read_input_tokens":70,"cache_creation_input_tokens":10}
	}`)
	out, err := (&provider{}).NormalizeResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Usage anthropicTestUsage `json:"usage"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Usage.PromptTokens != 100 || resp.Usage.CompletionTokens != 30 || resp.Usage.TotalTokens != 130 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.Usage.PromptDetails == nil ||
		resp.Usage.PromptDetails.CachedTokens != 70 ||
		resp.Usage.PromptDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", resp.Usage.PromptDetails)
	}
}

func TestConvertStreamEventPreservesCacheUsage(t *testing.T) {
	state := &providerapi.StreamState{Model: "claude-test"}
	events := []struct {
		event string
		data  []byte
	}{
		{
			event: "message_start",
			data:  []byte(`{"type":"message_start","message":{"id":"msg-1","model":"claude-test","usage":{"input_tokens":20,"output_tokens":1,"cache_read_input_tokens":70,"cache_creation_input_tokens":10}}}`),
		},
		{
			event: "message_delta",
			data:  []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":30}}`),
		},
	}
	var chunks []providerapi.StreamChunk
	for _, evt := range events {
		out, err := (&provider{}).ConvertStreamEvent(evt.event, evt.data, state)
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, out...)
	}
	var usage *anthropicTestUsage
	for _, chunk := range chunks {
		var wrap struct {
			Usage *anthropicTestUsage `json:"usage"`
		}
		if err := json.Unmarshal(chunk.Data, &wrap); err != nil {
			t.Fatal(err)
		}
		if wrap.Usage != nil {
			usage = wrap.Usage
		}
	}
	if usage == nil {
		t.Fatal("missing converted usage chunk")
	}
	if usage.PromptTokens != 100 || usage.CompletionTokens != 30 || usage.TotalTokens != 130 {
		t.Fatalf("unexpected usage: %+v", *usage)
	}
	if usage.PromptDetails == nil ||
		usage.PromptDetails.CachedTokens != 70 ||
		usage.PromptDetails.CacheCreationTokens != 10 {
		t.Fatalf("cache usage lost: %+v", usage.PromptDetails)
	}
}
