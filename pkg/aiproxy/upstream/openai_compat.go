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

package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/outbound"
)

// Request is one upstream chat call (OpenAI-compatible by default, or provider-native when URL/headers are set).
type Request struct {
	BaseURL string
	URL     string
	APIKey  string
	Headers map[string]string
	Body    []byte
}

// Response is a non-streaming upstream response body.
type Response struct {
	StatusCode  int
	Body        []byte
	ContentType string
}

// RawResponse is a streaming upstream response whose body is forwarded as-is.
type RawResponse struct {
	StatusCode  int
	ContentType string
	Body        io.ReadCloser
}

// StreamChunk is one SSE event payload (bytes after "data: ").
type StreamChunk struct {
	Data []byte
	Done bool
}

// RawSSEEvent is one parsed server-sent event line group from an upstream.
type RawSSEEvent struct {
	Event string
	Data  []byte
}

// Error carries upstream HTTP status and optional JSON error body.
type Error struct {
	StatusCode int
	Message    string
	Body       []byte
	ErrorClass string
}

func classifyUpstreamStatus(status int) string {
	switch {
	case status == 401 || status == 403:
		return "auth"
	case status == 429:
		return "rate_limit"
	case status == 402:
		return "quota"
	case status >= 500 && status <= 599:
		return "server"
	case status >= 400 && status <= 499:
		return "client"
	default:
		return "upstream"
	}
}

func transportError(ctx context.Context, err error) *Error {
	class := "network_error"
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || (ctx != nil && ctx.Err() != nil) {
			class = "timeout"
		}
	}
	msg := ""
	body := []byte(nil)
	if err != nil {
		msg = err.Error()
	}
	return &Error{StatusCode: http.StatusBadGateway, Message: msg, Body: body, ErrorClass: class}
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if len(e.Body) > 0 {
		return string(e.Body)
	}
	return fmt.Sprintf("upstream HTTP %d", e.StatusCode)
}

// ChatCompletionsURL builds the chat completions endpoint from a provider base URL.
// BaseURL is the origin + optional path prefix (e.g. https://dashscope.aliyuncs.com/compatible-mode).
func ChatCompletionsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/chat/completions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") || hasAPIVersionPathSuffix(base) {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

// ModelsURL builds the OpenAI-compatible models list endpoint from a provider base URL.
func ModelsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/v1") {
		return base + "/models"
	}
	if hasAPIVersionPathSuffix(base) {
		return base + "/models"
	}
	return base + "/v1/models"
}

func hasAPIVersionPathSuffix(base string) bool {
	idx := strings.LastIndex(base, "/")
	if idx < 0 {
		return false
	}
	seg := base[idx+1:]
	return len(seg) >= 2 && seg[0] == 'v' && seg[1] >= '0' && seg[1] <= '9'
}

var (
	httpClient     *http.Client
	httpClientOnce sync.Once
)

func sharedHTTPClient() *http.Client {
	httpClientOnce.Do(func() {
		dialer := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
			Control: func(network, address string, c syscall.RawConn) error {
				return outbound.ControlConn(network, address, c)
			},
		}
		httpClient = &http.Client{
			Transport: &http.Transport{
				DialContext:         dialer.DialContext,
				MaxIdleConns:        256,
				MaxIdleConnsPerHost: 64,
				IdleConnTimeout:     90 * time.Second,
			},
			CheckRedirect: outbound.CheckRedirect,
		}
	})
	return httpClient
}

func requestURL(req *Request) string {
	if req == nil {
		return ""
	}
	if u := strings.TrimSpace(req.URL); u != "" {
		return u
	}
	return ChatCompletionsURL(req.BaseURL)
}

func newUpstreamRequest(ctx context.Context, req *Request) (*http.Request, error) {
	if req == nil {
		return nil, fmt.Errorf("nil upstream request")
	}
	url := requestURL(req)
	apiKey := strings.TrimSpace(req.APIKey)
	if url == "" {
		return nil, fmt.Errorf("empty upstream URL")
	}
	if apiKey == "" && len(req.Headers) == 0 {
		return nil, fmt.Errorf("empty API key")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(req.Body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	if apiKey != "" && httpReq.Header.Get("Authorization") == "" && httpReq.Header.Get("x-api-key") == "" && httpReq.Header.Get("api-key") == "" && httpReq.Header.Get("x-goog-api-key") == "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return httpReq, nil
}

func readResponseBody(resp *http.Response, maxBytes int64) ([]byte, error) {
	defer resp.Body.Close()
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBytes))
}

