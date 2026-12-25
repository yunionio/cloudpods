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
	"fmt"
	"io"
	"net/http"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/providers"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

// completionsHandler implements OpenAI-compatible POST /openai/v1/completions.
func completionsHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := newAPILogRecord(ctx, r, start)
	defer finishAPILogRecord(rec, start)

	if r.Method != http.MethodPost {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_method", nil)
		httperrors.InvalidInputError(ctx, w, "only POST is supported")
		return
	}

	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "read_body", err)
		httperrors.InvalidInputError(ctx, w, "read body: %v", err)
		return
	}

	body, err := jsonutils.Parse(raw)
	if err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_json", err)
		httperrors.InvalidInputError(ctx, w, "invalid JSON body: %v", err)
		return
	}
	dict, ok := body.(*jsonutils.JSONDict)
	if !ok {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_body", nil)
		httperrors.InvalidInputError(ctx, w, "body must be a JSON object")
		return
	}
	fillAPILogFromBody(rec, dict)

	dbg := NewProxyDebugSession(ctx, "openai-completions")
	dbg.ClientRequest(r, dict, nil, rec.Stream)

	vk := extractVirtualKey(r)
	userCred := auth.AdminCredential()
	up, err := models.ResolveChatUpstreamForProtocol(ctx, userCred, vk, dict, extractRoutingId(r), api.ProviderAPIModeOpenAI)
	if err != nil {
		dbg.Error("resolve upstream: %v", err)
		fillAPILogFromUpstream(rec, up)
		failAPILogRecord(rec, http.StatusInternalServerError, "resolve_upstream", err)
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	dbg.RoutingResolved(dict, up)
	fillAPILogFromUpstream(rec, up)

	if err := up.AllowsKind(models.UpstreamKindCompletions); err != nil {
		dbg.Error("capability check: %v", err)
		failAPILogRecord(rec, http.StatusBadRequest, "capability", err)
		httperrors.InvalidInputError(ctx, w, "%v", err)
		return
	}

	if err := models.AdmitVirtualKeyRequest(ctx, up.VirtualKeyId, time.Now().UTC()); err != nil {
		dbg.Error("rate limit: %v", err)
		failAPILogRecord(rec, aiProxyErrorStatus(err), aiProxyErrorCode(err), err)
		writeAIProxyError(ctx, w, err)
		return
	}
	var vkLim *api.SAiVirtualKeyLimits
	if up.MaxTokensPerRequest > 0 {
		vkLim = &api.SAiVirtualKeyLimits{
			MaxTokensPerRequest: up.MaxTokensPerRequest,
		}
	}
	if err := models.EnforceVirtualKeyMaxTokens(dict, vkLim); err != nil {
		dbg.Error("max tokens: %v", err)
		failAPILogRecord(rec, http.StatusInternalServerError, "max_tokens", err)
		httperrors.GeneralServerError(ctx, w, err)
		return
	}

	compProv, err := providers.GetCompletions(up.ProviderKey)
	if err != nil {
		dbg.Error("completions provider: %v", err)
		failAPILogRecord(rec, http.StatusBadRequest, "provider_request", err)
		httperrors.InvalidInputError(ctx, w, "%v", err)
		return
	}
	markAPILogCompletionsForwardMode(rec, up, compProv)

	isStream := rec.Stream
	if _, err := compProv.BuildCompletionsRequest(up.ProviderContext(), dict, isStream); err != nil {
		dbg.Error("provider request: %v", err)
		failAPILogRecord(rec, http.StatusBadRequest, "provider_request", err)
		httperrors.InvalidInputError(ctx, w, "provider request: %v", err)
		return
	}

	timeout := 120 * time.Second
	if isStream {
		timeout = 2 * time.Hour
	}

	if !isStream {
		resp, uerr := completionsWithKeyFailover(ctx, up, dict, isStream, timeout, dbg)
		fillAPILogFromUpstream(rec, up)
		compProv, _ = providers.GetCompletions(up.ProviderKey)
		markAPILogCompletionsForwardMode(rec, up, compProv)
		if uerr != nil {
			dbg.Error("upstream error status=%d body=%s", uerr.StatusCode, truncateLogBytes(uerr.Body, proxyDebugLogMax))
			recordUpstreamError(rec, uerr)
			writeUpstreamError(ctx, w, uerr)
			return
		}
		dbg.UpstreamResponse(resp.Body)
		out := resp.Body
		if norm, nerr := compProv.NormalizeCompletionsResponse(out); nerr == nil && len(norm) > 0 {
			out = norm
		}
		dbg.ClientResponse(out)
		markAPILogSuccess(rec, out)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)
		return
	}

	ch, uerr := completionsStreamWithKeyFailover(ctx, up, dict, isStream, timeout, dbg)
	fillAPILogFromUpstream(rec, up)
	markAPILogCompletionsForwardMode(rec, up, nil)
	if uerr != nil {
		dbg.Error("upstream stream error status=%d body=%s", uerr.StatusCode, truncateLogBytes(uerr.Body, proxyDebugLogMax))
		recordUpstreamError(rec, uerr)
		writeUpstreamError(ctx, w, uerr)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flushIf(w)

	streamOK := true
	sawUsage := false
	clientSeq := 0
	for chunk := range ch {
		if chunk.Done {
			break
		}
		if len(chunk.Data) == 0 {
			continue
		}
		if bytes.Contains(chunk.Data, []byte(`"usage"`)) {
			noteStreamUsage(rec, chunk.Data, &sawUsage)
		}
		appendAPILogStreamOutput(rec, chunk.Data)
		if isUpstreamErrorChunk(chunk.Data) {
			dbg.Error("upstream stream error chunk: %s", truncateLogBytes(chunk.Data, proxyDebugLogMax))
			streamOK = false
			rec.Success = false
			rec.ErrorCode, rec.ErrorMessage = parseUpstreamErrorInfo(chunk.Data)
			models.RecordAiKeyFailureWithReason(up.AiKeyId, parseUpstreamErrorStatus(chunk.Data), rec.RequestID, rec.ErrorMessage)
			clientSeq++
			dbg.ClientStreamData(clientSeq, chunk.Data)
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk.Data)
			flushIf(w)
			break
		}
		clientSeq++
		dbg.ClientStreamData(clientSeq, chunk.Data)
		_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk.Data)
		flushIf(w)
	}
	_, _ = fmt.Fprintf(w, "data: [DONE]\n\n")
	flushIf(w)
	finishAPILogStream(rec, streamOK, sawUsage)
	if streamOK {
		models.RecordAiKeySuccess(up.AiKeyId, rec.RequestID)
	}
}

