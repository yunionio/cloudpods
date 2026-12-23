package models

import (
	"context"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

func TestRejectProviderConfigAPIKeyInJSON(t *testing.T) {
	obj, err := jsonutils.Parse([]byte(`{"config":{"api_key":"sk-test"}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	err = rejectProviderConfigAPIKeyInJSON(obj)
	if err == nil {
		t.Fatal("expected error for config.api_key")
	}
	if !strings.Contains(err.Error(), "config.api_key is not supported") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRejectProviderConfigAPIKeyInJSONAllowsValidConfig(t *testing.T) {
	obj, err := jsonutils.Parse([]byte(`{"config":{"base_url":"https://api.openai.com"}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	err = rejectProviderConfigAPIKeyInJSON(obj)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAiProviderCreateInputDefaultsEnabled(t *testing.T) {
	input := api.AiProviderCreateInput{
		ProviderKey: "deepseek",
	}
	if input.Enabled != nil {
		t.Fatal("expected enabled unset before defaulting")
	}
	if input.Disabled != nil {
		t.Fatal("expected disabled unset before defaulting")
	}
	input.SetEnabled()
	if input.Enabled == nil || !*input.Enabled {
		t.Fatal("expected enabled=true after SetEnabled")
	}
}

func TestResolveUpstreamAPIKeyNilProvider(t *testing.T) {
	_, err := resolveUpstreamAPIKey(nil, "gpt-4o")
	if err == nil {
		t.Fatal("expected error for nil provider")
	}
}

func TestValidateAiProviderConfigCustomRequiresBaseURL(t *testing.T) {
	err := validateAiProviderConfig(nil, api.ProviderKeyCustom)
	if err == nil {
		t.Fatal("expected error when custom has no config")
	}
	err = validateAiProviderConfig(&api.SAiProviderConfig{}, api.ProviderKeyCustom)
	if err == nil {
		t.Fatal("expected error when custom base_url empty")
	}
}

func TestValidateAiProviderConfigCustomAnthropic(t *testing.T) {
	cfg := &api.SAiProviderConfig{
		BaseURL: "https://llm.example.com/anthropic",
		APIMode: api.ProviderAPIModeAnthropic,
	}
	if err := validateAiProviderConfig(cfg, api.ProviderKeyCustom); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateAiProviderConfigCustomMultiProtocol(t *testing.T) {
	cfg := &api.SAiProviderConfig{
		OpenAIBaseURL:    "https://llm.example.com/v1",
		AnthropicBaseURL: "https://llm.example.com/anthropic",
		GeminiBaseURL:    "https://llm.example.com/v1beta",
	}
	if err := validateAiProviderConfig(cfg, api.ProviderKeyCustom); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := validateAiProviderConfig(&api.SAiProviderConfig{GeminiBaseURL: "https://llm.example.com/v1beta"}, api.ProviderKeyCustom); err != nil {
		t.Fatalf("gemini-only custom config should be valid: %v", err)
	}
	if err := validateAiProviderConfig(&api.SAiProviderConfig{OpenAIBaseURL: "ftp://llm.example.com"}, api.ProviderKeyCustom); err == nil {
		t.Fatal("expected invalid protocol URL error")
	}
}

func TestValidateAiProviderConfigGeminiModeOnlyForCustom(t *testing.T) {
	if err := validateAiProviderConfig(&api.SAiProviderConfig{APIMode: api.ProviderAPIModeGemini}, api.ProviderKeyCustom); err == nil {
		t.Fatal("custom gemini mode requires a protocol base url")
	}
	if err := validateAiProviderConfig(&api.SAiProviderConfig{OpenAIBaseURL: "https://llm.example.com/v1", APIMode: api.ProviderAPIModeGemini}, api.ProviderKeyCustom); err != nil {
		t.Fatalf("custom gemini mode should be valid: %v", err)
	}
	if err := validateAiProviderConfig(&api.SAiProviderConfig{APIMode: api.ProviderAPIModeGemini}, api.ProviderKeyGemini); err == nil {
		t.Fatal("gemini provider config.api_mode=gemini should be rejected")
	}
}

func TestAiProviderReferrerManagers(t *testing.T) {
	managers := aiProviderReferrerManagers()
	got := make([]string, 0, len(managers))
	for _, man := range managers {
		got = append(got, man.KeywordPlural())
	}
	want := []string{"ai_models", "ai_keys"}
	if len(got) != len(want) {
		t.Fatalf("expected %d referrer managers %v, got %v", len(want), want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("referrer manager[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestAiProviderDeleteBusyErrors(t *testing.T) {
	prov := &SAiProvider{}
	prov.Name = "deepseek-1"
	refCnts := map[db.IModelManager]int{
		AiModelManager: 3,
	}
	errs := aiProviderDeleteBusyErrors(prov, refCnts)
	if len(errs) != 1 {
		t.Fatalf("expected 1 error, got %d", len(errs))
	}
	msg := errs[0].Error()
	if !strings.Contains(msg, "deepseek-1") {
		t.Fatalf("error should mention provider name: %q", msg)
	}
	if !strings.Contains(msg, "still referred to by") {
		t.Fatalf("error should mention referred to: %q", msg)
	}
	if !strings.Contains(msg, "ai_models") {
		t.Fatalf("error should mention ai_models: %q", msg)
	}
}

func TestResolveProviderSecretForConnectivityEmptyId(t *testing.T) {
	_, err := resolveProviderSecretForConnectivity(&SAiProvider{})
	if err == nil {
		t.Fatal("expected error for empty provider id")
	}
}

func TestPerformSetModelsRequiresModels(t *testing.T) {
	p := &SAiProvider{}
	_, err := p.PerformSetModels(context.Background(), nil, nil, api.AiProviderSetModelsInput{})
	if err == nil || !strings.Contains(err.Error(), "models is required") {
		t.Fatalf("expected models required error, got %v", err)
	}
}
