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

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
)

func TestMarkAPILogFirstToken(t *testing.T) {
	rec := &chatlog.Record{Stream: true, Timestamp: time.Now().Add(-60 * time.Millisecond)}
	markAPILogFirstToken(rec)
	if rec.TTFTMs < 40 || rec.TTFTMs > 500 {
		t.Fatalf("unexpected ttft_ms: %d", rec.TTFTMs)
	}
	marked := rec.TTFTMs
	markAPILogFirstToken(rec)
	if rec.TTFTMs != marked {
		t.Fatalf("markAPILogFirstToken should be idempotent: got %d want %d", rec.TTFTMs, marked)
	}

	rec.TTFTMs = 5
	markAPILogFirstToken(rec)
	if rec.TTFTMs != 5 {
		t.Fatalf("existing ttft should not be overwritten: %d", rec.TTFTMs)
	}

	// Sub-millisecond requests still record a positive value so the UI can
	// distinguish a measured TTFT from legacy zero/omitted values.
	rec = &chatlog.Record{Stream: true, Timestamp: time.Now()}
	markAPILogFirstToken(rec)
	if rec.TTFTMs != 1 {
		t.Fatalf("expected minimum ttft 1ms, got %d", rec.TTFTMs)
	}

	nonStream := &chatlog.Record{Stream: false, Timestamp: time.Now().Add(-60 * time.Millisecond)}
	markAPILogFirstToken(nonStream)
	if nonStream.TTFTMs != 0 {
		t.Fatalf("non-stream request should not record ttft: %d", nonStream.TTFTMs)
	}
}

func TestOpenAIStreamChunkHasToken(t *testing.T) {
	cases := []struct {
		name string
		data string
		want bool
	}{
		{"role only", `{"choices":[{"delta":{"role":"assistant"}}]}`, false},
		{"empty content", `{"choices":[{"delta":{"content":""}}]}`, false},
		{"content", `{"choices":[{"delta":{"content":"hi"}}]}`, true},
		{"reasoning_content", `{"choices":[{"delta":{"reasoning_content":"think"}}]}`, true},
		{"reasoning", `{"choices":[{"delta":{"reasoning":"think"}}]}`, true},
		{"tool calls", `{"choices":[{"delta":{"tool_calls":[{"index":0}]}}]}`, true},
		{"empty tool calls", `{"choices":[{"delta":{"tool_calls":[]}}]}`, false},
		{"message content", `{"choices":[{"message":{"content":"hi"}}]}`, true},
		{"text", `{"choices":[{"text":"hi"}]}`, true},
		{"usage only", `{"usage":{"prompt_tokens":10}}`, false},
		{"error", `{"error":{"message":"rate limit"}}`, false},
	}
	for _, tc := range cases {
		if got := openAIStreamChunkHasToken([]byte(tc.data)); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestAnthropicStreamEventHasToken(t *testing.T) {
	cases := []struct {
		name  string
		event string
		data  string
		want  bool
	}{
		{
			name:  "text delta",
			event: "content_block_delta",
			data:  `{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}`,
			want:  true,
		},
		{
			name:  "thinking delta",
			event: "content_block_delta",
			data:  `{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hmm"}}`,
			want:  true,
		},
		{
			name:  "input json delta",
			event: "content_block_delta",
			data:  `{"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"{\"a\":"}}`,
			want:  true,
		},
		{
			name:  "message start",
			event: "message_start",
			data:  `{"type":"message_start","message":{"id":"msg_1"}}`,
			want:  false,
		},
		{
			name:  "message delta stop",
			event: "message_delta",
			data:  `{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			want:  false,
		},
		{
			name:  "event name missing type in data",
			event: "",
			data:  `{"type":"content_block_delta","delta":{"type":"text_delta","text":"hi"}}`,
			want:  true,
		},
		{
			name:  "tool use content block without content",
			event: "content_block_start",
			data:  `{"type":"content_block_start","content_block":{"type":"tool_use","input":{}}}`,
			want:  false,
		},
	}
	for _, tc := range cases {
		if got := anthropicStreamEventHasToken(tc.event, []byte(tc.data)); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestResponsesStreamEventHasToken(t *testing.T) {
	cases := []struct {
		name  string
		event string
		data  string
		want  bool
	}{
		{"output text delta", "response.output_text.delta", `{"type":"response.output_text.delta","delta":"hi"}`, true},
		{"function args delta", "response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta"}`, true},
		{"reasoning delta", "response.reasoning_summary_text.delta", `{"type":"response.reasoning_summary_text.delta"}`, true},
		{"created", "response.created", `{"type":"response.created"}`, false},
		{"completed", "response.completed", `{"type":"response.completed"}`, false},
		{"empty event with type in data", "", `{"type":"response.output_text.delta","delta":"hi"}`, true},
		{"usage event", "response.usage.delta", `{"type":"response.usage.delta"}`, false},
	}
	for _, tc := range cases {
		if got := responsesStreamEventHasToken(tc.event, []byte(tc.data)); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestAppendAPILogStreamOutputMarksFirstToken(t *testing.T) {
	rec := &chatlog.Record{Stream: true, Timestamp: time.Now().Add(-30 * time.Millisecond)}
	appendAPILogStreamOutput(rec, []byte(`{"choices":[{"delta":{"role":"assistant"}}]}`))
	if rec.TTFTMs != 0 {
		t.Fatalf("role-only chunk should not mark ttft: %d", rec.TTFTMs)
	}
	appendAPILogStreamOutput(rec, []byte(`{"choices":[{"delta":{"content":"hi"}}]}`))
	if rec.TTFTMs <= 0 {
		t.Fatal("content chunk should mark ttft")
	}
	first := rec.TTFTMs
	rec.Timestamp = time.Now().Add(-time.Second)
	appendAPILogStreamOutput(rec, []byte(`{"choices":[{"delta":{"content":"!"}}]}`))
	if rec.TTFTMs != first {
		t.Fatalf("subsequent chunk should not overwrite ttft: got %d want %d", rec.TTFTMs, first)
	}
}

func TestMarkAPILogSuccessKeepsNonStreamTTFTEmpty(t *testing.T) {
	rec := &chatlog.Record{Timestamp: time.Now().Add(-25 * time.Millisecond)}
	markAPILogSuccess(rec, []byte(`{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	if !rec.Success || rec.TTFTMs != 0 {
		t.Fatalf("expected non-stream success without ttft, got success=%v ttft=%d", rec.Success, rec.TTFTMs)
	}
}
