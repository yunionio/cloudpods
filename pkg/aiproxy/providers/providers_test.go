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

package providers

import (
	"encoding/json"
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/aliyun"
	apapi "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestAliyunProviderEnableThinkingPatch(t *testing.T) {
	body := jsonutils.NewDict()
	body.Add(jsonutils.NewString("qwen-turbo"), "model")
	body.Add(jsonutils.NewArray(jsonutils.NewDict()), "messages")

	p := aliyun.New()
	req, err := p.BuildUpstreamRequest(&ChatContext{
		ProviderKey:   "aliyun",
		BaseURL:       "https://dashscope.aliyuncs.com/compatible-mode",
		APIKey:        "sk-test",
		UpstreamModel: "qwen-turbo",
	}, body, false)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if v, ok := wire["enable_thinking"].(bool); !ok || v {
		t.Fatalf("expected enable_thinking=false, got %#v", wire["enable_thinking"])
	}
}

func TestAnthropicProviderBuildRequest(t *testing.T) {
	body := jsonutils.NewDict()
	body.Add(jsonutils.NewString("claude-3-5-sonnet"), "model")
	body.Add(jsonutils.NewInt(1024), "max_tokens")
	sysMsg := jsonutils.NewDict()
	sysMsg.Set("role", jsonutils.NewString("system"))
	sysMsg.Set("content", jsonutils.NewString("You are helpful."))
	userMsg := jsonutils.NewDict()
	userMsg.Set("role", jsonutils.NewString("user"))
	userMsg.Set("content", jsonutils.NewString("Hi"))
	msgs := jsonutils.NewArray(sysMsg, userMsg)
	body.Add(msgs, "messages")

	p := Get("anthropic")
	req, err := p.BuildUpstreamRequest(&ChatContext{
		ProviderKey:   "anthropic",
		BaseURL:       "https://api.anthropic.com",
		APIKey:        "sk-ant",
		UpstreamModel: "claude-3-5-sonnet-20241022",
	}, body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("unexpected url: %s", req.URL)
	}
	if req.Headers["x-api-key"] != "sk-ant" {
		t.Fatalf("missing x-api-key header")
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["system"] != "You are helpful." {
		t.Fatalf("expected system prompt, got %#v", wire["system"])
	}
}

func TestAnthropicNormalizeResponse(t *testing.T) {
	p := Get("anthropic")
	raw := []byte(`{
		"id":"msg_1",
		"model":"claude-3-5-sonnet-20241022",
		"content":[{"type":"text","text":"Hello"}],
		"stop_reason":"end_turn",
		"usage":{"input_tokens":3,"output_tokens":1}
	}`)
	out, err := p.NormalizeResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	if resp["object"] != "chat.completion" {
		t.Fatalf("unexpected object: %#v", resp["object"])
	}
	choices := resp["choices"].([]interface{})
	msg := choices[0].(map[string]interface{})["message"].(map[string]interface{})
	if msg["content"] != "Hello" {
		t.Fatalf("unexpected content: %#v", msg["content"])
	}
}

func TestAnthropicToolCalling(t *testing.T) {
	body := jsonutils.NewDict()
	userMsg := jsonutils.NewDict()
	userMsg.Set("role", jsonutils.NewString("user"))
	userMsg.Set("content", jsonutils.NewString("Weather in Boston?"))
	msgs := jsonutils.NewArray(userMsg)
	body.Add(msgs, "messages")
	tool := jsonutils.NewDict()
	tool.Set("type", jsonutils.NewString("function"))
	fn := jsonutils.NewDict()
	fn.Set("name", jsonutils.NewString("get_weather"))
	fn.Set("parameters", jsonutils.NewDict())
	tool.Set("function", fn)
	body.Add(jsonutils.NewArray(tool), "tools")

	p := Get("anthropic")
	req, err := p.BuildUpstreamRequest(&ChatContext{
		BaseURL:       "https://api.anthropic.com",
		APIKey:        "sk-ant",
		UpstreamModel: "claude-3-5-sonnet-20241022",
	}, body, false)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	tools, ok := wire["tools"].([]interface{})
	if !ok || len(tools) != 1 {
		t.Fatalf("expected tools in request, got %#v", wire["tools"])
	}

	raw := []byte(`{
		"id":"msg_2",
		"model":"claude-3-5-sonnet-20241022",
		"content":[{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"Boston"}}],
		"stop_reason":"tool_use",
		"usage":{"input_tokens":10,"output_tokens":5}
	}`)
	out, err := p.NormalizeResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	choices := resp["choices"].([]interface{})
	choice := choices[0].(map[string]interface{})
	if choice["finish_reason"] != "tool_calls" {
		t.Fatalf("expected finish_reason tool_calls, got %#v", choice["finish_reason"])
	}
	msg := choice["message"].(map[string]interface{})
	if msg["tool_calls"] == nil {
		t.Fatal("expected tool_calls in normalized response")
	}
}

func TestOpenAICompatPassthrough(t *testing.T) {
	body := jsonutils.NewDict()
	body.Add(jsonutils.NewString("gpt-4o"), "model")
	body.Add(jsonutils.NewArray(jsonutils.NewDict()), "messages")

	p := Get("openai")
	req, err := p.BuildUpstreamRequest(&ChatContext{
		BaseURL:       "https://api.openai.com",
		APIKey:        "sk-test",
		UpstreamModel: "gpt-4o-mini",
	}, body, true)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("unexpected url: %s", req.URL)
	}
}

