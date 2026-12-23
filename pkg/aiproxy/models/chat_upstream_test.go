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
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestVirtualKeyUsageIdentity(t *testing.T) {
	if virtualKeyUsageIdentity(nil) != nil {
		t.Fatal("nil key should not produce an upstream")
	}
	vk := &SAiVirtualKey{}
	vk.Id = "vk-1"
	vk.ProjectId = "proj"
	vk.DomainId = "dom"
	got := virtualKeyUsageIdentity(vk)
	if got == nil || got.VirtualKeyId != "vk-1" || got.ProjectId != "proj" || got.DomainId != "dom" {
		t.Fatalf("identity = %+v", got)
	}
	if got.AiKeyId != "" || got.AiProviderId != "" || got.APIKey != "" {
		t.Fatal("identity must not carry provider credentials")
	}
}

func TestNormalizeAiRoutingModelKeyRejectsSlash(t *testing.T) {
	_, err := normalizeAiRoutingModelKey("my/route")
	if err == nil {
		t.Fatal("expected error for model_key containing slash")
	}
	if _, err := normalizeAiRoutingModelKey("my-route"); err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
}

func TestPickRoutingForRequestExactModelKey(t *testing.T) {
	routings := []SAiRouting{
		{ModelKey: "claude"},
		{ModelKey: "Other"},
	}
	picked, err := pickRoutingForRequest(routings, "claude")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked == nil || picked.ModelKey != "claude" {
		t.Fatalf("expected claude routing, got %#v", picked)
	}
	picked, err = pickRoutingForRequest(routings, "other")
	if err != nil || picked == nil || picked.ModelKey != "Other" {
		t.Fatalf("expected case-insensitive exact match, got %#v err=%v", picked, err)
	}
}

func TestPickRoutingForRequestDoesNotMatchHierarchicalOrUnknown(t *testing.T) {
	routings := []SAiRouting{{ModelKey: "claude"}}
	picked, err := pickRoutingForRequest(routings, "claude/claude-sonnet-4-6")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked != nil {
		t.Fatalf("hierarchical model id must not match, got %#v", picked)
	}
	picked, err = pickRoutingForRequest(routings, "missing")
	if err != nil || picked != nil {
		t.Fatalf("unknown model must not match, got %#v err=%v", picked, err)
	}
}

func TestPickRoutingByIdHitsPreferred(t *testing.T) {
	qwen := SAiRouting{ModelKey: "qwen38-Qwen3.8-27B-NVFP4"}
	qwen.Id = "rid-qwen"
	qwen.Name = "qwen"
	ds := SAiRouting{ModelKey: "deepseek-v4-flash"}
	ds.Id = "rid-ds"
	ds.Name = "deepseek"
	routings := []SAiRouting{qwen, ds}

	picked, err := pickRoutingById(routings, "rid-qwen")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked == nil || picked.Id != "rid-qwen" {
		t.Fatalf("expected pinned qwen routing, got %#v", picked)
	}
}

func TestPickRoutingByIdNotInList(t *testing.T) {
	ds := SAiRouting{ModelKey: "deepseek-v4-flash"}
	ds.Id = "rid-ds"
	picked, err := pickRoutingById([]SAiRouting{ds}, "rid-missing")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked != nil {
		t.Fatalf("expected nil when routing id is not visible, got %#v", picked)
	}
}

func TestResolveProviderUpstreamCustomMultiProtocol(t *testing.T) {
	prov := &SAiProvider{ProviderKey: "custom"}
	prov.Config = &api.SAiProviderConfig{
		OpenAIBaseURL:    "https://llm.example.com/v1",
		AnthropicBaseURL: "https://llm.example.com/anthropic",
		GeminiBaseURL:    "https://llm.example.com/v1beta",
	}
	cases := []struct {
		protocol string
		base     string
		mode     string
	}{
		{api.ProviderAPIModeOpenAI, "https://llm.example.com/v1", api.ProviderAPIModeOpenAI},
		{api.ProviderAPIModeAnthropic, "https://llm.example.com/anthropic", api.ProviderAPIModeAnthropic},
		{api.ProviderAPIModeGemini, "https://llm.example.com/v1beta", api.ProviderAPIModeGemini},
	}
	for _, tc := range cases {
		base, mode, err := resolveProviderUpstream(prov, tc.protocol)
		if err != nil {
			t.Fatalf("%s: %v", tc.protocol, err)
		}
		if base != tc.base || mode != tc.mode {
			t.Fatalf("%s resolved = %s/%s, want %s/%s", tc.protocol, base, mode, tc.base, tc.mode)
		}
	}
}