func errorFromResponse(resp *http.Response, body []byte) *Error {
	status := resp.StatusCode
	msg := strings.TrimSpace(resp.Status)
	if len(body) > 0 {
		var wrap struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &wrap); err == nil && wrap.Error != nil && wrap.Error.Message != "" {
			msg = wrap.Error.Message
		}
	}
	return &Error{StatusCode: status, Message: msg, Body: body, ErrorClass: classifyUpstreamStatus(status)}
}

// ChatCompletion performs a non-streaming chat completions request.
func ChatCompletion(ctx context.Context, req *Request) (*Response, *Error) {
	return HTTPDo(ctx, http.MethodPost, req)
}

// HTTPDo performs a generic upstream HTTP request (GET/POST/DELETE, etc.).
func HTTPDo(ctx context.Context, method string, req *Request) (*Response, *Error) {
	httpReq, err := newUpstreamHTTPRequest(ctx, method, req)
	if err != nil {
		return nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error(), ErrorClass: "request_error"}
	}
	resp, err := sharedHTTPClient().Do(httpReq)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	body, err := readResponseBody(resp, 32<<20)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp, body)
	}
	return &Response{
		StatusCode:  resp.StatusCode,
		Body:        body,
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
	}, nil
}

// HTTPStream opens a generic upstream request and returns the raw response body stream.
func HTTPStream(ctx context.Context, method string, req *Request) (*RawResponse, *Error) {
	httpReq, err := newUpstreamHTTPRequest(ctx, method, req)
	if err != nil {
		return nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error(), ErrorClass: "request_error"}
	}
	resp, err := sharedHTTPClient().Do(httpReq)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := readResponseBody(resp, 1<<20)
		return nil, errorFromResponse(resp, body)
	}
	return &RawResponse{
		StatusCode:  resp.StatusCode,
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
		Body:        resp.Body,
	}, nil
}

func newUpstreamHTTPRequest(ctx context.Context, method string, req *Request) (*http.Request, error) {
	if req == nil {
		return nil, fmt.Errorf("nil upstream request")
	}
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		m = http.MethodPost
	}
	url := requestURL(req)
	apiKey := strings.TrimSpace(req.APIKey)
	if url == "" {
		return nil, fmt.Errorf("empty upstream URL")
	}
	if apiKey == "" && len(req.Headers) == 0 {
		return nil, fmt.Errorf("empty API key")
	}
	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, m, url, bodyReader)
	if err != nil {
		return nil, err
	}
	if len(req.Body) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	if apiKey != "" && httpReq.Header.Get("Authorization") == "" && httpReq.Header.Get("x-api-key") == "" && httpReq.Header.Get("api-key") == "" && httpReq.Header.Get("x-goog-api-key") == "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return httpReq, nil
}

// ListModels performs a GET on the upstream models list endpoint.
func ListModels(ctx context.Context, baseURL, apiKey string) (*Response, *Error) {
	return ListModelsWithHeaders(ctx, baseURL, apiKey, nil)
}

// ListModelsWithHeaders performs a GET on the upstream models list endpoint with extra headers.
func ListModelsWithHeaders(ctx context.Context, baseURL, apiKey string, headers map[string]string) (*Response, *Error) {
	req := &Request{
		BaseURL: strings.TrimSpace(baseURL),
		URL:     ModelsURL(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Headers: headers,
	}
	httpReq, err := newUpstreamGETRequest(ctx, req)
	if err != nil {
		return nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error(), ErrorClass: "request_error"}
	}
	resp, err := sharedHTTPClient().Do(httpReq)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	body, err := readResponseBody(resp, 4<<20)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errorFromResponse(resp, body)
	}
	if err := validateModelsListBody(body); err != nil {
		return nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error()}
	}
	if _, err := ParseModelsListBody(body); err != nil {
		return nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error()}
	}
	return &Response{StatusCode: resp.StatusCode, Body: body}, nil
}

// ModelListEntry is one upstream model from GET /v1/models (and Gemini-style lists).
type ModelListEntry struct {
	ID              string
	ContextWindow   int
	Description     string
	Type            string
	InputModalities []string
}

