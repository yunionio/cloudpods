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

package spec

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestProviderDefaultsAndCapabilities(t *testing.T) {
	cases := []struct {
		key                 string
		defaultBase         string
		defaultModel        string
		prompt              string
		custom              bool
		dual                bool
		autoDual            bool
		gemini              bool
		anthropicMessages   bool
		anthropicNative     bool
		nativeResponses     bool
		nativeResponsesMode ResponsesAdapterMode
		messagesMode        MessagesAdapterMode
		responsesMode       ResponsesAdapterMode
	}{
		{
			key: "openai", defaultBase: "https://api.openai.com", defaultModel: "gpt-4o-mini",
			prompt: "用一句话介绍这个模型", anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterPassthrough,
			messagesMode: MessagesAdapterTranslate, responsesMode: ResponsesAdapterPassthrough,
		},
		{
			key: "anthropic", defaultBase: "https://api.anthropic.com", defaultModel: "claude-sonnet-4-5",
			prompt: "用一句话介绍这个模型", anthropicMessages: true, anthropicNative: true,
			messagesMode: MessagesAdapterPassthrough, responsesMode: ResponsesAdapterAnthropicTranslation,
		},
		{
			key: "gemini", defaultBase: "https://generativelanguage.googleapis.com/v1beta",
			prompt: "用一句话介绍这个模型", gemini: true,
			messagesMode: MessagesAdapterUnsupported, responsesMode: ResponsesAdapterGeminiTranslation,
		},
		{
			key: "deepseek", defaultBase: "https://api.deepseek.com", defaultModel: "deepseek-v4-flash",
			prompt: "用一句话介绍这个模型", dual: true, autoDual: true, anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterPassthrough,
			messagesMode: MessagesAdapterPassthrough, responsesMode: ResponsesAdapterPassthrough,
		},
		{
			key: "moonshot", defaultBase: "https://api.moonshot.cn", defaultModel: "kimi-k2.6",
			prompt: "用一句话介绍 Kimi", dual: true, autoDual: true, anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterPassthrough,
			messagesMode: MessagesAdapterPassthrough, responsesMode: ResponsesAdapterPassthrough,
		},
		{
			key: "zhipu", defaultBase: "https://open.bigmodel.cn/api/paas/v4", defaultModel: "glm-5.2",
			prompt: "用一句话介绍 Z.AI GLM", dual: true, autoDual: true, anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterPassthrough,
			messagesMode: MessagesAdapterPassthrough, responsesMode: ResponsesAdapterPassthrough,
		},
		{
			key: "opencode-go", defaultBase: "https://opencode.ai/inference/go/openai",
			defaultModel: "deepseek-v4.1-flash", prompt: "用一句话介绍这个模型",
			dual: true, autoDual: true, anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterPassthrough,
			messagesMode: MessagesAdapterPassthrough, responsesMode: ResponsesAdapterPassthrough,
		},
		{
			key: "custom", custom: true, dual: true, gemini: true, anthropicMessages: true,
			messagesMode: MessagesAdapterTranslate, responsesMode: ResponsesAdapterChatTranslation,
		},
		{
			key: "vllm", anthropicMessages: true,
			messagesMode: MessagesAdapterTranslate, responsesMode: ResponsesAdapterChatTranslation,
		},
		{
			key: "azure", anthropicMessages: true,
			nativeResponses: true, nativeResponsesMode: ResponsesAdapterAzurePassthrough,
			messagesMode: MessagesAdapterTranslate, responsesMode: ResponsesAdapterAzurePassthrough,
		},
	}
	for _, tc := range cases {
		s := Get(tc.key)
		if s.Key() != tc.key {
			t.Errorf("%s: Key() = %q", tc.key, s.Key())
		}
		if s.DefaultBaseURL() != tc.defaultBase {
			t.Errorf("%s: DefaultBaseURL() = %q, want %q", tc.key, s.DefaultBaseURL(), tc.defaultBase)
		}
		if s.DefaultModelKey() != tc.defaultModel {
			t.Errorf("%s: DefaultModelKey() = %q, want %q", tc.key, s.DefaultModelKey(), tc.defaultModel)
		}
		if s.DefaultPrompt() != tc.prompt {
			t.Errorf("%s: DefaultPrompt() = %q, want %q", tc.key, s.DefaultPrompt(), tc.prompt)
		}
		if s.IsCustom() != tc.custom {
			t.Errorf("%s: IsCustom() = %v", tc.key, s.IsCustom())
		}
		if s.SupportsDualAPIMode() != tc.dual {
			t.Errorf("%s: SupportsDualAPIMode() = %v", tc.key, s.SupportsDualAPIMode())
		}
		if s.AutoSelectProtocol() != tc.autoDual {
			t.Errorf("%s: AutoSelectProtocol() = %v", tc.key, s.AutoSelectProtocol())
		}
		if s.SupportsGeminiAPIMode() != tc.gemini {
			t.Errorf("%s: SupportsGeminiAPIMode() = %v", tc.key, s.SupportsGeminiAPIMode())
		}
		if s.SupportsAnthropicMessages() != tc.anthropicMessages {
			t.Errorf("%s: SupportsAnthropicMessages() = %v", tc.key, s.SupportsAnthropicMessages())
		}
		if s.IsAnthropicNative() != tc.anthropicNative {
			t.Errorf("%s: IsAnthropicNative() = %v", tc.key, s.IsAnthropicNative())
		}
		if s.MessagesAdapterMode("") != tc.messagesMode {
			t.Errorf("%s: MessagesAdapterMode() = %v, want %v", tc.key, s.MessagesAdapterMode(""), tc.messagesMode)
		}
		if s.ResponsesAdapterMode("") != tc.responsesMode {
			t.Errorf("%s: ResponsesAdapterMode() = %v, want %v", tc.key, s.ResponsesAdapterMode(""), tc.responsesMode)
		}
		if got := isNativeResponses(s); got != tc.nativeResponses {
			t.Errorf("%s: native responses = %v", tc.key, got)
		}
		if tc.nativeResponses && s.ResponsesAdapterMode("") != tc.nativeResponsesMode {
			t.Errorf("%s: native responses mode = %v, want %v", tc.key, s.ResponsesAdapterMode(""), tc.nativeResponsesMode)
		}
	}
}

