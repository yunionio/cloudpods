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

package requestlog

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	// CurrentSchemaVersion is written into every new request log record.
	CurrentSchemaVersion = 3
	// BodyMaxBytes caps request/response payloads stored for Langfuse / request logs.
	BodyMaxBytes = 64 << 10
)

const (
	ForwardModeDirect     = "direct"
	ForwardModeTranslated = "translated"
)

// TruncateBody limits stored I/O payloads.
func TruncateBody(s string) string {
	if len(s) <= BodyMaxBytes {
		return s
	}
	return s[:BodyMaxBytes] + "...(truncated)"
}

// AttemptRecord captures one upstream business attempt or route-resolution skip.
type AttemptRecord struct {
	Seq                int    `json:"seq"`
	Stage              string `json:"stage,omitempty"`
	Outcome            string `json:"outcome,omitempty"`
	TargetId           string `json:"target_id,omitempty"`
	ModelId            string `json:"model_id,omitempty"`
	ModelKey           string `json:"model_key,omitempty"`
	ProviderId         string `json:"provider_id,omitempty"`
	ProviderKey        string `json:"provider_key,omitempty"`
	CredentialId       string `json:"credential_id,omitempty"`
	CredentialName     string `json:"credential_name,omitempty"`
	CredentialPriority int    `json:"credential_priority,omitempty"`
	CredentialWeight   int    `json:"credential_weight,omitempty"`
	HttpStatus         int    `json:"http_status,omitempty"`
	ErrorCode          string `json:"error_code,omitempty"`
	ErrorClass         string `json:"error_class,omitempty"`
	ErrorMessage       string `json:"error_message,omitempty"`
	ResponseBody       string `json:"response_body,omitempty"`
	FallbackReason     string `json:"fallback_reason,omitempty"`
	Action             string `json:"action,omitempty"`
	NextTargetId       string `json:"next_target_id,omitempty"`
	NextModelKey       string `json:"next_model_key,omitempty"`
	NextProviderKey    string `json:"next_provider_key,omitempty"`
	NextCredentialId   string `json:"next_credential_id,omitempty"`
	NextCredentialName string `json:"next_credential_name,omitempty"`
	LatencyMs          int64  `json:"latency_ms,omitempty"`
	InputTokens        int    `json:"input_tokens,omitempty"`
	OutputTokens       int    `json:"output_tokens,omitempty"`
	CacheRead          int    `json:"cache_read,omitempty"`
	CacheWrite         int    `json:"cache_write,omitempty"`
	Reasoning          int    `json:"reasoning,omitempty"`
}

