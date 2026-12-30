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
	"encoding/json"
	"fmt"
	"strings"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
)

const fallbackReasonStreamStartedNoFallback = "stream_started_no_fallback"

type upstreamErrorDetail struct {
	Type      string
	Code      string
	Message   string
	RequestID string
}

func upstreamErrorScalarText(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func parseUpstreamErrorDetail(data []byte) upstreamErrorDetail {
	raw := strings.TrimSpace(string(data))
	detail := upstreamErrorDetail{}
	if raw == "" {
		return detail
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		detail.Message = raw
		return detail
	}
	var topType, topMessage, topRequestID string
	if v, ok := top["type"]; ok {
		_ = json.Unmarshal(v, &topType)
	}
	if v, ok := top["message"]; ok {
		_ = json.Unmarshal(v, &topMessage)
	}
	if v, ok := top["request_id"]; ok {
		_ = json.Unmarshal(v, &topRequestID)
	}
	detail.Type = strings.TrimSpace(topType)
	if detail.Type == "error" {
		detail.Type = ""
	}
	detail.Message = strings.TrimSpace(topMessage)
	detail.RequestID = strings.TrimSpace(topRequestID)
	if rawErr, ok := top["error"]; ok && len(rawErr) > 0 {
		var errStr string
		if json.Unmarshal(rawErr, &errStr) == nil {
			if detail.Message == "" {
				detail.Message = strings.TrimSpace(errStr)
			}
		} else {
			var errObj struct {
				Type      interface{} `json:"type"`
				Code      interface{} `json:"code"`
				Message   string      `json:"message"`
				RequestID string      `json:"request_id"`
			}
			if json.Unmarshal(rawErr, &errObj) == nil {
				if v := upstreamErrorScalarText(errObj.Type); v != "" {
					detail.Type = v
				}
				if v := upstreamErrorScalarText(errObj.Code); v != "" {
					detail.Code = v
				}
				if v := strings.TrimSpace(errObj.Message); v != "" {
					detail.Message = v
				}
				if v := strings.TrimSpace(errObj.RequestID); v != "" {
					detail.RequestID = v
				}
			}
		}
	}
	if detail.Message == "" {
		if rawResp, ok := top["response"]; ok && len(rawResp) > 0 {
			var resp struct {
				Error *struct {
					Type    interface{} `json:"type"`
					Code    interface{} `json:"code"`
					Message string      `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(rawResp, &resp) == nil && resp.Error != nil {
				if v := upstreamErrorScalarText(resp.Error.Type); v != "" {
					detail.Type = v
				}
				if v := upstreamErrorScalarText(resp.Error.Code); v != "" {
					detail.Code = v
				}
				if v := strings.TrimSpace(resp.Error.Message); v != "" {
					detail.Message = v
				}
			}
		}
	}
	if detail.Type == "error" {
		detail.Type = ""
	}
	return detail
}

func recordUpstreamStreamError(rec *chatlog.Record, event string, data []byte) (string, string) {
	detail := parseUpstreamErrorDetail(data)
	code := firstNonEmptyStr(detail.Code, detail.Type, "upstream_stream_error")
	message := strings.TrimSpace(detail.Message)
	if message == "" {
		message = strings.TrimSpace(string(data))
	}
	if message == "" {
		message = strings.TrimSpace(event)
	}
	if rec == nil {
		return code, message
	}
	rec.Success = false
	rec.ErrorClass = "upstream_stream_error"
	rec.ErrorCode = code
	rec.ErrorMessage = message
	if strings.TrimSpace(rec.FallbackReason) == "" {
		rec.FallbackReason = fallbackReasonStreamStartedNoFallback
	}
	model := firstNonEmptyStr(rec.ModelFinal, rec.ModelRequested, "-")
	provider := firstNonEmptyStr(rec.Provider, "-")
	log.Warningf("upstream stream error after response started; fallback skipped: request_id=%s provider=%s model=%s cause=%s",
		rec.RequestID, provider, model, message)
	if n := len(rec.Attempts); n > 0 {
		att := &rec.Attempts[n-1]
		att.Outcome = "failure"
		att.ErrorClass = "upstream_stream_error"
		att.ErrorCode = code
		att.ErrorMessage = truncateAttemptText(message, 1024)
		att.FallbackReason = fallbackReasonStreamStartedNoFallback
		if len(data) > 0 {
			att.ResponseBody = truncateAttemptText(string(data), 1024)
		}
	}
	return code, message
}
