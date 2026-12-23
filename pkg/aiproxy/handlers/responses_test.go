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
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
)

func TestIsResponsesUpstreamErrorChunk(t *testing.T) {
	if !isResponsesUpstreamErrorChunk([]byte(`{"error":{"message":"fail"}}`)) {
		t.Fatal("expected error chunk")
	}
	if isResponsesUpstreamErrorChunk([]byte(`{"choices":[]}`)) {
		t.Fatal("unexpected error chunk")
	}
}

func TestResponsesStreamEventIsFailed(t *testing.T) {
	if !responsesStreamEventIsFailed("response.failed", nil) {
		t.Fatal("expected response.failed event to be failed")
	}
	if !responsesStreamEventIsFailed("", []byte(`{"type":"response.failed"}`)) {
		t.Fatal("expected payload type response.failed to be failed")
	}
	if responsesStreamEventIsFailed("response.completed", []byte(`{"type":"response.completed"}`)) {
		t.Fatal("completed event should not be failed")
	}
}

func TestParseResponsesStreamFailure(t *testing.T) {
	code, msg := parseResponsesStreamFailure([]byte(`{"type":"response.failed","response":{"error":{"code":"server_error","message":"boom"}}}`))
	if code != "server_error" || msg != "boom" {
		t.Fatalf("code=%q msg=%q", code, msg)
	}
	code, msg = parseResponsesStreamFailure([]byte(`{"type":"response.failed"}`))
	if code != "upstream_error" || msg == "" {
		t.Fatalf("fallback code=%q msg=%q", code, msg)
	}
}

func TestWriteResponsesPassthroughStreamWithoutDone(t *testing.T) {
	ch := make(chan upstream.RawSSEEvent, 3)
	ch <- upstream.RawSSEEvent{
		Event: "response.created",
		Data:  []byte(`{"type":"response.created","response":{"id":"resp_1","usage":null}}`),
	}
	ch <- upstream.RawSSEEvent{
		Event: "response.output_text.delta",
		Data:  []byte(`{"type":"response.output_text.delta","delta":"Hi"}`),
	}
	ch <- upstream.RawSSEEvent{
		Event: "response.completed",
		Data:  []byte(`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":80},"output_tokens":30,"output_tokens_details":{"reasoning_tokens":12},"total_tokens":150}}}`),
	}
	close(ch)

	rec := &chatlog.Record{RequestID: "req_test"}
	rr := httptest.NewRecorder()
	writeResponsesPassthroughStream(context.Background(), rr, ch, "", nil, rec)

	body := rr.Body.String()
	for _, want := range []string{
		"event: response.created\n",
		"event: response.output_text.delta\n",
		"event: response.completed\n",
		`"input_tokens_details":{"cached_tokens":80}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("stream output missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "[DONE]") {
		t.Fatalf("unexpected [DONE] marker: %s", body)
	}
	if !rec.Success || rec.UsageMissing {
		t.Fatalf("unexpected log record: success=%v missing=%v", rec.Success, rec.UsageMissing)
	}
	if rec.PromptTokens != 120 || rec.CompletionTokens != 30 || rec.TotalTokens != 150 {
		t.Fatalf("unexpected tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 80 || rec.CachedTokens != 80 || rec.ReasoningTokens != 12 {
		t.Fatalf("unexpected cache/reasoning tokens: %+v", rec)
	}
}

func TestWriteResponsesPassthroughStreamFailedEvent(t *testing.T) {
	ch := make(chan upstream.RawSSEEvent, 2)
	ch <- upstream.RawSSEEvent{
		Event: "response.created",
		Data:  []byte(`{"type":"response.created","response":{"id":"resp_1","usage":null}}`),
	}
	ch <- upstream.RawSSEEvent{
		Event: "response.failed",
		Data:  []byte(`{"type":"response.failed","response":{"id":"resp_1","error":{"code":"server_error","message":"boom"}}}`),
	}
	close(ch)

	rec := &chatlog.Record{RequestID: "req_test"}
	rr := httptest.NewRecorder()
	writeResponsesPassthroughStream(context.Background(), rr, ch, "", nil, rec)

	body := rr.Body.String()
	if !strings.Contains(body, "event: response.failed\n") {
		t.Fatalf("failed event not forwarded: %s", body)
	}
	if rec.Success {
		t.Fatal("failed stream should not be marked successful")
	}
	if rec.ErrorCode != "server_error" || rec.ErrorMessage != "boom" {
		t.Fatalf("unexpected error info: code=%q msg=%q", rec.ErrorCode, rec.ErrorMessage)
	}
}
