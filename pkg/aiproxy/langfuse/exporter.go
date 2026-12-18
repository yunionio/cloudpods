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
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
)

// Options configures Langfuse OTLP export for aiproxy request logs.
type Options struct {
	Enabled   bool
	BaseURL   string
	PublicKey string
	SecretKey string
	// ProjectID is required for Bearer/OTEL on Langfuse v4. If empty and PublicKey
	// does not start with "pk-", PublicKey is treated as the project id.
	ProjectID string
	Timeout   time.Duration
}

type Exporter struct {
	opts     Options
	client   *http.Client
	endpoint string

	mu     sync.Mutex
	closed bool
	queue  chan *chatlog.Record
	wg     sync.WaitGroup
}

var (
	defaultExporterMu sync.Mutex
	defaultExporter   *Exporter
)

// Configure replaces the process-wide Langfuse exporter.
//
// The previous exporter is retired under the lock but closed outside it: Close
// drains the queue synchronously (HTTP posts), and Emit runs on every request's
// chatlog.Write path, so holding defaultExporterMu while draining would stall
// request completion for the whole process.
func Configure(opts Options) {
	defaultExporterMu.Lock()
	old := defaultExporter
	defaultExporter = nil
	defaultExporterMu.Unlock()
	if old != nil {
		old.Close()
	}
	if !opts.Enabled {
		return
	}
	exp, err := NewExporter(opts)
	if err != nil {
		log.Errorf("langfuse configure: %v", err)
		return
	}
	defaultExporterMu.Lock()
	defaultExporter = exp
	defaultExporterMu.Unlock()
}

// Emit queues a chatlog record for Langfuse export (best-effort, non-blocking).
func Emit(rec *chatlog.Record) {
	defaultExporterMu.Lock()
	exp := defaultExporter
	defaultExporterMu.Unlock()
	if exp == nil {
		return
	}
	exp.Emit(rec)
}

// Close shuts down the process-wide exporter.
func Close() {
	defaultExporterMu.Lock()
	exp := defaultExporter
	defaultExporter = nil
	defaultExporterMu.Unlock()
	if exp != nil {
		exp.Close()
	}
}

func NewExporter(opts Options) (*Exporter, error) {
	opts.BaseURL = strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	opts.PublicKey = strings.TrimSpace(opts.PublicKey)
	opts.SecretKey = strings.TrimSpace(opts.SecretKey)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	if opts.BaseURL == "" {
		return nil, fmt.Errorf("langfuse base_url is required")
	}
	if opts.SecretKey == "" {
		return nil, fmt.Errorf("langfuse secret_key is required")
	}
	if opts.PublicKey == "" && opts.ProjectID == "" {
		return nil, fmt.Errorf("langfuse public_key or project_id is required")
	}
	if opts.ProjectID == "" && !strings.HasPrefix(opts.PublicKey, "pk-") {
		opts.ProjectID = opts.PublicKey
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	u, err := url.Parse(opts.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse langfuse base_url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("langfuse base_url must be absolute")
	}
	exp := &Exporter{
		opts:     opts,
		client:   &http.Client{Timeout: opts.Timeout},
		endpoint: opts.BaseURL + "/api/public/otel/v1/traces",
		queue:    make(chan *chatlog.Record, 256),
	}
	exp.wg.Add(1)
	go exp.loop()
	return exp, nil
}

func (e *Exporter) Emit(rec *chatlog.Record) {
	if e == nil || rec == nil {
		return
	}
	// Keep the closed check and the send under the same lock that Close takes
	// before close(e.queue); otherwise a concurrent Close can close the channel
	// between the check and the send (send on closed channel panic).
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	select {
	case e.queue <- rec:
	default:
		log.Warningf("langfuse export queue full, drop request_id=%s", rec.RequestID)
	}
}

func (e *Exporter) Close() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.queue)
	e.mu.Unlock()
	e.wg.Wait()
}

func (e *Exporter) loop() {
	defer e.wg.Done()
	for rec := range e.queue {
		if err := e.exportOne(context.Background(), rec); err != nil {
			log.Errorf("langfuse export request_id=%s: %v", rec.RequestID, err)
		}
	}
}

