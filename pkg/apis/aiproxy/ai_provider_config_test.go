package aiproxy

import "testing"

func TestResolvedAPIModeDefault(t *testing.T) {
	cfg := &SAiProviderConfig{}
	if got := cfg.ResolvedAPIMode(); got != ProviderAPIModeOpenAI {
		t.Fatalf("ResolvedAPIMode() = %q, want %q", got, ProviderAPIModeOpenAI)
	}
}

func TestCustomProtocolBaseURLs(t *testing.T) {
	cfg := &SAiProviderConfig{
		OpenAIBaseURL:    "https://llm.example.com/v1/",
		AnthropicBaseURL: "https://llm.example.com/anthropic/",
		GeminiBaseURL:    "https://llm.example.com/v1beta/",
	}
	urls := cfg.CustomProtocolBaseURLs()
	if urls[ProviderAPIModeOpenAI] != "https://llm.example.com/v1" ||
		urls[ProviderAPIModeAnthropic] != "https://llm.example.com/anthropic" ||
		urls[ProviderAPIModeGemini] != "https://llm.example.com/v1beta" {
		t.Fatalf("custom protocol urls = %#v", urls)
	}
	legacy := &SAiProviderConfig{BaseURL: "https://legacy.example.com/anthropic", APIMode: ProviderAPIModeAnthropic}
	if got := legacy.CustomProtocolBaseURL(ProviderAPIModeAnthropic); got != "https://legacy.example.com/anthropic" {
		t.Fatalf("legacy custom anthropic url = %q", got)
	}
	if got := legacy.CustomProtocolBaseURL(ProviderAPIModeOpenAI); got != "" {
		t.Fatalf("legacy custom openai url = %q", got)
	}
}