func TestRegistryFallback(t *testing.T) {
	p := Get("unknown-provider-key")
	if !p.OpenAIStreamPassthrough() {
		t.Fatal("unknown provider should use openai-compatible passthrough")
	}
}

func TestAutoDualProvidersUseOpenAISideForChat(t *testing.T) {
	cases := []struct {
		key     string
		baseURL string
		wantURL string
	}{
		{apapi.ProviderKeyDeepseek, "https://api.deepseek.com", "https://api.deepseek.com/v1/chat/completions"},
		{apapi.ProviderKeyMoonshot, "https://api.moonshot.cn", "https://api.moonshot.cn/v1/chat/completions"},
		{apapi.ProviderKeyZhipu, "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn/api/paas/v4/chat/completions"},
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("requested"))
	body.Set("messages", jsonutils.NewArray(jsonutils.NewDict()))

	for _, tc := range cases {
		for _, mode := range []string{apapi.ProviderAPIModeOpenAI, apapi.ProviderAPIModeAnthropic} {
			prov := ChatProviderForUpstream(tc.key, mode)
			chatCtx := ChatContextFromUpstream(tc.key, tc.baseURL, "key", "upstream-model", mode)
			if !OpenAIStreamPassthrough(prov, chatCtx) {
				t.Fatalf("%s/%s should passthrough OpenAI chat", tc.key, mode)
			}
			if got := ChatForwardAdapter(tc.key, mode); got != "" {
				t.Fatalf("%s/%s forward adapter = %q, want empty", tc.key, mode, got)
			}
			req, err := prov.BuildUpstreamRequest(chatCtx, body, false)
			if err != nil {
				t.Fatalf("%s/%s build request: %v", tc.key, mode, err)
			}
			if req.URL != tc.wantURL {
				t.Fatalf("%s/%s url = %q, want %q", tc.key, mode, req.URL, tc.wantURL)
			}
		}
	}
}

func TestCustomGeminiProtocolUsesGeminiAdapter(t *testing.T) {
	prov := ChatProviderForUpstream(apapi.ProviderKeyCustom, apapi.ProviderAPIModeGemini)
	chatCtx := ChatContextFromUpstream(apapi.ProviderKeyCustom, "https://llm.example.com/v1beta", "key", "gemini-2.0-flash", apapi.ProviderAPIModeGemini)
	if OpenAIStreamPassthrough(prov, chatCtx) {
		t.Fatal("custom gemini protocol should translate OpenAI chat to Gemini")
	}
	if got := ChatForwardAdapter(apapi.ProviderKeyCustom, apapi.ProviderAPIModeGemini); got != "openai_to_gemini" {
		t.Fatalf("custom gemini forward adapter = %q", got)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("requested"))
	msg := jsonutils.NewDict()
	msg.Set("role", jsonutils.NewString("user"))
	msg.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(msg))
	req, err := prov.BuildUpstreamRequest(chatCtx, body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://llm.example.com/v1beta/models/gemini-2.0-flash:generateContent" {
		t.Fatalf("url = %q", req.URL)
	}
	if req.Headers["x-goog-api-key"] != "key" {
		t.Fatalf("headers = %#v", req.Headers)
	}
}

func TestExplicitAnthropicChatStillTranslates(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("requested"))
	msg := jsonutils.NewDict()
	msg.Set("role", jsonutils.NewString("user"))
	msg.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(msg))

	cases := []struct {
		key     string
		apiMode string
		baseURL string
	}{
		{apapi.ProviderKeyAnthropic, "", "https://api.anthropic.com"},
		{apapi.ProviderKeyCustom, apapi.ProviderAPIModeAnthropic, "https://llm.example.com/anthropic"},
	}
	for _, tc := range cases {
		prov := ChatProviderForUpstream(tc.key, tc.apiMode)
		chatCtx := ChatContextFromUpstream(tc.key, tc.baseURL, "key", "claude", tc.apiMode)
		if OpenAIStreamPassthrough(prov, chatCtx) {
			t.Fatalf("%s/%s should translate OpenAI chat", tc.key, tc.apiMode)
		}
		if got := ChatForwardAdapter(tc.key, tc.apiMode); got != "openai_to_anthropic" {
			t.Fatalf("%s/%s forward adapter = %q", tc.key, tc.apiMode, got)
		}
		req, err := prov.BuildUpstreamRequest(chatCtx, body, false)
		if err != nil {
			t.Fatalf("%s build request: %v", tc.key, err)
		}
		if req.URL != tc.baseURL+"/v1/messages" {
			t.Fatalf("%s url = %q", tc.key, req.URL)
		}
	}
}
