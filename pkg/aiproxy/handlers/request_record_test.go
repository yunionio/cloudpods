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
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
)

func TestBuildRequestRecordQuery(t *testing.T) {
	q := jsonutils.NewDict()
	q.Set("request_id", jsonutils.NewString("req-1"))
	q.Set("route_id", jsonutils.NewString("route-1"))
	q.Set("target_id", jsonutils.NewString("target-1"))
	q.Set("attempt_target_id", jsonutils.NewString("target-2"))
	q.Set("api_key_id", jsonutils.NewString("vk-1"))
	q.Set("model_id", jsonutils.NewString("model-1"))
	q.Set("provider_id", jsonutils.NewString("provider-1"))
	q.Set("credential_id", jsonutils.NewString("key-1"))
	q.Set("status", jsonutils.NewString("failure"))
	q.Set("error_code", jsonutils.NewString("rate_limit"))
	q.Set("is_test", jsonutils.NewBool(false))
	q.Set("has_fallback", jsonutils.NewBool(true))
	q.Set("since", jsonutils.NewString("2026-12-23T00:00:00Z"))
	q.Set("until", jsonutils.NewString("2026-12-23T02:00:00Z"))
	q.Set("limit", jsonutils.NewInt(20))
	q.Set("offset", jsonutils.NewInt(5))

	query, limit, offset, err := buildRequestRecordQuery(q, nil, "", "", false)
	if err != nil {
		t.Fatalf("build query: %v", err)
	}
	if limit != 20 || offset != 5 {
		t.Fatalf("limit=%d offset=%d", limit, offset)
	}
	if query.RequestID != "req-1" || query.RouteID != "route-1" || query.TargetID != "target-1" ||
		query.AttemptTargetID != "target-2" || query.APIKeyID != "vk-1" || query.ModelID != "model-1" ||
		query.ProviderID != "provider-1" || query.CredentialID != "key-1" {
		t.Fatalf("unexpected filters: %+v", query)
	}
	if query.Status != "failure" || query.ErrorCode != "rate_limit" {
		t.Fatalf("unexpected status/error filters: %+v", query)
	}
	if query.IsTest == nil || *query.IsTest || query.HasFallback == nil || !*query.HasFallback {
		t.Fatalf("unexpected bool filters: %+v %+v", query.IsTest, query.HasFallback)
	}
	if !query.AllInstances || !query.OrderDesc || query.IncludePayload {
		t.Fatalf("unexpected query flags: %+v", query)
	}
	if query.Start.Format(time.RFC3339) != "2026-12-23T00:00:00Z" ||
		query.End.Format(time.RFC3339) != "2026-12-23T02:00:00Z" {
		t.Fatalf("unexpected time range: %s ~ %s", query.Start, query.End)
	}
}

func TestBuildRequestRecordQueryAllowsUnifiedUsageRanges(t *testing.T) {
	q := jsonutils.NewDict()
	q.Set("since", jsonutils.NewString("2026-11-23T00:00:00Z"))
	q.Set("until", jsonutils.NewString("2026-12-23T00:00:00Z"))
	if _, _, _, err := buildRequestRecordQuery(q, nil, "", "", false); err != nil {
		t.Fatalf("expected 30-day range to be accepted: %v", err)
	}
}

func TestBuildRequestRecordQueryRejectsTooWideRange(t *testing.T) {
	q := jsonutils.NewDict()
	q.Set("since", jsonutils.NewString("2024-01-01T00:00:00Z"))
	q.Set("until", jsonutils.NewString("2026-12-23T00:00:00Z"))
	if _, _, _, err := buildRequestRecordQuery(q, nil, "", "", false); err == nil {
		t.Fatal("expected range validation error")
	}
}

func TestBuildRequestRecordQueryForceRequestID(t *testing.T) {
	q := jsonutils.NewDict()
	q.Set("since", jsonutils.NewString("2026-12-23T00:00:00Z"))
	q.Set("until", jsonutils.NewString("2026-12-23T01:00:00Z"))
	query, _, _, err := buildRequestRecordQuery(q, nil, "", "req-detail", true)
	if err != nil {
		t.Fatalf("build query: %v", err)
	}
	if query.RequestID != "req-detail" || !query.IncludePayload {
		t.Fatalf("unexpected detail query: %+v", query)
	}
}

