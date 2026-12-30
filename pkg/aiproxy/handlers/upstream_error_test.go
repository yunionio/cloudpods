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
	"net/http/httptest"
	"strings"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
)

func TestParseUpstreamErrorDetailAnthropicFormat(t *testing.T) {
	body := []byte(`{"type":"error","error":{"type":"api_error","message":"Upstream returned an invalid tool call: MALFORMED_FUNCTION_CALL"}}`)
	detail := parseUpstreamErrorDetail(body)
	if detail.Type != "api_error" {
		t.Fatalf("type = %q, want api_error", detail.Type)
	}
	if detail.Code != "" {
		t.Fatalf("code = %q, want empty", detail.Code)
	}
	if detail.Message != "Upstream returned an invalid tool call: MALFORMED_FUNCTION_CALL" {
		t.Fatalf("message = %q", detail.Message)
	}
	code, msg := parseUpstreamErrorInfo(body)
	if code != "api_error" || msg != detail.Message {
		t.Fatalf("parseUpstreamErrorInfo = (%q, %q)", code, msg)
	}
}

func TestFillAttemptErrorUsesAnthropicErrorType(t *testing.T) {
	att := &chatlog.AttemptRecord{}
	fillAttemptError(att, &upstream.Error{
		StatusCode: 502,
		Message:    "Upstream response was invalid",
		ErrorClass: "server",
		Body:       []byte(`{"type":"error","error":{"type":"api_error","message":"Upstream response was invalid"}}`),
	})
	if att.ErrorCode != "api_error" {
		t.Fatalf("error code = %q, want api_error", att.ErrorCode)
	}
	if att.ResponseBody == "" {
		t.Fatal("response body was not recorded")
	}
}

func TestFillAPILogFromUpstreamKeepsFailedAttempt(t *testing.T) {
	up := &models.ChatUpstream{
		UpstreamModel: "deepseek-flash",
		ProviderKey:   "deepseek",
		FallbackCount: 1,
		Attempts: []chatlog.AttemptRecord{
			{
				Seq:          1,
				Stage:        "business",
				Outcome:      "failure",
				ModelKey:     "gemini-4-argon",
				ProviderKey:  "opencode-go",
				HttpStatus:   502,
				ErrorClass:   "server",
				ErrorCode:    "api_error",
				ErrorMessage: "Upstream response was invalid",
				ResponseBody: `{"type":"error","error":{"type":"api_error","message":"Upstream response was invalid"}}`,
			},
			{Seq: 2, Stage: "business", Outcome: "success", ModelKey: "deepseek-flash", ProviderKey: "deepseek"},
		},
	}
	rec := &chatlog.Record{Success: true}
	fillAPILogFromUpstream(rec, up)
	if len(rec.Attempts) != 2 || rec.Attempts[0].ErrorCode != "api_error" ||
		rec.Attempts[0].ErrorMessage != "Upstream response was invalid" {
		t.Fatalf("attempts = %#v", rec.Attempts)
	}
	if !rec.Success {
		t.Fatal("final success state should be preserved")
	}
	if got := rec.Status(); got != "degraded" {
		t.Fatalf("status = %q, want degraded", got)
	}
}

