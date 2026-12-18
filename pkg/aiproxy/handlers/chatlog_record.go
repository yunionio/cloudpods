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
	"yunion.io/x/pkg/appctx"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
)

func newAPILogRecord(ctx context.Context, r *http.Request, start time.Time) *chatlog.Record {
	return &chatlog.Record{
		RequestID: appctx.AppContextRequestId(ctx),
		Timestamp: start,
		Path:      r.URL.Path,
		Client:    r.RemoteAddr,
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
	chatlog.Write(rec)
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
	for _, key := range []string{"messages", "input", "prompt"} {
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
	rec.ModelFinal = up.UpstreamModel
	rec.Provider = up.ProviderKey
	rec.AiProviderId = up.AiProviderId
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
	}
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
		Output  interface{} `json:"output"`
		Content interface{} `json:"content"`
	}
	if err := json.Unmarshal(body, &out); err == nil {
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
	if len(rec.ResponseOutput) >= chatlog.BodyMaxBytes {
		return
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content   string          `json:"content"`
				ToolCalls json.RawMessage `json:"tool_calls,omitempty"`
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
		piece = c.Message.Content
	}
	if piece == "" {
		piece = c.Text
	}
	if piece == "" && len(c.Delta.ToolCalls) > 0 {
		piece = string(c.Delta.ToolCalls)
	}
	if piece == "" {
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
