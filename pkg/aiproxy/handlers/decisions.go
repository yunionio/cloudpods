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
	"io"
	"net/http"

	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

// decisionsHandler implements decisions/systemone-compatible POST endpoints:
//
//	POST /ai/openai/v1/decisions
//	POST /ai/openai/v1/systemone
//
// Auth is the ai_virtual_key only (Authorization: Bearer <vk> or X-Ai-Virtual-Key).
// Optional X-Ai-Routing-Id pins which ai_routing decision backend/candidates to use.
func decisionsHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		httperrors.InvalidInputError(ctx, w, "only POST is supported")
		return
	}

	dbg := NewProxyDebugSession(ctx, "openai-decisions")
	dbg.ClientRequestNoBody(r)
	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		dbg.Error("read body: %v", err)
		httperrors.InvalidInputError(ctx, w, "read body: %v", err)
		return
	}

	vk := extractVirtualKey(r)
	if vk == "" {
		dbg.Error("missing virtual key")
		writePublicDecisionError(w, http.StatusUnauthorized, map[string]interface{}{
			"error": map[string]interface{}{
				"message": "missing ai virtual key (Authorization: Bearer <vk> or X-Ai-Virtual-Key)",
				"type":    "unauthorized",
				"code":    "unauthorized",
			},
		})
		return
	}

	userCred := auth.AdminCredential()
	out, err := models.RunPublicDecision(ctx, userCred, vk, extractRoutingId(r), raw)
	if err != nil {
		dbg.Error("decision: %v", err)
		status := models.PublicDecisionHTTPStatus(err)
		writePublicDecisionError(w, status, models.PublicDecisionErrorPayload(err))
		return
	}

	payload, err := json.Marshal(out)
	if err != nil {
		dbg.Error("marshal: %v", err)
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	dbg.ClientResponse(payload)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func writePublicDecisionError(w http.ResponseWriter, status int, payload map[string]interface{}) {
	if status <= 0 {
		status = http.StatusBadGateway
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