func TestRecordUpstreamStreamError(t *testing.T) {
	rec := &chatlog.Record{
		ModelFinal: "gemini-4-argon",
		Provider:   "opencode-go",
		Attempts: []chatlog.AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "success", ModelKey: "gemini-4-argon", ProviderKey: "opencode-go"},
		},
	}
	data := []byte(`{"type":"error","error":{"type":"api_error","message":"Upstream returned an invalid tool call: MALFORMED_FUNCTION_CALL"}}`)
	code, msg := recordUpstreamStreamError(rec, "error", data)
	if code != "api_error" || !strings.Contains(msg, "MALFORMED_FUNCTION_CALL") {
		t.Fatalf("stream error = (%q, %q)", code, msg)
	}
	if rec.Success || rec.ErrorClass != "upstream_stream_error" || rec.ErrorCode != "api_error" ||
		!strings.Contains(rec.ErrorMessage, "MALFORMED_FUNCTION_CALL") {
		t.Fatalf("record = %#v", rec)
	}
	if rec.FallbackReason != fallbackReasonStreamStartedNoFallback {
		t.Fatalf("fallback reason = %q", rec.FallbackReason)
	}
	if rec.Status() != "failure" {
		t.Fatalf("status = %q, want failure", rec.Status())
	}
	att := rec.Attempts[0]
	if att.Outcome != "failure" || att.ErrorClass != "upstream_stream_error" || att.ErrorCode != "api_error" ||
		!strings.Contains(att.ErrorMessage, "MALFORMED_FUNCTION_CALL") || !strings.Contains(att.ResponseBody, "MALFORMED_FUNCTION_CALL") ||
		att.FallbackReason != fallbackReasonStreamStartedNoFallback {
		t.Fatalf("attempt = %#v", att)
	}
}

func TestAnthropicPassthroughStreamRecordsUpstreamErrorEvent(t *testing.T) {
	ch := make(chan upstream.RawSSEEvent, 1)
	ch <- upstream.RawSSEEvent{
		Event: "error",
		Data:  []byte(`{"type":"error","error":{"type":"api_error","message":"Upstream returned an invalid tool call: MALFORMED_FUNCTION_CALL"}}`),
	}
	close(ch)
	rec := &chatlog.Record{
		Stream:     true,
		ModelFinal: "gemini-4-argon",
		Provider:   "opencode-go",
		Attempts: []chatlog.AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "success", ModelKey: "gemini-4-argon", ProviderKey: "opencode-go"},
		},
	}
	w := httptest.NewRecorder()
	writeAnthropicPassthroughStream(context.Background(), w, ch, "", &ProxyDebugSession{}, rec)
	if !strings.Contains(w.Body.String(), "event: error") || !strings.Contains(w.Body.String(), "MALFORMED_FUNCTION_CALL") {
		t.Fatalf("client stream body = %q", w.Body.String())
	}
	if rec.Success || rec.ErrorCode != "api_error" || !strings.Contains(rec.ErrorMessage, "MALFORMED_FUNCTION_CALL") {
		t.Fatalf("request log record = %#v", rec)
	}
	if rec.FallbackReason != fallbackReasonStreamStartedNoFallback {
		t.Fatalf("fallback reason = %q", rec.FallbackReason)
	}
	if rec.Status() != "failure" || rec.Attempts[0].Outcome != "failure" ||
		rec.Attempts[0].FallbackReason != fallbackReasonStreamStartedNoFallback {
		t.Fatalf("attempt summary = %#v", rec.Attempts[0])
	}
}

func TestFlattenRequestRecordDegradedStatus(t *testing.T) {
	rec := &chatlog.Record{
		RequestID:     "82bdd063-b83f-432a-8d0a-88e50f8eae3f",
		Success:       true,
		FallbackCount: 1,
		Attempts: []chatlog.AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "failure", ModelKey: "gemini-4-argon", ErrorCode: "api_error", HttpStatus: 502},
			{Seq: 2, Stage: "business", Outcome: "success", ModelKey: "deepseek-flash"},
		},
	}
	out := flattenRequestRecord(rec, usageNames{}, nil, false)
	if out["status"] != "degraded" || out["success"] != true {
		t.Fatalf("degraded projection = status %v success %v", out["status"], out["success"])
	}
	for _, key := range []string{
		"upstream_error_type", "upstream_error_code", "upstream_error_message",
		"upstream_error_status", "upstream_error_attempt_seq",
		"upstream_error_model", "upstream_error_provider",
	} {
		if _, exists := out[key]; exists {
			t.Fatalf("redundant field %s should not be projected", key)
		}
	}
}