func isNativeResponses(s ProviderSpec) bool {
	m := s.ResponsesAdapterMode("")
	return m == ResponsesAdapterPassthrough || m == ResponsesAdapterAzurePassthrough
}

func TestEffectiveBaseURLDeepseekIgnoresLegacyAPIMode(t *testing.T) {
	for _, mode := range []string{api.ProviderAPIModeOpenAI, api.ProviderAPIModeAnthropic} {
		cfg := &api.SAiProviderConfig{
			BaseURL: "https://api.deepseek.com",
			APIMode: mode,
		}
		s := Get(api.ProviderKeyDeepseek)
		if got := s.EffectiveBaseURL(cfg); got != "https://api.deepseek.com" {
			t.Fatalf("EffectiveBaseURL(mode=%s) = %q", mode, got)
		}
		if got := s.EffectiveAnthropicBaseURL(cfg); got != "https://api.deepseek.com/anthropic" {
			t.Fatalf("EffectiveAnthropicBaseURL(mode=%s) = %q", mode, got)
		}
	}
}

func TestEffectiveBaseURLDeepseekNormalizesLegacyAnthropicBase(t *testing.T) {
	cfg := &api.SAiProviderConfig{
		BaseURL: "https://api.deepseek.com/anthropic",
		APIMode: api.ProviderAPIModeAnthropic,
	}
	s := Get(api.ProviderKeyDeepseek)
	if got := s.EffectiveBaseURL(cfg); got != "https://api.deepseek.com" {
		t.Fatalf("EffectiveBaseURL() = %q", got)
	}
	if got := s.EffectiveAnthropicBaseURL(cfg); got != "https://api.deepseek.com/anthropic" {
		t.Fatalf("EffectiveAnthropicBaseURL() = %q", got)
	}
}