// ParseModelsListBody extracts upstream model ids from a list-models JSON body.
func ParseModelsListBody(body []byte) ([]string, error) {
	entries, err := ParseModelsListEntries(body)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		keys = append(keys, e.ID)
	}
	return keys, nil
}

// ParseModelsListEntries extracts model ids and optional context window hints from a
// list-models JSON body. Prefers context_length / max_model_len / context_window when present
// (common on vLLM / SGLang / TensorFold-style local gateways).
func ParseModelsListEntries(body []byte) ([]ModelListEntry, error) {
	if err := validateModelsListBody(body); err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("invalid models response JSON")
	}
	entries := make([]ModelListEntry, 0)
	if dataRaw, ok := raw["data"]; ok {
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(dataRaw, &items); err != nil {
			return nil, fmt.Errorf("invalid models data array")
		}
		for _, item := range items {
			id := jsonRawString(item["id"])
			if id == "" {
				continue
			}
			entries = append(entries, ModelListEntry{
				ID:              id,
				ContextWindow:   contextWindowFromModelObject(item),
				Description:     firstNonEmptyModelText(item, "description", "name"),
				Type:            jsonRawString(item["type"]),
				InputModalities: inputModalitiesFromModelObject(item),
			})
		}
	}
	if modelsRaw, ok := raw["models"]; ok {
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(modelsRaw, &items); err != nil {
			return nil, fmt.Errorf("invalid models array")
		}
		for _, item := range items {
			name := jsonRawString(item["name"])
			name = strings.TrimPrefix(strings.TrimSpace(name), "models/")
			if name == "" {
				continue
			}
			entries = append(entries, ModelListEntry{
				ID:              name,
				ContextWindow:   contextWindowFromModelObject(item),
				Description:     firstNonEmptyModelText(item, "description", "displayName"),
				Type:            jsonRawString(item["type"]),
				InputModalities: inputModalitiesFromModelObject(item),
			})
		}
	}
	if len(entries) == 0 {
		return []ModelListEntry{}, nil
	}
	seen := make(map[string]ModelListEntry, len(entries))
	order := make([]string, 0, len(entries))
	for _, e := range entries {
		prev, ok := seen[e.ID]
		if !ok {
			seen[e.ID] = e
			order = append(order, e.ID)
			continue
		}
		if prev.ContextWindow <= 0 && e.ContextWindow > 0 {
			seen[e.ID] = e
		}
	}
	sort.Strings(order)
	out := make([]ModelListEntry, 0, len(order))
	for _, id := range order {
		out = append(out, seen[id])
	}
	return out, nil
}

func jsonRawString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func firstNonEmptyModelText(item map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if text := strings.TrimSpace(jsonRawString(item[key])); text != "" {
			return text
		}
	}
	return ""
}

func inputModalitiesFromModelObject(item map[string]json.RawMessage) []string {
	if len(item) == 0 {
		return nil
	}
	rawModalities, ok := item["modalities"]
	if !ok || len(rawModalities) == 0 {
		return nil
	}
	var modalities struct {
		Input []string `json:"input"`
	}
	if err := json.Unmarshal(rawModalities, &modalities); err != nil {
		return nil
	}
	return normalizeModelInputModalities(modalities.Input)
}