func (e *Exporter) exportOne(ctx context.Context, rec *chatlog.Record) error {
	payload, err := buildOTLPTrace(rec)
	if err != nil {
		return err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-langfuse-ingestion-version", "4")
	if e.opts.PublicKey != "" {
		req.SetBasicAuth(e.opts.PublicKey, e.opts.SecretKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+e.opts.SecretKey)
	}
	if e.opts.ProjectID != "" {
		req.Header.Set("langfuse-project-id", e.opts.ProjectID)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

type otlpAnyValue struct {
	StringValue string `json:"stringValue,omitempty"`
	IntValue    string `json:"intValue,omitempty"`
	BoolValue   *bool  `json:"boolValue,omitempty"`
}

type otlpKV struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpSpan struct {
	TraceID           string   `json:"traceId"`
	SpanID            string   `json:"spanId"`
	ParentSpanID      string   `json:"parentSpanId,omitempty"`
	Name              string   `json:"name"`
	Kind              int      `json:"kind"`
	StartTimeUnixNano string   `json:"startTimeUnixNano"`
	EndTimeUnixNano   string   `json:"endTimeUnixNano"`
	Attributes        []otlpKV `json:"attributes"`
	Status            struct {
		Code int `json:"code"`
	} `json:"status"`
}

type otlpPayload struct {
	ResourceSpans []struct {
		Resource struct {
			Attributes []otlpKV `json:"attributes"`
		} `json:"resource"`
		ScopeSpans []struct {
			Scope struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"scope"`
			Spans []otlpSpan `json:"spans"`
		} `json:"scopeSpans"`
	} `json:"resourceSpans"`
}

func buildOTLPTrace(rec *chatlog.Record) (*otlpPayload, error) {
	if rec == nil {
		return nil, fmt.Errorf("nil record")
	}
	traceID, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	if id := strings.TrimSpace(rec.RequestID); len(id) >= 32 {
		// Prefer stable hex from request id when possible.
		cleaned := strings.ReplaceAll(strings.ToLower(id), "-", "")
		if isHex(cleaned) && len(cleaned) >= 32 {
			traceID = cleaned[:32]
		}
	}
	chatSpanID, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	start := rec.Timestamp
	if start.IsZero() {
		start = time.Now()
	}
	end := start.Add(time.Duration(rec.LatencyMs) * time.Millisecond)
	if end.Before(start) || rec.LatencyMs <= 0 {
		end = start.Add(time.Millisecond)
	}
	model := strings.TrimSpace(rec.ModelFinal)
	if model == "" {
		model = strings.TrimSpace(rec.ModelRequested)
	}
	if model == "" {
		model = "unknown"
	}
	name := "chat " + model
	attrs := []otlpKV{
		strAttr("gen_ai.operation.name", "chat"),
		strAttr("gen_ai.request.model", firstNonEmpty(rec.ModelRequested, model)),
		strAttr("gen_ai.response.model", model),
		strAttr("langfuse.observation.type", "generation"),
		strAttr("aiproxy.path", rec.Path),
		strAttr("aiproxy.provider", rec.Provider),
		strAttr("aiproxy.virtual_key_id", rec.VirtualKey),
		strAttr("aiproxy.project_id", rec.ProjectID),
		strAttr("aiproxy.request_id", rec.RequestID),
		boolAttr("aiproxy.success", rec.Success),
		boolAttr("aiproxy.stream", rec.Stream),
	}
	if rec.PromptTokens > 0 {
		attrs = append(attrs, intAttr("gen_ai.usage.input_tokens", rec.PromptTokens))
	}
	if rec.CompletionTokens > 0 {
		attrs = append(attrs, intAttr("gen_ai.usage.output_tokens", rec.CompletionTokens))
	}
	if rec.TotalTokens > 0 {
		attrs = append(attrs, intAttr("gen_ai.usage.total_tokens", rec.TotalTokens))
	}
	if rec.RoutingEnabled {
		attrs = append(attrs,
			strAttr("aiproxy.routing.method", rec.RoutingMethod),
			strAttr("aiproxy.routing.selected_model", rec.RoutingSelectedModel),
			strAttr("aiproxy.routing.reason", rec.RoutingReason),
		)
		if rec.RoutingError != "" {
			// Keep chat span success status, but surface router failure on the
			// execution span so quota/timeout fallback is visible without opening decision.
			attrs = append(attrs, strAttr("aiproxy.routing.error", rec.RoutingError))
			if class := routingErrorClass(rec.RoutingError, rec.RoutingReason); class != "" {
				attrs = append(attrs, strAttr("aiproxy.routing.error_type", class))
			}
		}
	}
	if strings.TrimSpace(rec.RequestInput) != "" {
		attrs = append(attrs, strAttr("langfuse.observation.input", rec.RequestInput))
	}
	if strings.TrimSpace(rec.ResponseOutput) != "" {
		attrs = append(attrs, strAttr("langfuse.observation.output", rec.ResponseOutput))
	}
	if !rec.Success {
		if rec.ErrorCode != "" {
			attrs = append(attrs, strAttr("error.type", rec.ErrorCode))
		}
		if rec.ErrorMessage != "" {
			attrs = append(attrs, strAttr("error.message", rec.ErrorMessage))
		}
	}
	statusCode := 1 // OK
	if !rec.Success {
		statusCode = 2 // ERROR
	}

	spans := make([]otlpSpan, 0, 2)
	parentSpanID := ""
	if hasDecisionIO(rec) {
		decisionSpanID, err := randomHex(8)
		if err != nil {
			return nil, err
		}
		decisionModel := strings.TrimSpace(rec.DecisionModel)
		if decisionModel == "" {
			decisionModel = "decision"
		}
		decisionEnd := start.Add(time.Duration(rec.RoutingLatencyMs) * time.Millisecond)
		if decisionEnd.Before(start) || rec.RoutingLatencyMs <= 0 {
			decisionEnd = start.Add(time.Millisecond)
		}
		decisionAttrs := []otlpKV{
			strAttr("gen_ai.operation.name", "decision"),
			strAttr("gen_ai.request.model", decisionModel),
			strAttr("gen_ai.response.model", decisionModel),
			strAttr("langfuse.observation.type", "generation"),
			strAttr("langfuse.observation.input", rec.DecisionRequest),
			strAttr("langfuse.observation.output", rec.DecisionResponse),
			strAttr("aiproxy.request_id", rec.RequestID),
			strAttr("aiproxy.routing.method", rec.RoutingMethod),
			strAttr("aiproxy.routing.selected_model", rec.RoutingSelectedModel),
			strAttr("aiproxy.routing.reason", rec.RoutingReason),
			boolAttr("aiproxy.decision", true),
		}
		if rec.RoutingError != "" {
			decisionAttrs = append(decisionAttrs, strAttr("error.message", rec.RoutingError))
			if class := routingErrorClass(rec.RoutingError, rec.RoutingReason); class != "" {
				decisionAttrs = append(decisionAttrs, strAttr("error.type", class))
			}
		}
		decisionStatus := 1
		if rec.RoutingError != "" {
			decisionStatus = 2
		}
		decisionSpan := otlpSpan{
			TraceID:           traceID,
			SpanID:            decisionSpanID,
			Name:              "decision " + decisionModel,
			Kind:              3, // CLIENT
			StartTimeUnixNano: fmt.Sprintf("%d", start.UnixNano()),
			EndTimeUnixNano:   fmt.Sprintf("%d", decisionEnd.UnixNano()),
			Attributes:        decisionAttrs,
		}
		decisionSpan.Status.Code = decisionStatus
		spans = append(spans, decisionSpan)
		parentSpanID = decisionSpanID
	}

	chatSpan := otlpSpan{
		TraceID:           traceID,
		SpanID:            chatSpanID,
		ParentSpanID:      parentSpanID,
		Name:              name,
		Kind:              3, // CLIENT
		StartTimeUnixNano: fmt.Sprintf("%d", start.UnixNano()),
		EndTimeUnixNano:   fmt.Sprintf("%d", end.UnixNano()),
		Attributes:        attrs,
	}
	chatSpan.Status.Code = statusCode
	spans = append(spans, chatSpan)

	var payload otlpPayload
	payload.ResourceSpans = make([]struct {
		Resource struct {
			Attributes []otlpKV `json:"attributes"`
		} `json:"resource"`
		ScopeSpans []struct {
			Scope struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"scope"`
			Spans []otlpSpan `json:"spans"`
		} `json:"scopeSpans"`
	}, 1)
	payload.ResourceSpans[0].Resource.Attributes = []otlpKV{
		strAttr("service.name", "aiproxy"),
	}
	payload.ResourceSpans[0].ScopeSpans = make([]struct {
		Scope struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"scope"`
		Spans []otlpSpan `json:"spans"`
	}, 1)
	payload.ResourceSpans[0].ScopeSpans[0].Scope.Name = "aiproxy"
	payload.ResourceSpans[0].ScopeSpans[0].Scope.Version = "1.0.0"
	payload.ResourceSpans[0].ScopeSpans[0].Spans = spans
	return &payload, nil
}

func hasDecisionIO(rec *chatlog.Record) bool {
	if rec == nil {
		return false
	}
	if strings.TrimSpace(rec.DecisionRequest) != "" || strings.TrimSpace(rec.DecisionResponse) != "" {
		return true
	}
	// Still emit a decision span on router failure so Langfuse shows routing_error
	// even when the backend never returned a body.
	return rec.RoutingEnabled && strings.TrimSpace(rec.RoutingError) != ""
}

func routingErrorClass(routingError, routingReason string) string {
	reason := strings.ToLower(strings.TrimSpace(routingReason))
	if i := strings.LastIndex(reason, ":"); i >= 0 && i+1 < len(reason) {
		class := strings.TrimSpace(reason[i+1:])
		if class != "" {
			return class
		}
	}
	s := strings.ToLower(routingError)
	switch {
	case strings.Contains(s, "insufficient_quota"),
		strings.Contains(s, "quota exhausted"),
		strings.Contains(s, "free quota"):
		return "insufficient_quota"
	case strings.Contains(s, "rate limit"), strings.Contains(s, "status 429"):
		return "rate_limited"
	case strings.Contains(s, "deadline exceeded"), strings.Contains(s, "timeout"):
		return "timeout"
	case strings.Contains(s, "status 401"), strings.Contains(s, "unauthorized"):
		return "unauthorized"
	case strings.Contains(s, "status 403"):
		return "forbidden"
	case strings.TrimSpace(routingError) == "":
		return ""
	default:
		return "decision_failed"
	}
}

func strAttr(key, value string) otlpKV {
	return otlpKV{Key: key, Value: otlpAnyValue{StringValue: value}}
}

func intAttr(key string, value int) otlpKV {
	return otlpKV{Key: key, Value: otlpAnyValue{IntValue: fmt.Sprintf("%d", value)}}
}

func boolAttr(key string, value bool) otlpKV {
	v := value
	return otlpKV{Key: key, Value: otlpAnyValue{BoolValue: &v}}
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return s != ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
