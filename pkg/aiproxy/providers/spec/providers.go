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
	"strings"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/deepseek"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

const defaultPrompt = "用一句话介绍这个模型"

func init() {
	Register(&CompatSpec{
		KeyValue: "openai", DefaultBase: "https://api.openai.com",
		DefaultModel: "gpt-4o-mini", Prompt: defaultPrompt,
		Catalog:         openaiCatalogModels,
		APIKeyEnvs:      []string{"DEEPSEEK_API_KEY", "OPENAI_API_KEY"},
		NativeResponses: true, NativeResponsesMode: ResponsesAdapterPassthrough,
	})
	Register(&CompatSpec{
		KeyValue: "azure", DefaultModel: "",
		NativeResponses: true, NativeResponsesMode: ResponsesAdapterAzurePassthrough,
	})
	Register(&CompatSpec{
		KeyValue: "anthropic", DefaultBase: "https://api.anthropic.com",
		DefaultModel: "claude-sonnet-4-5", Prompt: defaultPrompt,
		Catalog:                anthropicCatalogModels,
		APIKeyEnvs:             []string{"ANTHROPIC_API_KEY"},
		AnthropicNative:        true,
		ResponsesDefaultMode:   ResponsesAdapterAnthropicTranslation,
		ChatForwardAdapterName: "openai_to_anthropic",
	})
	Register(&CompatSpec{
		KeyValue: "gemini", DefaultBase: "https://generativelanguage.googleapis.com/v1beta",
		DefaultModel: "", Prompt: defaultPrompt,
		Catalog:     geminiCatalogModels,
		SupportsGem: true, NoAnthropicMessages: true,
		ResponsesDefaultMode:   ResponsesAdapterGeminiTranslation,
		ChatForwardAdapterName: "openai_to_gemini",
	})
	Register(&CompatSpec{
		KeyValue: "deepseek", DefaultBase: "https://api.deepseek.com",
		DefaultModel: "deepseek-v4-flash", Prompt: defaultPrompt,
		Catalog:      deepseekCatalogModels,
		SupportsDual: true, AutoDual: true,
		NormalizeBaseFn: func(base string) string {
			if strings.HasSuffix(strings.ToLower(base), "/anthropic") {
				return strings.TrimRight(base[:len(base)-len("/anthropic")], "/")
			}
			return base
		},
		AnthropicBaseFn: func(base string) string {
			if strings.HasSuffix(strings.ToLower(base), "/anthropic") {
				return base
			}
			return base + "/anthropic"
		},
		NativeResponses: true, NativeResponsesMode: ResponsesAdapterPassthrough,
		NoResponsesSubResource: true,
		ResponsesRequestURLFn:  func(base string) string { return deepseek.ResponsesURL(base) },
	})
	Register(&CompatSpec{
		KeyValue: "moonshot", DefaultBase: "https://api.moonshot.cn",
		DefaultModel: "kimi-k2.6", Prompt: "用一句话介绍 Kimi",
		Catalog:      moonshotKimiSeedModels,
		APIKeyEnvs:   []string{"MOONSHOT_API_KEY"},
		SupportsDual: true, AutoDual: true,
		NormalizeBaseFn: func(base string) string {
			if strings.HasSuffix(strings.ToLower(base), "/anthropic") {
				return strings.TrimRight(base[:len(base)-len("/anthropic")], "/")
			}
			return base
		},
		AnthropicBaseFn: func(base string) string {
			if strings.HasSuffix(strings.ToLower(base), "/anthropic") {
				return base
			}
			return base + "/anthropic"
		},
		NativeResponses: true, NativeResponsesMode: ResponsesAdapterPassthrough,
		NoResponsesSubResource: true,
	})
	Register(&CompatSpec{
		KeyValue: "zhipu", DefaultBase: "https://open.bigmodel.cn/api/paas/v4",
		DefaultModel: "glm-5.2", Prompt: "用一句话介绍 Z.AI GLM",
		Catalog:      zhipuGLMSeedModels,
		APIKeyEnvs:   []string{"ZHIPU_API_KEY", "ZAI_API_KEY"},
		SupportsDual: true, AutoDual: true,
		NormalizeBaseFn: func(base string) string {
			if strings.HasSuffix(strings.ToLower(base), "/api/anthropic") {
				return strings.TrimRight(base[:len(base)-len("/api/anthropic")], "/") + "/api/paas/v4"
			}
			return base
		},
		AnthropicBaseFn: func(base string) string {
			lower := strings.ToLower(base)
			switch {
			case strings.HasSuffix(lower, "/api/anthropic"):
				return base
			case strings.HasSuffix(lower, "/api/paas/v4"):
				return strings.TrimRight(base[:len(base)-len("/api/paas/v4")], "/") + "/api/anthropic"
			case strings.EqualFold(base, "https://open.bigmodel.cn/api/paas/v4"):
				return "https://open.bigmodel.cn/api/anthropic"
			default:
				return base
			}
		},
		ResponsesBaseFn: func(base string) string {
			lower := strings.ToLower(base)
			switch {
			case strings.HasSuffix(lower, "/api/paas/v4"):
				return strings.TrimRight(base[:len(base)-len("/api/paas/v4")], "/") + "/api/v1"
			case strings.HasSuffix(lower, "/api/v1"):
				return base
			default:
				return base
			}
		},
		NativeResponses: true, NativeResponsesMode: ResponsesAdapterPassthrough,
	})
	Register(&CompatSpec{
		KeyValue: "opencode-go", DefaultBase: openCodeGoDefaultBase,
		DefaultModel: "deepseek-v4.1-flash", Prompt: defaultPrompt,
		Catalog:      opencodeGoSeedModels,
		SupportsDual: true, AutoDual: true,
		NormalizeBaseFn:        openCodeGoNormalizeBase,
		AnthropicBaseFn:        openCodeGoAnthropicBase,
		ModelsListBaseURLFn:    openCodeGoModelsListBase,
		AcceptModelEntryFn:     acceptOpenCodeGoModel,
		AnthropicAuthHeadersFn: openCodeGoAuthHeaders,
		SessionRequired:        true,
		UpstreamHeadersFn:      openCodeGoUpstreamHeaders,
		NativeResponses:        true, NativeResponsesMode: ResponsesAdapterPassthrough,
	})
	Register(&CustomSpec{CompatSpec: CompatSpec{
		KeyValue: "custom", SupportsDual: true, Custom: true,
		MessagesAdapterModeFn: func(apiMode string) MessagesAdapterMode {
			switch normalize(apiMode) {
			case api.ProviderAPIModeAnthropic:
				return MessagesAdapterPassthrough
			case api.ProviderAPIModeGemini:
				return MessagesAdapterUnsupported
			default:
				return MessagesAdapterTranslate
			}
		},
		ResponsesAdapterModeFn: func(apiMode string) ResponsesAdapterMode {
			switch normalize(apiMode) {
			case api.ProviderAPIModeAnthropic:
				return ResponsesAdapterAnthropicTranslation
			case api.ProviderAPIModeGemini:
				return ResponsesAdapterGeminiTranslation
			default:
				return ResponsesAdapterChatTranslation
			}
		},
		ChatAdapterModeFn: func(apiMode string) ChatAdapterMode {
			switch normalize(apiMode) {
			case api.ProviderAPIModeGemini:
				return ChatAdapterGemini
			case api.ProviderAPIModeAnthropic:
				return ChatAdapterAnthropicBridge
			default:
				return ChatAdapterDefault
			}
		},
		ChatForwardAdapterFn: func(apiMode string) string {
			switch normalize(apiMode) {
			case api.ProviderAPIModeGemini:
				return "openai_to_gemini"
			case api.ProviderAPIModeAnthropic:
				return "openai_to_anthropic"
			default:
				return ""
			}
		},
	}})

	registerCompatProviders()
}