func normalizeModelInputModalities(values []string) []string {
	seen := make(map[string]struct{}, 5)
	out := make([]string, 0, 5)
	for _, raw := range values {
		lower := strings.ToLower(strings.TrimSpace(raw))
		if lower == "" {
			continue
		}
		modality := ""
		switch {
		case lower == "text" || strings.HasPrefix(lower, "text/"):
			modality = "text"
		case lower == "image" || strings.HasPrefix(lower, "image/"):
			modality = "image"
		case lower == "audio" || strings.HasPrefix(lower, "audio/"):
			modality = "audio"
		case lower == "video" || strings.HasPrefix(lower, "video/"):
			modality = "video"
		case lower == "file", strings.Contains(lower, "pdf"):
			modality = "file"
		}
		if modality == "" {
			continue
		}
		if _, ok := seen[modality]; ok {
			continue
		}
		seen[modality] = struct{}{}
		out = append(out, modality)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func contextWindowFromModelObject(item map[string]json.RawMessage) int {
	if item == nil {
		return 0
	}
	for _, key := range []string{"context_length", "max_model_len", "context_window", "max_context_length", "max_input_tokens"} {
		if n := jsonRawPositiveInt(item[key]); n > 0 {
			return n
		}
	}
	if rawLimit, ok := item["limit"]; ok && len(rawLimit) > 0 {
		var limit map[string]json.RawMessage
		if err := json.Unmarshal(rawLimit, &limit); err == nil {
			if n := jsonRawPositiveInt(limit["context"]); n > 0 {
				return n
			}
		}
	}
	return 0
}

func jsonRawPositiveInt(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err == nil && n > 0 {
		return int(n)
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err == nil && f > 0 {
		return int(f)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		var parsed int64
		if _, err := fmt.Sscan(s, &parsed); err == nil && parsed > 0 {
			return int(parsed)
		}
	}
	return 0
}

func newUpstreamGETRequest(ctx context.Context, req *Request) (*http.Request, error) {
	if req == nil {
		return nil, fmt.Errorf("nil upstream request")
	}
	url := strings.TrimSpace(req.URL)
	if url == "" {
		url = ModelsURL(req.BaseURL)
	}
	apiKey := strings.TrimSpace(req.APIKey)
	if url == "" {
		return nil, fmt.Errorf("empty upstream URL")
	}
	if apiKey == "" && len(req.Headers) == 0 {
		return nil, fmt.Errorf("empty API key")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	if apiKey != "" && httpReq.Header.Get("Authorization") == "" && httpReq.Header.Get("x-api-key") == "" && httpReq.Header.Get("api-key") == "" && httpReq.Header.Get("x-goog-api-key") == "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	return httpReq, nil
}

func validateModelsListBody(body []byte) error {
	if len(body) == 0 {
		return fmt.Errorf("empty models response")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return fmt.Errorf("invalid models response JSON")
	}
	if _, ok := raw["data"]; ok {
		return nil
	}
	if _, ok := raw["models"]; ok {
		return nil
	}
	return fmt.Errorf("models response missing data or models field")
}

// ChatCompletionStream opens a streaming chat completions request and returns SSE data chunks.
func ChatCompletionStream(ctx context.Context, req *Request) (<-chan StreamChunk, *Error) {
	_, resp, uerr := openChatCompletionStream(ctx, req)
	if uerr != nil {
		return nil, uerr
	}
	out := make(chan StreamChunk, 16)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		for evt := range readSSE(resp.Body) {
			if evt.Done {
				out <- StreamChunk{Done: true}
				return
			}
			out <- StreamChunk{Data: evt.Data}
		}
		if ctx.Err() != nil {
			return
		}
	}()
	return out, nil
}

// ChatCompletionStreamRaw opens a streaming request and returns raw SSE events (event + data lines).
func ChatCompletionStreamRaw(ctx context.Context, req *Request) (<-chan RawSSEEvent, *Error) {
	_, resp, uerr := openChatCompletionStream(ctx, req)
	if uerr != nil {
		return nil, uerr
	}
	out := make(chan RawSSEEvent, 16)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		for evt := range readSSE(resp.Body) {
			if evt.Done {
				return
			}
			out <- RawSSEEvent{Event: evt.Event, Data: evt.Data}
		}
	}()
	return out, nil
}

type sseFrame struct {
	Event string
	Data  []byte
	Done  bool
}

func openChatCompletionStream(ctx context.Context, req *Request) (*http.Request, *http.Response, *Error) {
	httpReq, err := newUpstreamRequest(ctx, req)
	if err != nil {
		return nil, nil, &Error{StatusCode: http.StatusBadGateway, Message: err.Error(), ErrorClass: "request_error"}
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	resp, err := sharedHTTPClient().Do(httpReq)
	if err != nil {
		return nil, nil, transportError(ctx, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := readResponseBody(resp, 1<<20)
		return nil, nil, errorFromResponse(resp, body)
	}
	return httpReq, resp, nil
}

func readSSE(r io.Reader) <-chan sseFrame {
	out := make(chan sseFrame, 16)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		var pendingEvent string
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				pendingEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				out <- sseFrame{Done: true}
				return
			}
			out <- sseFrame{Event: pendingEvent, Data: []byte(payload)}
			pendingEvent = ""
		}
	}()
	return out
}
