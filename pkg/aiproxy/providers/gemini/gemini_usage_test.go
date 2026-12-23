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

package gemini

import (
	"encoding/json"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

type geminiTestUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptDetails    *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func TestNormalizeResponsePreservesUsageMetadata(t *testing.T) {
	body := []byte(`{
		"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],
		"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120,"cachedContentTokenCount":60}
	}`)
	out, err := (&provider{}).NormalizeResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Usage geminiTestUsage `json:"usage"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Usage.PromptTokens != 100 || resp.Usage.CompletionTokens != 20 || resp.Usage.TotalTokens != 120 {
		t.Fatalf("unexpected usage: %+v", resp.Usage)
	}
	if resp.Usage.PromptDetails == nil || resp.Usage.PromptDetails.CachedTokens != 60 {
		t.Fatalf("cache usage lost: %+v", resp.Usage.PromptDetails)
	}
}

func TestConvertStreamEventEmitsUsageMetadata(t *testing.T) {
	state := &providerapi.StreamState{Model: "gemini-test"}
	out, err := (&provider{}).ConvertStreamEvent("", []byte(`{"candidates":[],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120,"cachedContentTokenCount":60}}`), state)
	if err != nil {
		t.Fatal(err)
	}
	var usage *geminiTestUsage
	for _, chunk := range out {
		var wrap struct {
			Usage *geminiTestUsage `json:"usage"`
		}
		if err := json.Unmarshal(chunk.Data, &wrap); err != nil {
			t.Fatal(err)
		}
		if wrap.Usage != nil {
			usage = wrap.Usage
		}
	}
	if usage == nil {
		t.Fatal("missing usage chunk")
	}
	if usage.PromptTokens != 100 || usage.CompletionTokens != 20 || usage.TotalTokens != 120 {
		t.Fatalf("unexpected usage: %+v", *usage)
	}
	if usage.PromptDetails == nil || usage.PromptDetails.CachedTokens != 60 {
		t.Fatalf("cache usage lost: %+v", usage.PromptDetails)
	}
}
