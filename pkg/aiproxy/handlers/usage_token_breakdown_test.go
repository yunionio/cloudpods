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

package handlers

import (
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
)

func TestParseUsageTokenBreakdownDimension(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  string
		ok    bool
	}{
		{query: `{}`, want: "provider", ok: true},
		{query: `{"dimension":"MODEL"}`, want: "model", ok: true},
		{query: `{"dimension":"api_key"}`, want: "api_key", ok: true},
		{query: `{"dimension":"unknown"}`, ok: false},
	} {
		q, _ := jsonutils.ParseString(tc.query)
		got, err := parseUsageTokenBreakdownDimension(q)
		if tc.ok {
			if err != nil || got != tc.want {
				t.Fatalf("query %s: got %q err %v want %q", tc.query, got, err, tc.want)
			}
		} else if err == nil {
			t.Fatalf("query %s: expected error", tc.query)
		}
	}
}

func TestBuildUsageTokenBreakdownByDimensions(t *testing.T) {
	base := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	next := base.Add(time.Hour)
	records := []chatlog.Record{
		{Timestamp: base.Add(5 * time.Minute), AiProviderId: "p1", Provider: "deepseek", VirtualKey: "vk1", ModelFinal: "deepseek-v4", PromptTokens: 60, CompletionTokens: 10, Success: true},
		{Timestamp: base.Add(10 * time.Minute), AiProviderId: "p2", Provider: "openai", VirtualKey: "vk2", ModelFinal: "gpt-4o", PromptTokens: 20, CompletionTokens: 5, Success: true},
		{Timestamp: next.Add(1 * time.Minute), AiProviderId: "p1", Provider: "deepseek", VirtualKey: "vk1", ModelFinal: "deepseek-v4", PromptTokens: 30, CompletionTokens: 5, Success: true},
	}
	names := usageNames{
		Providers:   map[string]string{"p1": "DeepSeek Prod", "p2": "OpenAI Proxy"},
		VirtualKeys: map[string]string{"vk1": "key-one", "vk2": "key-two"},
	}
	filter := usageFilter{
		Start:    base,
		End:      base.Add(2 * time.Hour),
		Timezone: "UTC",
	}

	byProvider := buildUsageTokenBreakdown(records, filter, names, "provider")
	if byProvider.Dimension != "provider" {
		t.Fatalf("dimension=%q", byProvider.Dimension)
	}
	if len(byProvider.Buckets) != 2 {
		t.Fatalf("buckets=%d want 2", len(byProvider.Buckets))
	}
	first := byProvider.Buckets[0]
	if first.TokenCount != 95 {
		t.Fatalf("first bucket tokens=%d want 95", first.TokenCount)
	}
	if len(first.Items) != 2 || first.Items[0].ID != "p1" || first.Items[0].TokenCount != 70 || first.Items[0].Name != "DeepSeek Prod" || first.Items[0].Provider != "deepseek" {
		t.Fatalf("provider items=%+v", first.Items)
	}
	if len(first.Items[0].Children) != 1 || first.Items[0].Children[0].Model != "deepseek-v4" || first.Items[0].Children[0].TokenCount != 70 || first.Items[0].Children[0].Label != "DeepSeek Prod / deepseek-v4" {
		t.Fatalf("provider children=%+v", first.Items[0].Children)
	}
	if byProvider.Buckets[1].Items[0].ID != "p1" || byProvider.Buckets[1].TokenCount != 35 {
		t.Fatalf("second bucket=%+v", byProvider.Buckets[1])
	}
	if len(byProvider.Buckets[1].Items[0].Children) != 1 || byProvider.Buckets[1].Items[0].Children[0].TokenCount != 35 {
		t.Fatalf("second bucket provider children=%+v", byProvider.Buckets[1].Items[0].Children)
	}

	byModel := buildUsageTokenBreakdown(records, filter, names, "model")
	if byModel.Buckets[0].Items[0].Name != "deepseek-v4" || byModel.Buckets[0].Items[0].TokenCount != 70 ||
		byModel.Buckets[0].Items[0].Provider != "deepseek" || byModel.Buckets[0].Items[0].Model != "deepseek-v4" ||
		byModel.Buckets[0].Items[0].Label != "DeepSeek Prod / deepseek-v4" {
		t.Fatalf("model items=%+v", byModel.Buckets[0].Items)
	}

	byKey := buildUsageTokenBreakdown(records, filter, names, "api_key")
	if byKey.Buckets[0].Items[0].ID != "vk1" || byKey.Buckets[0].Items[0].Name != "key-one" || byKey.Buckets[0].Items[0].TokenCount != 70 {
		t.Fatalf("api key items=%+v", byKey.Buckets[0].Items)
	}
}

func TestBuildUsageTokenBreakdownKeepsSameModelPerProvider(t *testing.T) {
	base := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	records := []chatlog.Record{
		{Timestamp: base.Add(5 * time.Minute), AiProviderId: "p1", Provider: "provider-a", ModelFinal: "deepseek-v4", PromptTokens: 60, CompletionTokens: 10, Success: true},
		{Timestamp: base.Add(6 * time.Minute), AiProviderId: "p2", Provider: "provider-b", ModelFinal: "deepseek-v4", PromptTokens: 20, CompletionTokens: 5, Success: true},
	}
	names := usageNames{Providers: map[string]string{"p1": "Provider A", "p2": "Provider B"}}
	filter := usageFilter{Start: base, End: base.Add(time.Hour), Timezone: "UTC"}

	byModel := buildUsageTokenBreakdown(records, filter, names, "model")
	items := byModel.Buckets[0].Items
	if len(items) != 2 {
		t.Fatalf("model items=%+v", items)
	}
	seen := map[string]bool{}
	for _, item := range items {
		seen[item.Provider+"|"+item.Label] = true
	}
	if !seen["provider-a|Provider A / deepseek-v4"] || !seen["provider-b|Provider B / deepseek-v4"] {
		t.Fatalf("provider/model labels=%+v", items)
	}

	byProvider := buildUsageTokenBreakdown(records, filter, names, "provider")
	if len(byProvider.Buckets[0].Items) != 2 {
		t.Fatalf("provider items=%+v", byProvider.Buckets[0].Items)
	}
	for _, item := range byProvider.Buckets[0].Items {
		if len(item.Children) != 1 || item.Children[0].Model != "deepseek-v4" || item.Children[0].TokenCount != item.TokenCount {
			t.Fatalf("provider %s children=%+v", item.ID, item.Children)
		}
	}
}

func TestUsageTokenBreakdownResource(t *testing.T) {
	items := aiProxyUsage.List()
	for _, item := range items {
		if item.ID == "token-breakdown" && item.Path == "/api/v2/ai_proxy_usage/token-breakdown" {
			return
		}
	}
	t.Fatalf("token-breakdown resource not registered: %+v", items)
}
