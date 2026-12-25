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
	"fmt"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
)

type upstreamRequestBuilder func() (*upstream.Request, error)

func truncateAttemptText(value string, max int) string {
	value = strings.TrimSpace(value)
	if value == "" || max <= 0 || len(value) <= max {
		return value
	}
	return value[:max] + fmt.Sprintf("...(truncated, total=%d)", len(value))
}

func extractUpstreamErrorCode(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var wrap struct {
		Error struct {
			Code interface{} `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &wrap) != nil || wrap.Error.Code == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(wrap.Error.Code))
}

func classifyAttemptStatus(status int) string {
	switch {
	case status <= 0:
		return "network_error"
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

func fillAttemptError(att *chatlog.AttemptRecord, uerr *upstream.Error) {
	if att == nil {
		return
	}
	att.Outcome = "failure"
	if uerr == nil {
		return
	}
	status := upstreamErrorStatusCode(uerr)
	att.HttpStatus = status
	class := strings.TrimSpace(uerr.ErrorClass)
	if class == "" {
		class = classifyAttemptStatus(status)
	}
	att.ErrorClass = class
	message := strings.TrimSpace(uerr.Message)
	if message == "" {
		message = strings.TrimSpace(uerr.Error())
	}
	att.ErrorMessage = truncateAttemptText(message, 1024)
	if len(uerr.Body) > 0 {
		att.ResponseBody = truncateAttemptText(string(uerr.Body), 1024)
	}
	code := extractUpstreamErrorCode(uerr.Body)
	if code == "" {
		switch class {
		case "rate_limit":
			code = "rate_limit"
		case "auth":
			code = "auth_error"
		case "quota":
			code = "quota_exhausted"
		case "timeout":
			code = "timeout"
		case "network_error":
			code = "network_error"
		case "server":
			code = "upstream_server_error"
		case "request_error":
			code = "request_error"
		case "client":
			code = "upstream_client_error"
		default:
			if status > 0 {
				code = fmt.Sprintf("upstream_http_%d", status)
			} else {
				code = "upstream_error"
			}
		}
	}
	att.ErrorCode = code
}

func completeUpstreamAttempt(up *models.ChatUpstream, att *chatlog.AttemptRecord, started time.Time, uerr *upstream.Error) int {
	if att == nil {
		att = &chatlog.AttemptRecord{Stage: "business"}
	}
	att.LatencyMs = time.Since(started).Milliseconds()
	if uerr == nil {
		att.Outcome = "success"
	} else {
		fillAttemptError(att, uerr)
	}
	return up.AppendAttempt(*att)
}

func recordBuildAttemptFailure(up *models.ChatUpstream, err error) *upstream.Error {
	att := up.NewAttemptRecord("business")
	att.Outcome = "failure"
	att.ErrorClass = "request_error"
	att.ErrorCode = "build_request_failed"
	att.ErrorMessage = truncateAttemptText(err.Error(), 1024)
	up.AppendAttempt(att)
	return &upstream.Error{StatusCode: http.StatusBadRequest, Message: err.Error(), ErrorClass: "request_error"}
}

func markAttemptSwitchResult(up *models.ChatUpstream, idx int, prevTargetId string) {
	if up == nil || idx < 0 || idx >= len(up.Attempts) {
		return
	}
	reason := "key_failover"
	if up.TargetId != prevTargetId {
		reason = "target_failover"
	}
	up.Attempts[idx].FallbackReason = reason
	up.Attempts[idx].NextTargetId = up.TargetId
	up.Attempts[idx].NextModelKey = up.UpstreamModel
	up.Attempts[idx].NextProviderKey = up.ProviderKey
	up.Attempts[idx].NextCredentialId = up.AiKeyId
	up.Attempts[idx].NextCredentialName = up.AiKeyName
}

func markAttemptFailureStop(up *models.ChatUpstream, idx int, reason string) {
	if up == nil || idx < 0 || idx >= len(up.Attempts) {
		return
	}
	up.Attempts[idx].FallbackReason = reason
}

func upstreamFailureClass(uerr *upstream.Error) string {
	if uerr == nil {
		return ""
	}
	if class := strings.ToLower(strings.TrimSpace(uerr.ErrorClass)); class != "" {
		return class
	}
	return classifyAttemptStatus(upstreamErrorStatusCode(uerr))
}

// isRetryableUpstreamCredentialFailure reports whether the upstream failure
// should update credential health and may retry another credential on the
// current target. Upstream client 4xx errors do not mark credentials unhealthy,
// but still advance to the next route target.
func isRetryableUpstreamCredentialFailure(uerr *upstream.Error) bool {
	if uerr == nil {
		return false
	}
	switch upstreamFailureClass(uerr) {
	case "auth", "rate_limit", "quota", "timeout", "network_error", "server":
		return true
	case "client", "request_error":
		return false
	default:
		return models.IsRetryableAiKeyUpstreamStatus(upstreamErrorStatusCode(uerr))
	}
}

func upstreamCredentialFailureHealthStatus(uerr *upstream.Error) int {
	if uerr == nil {
		return 0
	}
	status := upstreamErrorStatusCode(uerr)
	if status > 0 && models.IsRetryableAiKeyUpstreamStatus(status) {
		return status
	}
	switch upstreamFailureClass(uerr) {
	case "auth":
		return http.StatusUnauthorized
	case "rate_limit":
		return http.StatusTooManyRequests
	case "quota":
		return http.StatusPaymentRequired
	case "timeout", "network_error":
		return http.StatusGatewayTimeout
	case "server":
		return http.StatusBadGateway
	default:
		return status
	}
}

func advanceUpstreamFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	uerr *upstream.Error,
	attempt, idx int,
	tried map[string]bool,
) bool {
	if up == nil || uerr == nil {
		return false
	}
	if ctx.Err() != nil {
		markAttemptFailureStop(up, idx, "request_canceled")
		return false
	}
	credentialFailure := isRetryableUpstreamCredentialFailure(uerr)
	if credentialFailure {
		models.RecordAiKeyFailureWithReason(
			up.AiKeyId,
			upstreamCredentialFailureHealthStatus(uerr),
			aiRequestIDFromContext(ctx),
			upstreamFailureReason(uerr),
		)
	}
	if attempt+1 >= up.MaxAttemptsOr() {
		markAttemptFailureStop(up, idx, "attempt_limit_reached")
		return false
	}
	prevTargetId := up.TargetId
	if credentialFailure {
		if err := models.RepickUpstreamCredentialOrTarget(up, tried); err != nil {
			markAttemptFailureStop(up, idx, "no_available_credential_or_target")
			return false
		}
	} else {
		switched, err := up.SwitchToNextTarget(tried)
		if err != nil || !switched {
			markAttemptFailureStop(up, idx, "no_available_credential_or_target")
			return false
		}
	}
	markAttemptSwitchResult(up, idx, prevTargetId)
	if up.AiKeyId != "" {
		tried[up.AiKeyId] = true
	}
	return true
}

func upstreamFailureReason(uerr *upstream.Error) string {
	if uerr == nil {
		return ""
	}
	if msg := strings.TrimSpace(uerr.Message); msg != "" {
		return msg
	}
	if len(uerr.Body) > 0 {
		if _, msg := parseUpstreamErrorInfo(uerr.Body); strings.TrimSpace(msg) != "" {
			return msg
		}
	}
	return strings.TrimSpace(uerr.Error())
}

func upstreamWithKeyFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	timeout time.Duration,
	build upstreamRequestBuilder,
) (*upstream.Response, *upstream.Error) {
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
		resp, uerr := upstream.ChatCompletion(reqCtx, upReq)
		cancel()
		idx := completeUpstreamAttempt(up, &att, started, uerr)
		if uerr == nil {
			models.RecordAiKeySuccess(up.AiKeyId, aiRequestIDFromContext(ctx))
			return resp, nil
		}
		last = uerr
		if !advanceUpstreamFailover(ctx, up, uerr, attempt, idx, tried) {
			break
		}
	}
	return nil, last
}

type streamChunkProducer func(ctx context.Context, upReq *upstream.Request) (<-chan upstream.StreamChunk, *upstream.Error)

func upstreamStreamWithKeyFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	timeout time.Duration,
	build upstreamRequestBuilder,
	produce streamChunkProducer,
) (<-chan upstream.StreamChunk, *upstream.Error) {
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
		ch, uerr := produce(reqCtx, upReq)
		if uerr != nil {
			cancel()
		} else {
			ch = streamChunksWithCancel(ch, cancel)
		}
		idx := completeUpstreamAttempt(up, &att, started, uerr)
		if uerr == nil {
			return ch, nil
		}
		last = uerr
		if !advanceUpstreamFailover(ctx, up, uerr, attempt, idx, tried) {
			break
		}
	}
	return nil, last
}

type rawSSEProducer func(ctx context.Context, upReq *upstream.Request) (<-chan upstream.RawSSEEvent, *upstream.Error)

func upstreamRawStreamWithKeyFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	timeout time.Duration,
	build upstreamRequestBuilder,
	produce rawSSEProducer,
) (<-chan upstream.RawSSEEvent, *upstream.Error) {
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
		ch, uerr := produce(reqCtx, upReq)
		if uerr != nil {
			cancel()
		} else {
			ch = rawSSEWithCancel(ch, cancel)
		}
		idx := completeUpstreamAttempt(up, &att, started, uerr)
		if uerr == nil {
			return ch, nil
		}
		last = uerr
		if !advanceUpstreamFailover(ctx, up, uerr, attempt, idx, tried) {
			break
		}
	}
	return nil, last
}

func rawSSEWithCancel(ch <-chan upstream.RawSSEEvent, cancel context.CancelFunc) <-chan upstream.RawSSEEvent {
	out := make(chan upstream.RawSSEEvent, 16)
	go func() {
		defer cancel()
		defer close(out)
		for evt := range ch {
			out <- evt
		}
	}()
	return out
}

type upstreamStreamProduceResult struct {
	rawCh   <-chan upstream.RawSSEEvent
	chunkCh <-chan upstream.StreamChunk
}

type upstreamAdaptiveStreamProducer func(ctx context.Context, upReq *upstream.Request) (upstreamStreamProduceResult, *upstream.Error)

// upstreamAdaptiveStreamWithFailover retries key and route-target failover for
// stream endpoints whose stream representation depends on the final target
// (for example Anthropic passthrough vs OpenAI-compatible translation).
func upstreamAdaptiveStreamWithFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	timeout time.Duration,
	build upstreamRequestBuilder,
	produce upstreamAdaptiveStreamProducer,
) (upstreamStreamProduceResult, *upstream.Error) {
	tried := make(map[string]bool)
	if up.AiKeyId != "" {
		tried[up.AiKeyId] = true
	}
	var zero upstreamStreamProduceResult
	var last *upstream.Error
	for attempt := 0; attempt < up.MaxAttemptsOr(); attempt++ {
		upReq, err := build()
		if err != nil {
			return zero, recordBuildAttemptFailure(up, err)
		}
		att := up.NewAttemptRecord("business")
		started := time.Now()
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		res, uerr := produce(reqCtx, upReq)
		if uerr == nil {
			switch {
			case res.rawCh != nil:
				res.rawCh = rawSSEWithCancel(res.rawCh, cancel)
			case res.chunkCh != nil:
				res.chunkCh = streamChunksWithCancel(res.chunkCh, cancel)
			default:
				cancel()
			}
		} else {
			cancel()
		}
		idx := completeUpstreamAttempt(up, &att, started, uerr)
		if uerr == nil {
			return res, nil
		}
		last = uerr
		if !advanceUpstreamFailover(ctx, up, uerr, attempt, idx, tried) {
			break
		}
	}
	return zero, last
}