func markAPILogCompletionsForwardMode(rec *chatlog.Record, up *models.ChatUpstream, compProv providers.CompletionsProvider) {
	if rec == nil || up == nil {
		return
	}
	if compProv == nil {
		resolved, err := providers.GetCompletions(up.ProviderKey)
		if err != nil {
			return
		}
		compProv = resolved
	}
	passthrough := compProv.OpenAICompletionsStreamPassthrough()
	adapter := ""
	if !passthrough {
		adapter = "completions_" + up.ProviderKey
	}
	markAPILogForwardMode(rec, passthrough, adapter)
}

func completionsWithKeyFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	dict *jsonutils.JSONDict,
	stream bool,
	timeout time.Duration,
	dbg *ProxyDebugSession,
) (*upstream.Response, *upstream.Error) {
	tried := make(map[string]bool)
	if up.AiKeyId != "" {
		tried[up.AiKeyId] = true
	}
	var last *upstream.Error
	for attempt := 0; attempt < up.MaxAttemptsOr(); attempt++ {
		upReq, err := buildCompletionsUpstream(up, dict, stream)
		if err != nil {
			return nil, recordBuildAttemptFailure(up, err)
		}
		dbg.UpstreamRequest(upReq)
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

func completionsStreamWithKeyFailover(
	ctx context.Context,
	up *models.ChatUpstream,
	dict *jsonutils.JSONDict,
	stream bool,
	timeout time.Duration,
	dbg *ProxyDebugSession,
) (<-chan upstream.StreamChunk, *upstream.Error) {
	tried := make(map[string]bool)
	if up.AiKeyId != "" {
		tried[up.AiKeyId] = true
	}
	var last *upstream.Error
	for attempt := 0; attempt < up.MaxAttemptsOr(); attempt++ {
		upReq, err := buildCompletionsUpstream(up, dict, stream)
		if err != nil {
			return nil, recordBuildAttemptFailure(up, err)
		}
		dbg.UpstreamRequest(upReq)
		att := up.NewAttemptRecord("business")
		started := time.Now()
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		var ch <-chan upstream.StreamChunk
		var uerr *upstream.Error
		currentProv, pErr := providers.GetCompletions(up.ProviderKey)
		if pErr != nil {
			cancel()
			att.Outcome = "failure"
			att.ErrorClass = "request_error"
			att.ErrorCode = "provider_not_supported"
			att.ErrorMessage = pErr.Error()
			up.AppendAttempt(att)
			return nil, &upstream.Error{StatusCode: http.StatusBadRequest, Message: pErr.Error(), ErrorClass: "request_error"}
		}
		if currentProv.OpenAICompletionsStreamPassthrough() {
			ch, uerr = upstream.ChatCompletionStream(reqCtx, upReq)
		} else {
			cancel()
			att.Outcome = "failure"
			att.ErrorClass = "client"
			att.ErrorCode = "stream_not_supported"
			att.ErrorMessage = "streaming completions not supported for provider"
			up.AppendAttempt(att)
			return nil, &upstream.Error{StatusCode: http.StatusBadRequest, Message: att.ErrorMessage, ErrorClass: "client"}
		}
		if uerr != nil {
			cancel()
		} else {
			out := make(chan upstream.StreamChunk, 16)
			go func() {
				defer cancel()
				defer close(out)
				seq := 0
				for chunk := range ch {
					if len(chunk.Data) > 0 {
						seq++
						dbg.UpstreamStreamChunk(seq, chunk.Data)
					}
					out <- chunk
				}
			}()
			ch = out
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

func buildCompletionsUpstream(up *models.ChatUpstream, dict *jsonutils.JSONDict, isStream bool) (*upstream.Request, error) {
	compProv, err := providers.GetCompletions(up.ProviderKey)
	if err != nil {
		return nil, err
	}
	httpReq, err := compProv.BuildCompletionsRequest(up.ProviderContext(), dict, isStream)
	if err != nil {
		return nil, err
	}
	return providers.ToUpstreamRequest(httpReq, up.APIKey), nil
}