// Record is the canonical request log record stored by request log backends.
type Record struct {
	SchemaVersion int `json:"schema_version,omitempty"`

	RequestID         string      `json:"request_id,omitempty"`
	ClientRequestID   string      `json:"client_request_id,omitempty"`
	TraceID           string      `json:"trace_id,omitempty"`
	UpstreamRequestID string      `json:"upstream_request_id,omitempty"`
	Timestamp         time.Time   `json:"timestamp"`
	CompletedAt       time.Time   `json:"completed_at,omitempty"`
	Method            string      `json:"method,omitempty"`
	Path              string      `json:"path,omitempty"`
	ForwardMode       string      `json:"forward_mode,omitempty"`
	ForwardAdapter    string      `json:"forward_adapter,omitempty"`
	Stream            bool        `json:"stream"`
	Client            string      `json:"client,omitempty"`
	Metadata          interface{} `json:"metadata,omitempty"`
	VirtualKey        string      `json:"virtual_key,omitempty"`
	ApiKeyName        string      `json:"api_key_name,omitempty"`
	ProjectID         string      `json:"project_id,omitempty"`
	DomainID          string      `json:"domain_id,omitempty"`
	AiKey             string      `json:"ai_key,omitempty"`
	AiKeyName         string      `json:"ai_key_name,omitempty"`
	AiKeyPriority     int         `json:"ai_key_priority,omitempty"`
	AiKeyWeight       int         `json:"ai_key_weight,omitempty"`
	ModelRequested    string      `json:"model_requested,omitempty"`
	ModelFinal        string      `json:"model_final,omitempty"`
	Provider          string      `json:"provider,omitempty"`
	AiProviderId      string      `json:"provider_id,omitempty"`
	AiModelId         string      `json:"model_id,omitempty"`
	RouteId           string      `json:"route_id,omitempty"`
	RouteName         string      `json:"route_name,omitempty"`
	TargetId          string      `json:"target_id,omitempty"`
	Success           bool        `json:"success"`
	StatusCode        int         `json:"status_code,omitempty"`
	ErrorCode         string      `json:"error_code,omitempty"`
	ErrorClass        string      `json:"error_class,omitempty"`
	ErrorMessage      string      `json:"error_message,omitempty"`
	LatencyMs         int64       `json:"latency_ms,omitempty"`
	TTFTMs            int64       `json:"ttft_ms,omitempty"`
	IsTest            bool        `json:"is_test,omitempty"`

	// FallbackCount / FallbackReason attribute key or decision fallbacks for this request.
	FallbackCount  int    `json:"fallback_count,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`

	PromptTokens        int    `json:"prompt_tokens,omitempty"`
	CompletionTokens    int    `json:"completion_tokens,omitempty"`
	TotalTokens         int    `json:"total_tokens,omitempty"`
	CachedTokens        int    `json:"cached_tokens,omitempty"`
	CacheReadTokens     int    `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens int    `json:"cache_creation_tokens,omitempty"`
	ReasoningTokens     int    `json:"reasoning_tokens,omitempty"`
	UsageMissing        bool   `json:"usage_missing,omitempty"`
	UsageSource         string `json:"usage_source,omitempty"`
	CostMicro           int64  `json:"cost_micro,omitempty"`
	Currency            string `json:"currency,omitempty"`

	RoutingEnabled       bool                   `json:"routing_enabled"`
	RoutingCandidates    []string               `json:"routing_candidates,omitempty"`
	RoutingSelectedModel string                 `json:"routing_selected_model,omitempty"`
	RoutingMethod        string                 `json:"routing_method,omitempty"`
	RoutingScores        map[string]interface{} `json:"routing_scores,omitempty"`
	RoutingConfidence    *float64               `json:"routing_confidence,omitempty"`
	RoutingReason        string                 `json:"routing_reason,omitempty"`
	RoutingLatencyMs     int64                  `json:"routing_latency_ms,omitempty"`
	RoutingError         string                 `json:"routing_error,omitempty"`
	// Decision* is the router-backend request/response (systemone/chat/http).
	DecisionModel    string `json:"decision_model,omitempty"`
	DecisionRequest  string `json:"decision_request,omitempty"`
	DecisionResponse string `json:"decision_response,omitempty"`

	DecisionRequests          int    `json:"decision_requests,omitempty"`
	DecisionFailures          int    `json:"decision_failures,omitempty"`
	DecisionOutcome           string `json:"decision_outcome,omitempty"`
	DecisionPriorityFallbacks int    `json:"decision_priority_fallbacks,omitempty"`

	HasFallback        bool `json:"has_fallback,omitempty"`
	AttemptsCount      int  `json:"attempts_count,omitempty"`
	HealthSkippedCount int  `json:"health_skipped_count,omitempty"`

	// RequestInput / ResponseOutput are Langfuse generation I/O for the client chat call.
	RequestInput   string `json:"request_input,omitempty"`
	ResponseOutput string `json:"response_output,omitempty"`

	ToolCallEnabled      bool            `json:"tool_call_enabled"`
	ToolCallCount        int             `json:"tool_call_count,omitempty"`
	ToolCallSuccessCount int             `json:"tool_call_success_count,omitempty"`
	ToolCallErrorCount   int             `json:"tool_call_error_count,omitempty"`
	ToolCalls            json.RawMessage `json:"tool_calls,omitempty"`

	Attempts []AttemptRecord `json:"attempts,omitempty"`
}

const (
	StatusSuccess  = "success"
	StatusDegraded = "degraded"
	StatusFailure  = "failure"
)

// HasFailedBusinessAttempt reports whether the request had a failed business
// attempt before eventually succeeding through retry/fallback.
func (r *Record) HasFailedBusinessAttempt() bool {
	if r == nil {
		return false
	}
	for i := range r.Attempts {
		att := &r.Attempts[i]
		if strings.EqualFold(strings.TrimSpace(att.Stage), "resolve") {
			continue
		}
		outcome := strings.ToLower(strings.TrimSpace(att.Outcome))
		if outcome == "skipped" {
			continue
		}
		if outcome == "failure" {
			return true
		}
		if outcome == "" && (att.ErrorCode != "" || att.ErrorClass != "" || att.HttpStatus >= 400) {
			return true
		}
	}
	return false
}

// Status derives the user-visible request status from the final outcome and
// attempt history: degraded means the request succeeded after retry/failover.
func (r *Record) Status() string {
	if r == nil {
		return StatusFailure
	}
	if !r.Success {
		return StatusFailure
	}
	if r.HasFallback || r.FallbackCount > 0 || r.HasFailedBusinessAttempt() {
		return StatusDegraded
	}
	return StatusSuccess
}

// Normalize sets defaults required before a record is persisted.
func (r *Record) Normalize() {
	if r == nil {
		return
	}
	if r.SchemaVersion == 0 {
		r.SchemaVersion = CurrentSchemaVersion
	}
}

// EnrichDerived fills derived summary fields used by query/list backends.
func (r *Record) EnrichDerived() {
	if r == nil {
		return
	}
	r.Normalize()
	if r.AttemptsCount == 0 {
		r.AttemptsCount = r.BusinessAttemptCount()
	}
	if r.FallbackCount > 0 {
		r.HasFallback = true
	}
	skipped := 0
	for i := range r.Attempts {
		att := &r.Attempts[i]
		stage := strings.ToLower(strings.TrimSpace(att.Stage))
		outcome := strings.ToLower(strings.TrimSpace(att.Outcome))
		if stage == "resolve" || outcome == "skipped" {
			skipped++
		}
	}
	if skipped > 0 {
		r.HealthSkippedCount = skipped
	}
	if r.UsageSource == "" {
		if r.UsageMissing {
			r.UsageSource = "missing"
		} else {
			r.UsageSource = "upstream"
		}
	}
	if r.DecisionRequests == 0 && (r.RoutingEnabled || r.DecisionModel != "" || strings.TrimSpace(r.DecisionRequest) != "") {
		r.DecisionRequests = 1
		r.DecisionOutcome = "success"
		if strings.TrimSpace(r.RoutingError) != "" {
			r.DecisionOutcome = "error"
			r.DecisionFailures = 1
		}
	}
	if r.DecisionOutcome == "" && r.DecisionRequests > 0 {
		r.DecisionOutcome = "success"
	}
	switch strings.TrimSpace(r.RoutingMethod) {
	case "priority_fallback", "circuit_open":
		if r.DecisionPriorityFallbacks == 0 {
			r.DecisionPriorityFallbacks = 1
		}
	}
}

// BusinessAttemptCount returns the number of actual upstream business attempts.
// Legacy records without structured attempts count as one attempt.
func (r *Record) BusinessAttemptCount() int {
	if r == nil {
		return 0
	}
	if len(r.Attempts) == 0 {
		return 1
	}
	count := 0
	for i := range r.Attempts {
		stage := strings.TrimSpace(r.Attempts[i].Stage)
		if stage == "" || stage == "business" {
			count++
		}
	}
	return count
}

// LastFailedAttempt returns the last failed attempt, if any.
func (r *Record) LastFailedAttempt() *AttemptRecord {
	if r == nil {
		return nil
	}
	for i := len(r.Attempts) - 1; i >= 0; i-- {
		att := &r.Attempts[i]
		outcome := strings.ToLower(strings.TrimSpace(att.Outcome))
		if outcome == "failure" || (outcome == "" && (att.ErrorCode != "" || att.ErrorClass != "" || att.HttpStatus >= 400)) {
			return att
		}
	}
	return nil
}

type usageDetailsPayload struct {
	CachedTokens        *int `json:"cached_tokens"`
	CacheCreationTokens *int `json:"cache_creation_tokens"`
}

type usagePayload struct {
	PromptTokens             *int                 `json:"prompt_tokens"`
	CompletionTokens         *int                 `json:"completion_tokens"`
	TotalTokens              *int                 `json:"total_tokens"`
	InputTokens              *int                 `json:"input_tokens"`
	OutputTokens             *int                 `json:"output_tokens"`
	CacheReadInputTokens     *int                 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens *int                 `json:"cache_creation_input_tokens"`
	PromptCacheHitTokens     *int                 `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens    *int                 `json:"prompt_cache_miss_tokens"`
	CachedTokens             *int                 `json:"cached_tokens"`
	CacheReadTokens          *int                 `json:"cache_read_tokens"`
	CacheWriteTokens         *int                 `json:"cache_write_tokens"`
	CacheCreationTokens      *int                 `json:"cache_creation_tokens"`
	PromptTokensDetails      *usageDetailsPayload `json:"prompt_tokens_details"`
	InputTokensDetails       *usageDetailsPayload `json:"input_tokens_details"`
	CompletionTokensDetails  *struct {
		ReasoningTokens *int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	OutputTokensDetails *struct {
		ReasoningTokens *int `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func firstPositiveIntPtr(vals ...*int) (int, bool) {
	var zeroPresent *int
	for _, v := range vals {
		if v == nil {
			continue
		}
		if *v > 0 {
			return *v, true
		}
		if zeroPresent == nil {
			zeroPresent = v
		}
	}
	if zeroPresent != nil {
		return *zeroPresent, true
	}
	return 0, false
}

// FillUsageFromJSON fills token usage from an upstream response body.
// Streaming APIs may report partial usage across multiple chunks/events; fields
// omitted from a later payload keep their previously parsed values.
func FillUsageFromJSON(rec *Record, data []byte) bool {
	var wrap struct {
		Usage   *usagePayload `json:"usage"`
		Message *struct {
			Usage *usagePayload `json:"usage"`
		} `json:"message"`
		Response *struct {
			Usage *usagePayload `json:"usage"`
		} `json:"response"`
		UsageMetadata *struct {
			PromptTokenCount        int `json:"promptTokenCount"`
			CandidatesTokenCount    int `json:"candidatesTokenCount"`
			TotalTokenCount         int `json:"totalTokenCount"`
			CachedContentTokenCount int `json:"cachedContentTokenCount"`
			ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
		} `json:"usageMetadata"`
	}
	if rec == nil {
		return false
	}
	if err := json.Unmarshal(data, &wrap); err != nil {
		rec.UsageMissing = true
		return false
	}
	if wrap.Usage == nil && wrap.Message == nil && wrap.Response == nil && wrap.UsageMetadata != nil {
		gm := wrap.UsageMetadata
		if gm.PromptTokenCount <= 0 && gm.CandidatesTokenCount <= 0 && gm.TotalTokenCount <= 0 &&
			gm.CachedContentTokenCount <= 0 && gm.ThoughtsTokenCount <= 0 {
			rec.UsageMissing = true
			return false
		}
		rec.PromptTokens = gm.PromptTokenCount
		rec.CompletionTokens = gm.CandidatesTokenCount
		rec.TotalTokens = gm.TotalTokenCount
		if rec.TotalTokens <= 0 {
			rec.TotalTokens = rec.PromptTokens + rec.CompletionTokens
		}
		rec.CacheReadTokens = gm.CachedContentTokenCount
		rec.CachedTokens = rec.CacheReadTokens
		rec.ReasoningTokens = gm.ThoughtsTokenCount
		rec.UsageMissing = false
		rec.UsageSource = "upstream"
		return true
	}
	u := wrap.Usage
	if u == nil && wrap.Message != nil {
		u = wrap.Message.Usage
	}
	if u == nil && wrap.Response != nil {
		u = wrap.Response.Usage
	}
	if u == nil {
		rec.UsageMissing = true
		return false
	}
	prompt, promptPresent := firstPositiveIntPtr(u.PromptTokens, u.InputTokens)
	completion, completionPresent := firstPositiveIntPtr(u.CompletionTokens, u.OutputTokens)
	total, totalPresent := firstPositiveIntPtr(u.TotalTokens)

	promptDetailsCached := (*int)(nil)
	promptDetailsCreation := (*int)(nil)
	if u.PromptTokensDetails != nil {
		promptDetailsCached = u.PromptTokensDetails.CachedTokens
		promptDetailsCreation = u.PromptTokensDetails.CacheCreationTokens
	}
	inputDetailsCached := (*int)(nil)
	inputDetailsCreation := (*int)(nil)
	if u.InputTokensDetails != nil {
		inputDetailsCached = u.InputTokensDetails.CachedTokens
		inputDetailsCreation = u.InputTokensDetails.CacheCreationTokens
	}
	cacheRead, cacheReadPresent := firstPositiveIntPtr(
		u.CacheReadInputTokens,
		u.PromptCacheHitTokens,
		promptDetailsCached,
		inputDetailsCached,
		u.CacheReadTokens,
		u.CachedTokens,
	)
	cacheCreation, cacheCreationPresent := firstPositiveIntPtr(
		u.CacheCreationInputTokens,
		u.CacheCreationTokens,
		u.CacheWriteTokens,
		promptDetailsCreation,
		inputDetailsCreation,
	)

	if prompt <= 0 && completion <= 0 && total <= 0 && cacheRead <= 0 && cacheCreation <= 0 {
		if rec.PromptTokens == 0 && rec.CompletionTokens == 0 && rec.TotalTokens == 0 &&
			rec.CacheReadTokens == 0 && rec.CacheCreationTokens == 0 {
			rec.UsageMissing = true
		}
		return false
	}

	if promptPresent {
		rec.PromptTokens = prompt
	}
	if completionPresent {
		rec.CompletionTokens = completion
	}
	if totalPresent && total > 0 {
		rec.TotalTokens = total
	} else {
		rec.TotalTokens = rec.PromptTokens + rec.CompletionTokens
	}
	if cacheReadPresent {
		rec.CacheReadTokens = cacheRead
	}
	if cacheCreationPresent {
		rec.CacheCreationTokens = cacheCreation
	}
	rec.CachedTokens = rec.CacheReadTokens
	if rec.CachedTokens <= 0 {
		rec.CachedTokens = rec.CacheCreationTokens
	}

	reasoning, reasoningPresent := firstPositiveIntPtr(
		func() *int {
			if u.CompletionTokensDetails != nil {
				return u.CompletionTokensDetails.ReasoningTokens
			}
			return nil
		}(),
		func() *int {
			if u.OutputTokensDetails != nil {
				return u.OutputTokensDetails.ReasoningTokens
			}
			return nil
		}(),
	)
	if reasoningPresent {
		rec.ReasoningTokens = reasoning
	}

	rec.UsageMissing = false
	rec.UsageSource = "upstream"
	return true
}

// FillToolCallsFromJSON fills tool call counters from an upstream response body.
func FillToolCallsFromJSON(rec *Record, data []byte) bool {
	var wrap struct {
		Choices []struct {
			Message struct {
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"message"`
			Delta struct {
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if rec == nil || json.Unmarshal(data, &wrap) != nil {
		return false
	}
	var calls []json.RawMessage
	for _, c := range wrap.Choices {
		for _, raw := range []json.RawMessage{c.Message.ToolCalls, c.Delta.ToolCalls} {
			if len(raw) == 0 || string(raw) == "null" {
				continue
			}
			var arr []json.RawMessage
			if json.Unmarshal(raw, &arr) == nil {
				calls = append(calls, arr...)
			}
		}
	}
	if len(calls) == 0 {
		return false
	}
	rec.ToolCallCount += len(calls)
	rec.ToolCallSuccessCount += len(calls)
	rec.ToolCalls, _ = json.Marshal(calls)
	return true
}
