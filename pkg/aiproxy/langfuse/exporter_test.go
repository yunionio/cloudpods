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

package langfuse

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
)

func TestBuildOTLPTrace(t *testing.T) {
	rec := &chatlog.Record{
		RequestID:            "aabbccddeeff00112233445566778899",
		Timestamp:            time.Unix(1700000000, 0).UTC(),
		LatencyMs:            42,
		Path:                 "/ai/openai/v1/chat/completions",
		ModelRequested:       "auto",
		ModelFinal:           "qwen-plus",
		Provider:             "aliyun",
		Success:              true,
		PromptTokens:         3,
		CompletionTokens:     5,
		TotalTokens:          8,
		RoutingEnabled:       true,
		RoutingMethod:        "router",
		RoutingSelectedModel: "qwen-plus",
		RoutingLatencyMs:     12,
		DecisionModel:        "decision-model",
		DecisionRequest:      `{"model":"decision-model","state":[]}`,
		DecisionResponse:     `{"answers":{"route":{"choice":"qwen-plus"}}}`,
		RequestInput:         `[{"role":"user","content":"hi"}]`,
		ResponseOutput:       `{"role":"assistant","content":"hello"}`,
	}
	payload, err := buildOTLPTrace(rec)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(payload.ResourceSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatalf("unexpected payload shape: %#v", payload)
	}
	spans := payload.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 2 {
		t.Fatalf("want 2 spans (decision+chat), got %d", len(spans))
	}
	decision := spans[0]
	chat := spans[1]
	if decision.TraceID != "aabbccddeeff00112233445566778899" {
		t.Fatalf("traceId=%q", decision.TraceID)
	}
	if decision.Name != "decision decision-model" {
		t.Fatalf("decision name=%q", decision.Name)
	}
	if chat.Name != "chat qwen-plus" {
		t.Fatalf("chat name=%q", chat.Name)
	}
	if chat.ParentSpanID != decision.SpanID {
		t.Fatalf("chat parent=%q want=%q", chat.ParentSpanID, decision.SpanID)
	}
	foundTokens := false
	foundChatIO := false
	foundDecisionIO := false
	for _, a := range chat.Attributes {
		if a.Key == "gen_ai.usage.input_tokens" && a.Value.IntValue == "3" {
			foundTokens = true
		}
		if a.Key == "langfuse.observation.input" && strings.Contains(a.Value.StringValue, "hi") {
			foundChatIO = true
		}
	}
	for _, a := range decision.Attributes {
		if a.Key == "langfuse.observation.input" && strings.Contains(a.Value.StringValue, "decision-model") {
			foundDecisionIO = true
		}
	}
	if !foundTokens {
		t.Fatalf("missing input tokens attr: %#v", chat.Attributes)
	}
	if !foundChatIO {
		t.Fatalf("missing chat input attr: %#v", chat.Attributes)
	}
	if !foundDecisionIO {
		t.Fatalf("missing decision input attr: %#v", decision.Attributes)
	}
}

func TestBuildOTLPTraceDecisionErrorOnly(t *testing.T) {
	rec := &chatlog.Record{
		RequestID:            "aabbccddeeff00112233445566778899",
		Timestamp:            time.Unix(1700000000, 0).UTC(),
		LatencyMs:            10,
		ModelFinal:           "qwen-plus",
		Success:              true,
		RoutingEnabled:       true,
		RoutingMethod:        "priority_fallback",
		RoutingSelectedModel: "qwen-plus",
		RoutingReason:        "priority_fallback:insufficient_quota",
		RoutingError:         `systemone status 403: {"error":{"code":"insufficient_quota","message":"Free quota exhausted"}}`,
		RoutingLatencyMs:     120,
	}
	payload, err := buildOTLPTrace(rec)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	spans := payload.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 2 {
		t.Fatalf("want decision+chat spans, got %d", len(spans))
	}
	if spans[0].Status.Code != 2 {
		t.Fatalf("decision status=%d", spans[0].Status.Code)
	}
	if spans[1].Status.Code != 1 {
		t.Fatalf("chat should stay OK on routing fallback, status=%d", spans[1].Status.Code)
	}
	foundErr, foundType, foundChatErr := false, false, false
	for _, a := range spans[0].Attributes {
		if a.Key == "error.message" && strings.Contains(a.Value.StringValue, "insufficient_quota") {
			foundErr = true
		}
		if a.Key == "error.type" && a.Value.StringValue == "insufficient_quota" {
			foundType = true
		}
	}
	for _, a := range spans[1].Attributes {
		if a.Key == "aiproxy.routing.error_type" && a.Value.StringValue == "insufficient_quota" {
			foundChatErr = true
		}
	}
	if !foundErr || !foundType || !foundChatErr {
		t.Fatalf("missing quota attrs decision/chat foundErr=%v foundType=%v foundChatErr=%v", foundErr, foundType, foundChatErr)
	}
}

func TestExporterEmit(t *testing.T) {
	var got atomic.Int32
	var authOK atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/public/otel/v1/traces" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user == "" || pass == "" {
			t.Fatalf("missing basic auth")
		}
		if r.Header.Get("langfuse-project-id") == "" {
			t.Fatalf("missing project header")
		}
		authOK.Store(true)
		body, _ := io.ReadAll(r.Body)
		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("json: %v", err)
		}
		if _, ok := payload["resourceSpans"]; !ok {
			t.Fatalf("missing resourceSpans")
		}
		got.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	exp, err := NewExporter(Options{
		Enabled:   true,
		BaseURL:   srv.URL,
		PublicKey: "pk-lf-test",
		SecretKey: "sk-lf-test",
		ProjectID: "proj-1",
		Timeout:   2 * time.Second,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer exp.Close()

	exp.Emit(&chatlog.Record{
		RequestID:  "req-1",
		Timestamp:  time.Now(),
		LatencyMs:  10,
		ModelFinal: "m1",
		Success:    true,
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got.Load() > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got.Load() == 0 || !authOK.Load() {
		t.Fatalf("export not received got=%d auth=%v", got.Load(), authOK.Load())
	}
}

func TestNewExporterProjectIDFromPublicKey(t *testing.T) {
	exp, err := NewExporter(Options{
		Enabled:   true,
		BaseURL:   "http://127.0.0.1:9",
		PublicKey: "cmxn2wtow0009o207b3kyhre0",
		SecretKey: "sk-lf-x",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	defer exp.Close()
	if exp.opts.ProjectID != "cmxn2wtow0009o207b3kyhre0" {
		t.Fatalf("project id=%q", exp.opts.ProjectID)
	}
}

// TestExporterConcurrentEmitAndClose covers the Emit/Close race: Emit used to
// check closed and send on the queue outside the lock, so a concurrent Close
// could close the channel mid-send (data race / send on closed channel panic).
// Run with -race to exercise it.
func TestExporterConcurrentEmitAndClose(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	exp, err := NewExporter(Options{
		Enabled:   true,
		BaseURL:   srv.URL,
		PublicKey: "pk-lf-test",
		SecretKey: "sk-lf-test",
		ProjectID: "proj-1",
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				exp.Emit(&chatlog.Record{RequestID: "req-1", Timestamp: time.Now()})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		exp.Close()
	}()
	wg.Wait()

	// Emit after Close must be a no-op, not a panic.
	exp.Emit(&chatlog.Record{RequestID: "req-2", Timestamp: time.Now()})
	exp.Close()
}
