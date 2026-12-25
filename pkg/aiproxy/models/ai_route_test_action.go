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

package models

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/aiproxy/providers"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// PerformTest runs one minimal chat call through the same resolver path and
// records it as is_test=true (cost retained for audit, excluded from quotas/rollup).
func (routing *SAiRouting) PerformTest(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiRouteTestInput,
) (jsonutils.JSONObject, error) {
	modelName := strings.TrimSpace(routing.ModelKey)
	if modelName == "" {
		modelName = strings.TrimSpace(routing.Name)
	}
	prompt := strings.TrimSpace(input.Prompt)
	if prompt == "" {
		prompt = "ping"
	}
	maxTokens := input.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 1
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString(modelName))
	body.Set("max_tokens", jsonutils.NewInt(int64(maxTokens)))
	msg := jsonutils.NewDict()
	msg.Set("role", jsonutils.NewString("user"))
	msg.Set("content", jsonutils.NewString(prompt))
	body.Set("messages", jsonutils.NewArray(msg))

	vk := &SAiVirtualKey{}
	vk.Id = "route-test"
	vk.ProjectId = routing.ProjectId
	vk.DomainId = routing.DomainId
	vk.AllowAllRoutes = true
	up, err := resolveChatUpstreamForVirtualKey(ctx, userCred, vk, body, routing.Id, api.ProviderAPIModeOpenAI)
	if err != nil {
		return nil, PublicErrorToHTTP(err)
	}
	requestID := "test-" + db.DefaultUUIDGenerator()
	out := api.AiRouteTestOutput{
		RouteId:    routing.Id,
		TargetId:   up.TargetId,
		ModelId:    up.AiModelId,
		ProviderId: up.AiProviderId,
		RequestId:  requestID,
	}
	start := time.Now().UTC()
	timeout := 15 * time.Second
	if up.RequestTimeoutSeconds > 0 {
		timeout = time.Duration(up.RequestTimeoutSeconds) * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	chatCtx := up.ProviderContext()
	prov := providers.ChatProviderForUpstream(up.ProviderKey, up.APIMode)
	chatPassthrough := providers.OpenAIStreamPassthrough(prov, chatCtx)
	forwardMode := chatlog.ForwardModeDirect
	forwardAdapter := ""
	if !chatPassthrough {
		forwardMode = chatlog.ForwardModeTranslated
		forwardAdapter = providers.ChatForwardAdapter(up.ProviderKey, up.APIMode)
	}
	httpReq, err := prov.BuildUpstreamRequest(chatCtx, body, false)
	if err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "build test request: "+err.Error())
	}
	resp, uerr := upstream.ChatCompletion(reqCtx, providers.ToUpstreamRequest(httpReq, up.APIKey))
	latency := time.Since(start).Milliseconds()
	rec := &chatlog.Record{
		SchemaVersion:  chatlog.CurrentSchemaVersion,
		RequestID:      requestID,
		Timestamp:      start,
		Path:           "/ai/openai/v1/chat/completions",
		ForwardMode:    forwardMode,
		ForwardAdapter: forwardAdapter,
		VirtualKey:     "",
		ProjectID:      routing.ProjectId,
		RouteId:        routing.Id,
		RouteName:      routing.Name,
		TargetId:       up.TargetId,
		AiModelId:      up.AiModelId,
		AiProviderId:   up.AiProviderId,
		AiKey:          up.AiKeyId,
		AiKeyName:      up.AiKeyName,
		AiKeyPriority:  up.AiKeyPriority,
		AiKeyWeight:    up.AiKeyWeight,
		ModelFinal:     up.UpstreamModel,
		Provider:       up.ProviderKey,
		LatencyMs:      latency,
		IsTest:         true,
	}
	out.LatencyMs = latency
	runErr := uerr
	if uerr != nil {
		out.HttpStatus = uerr.StatusCode
		if out.HttpStatus == 0 {
			out.HttpStatus = http.StatusBadGateway
		}
		out.Error = strings.TrimSpace(uerr.Message)
		rec.StatusCode = out.HttpStatus
		rec.ErrorCode = "upstream_error"
		RecordAiKeyFailureWithReason(up.AiKeyId, out.HttpStatus, requestID, out.Error)
	} else {
		out.Ok = true
		out.HttpStatus = http.StatusOK
		content := extractChatContent(resp.Body)
		out.Content = content
		rec.StatusCode = http.StatusOK
		rec.Success = true
		usageBody := resp.Body
		if norm, nerr := prov.NormalizeResponse(resp.Body); nerr == nil && len(norm) > 0 {
			usageBody = norm
		}
		chatlog.FillUsageFromJSON(rec, usageBody)
		RecordAiKeySuccess(up.AiKeyId, requestID)
	}
	// Normalize usage for ledger.
	uncached := rec.PromptTokens - rec.CacheReadTokens - rec.CacheCreationTokens
	if uncached < 0 {
		uncached = 0
	}
	costMicro := int64(0)
	currency := ""
	if obj, merr := AiModelManager.FetchById(up.AiModelId); merr == nil {
		mdl := obj.(*SAiModel)
		if mdl.Pricing != nil && !mdl.Pricing.Unpriced() {
			costMicro = mdl.Pricing.CostMicro(uncached, rec.CacheReadTokens, rec.CacheCreationTokens, rec.CompletionTokens, rec.ReasoningTokens)
			currency = mdl.Pricing.Currency
			if !rec.Success && rec.PromptTokens == 0 && rec.CompletionTokens == 0 {
				costMicro = 0
			}
		}
	}
	out.InputTokens = rec.PromptTokens
	out.OutputTokens = rec.CompletionTokens
	out.CostMicro = costMicro
	out.Currency = currency
	rec.CostMicro = costMicro
	rec.Currency = currency
	rec.CompletedAt = start.Add(time.Duration(latency) * time.Millisecond)
	rec.EnrichDerived()
	chatlog.Write(rec)
	entry := engine.LedgerEntry{
		RequestID:           requestID,
		ProjectID:           routing.ProjectId,
		RouteID:             routing.Id,
		TargetID:            up.TargetId,
		ModelID:             up.AiModelId,
		ProviderID:          up.AiProviderId,
		Hour:                start,
		Success:             rec.Success,
		Status:              map[bool]string{true: "success", false: "failure"}[rec.Success],
		ErrorCode:           rec.ErrorCode,
		IsTest:              true,
		AttemptsCount:       1,
		UncachedInputTokens: uncached,
		CachedReadTokens:    rec.CacheReadTokens,
		CacheWriteTokens:    rec.CacheCreationTokens,
		InputTokens:         rec.PromptTokens,
		OutputTokens:        rec.CompletionTokens,
		ReasoningTokens:     rec.ReasoningTokens,
		CostMicro:           costMicro,
		Currency:            currency,
		UsageSource:         "upstream",
		LatencyMs:           int(latency),
		TTFTMs:              int(rec.TTFTMs),
		StartedAt:           start,
		SettledAt:           time.Now().UTC(),
	}
	if rec.UsageMissing {
		entry.UsageSource = "missing"
	}
	_ = SettleUsageLedger(context.Background(), entry)
	if runErr != nil {
		out.Error = strings.TrimSpace(runErr.Error())
	}
	return jsonutils.Marshal(out), nil
}

func extractChatContent(body []byte) string {
	var wrap struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return ""
	}
	if len(wrap.Choices) > 0 {
		return wrap.Choices[0].Message.Content
	}
	return ""
}