func TestResolveProviderUpstreamCustomPartialProtocols(t *testing.T) {
	openaiOnly := &SAiProvider{ProviderKey: "custom", Config: &api.SAiProviderConfig{OpenAIBaseURL: "https://llm.example.com/v1"}}
	if base, mode, err := resolveProviderUpstream(openaiOnly, api.ProviderAPIModeOpenAI); err != nil || base != "https://llm.example.com/v1" || mode != api.ProviderAPIModeOpenAI {
		t.Fatalf("openai-only openai = %s/%s err=%v", base, mode, err)
	}
	if base, mode, err := resolveProviderUpstream(openaiOnly, api.ProviderAPIModeAnthropic); err != nil || base != "https://llm.example.com/v1" || mode != api.ProviderAPIModeOpenAI {
		t.Fatalf("openai-only anthropic = %s/%s err=%v", base, mode, err)
	}
	if _, _, err := resolveProviderUpstream(openaiOnly, api.ProviderAPIModeGemini); err == nil {
		t.Fatal("openai-only should not support gemini")
	}

	geminiOnly := &SAiProvider{ProviderKey: "custom", Config: &api.SAiProviderConfig{GeminiBaseURL: "https://llm.example.com/v1beta"}}
	if base, mode, err := resolveProviderUpstream(geminiOnly, api.ProviderAPIModeGemini); err != nil || base != "https://llm.example.com/v1beta" || mode != api.ProviderAPIModeGemini {
		t.Fatalf("gemini-only gemini = %s/%s err=%v", base, mode, err)
	}
	if base, mode, err := resolveProviderUpstream(geminiOnly, api.ProviderAPIModeOpenAI); err != nil || base != "https://llm.example.com/v1beta" || mode != api.ProviderAPIModeGemini {
		t.Fatalf("gemini-only openai = %s/%s err=%v", base, mode, err)
	}
	if _, _, err := resolveProviderUpstream(geminiOnly, api.ProviderAPIModeAnthropic); err == nil {
		t.Fatal("gemini-only should not support anthropic messages")
	}

	legacy := &SAiProvider{ProviderKey: "custom", Config: &api.SAiProviderConfig{BaseURL: "https://legacy.example.com/anthropic", APIMode: api.ProviderAPIModeAnthropic}}
	if base, mode, err := resolveProviderUpstream(legacy, api.ProviderAPIModeAnthropic); err != nil || base != "https://legacy.example.com/anthropic" || mode != api.ProviderAPIModeAnthropic {
		t.Fatalf("legacy anthropic = %s/%s err=%v", base, mode, err)
	}
	if base, mode, err := resolveProviderUpstream(legacy, api.ProviderAPIModeOpenAI); err != nil || base != "https://legacy.example.com/anthropic" || mode != api.ProviderAPIModeAnthropic {
		t.Fatalf("legacy openai = %s/%s err=%v", base, mode, err)
	}
}

func TestResolveProviderUpstreamBuiltinProtocols(t *testing.T) {
	deepseek := &SAiProvider{ProviderKey: "deepseek", Config: &api.SAiProviderConfig{APIMode: api.ProviderAPIModeAnthropic}}
	if base, mode, err := resolveProviderUpstream(deepseek, api.ProviderAPIModeOpenAI); err != nil || base != "https://api.deepseek.com" || mode != api.ProviderAPIModeOpenAI {
		t.Fatalf("deepseek openai = %s/%s err=%v", base, mode, err)
	}
	if base, mode, err := resolveProviderUpstream(deepseek, api.ProviderAPIModeAnthropic); err != nil || base != "https://api.deepseek.com/anthropic" || mode != api.ProviderAPIModeAnthropic {
		t.Fatalf("deepseek anthropic = %s/%s err=%v", base, mode, err)
	}
	if _, _, err := resolveProviderUpstream(deepseek, api.ProviderAPIModeGemini); err == nil {
		t.Fatal("deepseek should not support gemini")
	}
	geminiProv := &SAiProvider{ProviderKey: "gemini", Config: &api.SAiProviderConfig{}}
	if base, mode, err := resolveProviderUpstream(geminiProv, api.ProviderAPIModeGemini); err != nil || base != "https://generativelanguage.googleapis.com/v1beta" || mode != api.ProviderAPIModeGemini {
		t.Fatalf("gemini native = %s/%s err=%v", base, mode, err)
	}
	if _, _, err := resolveProviderUpstream(geminiProv, api.ProviderAPIModeAnthropic); err == nil {
		t.Fatal("gemini provider should not support anthropic messages")
	}
}