func registerCompatProviders() {
	specs := []*CompatSpec{
		{KeyValue: "groq", DefaultBase: "https://api.groq.com/openai", Catalog: groqCatalogModels},
		{KeyValue: "mistral", DefaultBase: "https://api.mistral.ai", Catalog: mistralCatalogModels},
		{KeyValue: "openrouter", DefaultBase: "https://openrouter.ai/api", Catalog: openrouterCatalogModels},
		{KeyValue: "huggingface", DefaultBase: "https://router.huggingface.co", Catalog: huggingfaceCatalogModels},
		{KeyValue: "xiaomi", DefaultBase: "https://api.xiaomimimo.com", DefaultModel: "mimo-v2-flash", Prompt: "用一句话介绍小米 MiMo", Catalog: xiaomiMimoSeedModels, APIKeyEnvs: []string{"MIMO_API_KEY"}},
		{KeyValue: "aliyun", DefaultModel: "qwen-turbo", Prompt: "用一句话介绍通义千问", APIKeyEnvs: []string{"DASHSCOPE_API_KEY"}},
		{KeyValue: "ollama", Catalog: ollamaCatalogModels},
		{KeyValue: "vllm", Catalog: vllmCatalogModels},
		{KeyValue: "sglang"},
		{KeyValue: "baidu"},
		{KeyValue: "bedrock"},
		{KeyValue: "cohere"},
		{KeyValue: "cerebras"},
		{KeyValue: "elevenlabs"},
		{KeyValue: "fireworks"},
		{KeyValue: "nebius"},
		{KeyValue: "parasail"},
		{KeyValue: "perplexity"},
		{KeyValue: "replicate"},
		{KeyValue: "runway"},
		{KeyValue: "vertex"},
		{KeyValue: "xai"},
	}
	for _, s := range specs {
		if strings.TrimSpace(s.Prompt) == "" && s.DefaultModel != "" {
			s.Prompt = defaultPrompt
		}
		Register(s)
	}
}