func TestFlattenRequestRecord(t *testing.T) {
	rec := &chatlog.Record{
		RequestID:        "req-1",
		Timestamp:        time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
		RouteId:          "route-1",
		TargetId:         "target-1",
		VirtualKey:       "vk-1",
		ProjectID:        "proj-1",
		AiModelId:        "model-1",
		ModelFinal:       "moonshot-v1-128k",
		Provider:         "moonshot",
		AiProviderId:     "provider-1",
		AiKey:            "key-1",
		AiKeyName:        "moonshot-key",
		Method:           "post",
		Path:             "/v1/chat/completions",
		ForwardMode:      chatlog.ForwardModeTranslated,
		ForwardAdapter:   "messages_to_openai_chat",
		Success:          false,
		StatusCode:       429,
		ErrorCode:        "rate_limit",
		ErrorClass:       "rate_limit",
		ErrorMessage:     "insufficient balance",
		LatencyMs:        500,
		TTFTMs:           123,
		FallbackCount:    1,
		FallbackReason:   "target_failover",
		PromptTokens:     100,
		CompletionTokens: 20,
		CacheReadTokens:  10,
		CostMicro:        1234,
		Currency:         "CNY",
		UsageSource:      "upstream",
		AttemptsCount:    2,
		Attempts: []chatlog.AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "failure", TargetId: "target-1", ModelKey: "moonshot-v1-128k", ProviderKey: "moonshot", HttpStatus: 429, ErrorClass: "rate_limit", FallbackReason: "target_failover"},
			{Seq: 2, Stage: "business", Outcome: "success", TargetId: "target-2", ModelKey: "qwen", ProviderKey: "vllm", HttpStatus: 200},
		},
	}
	names := usageNames{
		VirtualKeys: map[string]string{"vk-1": "dev-key"},
		Projects:    map[string]string{"proj-1": "project-a"},
		Providers:   map[string]string{"provider-1": "Moonshot"},
	}
	out := flattenRequestRecord(rec, names, map[string]string{"route-1": "test-refactor"}, false)
	if out["status"] != "failure" || out["http_status"] != 429 {
		t.Fatalf("unexpected status: %+v", out)
	}
	if out["api_key_name"] != "dev-key" || out["route_name"] != "test-refactor" ||
		out["project_name"] != "project-a" || out["provider_name"] != "Moonshot" {
		t.Fatalf("unexpected names: %+v", out)
	}
	if out["method"] != "POST" || out["path"] != "/v1/chat/completions" {
		t.Fatalf("unexpected request method/path: %+v %+v", out["method"], out["path"])
	}
	if out["forward_mode"] != chatlog.ForwardModeTranslated || out["forward_adapter"] != "messages_to_openai_chat" {
		t.Fatalf("unexpected forward fields: %+v %+v", out["forward_mode"], out["forward_adapter"])
	}
	if out["cost_micro"] != int64(1234) || out["currency"] != "CNY" {
		t.Fatalf("unexpected cost: %+v", out)
	}
	if out["ttft_ms"] != int64(123) {
		t.Fatalf("unexpected ttft_ms: %v", out["ttft_ms"])
	}
	if out["uncached_input_tokens"] != 90 || out["total_tokens"] != 120 {
		t.Fatalf("unexpected tokens: uncached=%v total=%v", out["uncached_input_tokens"], out["total_tokens"])
	}
	if _, ok := out["request_input"]; ok {
		t.Fatal("list projection should not include request_input")
	}
	attemptsRaw, _ := out["attempts_json"].(string)
	var attempts []chatlog.AttemptRecord
	if err := json.Unmarshal([]byte(attemptsRaw), &attempts); err != nil || len(attempts) != 2 {
		t.Fatalf("unexpected attempts_json: %s err=%v", attemptsRaw, err)
	}
	if attempts[0].TargetId != "target-1" || attempts[1].Outcome != "success" {
		t.Fatalf("unexpected attempts: %+v", attempts)
	}
	var decision map[string]interface{}
	if err := json.Unmarshal([]byte(out["decision_json"].(string)), &decision); err != nil {
		t.Fatalf("decision_json invalid: %v", err)
	}
}

func TestProtocolForRequestPathGemini(t *testing.T) {
	if got := protocolForRequestPath("/ai/gemini/v1beta/models/gemini-2.0-flash:generateContent"); got != "gemini" {
		t.Fatalf("protocol = %q", got)
	}
	if got := protocolForRequestPath("/ai/anthropic/v1/messages"); got != "anthropic" {
		t.Fatalf("protocol = %q", got)
	}
	if got := protocolForRequestPath("/ai/openai/v1/chat/completions"); got != "openai" {
		t.Fatalf("protocol = %q", got)
	}
}

func TestMarkAPILogForwardMode(t *testing.T) {
	rec := &chatlog.Record{}
	markAPILogForwardMode(rec, true, "ignored")
	if rec.ForwardMode != chatlog.ForwardModeDirect || rec.ForwardAdapter != "" {
		t.Fatalf("direct forward fields = %+v", rec)
	}
	markAPILogForwardMode(rec, false, "openai_to_anthropic")
	if rec.ForwardMode != chatlog.ForwardModeTranslated || rec.ForwardAdapter != "openai_to_anthropic" {
		t.Fatalf("translated forward fields = %+v", rec)
	}
}

func TestNewAPILogRecordStoresMethodAndPath(t *testing.T) {
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	rec := newAPILogRecord(context.Background(), req, time.Now())
	if rec.Method != "POST" || rec.Path != "/v1/chat/completions" {
		t.Fatalf("unexpected method/path: method=%q path=%q", rec.Method, rec.Path)
	}
}