func TestResolveProviderUpstreamNilConfigUsesBuiltinDefaults(t *testing.T) {
	opencodeGo := &SAiProvider{ProviderKey: "opencode-go"}
	if base, mode, err := resolveProviderUpstream(opencodeGo, api.ProviderAPIModeOpenAI); err != nil ||
		base != "https://opencode.ai/inference/go/openai" || mode != api.ProviderAPIModeOpenAI {
		t.Fatalf("opencode-go openai = %s/%s err=%v", base, mode, err)
	}
	if base, mode, err := resolveProviderUpstream(opencodeGo, api.ProviderAPIModeAnthropic); err != nil ||
		base != "https://opencode.ai/inference/go/anthropic" || mode != api.ProviderAPIModeAnthropic {
		t.Fatalf("opencode-go anthropic = %s/%s err=%v", base, mode, err)
	}
	openaiProv := &SAiProvider{ProviderKey: "openai"}
	if base, mode, err := resolveProviderUpstream(openaiProv, api.ProviderAPIModeOpenAI); err != nil ||
		base != "https://api.openai.com" || mode != api.ProviderAPIModeOpenAI {
		t.Fatalf("openai default = %s/%s err=%v", base, mode, err)
	}
	deepseek := &SAiProvider{ProviderKey: "deepseek"}
	if base, mode, err := resolveProviderUpstream(deepseek, api.ProviderAPIModeAnthropic); err != nil ||
		base != "https://api.deepseek.com/anthropic" || mode != api.ProviderAPIModeAnthropic {
		t.Fatalf("deepseek anthropic default = %s/%s err=%v", base, mode, err)
	}
	for _, key := range []string{"custom", "vllm", "ollama", "sglang"} {
		prov := &SAiProvider{ProviderKey: key}
		if _, _, err := resolveProviderUpstream(prov, api.ProviderAPIModeOpenAI); err == nil {
			t.Fatalf("%s with nil config should still fail", key)
		}
	}
}

func TestChatUpstreamAttemptSequenceAndSkippedAttempt(t *testing.T) {
	up := &ChatUpstream{
		TargetId:      "target-1",
		AiModelId:     "model-1",
		UpstreamModel: "moonshot-v1-128k",
		ProviderKey:   "moonshot",
		AiProviderId:  "provider-1",
		AiKeyId:       "key-1",
		AiKeyName:     "moonshot-key",
	}
	att := up.NewAttemptRecord("business")
	att.Outcome = "failure"
	att.ErrorCode = "rate_limit"
	att.ErrorClass = "rate_limit"
	att.HttpStatus = 429
	idx := up.AppendAttempt(att)
	if idx != 0 || up.Attempts[0].Seq != 1 || up.Attempts[0].TargetId != "target-1" || up.Attempts[0].CredentialName != "moonshot-key" {
		t.Fatalf("business attempt = %#v", up.Attempts)
	}
	skipIdx := up.AppendSkippedAttempt("target-2", "model-2", "Qwen3-0.6B", "provider-2", "vllm", "credential_cooldown", "key-2: cooldown 20s remaining")
	if skipIdx != 1 || up.Attempts[1].Seq != 2 || up.Attempts[1].Stage != "resolve" || up.Attempts[1].Outcome != "skipped" || up.Attempts[1].FallbackReason != "target_skip" {
		t.Fatalf("skipped attempt = %#v", up.Attempts)
	}
	if got := classifyCredentialSkipClass("key: cooldown 20s remaining"); got != "credential_cooldown" {
		t.Fatalf("skip class = %q", got)
	}
	if got := classifyCredentialSkipClass("key: invalid credentials (health_status=invalid)"); got != "credential_invalid" {
		t.Fatalf("skip class = %q", got)
	}
	if got := classifyCredentialSkipClass("key: model not allowed"); got != "credential_model_restricted" {
		t.Fatalf("skip class = %q", got)
	}
}
