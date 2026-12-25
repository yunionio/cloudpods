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
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/appctx"
	"yunion.io/x/pkg/utils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
)

func newAPILogRecord(ctx context.Context, r *http.Request, start time.Time) *chatlog.Record {
	rid := aiRequestIDFromContext(ctx)
	if strings.TrimSpace(rid) == "" {
		rid = appctx.AppContextRequestId(ctx)
	}
	if strings.TrimSpace(rid) == "" {
		rid = utils.GenRequestId(3)
	}
	return &chatlog.Record{
		SchemaVersion: chatlog.CurrentSchemaVersion,
		RequestID:     rid,
		Timestamp:     start,
		Method:        strings.ToUpper(strings.TrimSpace(r.Method)),
		Path:          r.URL.Path,
		Client:        r.RemoteAddr,
	}
}

func finishAPILogRecord(rec *chatlog.Record, start time.Time) {
	if rec == nil {
		return
	}
	if rec.StatusCode == 0 {
		rec.StatusCode = http.StatusInternalServerError
	}
	rec.LatencyMs = time.Since(start).Milliseconds()
	enrichAPILogRecord(rec)
	chatlog.Write(rec)
	settleAPILogRecord(rec)
}

// enrichAPILogRecord fills derived unified request-log fields before writing
// the record to the configured request log store.
func enrichAPILogRecord(rec *chatlog.Record) {
	if rec == nil {
		return
	}
	rec.SchemaVersion = chatlog.CurrentSchemaVersion
	if rec.CompletedAt.IsZero() {
		if !rec.Timestamp.IsZero() && rec.LatencyMs > 0 {
			rec.CompletedAt = rec.Timestamp.Add(time.Duration(rec.LatencyMs) * time.Millisecond)
		} else {
			rec.CompletedAt = time.Now().UTC()
		}
	}
	attr := resolveUsageRecordAttribution(*rec)
	if strings.TrimSpace(rec.AiProviderId) == "" && attr.ProviderID != usageUnattributedProviderID {
		rec.AiProviderId = attr.ProviderID
	}
	if strings.TrimSpace(rec.Provider) == "" && attr.ProviderKey != usageUnattributedProviderID {
		rec.Provider = attr.ProviderKey
	}
	if strings.TrimSpace(rec.AiModelId) == "" && attr.ModelID != "" {
		rec.AiModelId = attr.ModelID
	}
	if strings.TrimSpace(rec.ModelFinal) == "" && strings.TrimSpace(rec.ModelRequested) == "" && attr.ModelKey != "" {
		rec.ModelFinal = attr.ModelKey
	}
	rec.AttemptsCount = rec.BusinessAttemptCount()
	rec.HasFallback = rec.FallbackCount > 0
	rec.HealthSkippedCount = 0
	for i := range rec.Attempts {
		stage := strings.ToLower(strings.TrimSpace(rec.Attempts[i].Stage))
		outcome := strings.ToLower(strings.TrimSpace(rec.Attempts[i].Outcome))
		if stage == "resolve" || outcome == "skipped" {
			rec.HealthSkippedCount++
		}
	}
	rec.DecisionRequests = decisionRequestsOfRecord(rec)
	rec.DecisionFailures = decisionFailuresOfRecord(rec)
	rec.DecisionOutcome = decisionOutcomeOfRecord(rec)
	rec.DecisionPriorityFallbacks = decisionFallbacksOfRecord(rec)
	rec.UsageSource = usageSourceOfRecord(rec)
	uncached, totalInput := normalizedInputTokens(rec)
	rec.CostMicro, rec.Currency = recordCostMicro(rec, uncached, totalInput)
	if rec.TraceID == "" {
		rec.TraceID = traceIDFromRecordMetadata(rec)
	}
}