func TestEffectiveBaseURLMoonshotDualProtocol(t *testing.T) {
	cases := []struct {
		base       string
		openaiWant string
		anthropic  string
	}{
		{"https://api.moonshot.cn", "https://api.moonshot.cn", "https://api.moonshot.cn/anthropic"},
		{"https://api.moonshot.cn/", "https://api.moonshot.cn", "https://api.moonshot.cn/anthropic"},
		{"https://api.moonshot.ai", "https://api.moonshot.ai", "https://api.moonshot.ai/anthropic"},
		{"https://api.moonshot.cn/anthropic", "https://api.moonshot.cn", "https://api.moonshot.cn/anthropic"},
	}
	s := Get(api.ProviderKeyMoonshot)
	for _, tc := range cases {
		cfg := &api.SAiProviderConfig{BaseURL: tc.base, APIMode: api.ProviderAPIModeAnthropic}
		if got := s.EffectiveBaseURL(cfg); got != tc.openaiWant {
			t.Fatalf("base %q EffectiveBaseURL = %q, want %q", tc.base, got, tc.openaiWant)
		}
		if got := s.EffectiveAnthropicBaseURL(cfg); got != tc.anthropic {
			t.Fatalf("base %q EffectiveAnthropicBaseURL = %q, want %q", tc.base, got, tc.anthropic)
		}
	}
}

func TestAutoDualProvidersResolveOpenAIForConfigMode(t *testing.T) {
	for _, key := range []string{api.ProviderKeyDeepseek, api.ProviderKeyMoonshot, api.ProviderKeyZhipu, api.ProviderKeyOpencodeGo} {
		s := Get(key)
		if !s.AutoSelectProtocol() {
			t.Fatalf("%s should auto-switch upstream protocol", key)
		}
		if got := s.ResolveUpstreamMode(&api.SAiProviderConfig{APIMode: api.ProviderAPIModeAnthropic}); got != api.ProviderAPIModeOpenAI {
			t.Fatalf("%s ResolveUpstreamMode = %q", key, got)
		}
	}
	if Get(api.ProviderKeyCustom).AutoSelectProtocol() || Get(api.ProviderKeyOpenAI).AutoSelectProtocol() {
		t.Fatal("custom/openai should not be automatic dual providers")
	}
	if got := Get(api.ProviderKeyCustom).ResolveUpstreamMode(&api.SAiProviderConfig{APIMode: api.ProviderAPIModeAnthropic}); got != api.ProviderAPIModeAnthropic {
		t.Fatalf("custom ResolveUpstreamMode = %q", got)
	}
}

func TestEffectiveBaseURLFallbacks(t *testing.T) {
	if got := Get(api.ProviderKeyOpenAI).EffectiveBaseURL(&api.SAiProviderConfig{}); got != "https://api.openai.com" {
		t.Fatalf("openai EffectiveBaseURL() = %q", got)
	}
	cfg := &api.SAiProviderConfig{APIMode: api.ProviderAPIModeAnthropic}
	deepseek := Get(api.ProviderKeyDeepseek)
	if got := deepseek.EffectiveBaseURL(cfg); got != "https://api.deepseek.com" {
		t.Fatalf("deepseek EffectiveBaseURL() = %q", got)
	}
	if got := deepseek.EffectiveAnthropicBaseURL(cfg); got != "https://api.deepseek.com/anthropic" {
		t.Fatalf("deepseek EffectiveAnthropicBaseURL() = %q", got)
	}
	for _, key := range []string{api.ProviderKeyCustom, api.ProviderKeyVLLM, api.ProviderKeyOllama, api.ProviderKeySGLang} {
		if Get(key).DefaultBaseURL() != "" {
			t.Fatalf("%s should not have default base url", key)
		}
	}
}

