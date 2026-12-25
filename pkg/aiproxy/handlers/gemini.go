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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/appctx"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

func extractGeminiVirtualKey(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get("x-goog-api-key")); v != "" {
		return v
	}
	if v := strings.TrimSpace(r.URL.Query().Get("key")); v != "" {
		return v
	}
	return extractVirtualKey(r)
}

func parseGeminiModelAction(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if unescaped, err := url.PathUnescape(raw); err == nil {
		raw = strings.TrimSpace(unescaped)
	}
	idx := strings.LastIndex(raw, ":")
	if idx <= 0 || idx >= len(raw)-1 {
		return "", "", fmt.Errorf("invalid gemini model action %q", raw)
	}
	model := strings.TrimSpace(raw[:idx])
	action := strings.TrimSpace(raw[idx+1:])
	model = strings.TrimPrefix(model, "models/")
	if model == "" || action == "" {
		return "", "", fmt.Errorf("invalid gemini model action %q", raw)
	}
	return model, action, nil
}

func geminiActionKind(action string) (string, bool) {
	switch strings.TrimSpace(action) {
	case "generateContent", "streamGenerateContent":
		return models.UpstreamKindChat, true
	case "embedContent", "batchEmbedContents":
		return models.UpstreamKindEmbeddings, true
	case "predict":
		return models.UpstreamKindImages, true
	default:
		return "", false
	}
}

func writeGeminiError(ctx context.Context, w http.ResponseWriter, status int, message string) {
	if ctx.Err() != nil {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]interface{}{
			"code":    status,
			"message": message,
			"status":  http.StatusText(status),
		},
	})
}

func writeGeminiUpstreamError(ctx context.Context, w http.ResponseWriter, uerr *upstream.Error) {
	if ctx.Err() != nil {
		return
	}
	status := http.StatusBadGateway
	if uerr != nil && uerr.StatusCode > 0 {
		status = uerr.StatusCode
	}
	if uerr != nil && len(uerr.Body) > 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(uerr.Body)
		return
	}
	msg := "upstream request failed"
	if uerr != nil {
		msg = uerr.Error()
	}
	writeGeminiError(ctx, w, status, msg)
}

func buildGeminiNativeUpstream(up *models.ChatUpstream, action string, raw []byte, query url.Values) (*upstream.Request, error) {
	if up == nil {
		return nil, fmt.Errorf("nil upstream")
	}
	base := strings.TrimRight(strings.TrimSpace(up.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("empty gemini base url")
	}
	q := url.Values{}
	for k, vals := range query {
		if strings.EqualFold(k, "key") {
			continue
		}
		q[k] = append([]string(nil), vals...)
	}
	rawURL := fmt.Sprintf("%s/models/%s:%s", base, up.UpstreamModel, action)
	if encoded := q.Encode(); encoded != "" {
		rawURL += "?" + encoded
	}
	return &upstream.Request{
		URL:    rawURL,
		APIKey: up.APIKey,
		Headers: map[string]string{
			"x-goog-api-key": strings.TrimSpace(up.APIKey),
			"Content-Type":   "application/json",
		},
		Body: raw,
	}, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
	}
	return err
}

func geminiStreamWithFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	timeout time.Duration,
	build upstreamRequestBuilder,
) (*upstream.RawResponse, *upstream.Error) {
	tried := make(map[string]bool)
	if up.AiKeyId != "" {
		tried[up.AiKeyId] = true
	}
	var last *upstream.Error
	for attempt := 0; attempt < up.MaxAttemptsOr(); attempt++ {
		upReq, err := build()
		if err != nil {
			return nil, recordBuildAttemptFailure(up, err)
		}
		att := up.NewAttemptRecord("business")
		started := time.Now()
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		resp, uerr := upstream.HTTPStream(reqCtx, http.MethodPost, upReq)
		if uerr == nil {
			resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
			completeUpstreamAttempt(up, &att, started, nil)
			models.RecordAiKeySuccess(up.AiKeyId, aiRequestIDFromContext(ctx))
			return resp, nil
		}
		cancel()
		idx := completeUpstreamAttempt(up, &att, started, uerr)
		last = uerr
		if !advanceUpstreamFailover(ctx, up, uerr, attempt, idx, tried) {
			break
		}
	}
	return nil, last
}

type geminiStreamLogCollector struct {
	buf          bytes.Buffer
	tokenSeen    bool
	sseScanPos   int
	jsonScanPos  int
	jsonObjStart int
	jsonDepth    int
	jsonInString bool
	jsonEscape   bool
}

func (c *geminiStreamLogCollector) Write(data []byte) {
	if c == nil || len(data) == 0 {
		return
	}
	const maxCapture = 4 << 20
	if c.buf.Len() >= maxCapture {
		return
	}
	remain := maxCapture - c.buf.Len()
	if len(data) > remain {
		data = data[:remain]
	}
	_, _ = c.buf.Write(data)
}