func TestFlattenLegacyRequestRecordDefaultsPostMethod(t *testing.T) {
	rec := &chatlog.Record{
		RequestID: "legacy-path",
		Timestamp: time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
		Path:      "/v1/chat/completions",
	}
	out := flattenRequestRecord(rec, usageNames{}, nil, false)
	if out["method"] != "POST" || out["path"] != "/v1/chat/completions" {
		t.Fatalf("unexpected legacy method/path: %+v %+v", out["method"], out["path"])
	}
}

func TestFlattenLegacyRequestRecordSynthesizesAttempt(t *testing.T) {
	rec := &chatlog.Record{
		RequestID:  "legacy-1",
		Timestamp:  time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC),
		TargetId:   "target-1",
		ModelFinal: "qwen",
		Provider:   "vllm",
		StatusCode: 502,
		ErrorCode:  "upstream_error",
		ErrorClass: "network_error",
		LatencyMs:  100,
	}
	out := flattenRequestRecord(rec, usageNames{}, nil, true)
	var attempts []requestlog.AttemptRecord
	if err := json.Unmarshal([]byte(out["attempts_json"].(string)), &attempts); err != nil {
		t.Fatalf("attempts_json invalid: %v", err)
	}
	if len(attempts) != 1 || attempts[0].Outcome != "failure" || attempts[0].TargetId != "target-1" {
		t.Fatalf("unexpected synthesized attempt: %+v", attempts)
	}
	if out["request_input"] == nil {
		t.Fatal("detail projection should include request_input")
	}
}

func TestFlattenRequestRecordCacheHitRateAndTotalInput(t *testing.T) {
	tests := []struct {
		name          string
		rec           chatlog.Record
		wantUncached  int
		wantInput     int
		wantTotal     int
		wantCacheRate float64
	}{
		{
			name: "openai prompt includes cached tokens",
			rec: chatlog.Record{
				Path:             "/ai/openai/v1/chat/completions",
				PromptTokens:     1000,
				CompletionTokens: 20,
				CacheReadTokens:  990,
				TotalTokens:      1020,
			},
			wantUncached:  10,
			wantInput:     1000,
			wantTotal:     1020,
			wantCacheRate: 0.99,
		},
		{
			name: "anthropic input excludes cache tokens",
			rec: chatlog.Record{
				Path:                "/ai/anthropic/v1/messages",
				PromptTokens:        193,
				CompletionTokens:    88,
				CacheReadTokens:     137984,
				CacheCreationTokens: 0,
				TotalTokens:         281,
			},
			wantUncached:  193,
			wantInput:     138177,
			wantTotal:     138265,
			wantCacheRate: 137984.0 / 138177.0,
		},
		{
			name: "cache creation is not a cache hit",
			rec: chatlog.Record{
				Path:                "/ai/anthropic/v1/messages",
				PromptTokens:        10,
				CompletionTokens:    5,
				CacheCreationTokens: 90,
				TotalTokens:         15,
			},
			wantUncached:  10,
			wantInput:     100,
			wantTotal:     105,
			wantCacheRate: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := flattenRequestRecord(&tc.rec, usageNames{}, nil, false)
			if out["uncached_input_tokens"] != tc.wantUncached || out["total_input_tokens"] != tc.wantInput {
				t.Fatalf("input tokens mismatch: %+v", out)
			}
			if out["total_tokens"] != tc.wantTotal {
				t.Fatalf("total_tokens=%v want %d", out["total_tokens"], tc.wantTotal)
			}
			rate, _ := out["cache_hit_rate"].(float64)
			if diff := rate - tc.wantCacheRate; diff > 1e-9 || diff < -1e-9 {
				t.Fatalf("cache_hit_rate=%v want %v", rate, tc.wantCacheRate)
			}
		})
	}
}

func TestFlattenRequestRecordProviderAttributionFallback(t *testing.T) {
	rec := chatlog.Record{
		RequestID:      "req-attempt",
		Timestamp:      time.Now(),
		ModelRequested: "opencode-test",
		Attempts: []chatlog.AttemptRecord{{
			Seq:         1,
			Stage:       "resolve",
			Outcome:     "skipped",
			ProviderId:  "p-deleted",
			ProviderKey: "opencode-go",
			ModelKey:    "opencode-test",
		}},
	}
	names := usageNames{
		Providers:        map[string]string{"p-deleted": "OpenCode-Go"},
		DeletedProviders: map[string]bool{"p-deleted": true},
	}
	out := flattenRequestRecord(&rec, names, nil, false)
	if out["provider_id"] != "p-deleted" || out["provider_key"] != "opencode-go" ||
		out["provider_name"] != "OpenCode-Go" || out["provider_deleted"] != true {
		t.Fatalf("provider attribution=%+v", out)
	}
	if out["model_key"] != "opencode-test" {
		t.Fatalf("model_key=%v", out["model_key"])
	}
	unattributed := chatlog.Record{RequestID: "req-unattributed", Timestamp: time.Now()}
	out = flattenRequestRecord(&unattributed, usageNames{}, nil, false)
	if out["provider_id"] != "__unattributed__" || out["provider_name"] != "未匹配供应商" {
		t.Fatalf("unattributed provider=%+v", out)
	}
}
