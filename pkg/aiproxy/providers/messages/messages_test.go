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

package messages

import (
	"encoding/json"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

func TestPassthroughAdapterBuild(t *testing.T) {
	adapter, err := GetAdapter("anthropic", "")
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected passthrough stream")
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("claude-sonnet-4-5"))
	body.Set("max_tokens", jsonutils.NewInt(100))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("anthropic", "https://api.anthropic.com", "sk-ant", "claude-sonnet-4-5"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("url: %s", req.URL)
	}
	if req.Headers["x-api-key"] != "sk-ant" {
		t.Fatal("missing x-api-key")
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["model"] != "claude-sonnet-4-5" {
		t.Fatalf("model override: %#v", wire["model"])
	}
}

func TestTranslationAdapterBuildDeepSeek(t *testing.T) {
	adapter, err := GetAdapter("openai", "")
	if err != nil {
		t.Fatal(err)
	}
	if adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected translated stream")
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-chat"))
	body.Set("max_tokens", jsonutils.NewInt(256))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hello"))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("openai", "https://api.deepseek.com", "ds-key", "deepseek-chat"), body, true)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.deepseek.com/v1/chat/completions" {
		t.Fatalf("url: %s", req.URL)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["model"] != "deepseek-chat" {
		t.Fatalf("model: %#v", wire["model"])
	}
	if wire["stream"] != true {
		t.Fatalf("stream: %#v", wire["stream"])
	}
}

func TestGetAdapterDeepseekAnthropicPassthrough(t *testing.T) {
	adapter, err := GetAdapter("deepseek", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected passthrough stream for deepseek anthropic mode")
	}
}

func TestGetAdapterDeepseekAnthropicNormalizesToolThinkingHistory(t *testing.T) {
	adapter, err := GetAdapter("deepseek", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := jsonutils.Parse([]byte(`{
		"model": "deepseek-flash",
		"max_tokens": 100,
		"messages": [{
			"role": "assistant",
			"content": [{"type": "tool_use", "id": "t1", "name": "bash", "input": {}}]
		}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	body := obj.(*jsonutils.JSONDict)
	req, err := adapter.BuildUpstreamRequest(testChatCtx("deepseek", "https://api.deepseek.com", "ds-key", "deepseek-flash"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []struct {
			Content []map[string]interface{} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Messages) != 1 || len(wire.Messages[0].Content) != 2 {
		t.Fatalf("expected injected thinking block, got %s", string(req.Body))
	}
	if wire.Messages[0].Content[0]["type"] != "thinking" {
		t.Fatalf("first block = %#v, want thinking", wire.Messages[0].Content[0])
	}
	origMsgs, err := body.GetArray("messages")
	if err != nil {
		t.Fatal(err)
	}
	if len(origMsgs) != 1 {
		t.Fatalf("messages = %d", len(origMsgs))
	}
	origMsg, ok := origMsgs[0].(*jsonutils.JSONDict)
	if !ok {
		t.Fatalf("message type = %T", origMsgs[0])
	}
	origContent, err := origMsg.Get("content")
	if err != nil {
		t.Fatal(err)
	}
	origArr, ok := origContent.(*jsonutils.JSONArray)
	if !ok {
		t.Fatalf("content type = %T", origContent)
	}
	origBlocks, err := origArr.GetArray()
	if err != nil {
		t.Fatal(err)
	}
	if len(origBlocks) != 1 {
		t.Fatalf("original request body was mutated: %d blocks", len(origBlocks))
	}
}

func TestPassthroughDoesNotNormalizeNonDeepseekHistory(t *testing.T) {
	adapter, err := GetAdapter("anthropic", "")
	if err != nil {
		t.Fatal(err)
	}
	obj, err := jsonutils.Parse([]byte(`{
		"model": "claude-sonnet-4-5",
		"max_tokens": 100,
		"messages": [{
			"role": "assistant",
			"content": [{"type": "tool_use", "id": "t1", "name": "bash", "input": {}}]
		}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	req, err := adapter.BuildUpstreamRequest(testChatCtx("anthropic", "https://api.anthropic.com", "sk-ant", "claude-sonnet-4-5"), obj.(*jsonutils.JSONDict), false)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []struct {
			Content []map[string]interface{} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Messages) != 1 || len(wire.Messages[0].Content) != 1 {
		t.Fatalf("non-deepseek body should not be normalized: %s", string(req.Body))
	}
}

func TestGetAdapterDeepseekIgnoresAPIModeForPassthrough(t *testing.T) {
	for _, mode := range []string{"openai", "anthropic"} {
		adapter, err := GetAdapter("deepseek", mode)
		if err != nil {
			t.Fatal(err)
		}
		if !adapter.AnthropicStreamPassthrough() {
			t.Fatalf("expected passthrough stream for deepseek mode %q", mode)
		}
		if got := ForwardAdapterName(adapter); got != "" {
			t.Fatalf("deepseek forward adapter = %q, want empty", got)
		}
	}
	translated, err := GetAdapter("openai", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := ForwardAdapterName(translated); got != "messages_to_openai_chat" {
		t.Fatalf("translated forward adapter = %q", got)
	}
}

func TestGetAdapterMoonshotPassthroughURLs(t *testing.T) {
	for _, mode := range []string{"openai", "anthropic"} {
		adapter, err := GetAdapter("moonshot", mode)
		if err != nil {
			t.Fatal(err)
		}
		if !adapter.AnthropicStreamPassthrough() {
			t.Fatalf("expected passthrough stream for moonshot mode %q", mode)
		}
		body := jsonutils.NewDict()
		body.Set("model", jsonutils.NewString("kimi-k2.5"))
		user := jsonutils.NewDict()
		user.Set("role", jsonutils.NewString("user"))
		user.Set("content", jsonutils.NewString("hi"))
		body.Set("messages", jsonutils.NewArray(user))
		req, err := adapter.BuildUpstreamRequest(testChatCtx("moonshot", "https://api.moonshot.cn", "ms-key", "kimi-k2.5"), body, false)
		if err != nil {
			t.Fatal(err)
		}
		if req.URL != "https://api.moonshot.cn/anthropic/v1/messages" {
			t.Fatalf("url = %q", req.URL)
		}
		req, err = adapter.BuildUpstreamRequest(testChatCtx("moonshot", "https://api.moonshot.ai", "ms-key", "kimi-k2.5"), body, false)
		if err != nil {
			t.Fatal(err)
		}
		if req.URL != "https://api.moonshot.ai/anthropic/v1/messages" {
			t.Fatalf("global url = %q", req.URL)
		}
	}
}

func TestGetAdapterDeepseekOpenAIAdapterUsesAnthropicEndpointAndPreservesImages(t *testing.T) {
	adapter, err := GetAdapter("deepseek", "openai")
	if err != nil {
		t.Fatal(err)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-flash"))
	body.Set("max_tokens", jsonutils.NewInt(256))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewArray(
		jsonutils.Marshal(map[string]interface{}{"type": "text", "text": "describe"}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image",
			"source": map[string]interface{}{
				"type":       "base64",
				"media_type": "image/png",
				"data":       "abc123",
			},
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image",
			"source": map[string]interface{}{
				"type": "url",
				"url":  "https://example.com/a.png",
			},
		}),
	))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("deepseek", "https://api.deepseek.com", "ds-key", "deepseek-flash"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.deepseek.com/anthropic/v1/messages" {
		t.Fatalf("url = %q", req.URL)
	}
	got := string(req.Body)
	for _, want := range []string{
		`"type":"image"`,
		`"media_type":"image/png"`,
		`"data":"abc123"`,
		`"https://example.com/a.png"`,
	} {
		if !strings.Contains(got, want) && !strings.Contains(got, strings.ReplaceAll(want, `":`, `": `)) {
			t.Fatalf("image content %s not preserved: %s", want, got)
		}
	}
}

func TestGetAdapterDeepseekAnthropicPreservesImages(t *testing.T) {
	adapter, err := GetAdapter("deepseek", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-flash"))
	body.Set("max_tokens", jsonutils.NewInt(256))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewArray(
		jsonutils.Marshal(map[string]interface{}{"type": "text", "text": "describe"}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image",
			"source": map[string]interface{}{
				"type":       "base64",
				"media_type": "image/png",
				"data":       "abc123",
			},
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image",
			"source": map[string]interface{}{
				"type": "url",
				"url":  "https://example.com/a.png",
			},
		}),
	))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("deepseek", "https://api.deepseek.com/anthropic", "ds-key", "deepseek-flash"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.deepseek.com/anthropic/v1/messages" {
		t.Fatalf("url = %q", req.URL)
	}
	got := string(req.Body)
	for _, want := range []string{
		`"type":"image"`,
		`"media_type":"image/png"`,
		`"data":"abc123"`,
		`"https://example.com/a.png"`,
	} {
		if !strings.Contains(got, want) && !strings.Contains(got, strings.ReplaceAll(want, `":`, `": `)) {
			t.Fatalf("image content %s not preserved: %s", want, got)
		}
	}
}

func TestGetAdapterCustomAnthropicPassthrough(t *testing.T) {
	adapter, err := GetAdapter("custom", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected passthrough stream for custom anthropic mode")
	}
}

func TestGetAdapterZhipuAnthropicPassthrough(t *testing.T) {
	adapter, err := GetAdapter("zhipu", "anthropic")
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected passthrough stream for zhipu anthropic mode")
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("glm-5.2"))
	body.Set("max_tokens", jsonutils.NewInt(100))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("zhipu", "https://open.bigmodel.cn/api/anthropic", "zhipu-key", "glm-5.2"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://open.bigmodel.cn/api/anthropic/v1/messages"
	if req.URL != want {
		t.Fatalf("url: %s, want %s", req.URL, want)
	}
}

func TestGetAdapterOpencodeGoPassthrough(t *testing.T) {
	adapter, err := GetAdapter("opencode-go", "")
	if err != nil {
		t.Fatal(err)
	}
	if !adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected passthrough stream for opencode-go")
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("claude-haiku-5-5"))
	body.Set("max_tokens", jsonutils.NewInt(100))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("opencode-go", "https://opencode.ai/inference/go/openai", "oc_go_key", "claude-haiku-5-5"), body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://opencode.ai/inference/go/anthropic/v1/messages" {
		t.Fatalf("url = %q", req.URL)
	}
	if req.Headers["Authorization"] != "Bearer oc_go_key" {
		t.Fatalf("authorization = %q", req.Headers["Authorization"])
	}
	if req.Headers["x-api-key"] != "" {
		t.Fatalf("unexpected x-api-key = %q", req.Headers["x-api-key"])
	}
}

func TestGetAdapterCustomProtocols(t *testing.T) {
	anthropicAdapter, err := GetAdapter("custom", "anthropic")
	if err != nil || !anthropicAdapter.AnthropicStreamPassthrough() {
		t.Fatalf("custom anthropic adapter = %v err=%v", anthropicAdapter, err)
	}
	openaiAdapter, err := GetAdapter("custom", "openai")
	if err != nil || openaiAdapter.AnthropicStreamPassthrough() {
		t.Fatalf("custom openai adapter = %v err=%v", openaiAdapter, err)
	}
	if _, err := GetAdapter("custom", "gemini"); err == nil {
		t.Fatal("custom gemini-only should not support anthropic messages")
	}
}

func TestGetAdapterBlocksGemini(t *testing.T) {
	if _, err := GetAdapter("gemini", ""); err == nil {
		t.Fatal("expected gemini to be unsupported")
	}
}

func TestGetAdapterVLLMTranslation(t *testing.T) {
	adapter, err := GetAdapter("vllm", "")
	if err != nil {
		t.Fatal(err)
	}
	if adapter.AnthropicStreamPassthrough() {
		t.Fatal("expected translated stream for vllm")
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("t-vllm"))
	body.Set("max_tokens", jsonutils.NewInt(256))
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hello"))
	body.Set("messages", jsonutils.NewArray(user))

	req, err := adapter.BuildUpstreamRequest(testChatCtx("vllm", "http://127.0.0.1:8000/v1", "sk-test", "t-vllm"), body, true)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "http://127.0.0.1:8000/v1/chat/completions" {
		t.Fatalf("url: %s", req.URL)
	}
}

func testChatCtx(providerKey, baseURL, apiKey, model string) *providerapi.ChatContext {
	return &providerapi.ChatContext{
		ProviderKey:   providerKey,
		BaseURL:       baseURL,
		APIKey:        apiKey,
		UpstreamModel: model,
	}
}