// MarkFirstToken records TTFT once the stream actually produces output tokens.
// Gemini metadata/usage chunks must not be treated as the first token.
func (c *geminiStreamLogCollector) MarkFirstToken(rec *chatlog.Record, sse bool) {
	if c == nil || rec == nil || c.tokenSeen {
		return
	}
	if sse {
		c.scanSSEFirstToken(rec)
		return
	}
	c.scanJSONFirstToken(rec)
}

func (c *geminiStreamLogCollector) scanSSEFirstToken(rec *chatlog.Record) {
	data := c.buf.Bytes()
	if c.sseScanPos >= len(data) {
		return
	}
	segment := string(data[c.sseScanPos:])
	for {
		idx := strings.IndexByte(segment, '\n')
		if idx < 0 {
			break
		}
		line := segment[:idx]
		segment = segment[idx+1:]
		c.sseScanPos += idx + 1
		if c.markSSELineToken(rec, line) {
			return
		}
	}
	if segment != "" {
		// A final SSE line may not have a trailing newline yet. Only mark when
		// the buffered line is already complete and carries real output.
		c.markSSELineToken(rec, segment)
	}
}

func (c *geminiStreamLogCollector) markSSELineToken(rec *chatlog.Record, line string) bool {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "data:") {
		return false
	}
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == "[DONE]" {
		return false
	}
	if !geminiStreamPayloadHasToken([]byte(payload)) {
		return false
	}
	markAPILogFirstToken(rec)
	c.tokenSeen = true
	return true
}

func (c *geminiStreamLogCollector) scanJSONFirstToken(rec *chatlog.Record) {
	data := c.buf.Bytes()
	for i := c.jsonScanPos; i < len(data); i++ {
		b := data[i]
		if c.jsonInString {
			if c.jsonEscape {
				c.jsonEscape = false
				continue
			}
			switch b {
			case '\\':
				c.jsonEscape = true
			case '"':
				c.jsonInString = false
			}
			continue
		}
		switch b {
		case '"':
			c.jsonInString = true
		case '{':
			if c.jsonDepth == 0 {
				c.jsonObjStart = i
			}
			c.jsonDepth++
		case '}':
			if c.jsonDepth == 0 {
				continue
			}
			c.jsonDepth--
			if c.jsonDepth != 0 {
				continue
			}
			obj := data[c.jsonObjStart : i+1]
			c.jsonObjStart = 0
			if !geminiStreamPayloadHasToken(obj) {
				continue
			}
			markAPILogFirstToken(rec)
			c.tokenSeen = true
			c.jsonScanPos = i + 1
			return
		}
	}
	c.jsonScanPos = len(data)
}

