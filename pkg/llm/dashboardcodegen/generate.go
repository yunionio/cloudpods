// Copyright 2026 Yunion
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

package dashboardcodegen

import (
	"context"
	"fmt"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	llm_client "yunion.io/x/onecloud/pkg/llm/drivers/llm_client"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	// CodegenMaxTokens caps completion size so thinking-heavy models cannot run until aiproxy's
	// non-stream upstream timeout (120s) with empty/useless content.
	CodegenMaxTokens = 4096
)

// Generate calls the default MCP agent's LLM (no tools) and returns validated JS without saving.
func Generate(ctx context.Context, userCred mcclient.TokenCredential, input api.DashboardPanelGenerateInput) (*api.DashboardPanelGenerateOutput, error) {
	if err := ValidatePromptTitle(input.Prompt, input.Title); err != nil {
		return nil, err
	}
	scope, err := NormalizeScope(input.Scope)
	if err != nil {
		return nil, err
	}

	pre := Preflight(input)
	if !pre.Ready {
		return &api.DashboardPanelGenerateOutput{
			Status:    api.DashboardPanelGenerateStatusNeedsInput,
			Message:   pre.Message,
			Questions: pre.Questions,
			Scope:     scope,
		}, nil
	}

	userId := ""
	if userCred != nil {
		userId = userCred.GetUserId()
	}
	if err := AcquireGenerate(userId); err != nil {
		return nil, err
	}
	defer ReleaseGenerate(userId)

	agent, err := models.GetMCPAgentManager().GetDefaultAgent(ctx, userCred)
	if err != nil {
		return nil, errors.Wrap(err, "GetDefaultAgent")
	}
	if agent == nil {
		return nil, errors.Error("no default MCP agent set (set one agent with default_agent=true)")
	}
	if strings.ToLower(strings.TrimSpace(agent.LLMDriver)) != string(api.LLM_CLIENT_OPENAI) {
		return nil, errors.Errorf("dashboard panel generate requires openai-compatible agent, got %q", agent.LLMDriver)
	}

	msgs := make([]llm_client.OpenAIChatMessage, 0, 2+len(input.History))
	msgs = append(msgs, llm_client.OpenAIChatMessage{
		Role:    "system",
		Content: api.DASHBOARD_PANEL_CODEGEN_SYSTEM_PROMPT,
	})

	histLimit := api.DashboardPanelMaxHistoryItems
	start := 0
	if len(input.History) > histLimit {
		start = len(input.History) - histLimit
	}
	for _, h := range input.History[start:] {
		role := strings.ToLower(strings.TrimSpace(h.Role))
		content := strings.TrimSpace(h.Content)
		if content == "" {
			continue
		}
		switch role {
		case "assistant":
			msgs = append(msgs, llm_client.OpenAIChatMessage{Role: "assistant", Content: content})
		case "system":
			continue
		default:
			msgs = append(msgs, llm_client.OpenAIChatMessage{Role: "user", Content: content})
		}
	}

	scopeHint := "运行时由前端视图注入 ctx.scope（随 system/domain/project 视图切换），代码必须用 ctx.scope，禁止写死某一作用域"
	if scope != "" {
		scopeHint = fmt.Sprintf("请求侧提示作用域为 %s；仍须用 ctx.scope 取实际 scope，并按 usage_key 前缀规则适配", scope)
	}
	llmPrompt := pre.EnrichedPrompt
	if strings.TrimSpace(llmPrompt) == "" {
		llmPrompt = input.Prompt
	}
	contextHint := formatGenerateContextHint(input.Context)
	userPrompt := fmt.Sprintf("作用域：%s\n%s\n用户请求（JSON，含需求描述与内容区参考宽高 px）：\n%s",
		scopeHint, contextHint, llmPrompt)
	msgs = append(msgs, llm_client.OpenAIChatMessage{Role: "user", Content: userPrompt})

	// Disable thinking + max_tokens: DeepSeek/Qwen thinking models otherwise burn tokens on
	// reasoning_content (empty JS) or hit aiproxy's non-stream 120s timeout.
	resp, err := llm_client.ChatWithOptions(ctx, agent, msgs, nil, &llm_client.ChatCompletionOptions{
		MaxTokens:       CodegenMaxTokens,
		DisableThinking: true,
	})
	if err != nil {
		return nil, errors.Wrap(err, "llm chat")
	}
	raw := ""
	reasoning := ""
	finishReason := ""
	if resp != nil {
		raw = resp.GetContent()
		reasoning = resp.GetReasoningContent()
		if len(resp.Choices) > 0 {
			finishReason = resp.Choices[0].FinishReason
		}
	}
	source := ExtractSource(raw)
	// Some thinking backends put the final answer only in reasoning_content when content is empty.
	if strings.TrimSpace(source) == "" && strings.TrimSpace(reasoning) != "" {
		if cand := ExtractSource(reasoning); strings.TrimSpace(cand) != "" {
			log.Infof("dashboard panel generate using reasoning_content as source user=%s reasoning_len=%d", userId, len(reasoning))
			source = cand
		}
	}
	if strings.TrimSpace(source) == "" {
		log.Infof("dashboard panel generate empty source user=%s raw_len=%d reasoning_len=%d finish_reason=%q",
			userId, len(raw), len(reasoning), finishReason)
		switch {
		case strings.TrimSpace(raw) == "" && strings.TrimSpace(reasoning) != "" && finishReason == "length":
			return nil, errors.Error("model exhausted max_tokens on reasoning/thinking with empty content; disable thinking or switch to a non-thinking model")
		case strings.TrimSpace(raw) == "" && strings.TrimSpace(reasoning) != "":
			return nil, errors.Error("model returned empty content (only reasoning/thinking; no JS source)")
		case strings.TrimSpace(raw) == "":
			if finishReason != "" {
				return nil, errors.Errorf("model returned empty content (finish_reason=%s)", finishReason)
			}
			return nil, errors.Error("model returned empty content")
		default:
			// e.g. ```javascript\n\n``` or whitespace-only fence body
			return nil, errors.Errorf("extracted JS source is empty (raw length=%d, finish_reason=%s)", len(raw), finishReason)
		}
	}
	result, err := ValidateSource(source, nil)
	if err != nil {
		log.Infof("dashboard panel generate validation failed user=%s: %v", userId, err)
		return nil, errors.Wrap(err, "validate generated source")
	}

	out := &api.DashboardPanelGenerateOutput{
		Status:        api.DashboardPanelGenerateStatusOk,
		Source:        result.Source,
		Entry:         result.Entry,
		Scope:         scope,
		ContentSha256: result.ContentSha256,
		ApiAllowlist:  result.ApiAllowlist,
		Warnings:      result.Warnings,
	}
	return out, nil
}

func formatGenerateContextHint(ctx *api.DashboardPanelGenerateContext) string {
	if ctx == nil {
		return "运行时提示：前端仪表盘数据范围由 mount 时 ctx 与数据范围选择器注入；不要写死 domain_id/project_id 除非用户需求指定。"
	}
	var parts []string
	if s := strings.TrimSpace(ctx.DataRangeScope); s != "" {
		parts = append(parts, "仪表盘数据范围 scope="+s)
	}
	if s := strings.TrimSpace(ctx.DomainID); s != "" {
		parts = append(parts, "已选 domain_id="+s)
	}
	if s := strings.TrimSpace(ctx.ProjectID); s != "" {
		parts = append(parts, "已选 project_id="+s)
	}
	if len(parts) == 0 {
		return "运行时提示：前端仪表盘数据范围由 mount 时注入。"
	}
	return "运行时提示：" + strings.Join(parts, "；") + "。监控过滤用 metric tags，用量/配额用 request 参数，勿臆造 body 顶层 id。"
}