func TestEffectiveBaseURLCustomNoAnthropicSuffix(t *testing.T) {
	cfg := &api.SAiProviderConfig{
		BaseURL: "https://llm.example.com/v1",
		APIMode: api.ProviderAPIModeAnthropic,
	}
	if got := Get(api.ProviderKeyCustom).EffectiveBaseURL(cfg); got != "https://llm.example.com/v1" {
		t.Fatalf("EffectiveBaseURL(custom) = %q", got)
	}
}

func TestEffectiveBaseURLAndAnthropicForOpencodeGo(t *testing.T) {
	cases := []struct {
		base       string
		openaiWant string
		anthropic  string
	}{
		{"", "https://opencode.ai/inference/go/openai", "https://opencode.ai/inference/go/anthropic"},
		{"https://opencode.ai/inference/go/openai", "https://opencode.ai/inference/go/openai", "https://opencode.ai/inference/go/anthropic"},
		{"https://opencode.ai/inference/go/anthropic", "https://opencode.ai/inference/go/openai", "https://opencode.ai/inference/go/anthropic"},
		{"https://opencode.ai/inference/go", "https://opencode.ai/inference/go/openai", "https://opencode.ai/inference/go/anthropic"},
	}
	s := Get(api.ProviderKeyOpencodeGo)
	for _, tc := range cases {
		cfg := &api.SAiProviderConfig{BaseURL: tc.base}
		if got := s.EffectiveBaseURL(cfg); got != tc.openaiWant {
			t.Fatalf("base %q EffectiveBaseURL = %q, want %q", tc.base, got, tc.openaiWant)
		}
		if got := s.EffectiveAnthropicBaseURL(cfg); got != tc.anthropic {
			t.Fatalf("base %q EffectiveAnthropicBaseURL = %q, want %q", tc.base, got, tc.anthropic)
		}
	}
}

func TestEffectiveBaseURLZhipuDualProtocols(t *testing.T) {
	cases := []struct {
		base       string
		mode       string
		openaiWant string
		anthropic  string
	}{
		{"https://open.bigmodel.cn/api/paas/v4", api.ProviderAPIModeAnthropic, "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn/api/anthropic"},
		{"https://open.bigmodel.cn/api/anthropic", api.ProviderAPIModeAnthropic, "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn/api/anthropic"},
		{"", api.ProviderAPIModeAnthropic, "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn/api/anthropic"},
	}
	s := Get(api.ProviderKeyZhipu)
	for _, tc := range cases {
		cfg := &api.SAiProviderConfig{BaseURL: tc.base, APIMode: tc.mode}
		if got := s.EffectiveBaseURL(cfg); got != tc.openaiWant {
			t.Fatalf("base %q EffectiveBaseURL = %q, want %q", tc.base, got, tc.openaiWant)
		}
		if got := s.EffectiveAnthropicBaseURL(cfg); got != tc.anthropic {
			t.Fatalf("base %q EffectiveAnthropicBaseURL = %q, want %q", tc.base, got, tc.anthropic)
		}
		if got := s.EffectiveResponsesBaseURL(cfg); got != "https://open.bigmodel.cn/api/v1" {
			t.Fatalf("base %q EffectiveResponsesBaseURL = %q", tc.base, got)
		}
	}
}

func TestResponsesBaseURL(t *testing.T) {
	cases := []struct {
		key  string
		base string
		want string
	}{
		{api.ProviderKeyDeepseek, "https://api.deepseek.com", "https://api.deepseek.com"},
		{api.ProviderKeyMoonshot, "https://api.moonshot.ai", "https://api.moonshot.ai"},
		{api.ProviderKeyZhipu, "https://open.bigmodel.cn/api/paas/v4", "https://open.bigmodel.cn/api/v1"},
		{api.ProviderKeyOpenAI, "https://api.openai.com/v1", "https://api.openai.com/v1"},
	}
	for _, tc := range cases {
		cfg := &api.SAiProviderConfig{BaseURL: tc.base}
		if got := Get(tc.key).EffectiveResponsesBaseURL(cfg); got != tc.want {
			t.Fatalf("%s EffectiveResponsesBaseURL(%s) = %q, want %q", tc.key, tc.base, got, tc.want)
		}
	}
}