func geminiStreamPayloadHasToken(data []byte) bool {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return false
	}
	var payload struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text                string          `json:"text"`
					FunctionCall        json.RawMessage `json:"functionCall"`
					FunctionResponse    json.RawMessage `json:"functionResponse"`
					InlineData          json.RawMessage `json:"inlineData"`
					ExecutableCode      json.RawMessage `json:"executableCode"`
					CodeExecutionResult json.RawMessage `json:"codeExecutionResult"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return false
	}
	for _, candidate := range payload.Candidates {
		for _, part := range candidate.Content.Parts {
			if strings.TrimSpace(part.Text) != "" ||
				rawJSONHasValue(part.FunctionCall) ||
				rawJSONHasValue(part.FunctionResponse) ||
				rawJSONHasValue(part.InlineData) ||
				rawJSONHasValue(part.ExecutableCode) ||
				rawJSONHasValue(part.CodeExecutionResult) {
				return true
			}
		}
	}
	return false
}

func (c *geminiStreamLogCollector) Finish(rec *chatlog.Record, sse bool) bool {
	if c == nil || rec == nil || c.buf.Len() == 0 {
		return false
	}
	raw := c.buf.Bytes()
	sawUsage := false
	if sse {
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "" || payload == "[DONE]" {
				continue
			}
			if chatlog.FillUsageFromJSON(rec, []byte(payload)) {
				sawUsage = true
			}
		}
		return sawUsage
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err == nil {
		for _, item := range items {
			if chatlog.FillUsageFromJSON(rec, item) {
				sawUsage = true
			}
		}
		return sawUsage
	}
	if chatlog.FillUsageFromJSON(rec, raw) {
		return true
	}
	return false
}

// geminiNativeHandler implements Gemini-compatible native API passthrough.
func geminiNativeHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := newAPILogRecord(ctx, r, start)
	defer finishAPILogRecord(rec, start)

	if r.Method != http.MethodPost {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_method", nil)
		writeGeminiError(ctx, w, http.StatusBadRequest, "only POST is supported")
		return
	}
	params := appctx.AppContextParams(ctx)
	model, action, err := parseGeminiModelAction(params["<model_action>"])
	if err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_model_action", err)
		writeGeminiError(ctx, w, http.StatusBadRequest, err.Error())
		return
	}
	kind, ok := geminiActionKind(action)
	if !ok {
		failAPILogRecord(rec, http.StatusBadRequest, "unsupported_action", nil)
		writeGeminiError(ctx, w, http.StatusBadRequest, fmt.Sprintf("unsupported gemini action %q", action))
		return
	}

	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "read_body", err)
		writeGeminiError(ctx, w, http.StatusBadRequest, fmt.Sprintf("read body: %v", err))
		return
	}
	body, err := jsonutils.Parse(raw)
	if err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_json", err)
		writeGeminiError(ctx, w, http.StatusBadRequest, fmt.Sprintf("invalid JSON body: %v", err))
		return
	}
	dict, ok := body.(*jsonutils.JSONDict)
	if !ok {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_body", nil)
		writeGeminiError(ctx, w, http.StatusBadRequest, "body must be a JSON object")
		return
	}
	probe := dict.Copy()
	probe.Set("model", jsonutils.NewString(model))
	fillAPILogFromBody(rec, probe)
	isStream := action == "streamGenerateContent" ||
		strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("alt")), "sse")
	rec.Stream = isStream

	dbg := NewProxyDebugSession(ctx, "gemini-native")
	dbg.ClientRequest(r, probe, nil, isStream)

	vk := extractGeminiVirtualKey(r)
	userCred := auth.AdminCredential()
	up, err := models.ResolveChatUpstreamForProtocol(ctx, userCred, vk, probe, extractRoutingId(r), api.ProviderAPIModeGemini)
	if err != nil {
		dbg.Error("resolve upstream: %v", err)
		fillAPILogFromUpstream(rec, up)
		failAPILogRecord(rec, http.StatusInternalServerError, "resolve_upstream", err)
		writeGeminiError(ctx, w, http.StatusInternalServerError, err.Error())
		return
	}
	dbg.RoutingResolved(probe, up)
	fillAPILogFromUpstream(rec, up)

	if err := up.AllowsKind(kind); err != nil {
		dbg.Error("capability check: %v", err)
		failAPILogRecord(rec, http.StatusBadRequest, "capability", err)
		writeGeminiError(ctx, w, http.StatusBadRequest, err.Error())
		return
	}
	if err := models.AdmitVirtualKeyRequest(ctx, up.VirtualKeyId, time.Now().UTC()); err != nil {
		dbg.Error("rate limit: %v", err)
		failAPILogRecord(rec, aiProxyErrorStatus(err), aiProxyErrorCode(err), err)
		writeGeminiError(ctx, w, aiProxyErrorStatus(err), err.Error())
		return
	}
	markAPILogForwardMode(rec, true, "")

	timeout := 120 * time.Second
	if isStream {
		timeout = 2 * time.Hour
	}
	build := func() (*upstream.Request, error) {
		req, err := buildGeminiNativeUpstream(up, action, raw, r.URL.Query())
		if err == nil {
			dbg.UpstreamRequest(req)
		}
		return req, err
	}

	if !isStream {
		resp, uerr := upstreamWithKeyFailover(ctx, up, timeout, build)
		fillAPILogFromUpstream(rec, up)
		if uerr != nil {
			dbg.Error("upstream error status=%d body=%s", uerr.StatusCode, truncateLogBytes(uerr.Body, proxyDebugLogMax))
			recordUpstreamError(rec, uerr)
			writeGeminiUpstreamError(ctx, w, uerr)
			return
		}
		dbg.UpstreamResponse(resp.Body)
		markAPILogSuccess(rec, resp.Body)
		ct := strings.TrimSpace(resp.ContentType)
		if ct == "" {
			ct = "application/json"
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resp.Body)
		return
	}

	resp, uerr := geminiStreamWithFailover(ctx, up, timeout, build)
	fillAPILogFromUpstream(rec, up)
	if uerr != nil {
		dbg.Error("upstream stream error status=%d body=%s", uerr.StatusCode, truncateLogBytes(uerr.Body, proxyDebugLogMax))
		recordUpstreamError(rec, uerr)
		writeGeminiUpstreamError(ctx, w, uerr)
		return
	}
	defer resp.Body.Close()
	ct := strings.TrimSpace(resp.ContentType)
	if ct == "" {
		if strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("alt")), "sse") {
			ct = "text/event-stream"
		} else {
			ct = "application/json"
		}
	}
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	flushIf(w)

	collector := &geminiStreamLogCollector{}
	streamOK := true
	isSSE := strings.Contains(strings.ToLower(ct), "text/event-stream")
	buf := make([]byte, 32*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			collector.Write(buf[:n])
			collector.MarkFirstToken(rec, isSSE)
			if _, werr := w.Write(buf[:n]); werr != nil {
				streamOK = false
				break
			}
			flushIf(w)
		}
		if rerr != nil {
			if rerr != io.EOF {
				streamOK = false
			}
			break
		}
	}
	sawUsage := collector.Finish(rec, isSSE)
	finishAPILogStream(rec, streamOK, sawUsage)
	if streamOK {
		models.RecordAiKeySuccess(up.AiKeyId, rec.RequestID)
	}
}
