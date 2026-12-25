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

package aiproxy

import "strings"

// Built-in provider_key values (registered in providers runtime registry).
const (
	ProviderKeyAliyun      = "aliyun"
	ProviderKeyAnthropic   = "anthropic"
	ProviderKeyAzure       = "azure"
	ProviderKeyBaidu       = "baidu"
	ProviderKeyBedrock     = "bedrock"
	ProviderKeyCerebras    = "cerebras"
	ProviderKeyCohere      = "cohere"
	ProviderKeyCustom      = "custom"
	ProviderKeyDeepseek    = "deepseek"
	ProviderKeyElevenlabs  = "elevenlabs"
	ProviderKeyFireworks   = "fireworks"
	ProviderKeyGemini      = "gemini"
	ProviderKeyGroq        = "groq"
	ProviderKeyHuggingface = "huggingface"
	ProviderKeyMistral     = "mistral"
	ProviderKeyMoonshot    = "moonshot"
	ProviderKeyNebius      = "nebius"
	ProviderKeyOllama      = "ollama"
	ProviderKeyOpenAI      = "openai"
	ProviderKeyOpenrouter  = "openrouter"
	ProviderKeyOpencodeGo  = "opencode-go"
	ProviderKeyParasail    = "parasail"
	ProviderKeyPerplexity  = "perplexity"
	ProviderKeyReplicate   = "replicate"
	ProviderKeyRunway      = "runway"
	ProviderKeySGLang      = "sglang"
	ProviderKeyVertex      = "vertex"
	ProviderKeyVLLM        = "vllm"
	ProviderKeyXai         = "xai"
	ProviderKeyXiaomi      = "xiaomi"
	ProviderKeyZhipu       = "zhipu"
)

const (
	ProviderAPIModeOpenAI    = "openai"
	ProviderAPIModeAnthropic = "anthropic"
	ProviderAPIModeGemini    = "gemini"
)

// IsValidProviderAPIMode reports whether mode is a supported api_mode value.
func IsValidProviderAPIMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ProviderAPIModeOpenAI, ProviderAPIModeAnthropic, ProviderAPIModeGemini:
		return true
	default:
		return false
	}
}