func TestCustomProtocolBaseURLs(t *testing.T) {
	cfg := &api.SAiProviderConfig{
		OpenAIBaseURL:    "https://llm.example.com/v1/",
		AnthropicBaseURL: "https://llm.example.com/anthropic/",
		GeminiBaseURL:    "https://llm.example.com/v1beta/",
	}
	s := Get(api.ProviderKeyCustom)
	if got := s.EffectiveBaseURL(cfg); got != "https://llm.example.com/v1" {
		t.Fatalf("EffectiveBaseURL(custom) = %q", got)
	}
	if got := s.EffectiveAnthropicBaseURL(cfg); got != "https://llm.example.com/anthropic" {
		t.Fatalf("EffectiveAnthropicBaseURL(custom) = %q", got)
	}
}

func TestResolveUpstream(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		cfg      *api.SAiProviderConfig
		protocol string
		wantBase string
		wantMode string
		wantErr  bool
	}{
		{name: "deepseek default openai", key: api.ProviderKeyDeepseek, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://api.deepseek.com", wantMode: api.ProviderAPIModeOpenAI},
		{name: "deepseek default anthropic", key: api.ProviderKeyDeepseek, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://api.deepseek.com/anthropic", wantMode: api.ProviderAPIModeAnthropic},
		{name: "deepseek gemini unsupported", key: api.ProviderKeyDeepseek, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeGemini, wantErr: true},
		{name: "gemini native", key: api.ProviderKeyGemini, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeGemini, wantBase: "https://generativelanguage.googleapis.com/v1beta", wantMode: api.ProviderAPIModeGemini},
		{name: "gemini anthropic unsupported", key: api.ProviderKeyGemini, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeAnthropic, wantErr: true},
		{name: "opencode-go openai", key: api.ProviderKeyOpencodeGo, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://opencode.ai/inference/go/openai", wantMode: api.ProviderAPIModeOpenAI},
		{name: "opencode-go anthropic", key: api.ProviderKeyOpencodeGo, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://opencode.ai/inference/go/anthropic", wantMode: api.ProviderAPIModeAnthropic},
		{name: "opencode-go legacy anthropic base", key: api.ProviderKeyOpencodeGo, cfg: &api.SAiProviderConfig{BaseURL: "https://opencode.ai/inference/go/anthropic"}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://opencode.ai/inference/go/openai", wantMode: api.ProviderAPIModeOpenAI},
		{name: "openai default", key: api.ProviderKeyOpenAI, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://api.openai.com", wantMode: api.ProviderAPIModeOpenAI},
		{name: "openai anthropic protocol uses config mode", key: api.ProviderKeyOpenAI, cfg: &api.SAiProviderConfig{APIMode: api.ProviderAPIModeAnthropic}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://api.openai.com", wantMode: api.ProviderAPIModeAnthropic},
		{name: "anthropic native", key: api.ProviderKeyAnthropic, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://api.anthropic.com", wantMode: api.ProviderAPIModeAnthropic},
		{name: "vllm requires base url", key: api.ProviderKeyVLLM, cfg: &api.SAiProviderConfig{}, protocol: api.ProviderAPIModeOpenAI, wantErr: true},
		{name: "nil config error", key: api.ProviderKeyOpenAI, cfg: nil, protocol: api.ProviderAPIModeOpenAI, wantErr: true},
		{name: "custom gemini only openai falls back to gemini", key: api.ProviderKeyCustom, cfg: &api.SAiProviderConfig{GeminiBaseURL: "https://llm.example.com/v1beta"}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://llm.example.com/v1beta", wantMode: api.ProviderAPIModeGemini},
		{name: "custom gemini only anthropic unsupported", key: api.ProviderKeyCustom, cfg: &api.SAiProviderConfig{GeminiBaseURL: "https://llm.example.com/v1beta"}, protocol: api.ProviderAPIModeAnthropic, wantErr: true},
		{name: "custom openai only anthropic falls back", key: api.ProviderKeyCustom, cfg: &api.SAiProviderConfig{OpenAIBaseURL: "https://llm.example.com/v1"}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://llm.example.com/v1", wantMode: api.ProviderAPIModeOpenAI},
		{name: "custom multi protocol anthropic", key: api.ProviderKeyCustom, cfg: &api.SAiProviderConfig{OpenAIBaseURL: "https://llm.example.com/v1", AnthropicBaseURL: "https://llm.example.com/anthropic", GeminiBaseURL: "https://llm.example.com/v1beta"}, protocol: api.ProviderAPIModeAnthropic, wantBase: "https://llm.example.com/anthropic", wantMode: api.ProviderAPIModeAnthropic},
		{name: "custom legacy anthropic default openai", key: api.ProviderKeyCustom, cfg: &api.SAiProviderConfig{BaseURL: "https://legacy.example.com/anthropic", APIMode: api.ProviderAPIModeAnthropic}, protocol: api.ProviderAPIModeOpenAI, wantBase: "https://legacy.example.com/anthropic", wantMode: api.ProviderAPIModeAnthropic},
	}
	for _, tc := range cases {
		base, mode, err := Get(tc.key).ResolveUpstream(tc.cfg, tc.protocol)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error, got %s/%s", tc.name, base, mode)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.name, err)
			continue
		}
		if base != tc.wantBase || mode != tc.wantMode {
			t.Errorf("%s: got %s/%s, want %s/%s", tc.name, base, mode, tc.wantBase, tc.wantMode)
		}
	}
}

func TestAnthropicAuthHeaders(t *testing.T) {
	oc := Get(api.ProviderKeyOpencodeGo).AnthropicAuthHeaders("secret")
	if oc["Authorization"] != "Bearer secret" {
		t.Fatalf("opencode-go auth headers = %#v", oc)
	}
	if _, ok := oc["x-api-key"]; ok {
		t.Fatalf("opencode-go should not use x-api-key: %#v", oc)
	}
	m := Get(api.ProviderKeyMoonshot).AnthropicAuthHeaders("secret")
	if m["x-api-key"] != "secret" {
		t.Fatalf("moonshot auth headers = %#v", m)
	}
}

func TestAnthropicBaseURLAndModelsListBaseURL(t *testing.T) {
	oc := Get(api.ProviderKeyOpencodeGo)
	if got := oc.AnthropicBaseURL("https://opencode.ai/inference/go/openai"); got != "https://opencode.ai/inference/go/anthropic" {
		t.Fatalf("opencode-go AnthropicBaseURL = %q", got)
	}
	if got := oc.ModelsListBaseURL(&api.SAiProviderConfig{BaseURL: "https://opencode.ai/inference/go/openai"}); got != "https://opencode.ai/inference/go" {
		t.Fatalf("opencode-go ModelsListBaseURL = %q", got)
	}
	if got := Get(api.ProviderKeyDeepseek).ModelsListBaseURL(&api.SAiProviderConfig{BaseURL: "https://api.deepseek.com"}); got != "https://api.deepseek.com" {
		t.Fatalf("deepseek ModelsListBaseURL = %q", got)
	}
}

func TestChatAndResponsesAdapterModes(t *testing.T) {
	chatCases := []struct {
		key  string
		mode string
		want ChatAdapterMode
	}{
		{api.ProviderKeyCustom, api.ProviderAPIModeGemini, ChatAdapterGemini},
		{api.ProviderKeyCustom, api.ProviderAPIModeAnthropic, ChatAdapterAnthropicBridge},
		{api.ProviderKeyCustom, api.ProviderAPIModeOpenAI, ChatAdapterDefault},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic, ChatAdapterDefault},
		{api.ProviderKeyOpenAI, api.ProviderAPIModeAnthropic, ChatAdapterDefault},
	}
	for _, tc := range chatCases {
		if got := Get(tc.key).ChatAdapterMode(tc.mode); got != tc.want {
			t.Errorf("%s/%s ChatAdapterMode = %v, want %v", tc.key, tc.mode, got, tc.want)
		}
	}
	chatForward := []struct {
		key  string
		mode string
		want string
	}{
		{api.ProviderKeyCustom, api.ProviderAPIModeGemini, "openai_to_gemini"},
		{api.ProviderKeyCustom, api.ProviderAPIModeAnthropic, "openai_to_anthropic"},
		{api.ProviderKeyCustom, api.ProviderAPIModeOpenAI, ""},
		{api.ProviderKeyAnthropic, "", "openai_to_anthropic"},
		{api.ProviderKeyGemini, "", "openai_to_gemini"},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic, ""},
	}
	for _, tc := range chatForward {
		if got := Get(tc.key).ChatForwardAdapter(tc.mode); got != tc.want {
			t.Errorf("%s/%s ChatForwardAdapter = %q, want %q", tc.key, tc.mode, got, tc.want)
		}
	}

	messagesCases := []struct {
		key  string
		mode string
		want MessagesAdapterMode
	}{
		{api.ProviderKeyCustom, api.ProviderAPIModeAnthropic, MessagesAdapterPassthrough},
		{api.ProviderKeyCustom, api.ProviderAPIModeGemini, MessagesAdapterUnsupported},
		{api.ProviderKeyCustom, api.ProviderAPIModeOpenAI, MessagesAdapterTranslate},
		{api.ProviderKeyAnthropic, "", MessagesAdapterPassthrough},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic, MessagesAdapterPassthrough},
		{api.ProviderKeyGemini, "", MessagesAdapterUnsupported},
		{api.ProviderKeyOpenAI, "", MessagesAdapterTranslate},
	}
	for _, tc := range messagesCases {
		if got := Get(tc.key).MessagesAdapterMode(tc.mode); got != tc.want {
			t.Errorf("%s/%s MessagesAdapterMode = %v, want %v", tc.key, tc.mode, got, tc.want)
		}
	}

	responsesCases := []struct {
		key  string
		mode string
		want ResponsesAdapterMode
	}{
		{api.ProviderKeyCustom, api.ProviderAPIModeAnthropic, ResponsesAdapterAnthropicTranslation},
		{api.ProviderKeyCustom, api.ProviderAPIModeGemini, ResponsesAdapterGeminiTranslation},
		{api.ProviderKeyCustom, api.ProviderAPIModeOpenAI, ResponsesAdapterChatTranslation},
		{api.ProviderKeyAnthropic, "", ResponsesAdapterAnthropicTranslation},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic, ResponsesAdapterPassthrough},
		{api.ProviderKeyOpenAI, "", ResponsesAdapterPassthrough},
		{api.ProviderKeyAzure, "", ResponsesAdapterAzurePassthrough},
		{api.ProviderKeyGemini, "", ResponsesAdapterGeminiTranslation},
		{api.ProviderKeyVLLM, "", ResponsesAdapterChatTranslation},
	}
	for _, tc := range responsesCases {
		if got := Get(tc.key).ResponsesAdapterMode(tc.mode); got != tc.want {
			t.Errorf("%s/%s ResponsesAdapterMode = %v, want %v", tc.key, tc.mode, got, tc.want)
		}
	}
}

func TestOpencodeGoModelFilteringAndResponsesURL(t *testing.T) {
	s := Get(api.ProviderKeyOpencodeGo)
	if s.AcceptModelEntry("glm-5.3", "chat") != true {
		t.Fatal("chat model should be accepted")
	}
	if s.AcceptModelEntry("iceman-contributor-free", "chat") != false {
		t.Fatal("-free model should be filtered")
	}
	if s.AcceptModelEntry("jev-1.14", "decision") != false {
		t.Fatal("decision model should be filtered")
	}
	if got := s.ResponsesRequestURL("https://opencode.ai/inference/go/openai"); got != "https://opencode.ai/inference/go/openai/v1/responses" {
		t.Fatalf("opencode-go ResponsesRequestURL = %q", got)
	}
	zhipu := Get(api.ProviderKeyZhipu)
	if got := zhipu.ResponsesRequestURL("https://open.bigmodel.cn/api/paas/v4"); got != "https://open.bigmodel.cn/api/v1/responses" {
		t.Fatalf("zhipu ResponsesRequestURL = %q", got)
	}
	deepseek := Get(api.ProviderKeyDeepseek)
	if got := deepseek.ResponsesRequestURL("https://api.deepseek.com"); got != "https://api.deepseek.com/responses" {
		t.Fatalf("deepseek ResponsesRequestURL = %q", got)
	}
	if deepseek.SupportsResponsesSubResource() {
		t.Fatal("deepseek should not support responses subresources")
	}
	if !zhipu.SupportsResponsesSubResource() {
		t.Fatal("zhipu should support responses subresources")
	}
}

func TestCatalogModelsPerProvider(t *testing.T) {
	publicKeys := []string{
		api.ProviderKeyOpenAI, api.ProviderKeyDeepseek, api.ProviderKeyAnthropic,
		api.ProviderKeyGemini, api.ProviderKeyMoonshot, api.ProviderKeyXiaomi,
		api.ProviderKeyZhipu, api.ProviderKeyOpencodeGo,
	}
	for _, pk := range publicKeys {
		s := Get(pk)
		if s.DefaultBaseURL() == "" {
			t.Errorf("%q should have default public base URL", pk)
		}
		if len(s.CatalogModels()) == 0 {
			t.Errorf("expected catalog models for public provider %q", pk)
		}
	}
	for _, pk := range []string{api.ProviderKeyOllama, api.ProviderKeyVLLM, api.ProviderKeySGLang} {
		if Get(pk).DefaultBaseURL() != "" {
			t.Errorf("%q should not be treated as public SaaS provider", pk)
		}
	}
	if Get(api.ProviderKeyCustom).CatalogModels() != nil {
		t.Fatal("custom should have no built-in catalog")
	}
	if len(Get(api.ProviderKeyAliyun).CatalogModels()) != 0 {
		t.Fatal("aliyun catalog must remain offline (not auto-seeded)")
	}
	if got := CatalogContextWindow("qwen-turbo"); got != 1_000_000 {
		t.Fatalf("offline aliyun context window = %d", got)
	}
	if got := CatalogContextWindow("glm-5.3"); got != 1_000_000 {
		t.Fatalf("opencode-go catalog context window = %d", got)
	}
	if got := CatalogSeedDescription("deepseek-v4.1-flash"); got != "DeepSeek V4.1 Flash 1214" {
		t.Fatalf("opencode-go catalog description = %q", got)
	}
}

func TestOpencodeGoSessionHeaders(t *testing.T) {
	oc := Get(api.ProviderKeyOpencodeGo)
	if !oc.NeedsSessionID() {
		t.Fatal("opencode-go should require a conversation session id")
	}
	for _, key := range []string{api.ProviderKeyOpenAI, api.ProviderKeyAnthropic, api.ProviderKeyDeepseek, api.ProviderKeyCustom} {
		if Get(key).NeedsSessionID() {
			t.Fatalf("%s should not require a conversation session id", key)
		}
	}
	headers := oc.UpstreamHeaders("session-123")
	if headers["x-opencode-session"] != "session-123" {
		t.Fatalf("opencode-go session header = %#v", headers)
	}
	if ua := headers["User-Agent"]; ua == "" || ua == "Go-http-client/1.1" {
		t.Fatalf("opencode-go user agent = %q", ua)
	}
	noSession := oc.UpstreamHeaders("")
	if _, ok := noSession["x-opencode-session"]; ok {
		t.Fatalf("empty session should not set x-opencode-session: %#v", noSession)
	}
	if noSession["User-Agent"] == "" {
		t.Fatalf("opencode-go should always set user agent: %#v", noSession)
	}
	if got := Get(api.ProviderKeyOpenAI).UpstreamHeaders("session-123"); len(got) != 0 {
		t.Fatalf("openai should not add provider headers: %#v", got)
	}
}