func traceIDFromRecordMetadata(rec *chatlog.Record) string {
	if rec == nil || rec.Metadata == nil {
		return ""
	}
	var metadata map[string]interface{}
	switch v := rec.Metadata.(type) {
	case map[string]interface{}:
		metadata = v
	case json.RawMessage:
		if err := json.Unmarshal(v, &metadata); err != nil {
			return ""
		}
	case []byte:
		if err := json.Unmarshal(v, &metadata); err != nil {
			return ""
		}
	case string:
		if err := json.Unmarshal([]byte(v), &metadata); err != nil {
			return ""
		}
	default:
		return ""
	}
	for _, key := range []string{"trace_id", "traceId"} {
		if value, ok := metadata[key].(string); ok {
			if trimmed := strings.TrimSpace(value); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

// settleAPILogRecord writes the idempotent usage ledger/rollup from the same
// normalized record used for observability. Failures never break the response.
func settleAPILogRecord(rec *chatlog.Record) {
	if rec == nil || strings.TrimSpace(rec.RequestID) == "" {
		return
	}
	status := "failure"
	if rec.Success {
		status = "success"
	}
	uncached, totalInput := normalizedInputTokens(rec)
	costMicro, currency := recordCostMicro(rec, uncached, totalInput)
	entry := engine.LedgerEntry{
		RequestID:                 rec.RequestID,
		DecisionRequests:          decisionRequestsOfRecord(rec),
		DecisionOutcome:           decisionOutcomeOfRecord(rec),
		DecisionFailures:          decisionFailuresOfRecord(rec),
		DecisionPriorityFallbacks: decisionFallbacksOfRecord(rec),
		ProjectID:                 rec.ProjectID,
		APIKeyID:                  rec.VirtualKey,
		RouteID:                   rec.RouteId,
		TargetID:                  rec.TargetId,
		ModelID:                   rec.AiModelId,
		ProviderID:                rec.AiProviderId,
		Hour:                      rec.Timestamp,
		Success:                   rec.Success,
		Status:                    status,
		ErrorCode:                 rec.ErrorCode,
		AttemptsCount:             rec.BusinessAttemptCount(),
		FallbackCount:             rec.FallbackCount,
		InputTokens:               totalInput,
		UncachedInputTokens:       uncached,
		CachedReadTokens:          rec.CacheReadTokens,
		CacheWriteTokens:          rec.CacheCreationTokens,
		OutputTokens:              rec.CompletionTokens,
		ReasoningTokens:           rec.ReasoningTokens,
		CostMicro:                 costMicro,
		Currency:                  currency,
		UsageSource:               usageSourceOfRecord(rec),
		LatencyMs:                 int(rec.LatencyMs),
		TTFTMs:                    int(rec.TTFTMs),
		StartedAt:                 rec.Timestamp,
		SettledAt:                 time.Now().UTC(),
	}
	if err := models.SettleUsageLedger(context.Background(), entry); err != nil {
		log.Warningf("settle usage ledger for request %s failed: %v", rec.RequestID, err)
	}
}

func normalizedInputTokens(rec *chatlog.Record) (uncached, totalInput int) {
	if rec == nil {
		return 0, 0
	}
	if strings.Contains(rec.Path, "/anthropic/") {
		// Anthropic input_tokens excludes cache read/creation tokens.
		uncached = rec.PromptTokens
		totalInput = rec.PromptTokens + rec.CacheReadTokens + rec.CacheCreationTokens
		return uncached, totalInput
	}
	// OpenAI prompt_tokens already includes cached tokens.
	totalInput = rec.PromptTokens
	if totalInput == 0 {
		totalInput = rec.CacheReadTokens + rec.CacheCreationTokens
	}
	uncached = totalInput - rec.CacheReadTokens - rec.CacheCreationTokens
	if uncached < 0 {
		uncached = 0
	}
	return uncached, totalInput
}

func recordCostMicro(rec *chatlog.Record, uncached, totalInput int) (int64, string) {
	if rec == nil || strings.TrimSpace(rec.AiModelId) == "" {
		return 0, ""
	}
	if !rec.Success && totalInput == 0 && rec.CompletionTokens == 0 && rec.CacheReadTokens == 0 && rec.CacheCreationTokens == 0 {
		return 0, ""
	}
	obj, err := models.AiModelManager.FetchById(rec.AiModelId)
	if err != nil {
		return 0, ""
	}
	mdl := obj.(*models.SAiModel)
	if mdl.Pricing == nil || mdl.Pricing.Unpriced() {
		return 0, ""
	}
	_ = totalInput
	return mdl.Pricing.CostMicro(uncached, rec.CacheReadTokens, rec.CacheCreationTokens, rec.CompletionTokens, rec.ReasoningTokens), mdl.Pricing.Currency
}

func decisionRequestsOfRecord(rec *chatlog.Record) int {
	if rec == nil {
		return 0
	}
	if rec.RoutingEnabled || rec.DecisionModel != "" || strings.TrimSpace(rec.DecisionRequest) != "" {
		return 1
	}
	return 0
}

func decisionOutcomeOfRecord(rec *chatlog.Record) string {
	if decisionRequestsOfRecord(rec) == 0 {
		return ""
	}
	if strings.TrimSpace(rec.RoutingError) != "" {
		return "error"
	}
	return "success"
}

func decisionFailuresOfRecord(rec *chatlog.Record) int {
	if decisionRequestsOfRecord(rec) == 0 || strings.TrimSpace(rec.RoutingError) == "" {
		return 0
	}
	return 1
}

func decisionFallbacksOfRecord(rec *chatlog.Record) int {
	if rec == nil {
		return 0
	}
	switch strings.TrimSpace(rec.RoutingMethod) {
	case "priority_fallback", "circuit_open":
		return 1
	default:
		return 0
	}
}

func usageSourceOfRecord(rec *chatlog.Record) string {
	if rec.UsageMissing {
		return "missing"
	}
	return "upstream"
}

func markAPILogForwardMode(rec *chatlog.Record, passthrough bool, adapter string) {
	if rec == nil {
		return
	}
	if passthrough {
		rec.ForwardMode = chatlog.ForwardModeDirect
		rec.ForwardAdapter = ""
		return
	}
	rec.ForwardMode = chatlog.ForwardModeTranslated
	rec.ForwardAdapter = strings.TrimSpace(adapter)
}

func failAPILogRecord(rec *chatlog.Record, status int, code string, err error) {
	if rec == nil {
		return
	}
	rec.StatusCode = status
	rec.Success = false
	rec.ErrorCode = code
	if err != nil {
		rec.ErrorMessage = err.Error()
	}
}

func fillAPILogFromBody(rec *chatlog.Record, dict *jsonutils.JSONDict) {
	if rec == nil || dict == nil {
		return
	}
	rec.ModelRequested, _ = dict.GetString("model")
	rec.Stream, _ = dict.Bool("stream")
	rec.ToolCallEnabled = dict.Contains("tools") || dict.Contains("tool_choice")
	if metadata, err := dict.Get("metadata"); err == nil {
		rec.Metadata = json.RawMessage([]byte(metadata.String()))
	}
	rec.RequestInput = extractAPILogRequestInput(dict)
}

func extractAPILogRequestInput(dict *jsonutils.JSONDict) string {
	if dict == nil {
		return ""
	}
	// Prefer the conversational payload Langfuse users expect to see.
	for _, key := range []string{"messages", "input", "prompt", "contents"} {
		if obj, err := dict.Get(key); err == nil && obj != nil {
			s := strings.TrimSpace(obj.String())
			if s != "" && s != "null" {
				return chatlog.TruncateBody(s)
			}
		}
	}
	return ""
}

func fillAPILogFromUpstream(rec *chatlog.Record, up *models.ChatUpstream) {
	if rec == nil || up == nil {
		return
	}
	rec.VirtualKey = up.VirtualKeyId
	rec.ProjectID = up.ProjectId
	rec.DomainID = up.DomainId
	rec.AiKey = up.AiKeyId
	rec.AiKeyName = up.AiKeyName
	rec.AiKeyPriority = up.AiKeyPriority
	rec.AiKeyWeight = up.AiKeyWeight
	rec.ModelFinal = up.UpstreamModel
	rec.Provider = up.ProviderKey
	rec.AiProviderId = up.AiProviderId
	rec.AiModelId = up.AiModelId
	rec.RouteId = up.RouteId
	rec.TargetId = up.TargetId
	rec.FallbackCount = up.FallbackCount
	rec.FallbackReason = up.FallbackReason
	if len(up.Attempts) > 0 {
		rec.Attempts = append([]chatlog.AttemptRecord(nil), up.Attempts...)
	} else {
		rec.Attempts = nil
	}
	if up.RoutingLog != nil {
		rec.RoutingEnabled = up.RoutingLog.Enabled
		rec.RoutingCandidates = up.RoutingLog.Candidates
		rec.RoutingSelectedModel = up.RoutingLog.SelectedModel
		rec.RoutingMethod = up.RoutingLog.Method
		rec.RoutingScores = up.RoutingLog.Scores
		rec.RoutingConfidence = up.RoutingLog.Confidence
		rec.RoutingReason = up.RoutingLog.Reason
		rec.RoutingLatencyMs = up.RoutingLog.LatencyMs
		rec.RoutingError = up.RoutingLog.Error
		rec.DecisionModel = up.RoutingLog.DecisionModel
		rec.DecisionRequest = up.RoutingLog.DecisionRequest
		rec.DecisionResponse = up.RoutingLog.DecisionResponse
		if rec.FallbackReason == "" && isDecisionFallbackMethod(up.RoutingLog.Method) {
			rec.FallbackCount++
			rec.FallbackReason = "decision_fallback:" + up.RoutingLog.Method
		}
	}
}

func isDecisionFallbackMethod(method string) bool {
	switch strings.TrimSpace(method) {
	case "priority_fallback", "circuit_open":
		return true
	default:
		return false
	}
}

// markAPILogFirstToken records the elapsed time from request start to the
// first token/content delta. It is idempotent and guarantees a positive value
// so the request detail page can distinguish recorded TTFT from legacy zero.
func markAPILogFirstToken(rec *chatlog.Record) {
	if rec == nil || !rec.Stream || rec.TTFTMs > 0 {
		return
	}
	elapsed := time.Since(rec.Timestamp).Milliseconds()
	if elapsed <= 0 {
		elapsed = 1
	}
	rec.TTFTMs = elapsed
}

func rawJSONHasValue(raw json.RawMessage) bool {
	value := strings.TrimSpace(string(raw))
	return value != "" && value != "null" && value != "[]" && value != "{}"
}

// openAIStreamChunkHasToken reports whether an OpenAI-compatible streaming
// chunk carries actual content, reasoning, or tool-call delta tokens.
func openAIStreamChunkHasToken(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content          string          `json:"content"`
				ReasoningContent string          `json:"reasoning_content"`
				Reasoning        string          `json:"reasoning"`
				ToolCalls        json.RawMessage `json:"tool_calls"`
				FunctionCall     json.RawMessage `json:"function_call"`
			} `json:"delta"`
			Message struct {
				Content   string          `json:"content"`
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil {
		return false
	}
	for i := range chunk.Choices {
		c := &chunk.Choices[i]
		if strings.TrimSpace(c.Delta.Content) != "" ||
			strings.TrimSpace(c.Delta.ReasoningContent) != "" ||
			strings.TrimSpace(c.Delta.Reasoning) != "" ||
			strings.TrimSpace(c.Text) != "" ||
			strings.TrimSpace(c.Message.Content) != "" ||
			rawJSONHasValue(c.Delta.ToolCalls) ||
			rawJSONHasValue(c.Delta.FunctionCall) ||
			rawJSONHasValue(c.Message.ToolCalls) {
			return true
		}
	}
	return false
}

// anthropicStreamEventHasToken reports whether an Anthropic SSE event carries
// content, thinking, or tool input delta tokens.
func anthropicStreamEventHasToken(event string, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	eventName := strings.ToLower(strings.TrimSpace(event))
	var payload struct {
		Type  string `json:"type"`
		Delta *struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		ContentBlock *struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			Input json.RawMessage `json:"input"`
		} `json:"content_block"`
	}
	_ = json.Unmarshal(data, &payload)
	payloadType := strings.ToLower(strings.TrimSpace(payload.Type))
	if payload.Delta != nil {
		if strings.TrimSpace(payload.Delta.Text) != "" ||
			strings.TrimSpace(payload.Delta.Thinking) != "" ||
			strings.TrimSpace(payload.Delta.PartialJSON) != "" {
			return true
		}
	}
	if eventName == "content_block_delta" || payloadType == "content_block_delta" {
		// Text/input_json/thinking deltas are token chunks. A content_block_delta
		// with only an empty delta is ignored by the checks above.
		if payload.Delta == nil {
			return true
		}
	}
	if payload.ContentBlock != nil {
		if strings.TrimSpace(payload.ContentBlock.Text) != "" ||
			rawJSONHasValue(payload.ContentBlock.Input) {
			return true
		}
	}
	return false
}

// responsesStreamEventHasToken reports whether an OpenAI Responses SSE event
// carries a token delta (text, reasoning, refusal, or function arguments).
func responsesStreamEventHasToken(event string, data []byte) bool {
	eventName := strings.ToLower(strings.TrimSpace(event))
	if eventName == "" && len(data) > 0 {
		var payload struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(data, &payload) == nil {
			eventName = strings.ToLower(strings.TrimSpace(payload.Type))
		}
	}
	if eventName == "" || strings.Contains(eventName, "usage") {
		return false
	}
	return strings.HasSuffix(eventName, ".delta")
}

func markAPILogSuccess(rec *chatlog.Record, body []byte) {
	if rec == nil {
		return
	}
	if len(body) > 0 {
		chatlog.FillUsageFromJSON(rec, body)
		setAPILogResponseOutput(rec, body)
	} else {
		rec.UsageMissing = true
	}
	rec.Success = true
	rec.StatusCode = http.StatusOK
}

func setAPILogResponseOutput(rec *chatlog.Record, body []byte) {
	if rec == nil || len(body) == 0 {
		return
	}
	// Prefer assistant message content when present; otherwise keep raw JSON.
	var out struct {
		Choices []struct {
			Message struct {
				Content   interface{}     `json:"content"`
				Role      string          `json:"role"`
				ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
		Output     interface{} `json:"output"`
		Content    interface{} `json:"content"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &out); err == nil {
		if len(out.Candidates) > 0 {
			var parts []string
			for _, c := range out.Candidates {
				for _, p := range c.Content.Parts {
					if strings.TrimSpace(p.Text) != "" {
						parts = append(parts, p.Text)
					}
				}
			}
			if len(parts) > 0 {
				rec.ResponseOutput = chatlog.TruncateBody(strings.Join(parts, ""))
				return
			}
		}
		if len(out.Choices) > 0 {
			msg := out.Choices[0].Message
			payload := map[string]interface{}{"role": firstNonEmptyStr(msg.Role, "assistant")}
			if msg.Content != nil {
				payload["content"] = msg.Content
			}
			if len(msg.ToolCalls) > 0 {
				payload["tool_calls"] = json.RawMessage(msg.ToolCalls)
			}
			if out.Choices[0].Text != "" && msg.Content == nil {
				payload["content"] = out.Choices[0].Text
			}
			if b, err := json.Marshal(payload); err == nil {
				rec.ResponseOutput = chatlog.TruncateBody(string(b))
				return
			}
		}
		if out.Output != nil {
			if b, err := json.Marshal(out.Output); err == nil {
				rec.ResponseOutput = chatlog.TruncateBody(string(b))
				return
			}
		}
		if out.Content != nil {
			if b, err := json.Marshal(out.Content); err == nil {
				rec.ResponseOutput = chatlog.TruncateBody(string(b))
				return
			}
		}
	}
	rec.ResponseOutput = chatlog.TruncateBody(string(body))
}

func appendAPILogStreamOutput(rec *chatlog.Record, data []byte) {
	if rec == nil || len(data) == 0 {
		return
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content          string          `json:"content"`
				ReasoningContent string          `json:"reasoning_content"`
				Reasoning        string          `json:"reasoning"`
				ToolCalls        json.RawMessage `json:"tool_calls,omitempty"`
			} `json:"delta"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Text string `json:"text"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &chunk); err != nil || len(chunk.Choices) == 0 {
		return
	}
	c := chunk.Choices[0]
	piece := c.Delta.Content
	if piece == "" {
		piece = c.Delta.ReasoningContent
	}
	if piece == "" {
		piece = c.Delta.Reasoning
	}
	if piece == "" {
		piece = c.Message.Content
	}
	if piece == "" {
		piece = c.Text
	}
	if piece == "" && rawJSONHasValue(c.Delta.ToolCalls) {
		piece = string(c.Delta.ToolCalls)
	}
	if piece == "" {
		return
	}
	markAPILogFirstToken(rec)
	if len(rec.ResponseOutput) >= chatlog.BodyMaxBytes {
		return
	}
	rec.ResponseOutput = chatlog.TruncateBody(rec.ResponseOutput + piece)
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func finishAPILogStream(rec *chatlog.Record, streamOK, sawUsage bool) {
	if rec == nil {
		return
	}
	rec.StatusCode = http.StatusOK
	if sawUsage {
		rec.UsageMissing = false
	} else {
		rec.UsageMissing = true
	}
	if streamOK {
		rec.Success = true
	}
}

func noteStreamUsage(rec *chatlog.Record, data []byte, sawUsage *bool) {
	if rec == nil || len(data) == 0 || sawUsage == nil {
		return
	}
	if chatlog.FillUsageFromJSON(rec, data) {
		*sawUsage = true
	}
}
