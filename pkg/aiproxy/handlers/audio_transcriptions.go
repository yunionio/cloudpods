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
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/providers"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/openai"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

const (
	transcriptionUpstreamTimeout = 180 * time.Second
	transcriptionMaxMemory       = 64 << 20 // 64 MiB
)

// audioTranscriptionsHandler implements OpenAI-compatible POST /openai/v1/audio/transcriptions.
// Requests are multipart/form-data; successful responses are typically JSON {"text":"..."}.
func audioTranscriptionsHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := newAPILogRecord(ctx, r, start)
	defer finishAPILogRecord(rec, start)

	if r.Method != http.MethodPost {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_method", nil)
		httperrors.InvalidInputError(ctx, w, "only POST is supported")
		return
	}

	if err := r.ParseMultipartForm(transcriptionMaxMemory); err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_multipart", err)
		httperrors.InvalidInputError(ctx, w, "invalid multipart body: %v", err)
		return
	}
	form := r.MultipartForm
	if form == nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_multipart", nil)
		httperrors.InvalidInputError(ctx, w, "multipart form is required")
		return
	}
	defer form.RemoveAll()

	if err := openai.ValidateTranscriptionForm(form); err != nil {
		failAPILogRecord(rec, http.StatusBadRequest, "invalid_request", err)
		httperrors.InvalidInputError(ctx, w, "%v", err)
		return
	}

	model := strings.TrimSpace(form.Value["model"][0])
	dict := jsonutils.NewDict()
	dict.Set("model", jsonutils.NewString(model))
	if langs := form.Value["language"]; len(langs) > 0 && strings.TrimSpace(langs[0]) != "" {
		dict.Set("language", jsonutils.NewString(strings.TrimSpace(langs[0])))
	}
	fillAPILogFromBody(rec, dict)
	rec.Stream = false

	dbg := NewProxyDebugSession(ctx, "openai-audio-transcriptions")
	dbg.ClientRequest(r, dict, nil, false)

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
	markAPILogForwardMode(rec, true, "")

	if err := up.AllowsKind(models.UpstreamKindTranscription); err != nil {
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

	if _, _, err := openai.RebuildTranscriptionMultipart(form, up.UpstreamModel); err != nil {
		dbg.Error("rebuild multipart: %v", err)
		failAPILogRecord(rec, http.StatusBadRequest, "rebuild_multipart", err)
		httperrors.InvalidInputError(ctx, w, "%v", err)
		return
	}

	buildUpstream := func() (*upstream.Request, error) {
		multipartBody, contentType, err := openai.RebuildTranscriptionMultipart(form, up.UpstreamModel)
		if err != nil {
			return nil, err
		}
		req, err := buildTranscriptionUpstream(up, multipartBody, contentType)
		if err == nil {
			dbg.UpstreamRequest(req)
		}
		return req, err
	}

	resp, uerr := upstreamWithKeyFailover(ctx, up, transcriptionUpstreamTimeout, buildUpstream)
	fillAPILogFromUpstream(rec, up)
	if uerr != nil {
		dbg.Error("upstream error status=%d body=%s", uerr.StatusCode, truncateLogBytes(uerr.Body, proxyDebugLogMax))
		recordUpstreamError(rec, uerr)
		writeUpstreamError(ctx, w, uerr)
		return
	}
	dbg.UpstreamResponse(resp.Body)
	out := resp.Body
	dbg.ClientResponse(out)
	markAPILogSuccess(rec, out)

	ct := strings.TrimSpace(resp.ContentType)
	if ct == "" {
		ct = "application/json"
	}
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func buildTranscriptionUpstream(up *models.ChatUpstream, multipartBody []byte, contentType string) (*upstream.Request, error) {
	prov := providers.GetTranscription(up.ProviderKey)
	httpReq, err := prov.BuildTranscriptionRequest(up.ProviderContext(), multipartBody, contentType)
	if err != nil {
		return nil, err
	}
	return providers.ToUpstreamRequest(httpReq, up.APIKey), nil
}
