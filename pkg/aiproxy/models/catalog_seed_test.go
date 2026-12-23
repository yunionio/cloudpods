package models

import (
	"reflect"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestCatalogSeedModelsForPublicProviders(t *testing.T) {
	publicKeys := []string{
		api.ProviderKeyOpenAI,
		api.ProviderKeyDeepseek,
		api.ProviderKeyAnthropic,
		api.ProviderKeyGemini,
		api.ProviderKeyMoonshot,
		api.ProviderKeyXiaomi,
		api.ProviderKeyZhipu,
		api.ProviderKeyOpencodeGo,
	}
	for _, pk := range publicKeys {
		if spec.Get(pk).DefaultBaseURL() == "" {
			t.Fatalf("%q should have default public base URL", pk)
		}
		entries := catalogSeedModelsForProvider(pk)
		if len(entries) == 0 {
			t.Fatalf("expected catalog models for public provider %q", pk)
		}
	}
}

func TestCatalogSeedModelsSkippedForSelfHostedProviders(t *testing.T) {
	selfHosted := []string{api.ProviderKeyOllama, api.ProviderKeyVLLM, api.ProviderKeySGLang}
	for _, pk := range selfHosted {
		if spec.Get(pk).DefaultBaseURL() != "" {
			t.Fatalf("%q should not be treated as public SaaS provider", pk)
		}
	}
}

func TestCatalogContextWindow(t *testing.T) {
	cases := []struct {
		modelKey string
		want     int
	}{
		{modelKey: "deepseek-v4-pro", want: 1_000_000},
		{modelKey: "deepseek-v4-flash", want: 1_000_000},
		{modelKey: "deepseek-flash", want: 1_000_000},
		{modelKey: "deepseek-chat", want: 1_000_000},
		{modelKey: "glm-5.2", want: 1_000_000},
		{modelKey: "glm-5.3", want: 1_000_000},
		{modelKey: "kimi-k3", want: 1_000_000},
		{modelKey: "mimo-v2.5", want: 1_000_000},
		{modelKey: "gpt-4.1", want: 1_000_000},
		{modelKey: "gpt-5.6", want: 1_050_000},
		{modelKey: "gemini-2.0-flash", want: 1_000_000},
		{modelKey: "gemini-1.5-pro", want: 2_000_000},
		{modelKey: "claude-opus-4-20250514", want: 1_000_000},
		{modelKey: "claude-sonnet-5", want: 1_000_000},
		{modelKey: "claude-3-5-sonnet-20241022", want: 200_000},
		{modelKey: "gpt-4o", want: 128_000},
		{modelKey: "gpt-5.2", want: 400_000},
		{modelKey: "glm-5.1", want: 200_000},
		{modelKey: "kimi-k2.6", want: 262_144},
		{modelKey: "moonshot-v1-128k", want: 128_000},
		{modelKey: "qwen-turbo", want: 1_000_000},
		{modelKey: "qwen-plus", want: 1_000_000},
		{modelKey: "qwen2.5-72b-instruct", want: 128_000},
		{modelKey: "qwen3-235b-a22b", want: 128_000},
		{modelKey: "", want: 0},
	}
	for _, tc := range cases {
		got := CatalogContextWindow(tc.modelKey)
		if got != tc.want {
			t.Errorf("CatalogContextWindow(%q) = %d, want %d", tc.modelKey, got, tc.want)
		}
	}
}

func TestCatalogSeedInputModalities(t *testing.T) {
	cases := []struct {
		modelKey string
		want     []string
	}{
		{"deepseek-flash", []string{"text", "image"}},
		{"deepseek-v4-flash", []string{"text", "image"}},
		{"deepseek/deepseek-flash", []string{"text", "image"}},
		{"deepseek-v4-pro", nil},
		{"deepseek-chat", nil},
		{"unknown-model", nil},
	}
	for _, tc := range cases {
		got := CatalogSeedInputModalities(tc.modelKey)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("CatalogSeedInputModalities(%q) = %v, want %v", tc.modelKey, got, tc.want)
		}
	}
}

func TestWithCatalogInputModalities(t *testing.T) {
	cfg, changed := withCatalogInputModalities("deepseek-flash", nil)
	if !changed || cfg == nil {
		t.Fatal("expected nil config to receive catalog modalities")
	}
	if cfg.Version != api.AiModelConfigVersion {
		t.Fatalf("version = %d", cfg.Version)
	}
	if !reflect.DeepEqual(cfg.InputModalities, []string{"text", "image"}) {
		t.Fatalf("modalities = %v", cfg.InputModalities)
	}

	textOnly := &api.SAiModelConfig{Category: api.ModelCategoryLLM, InputModalities: []string{"text"}}
	cfg, changed = withCatalogInputModalities("deepseek-v4-flash", textOnly)
	if !changed || !reflect.DeepEqual(cfg.InputModalities, []string{"text", "image"}) {
		t.Fatalf("default text-only config = %+v changed=%v", cfg, changed)
	}
	if !reflect.DeepEqual(textOnly.InputModalities, []string{"text"}) {
		t.Fatalf("input config mutated: %v", textOnly.InputModalities)
	}

	explicit := &api.SAiModelConfig{Category: api.ModelCategoryLLM, InputModalities: []string{"text", "file"}}
	cfg, changed = withCatalogInputModalities("deepseek-flash", explicit)
	if changed || cfg != explicit {
		t.Fatalf("explicit modalities should be preserved: %+v changed=%v", cfg, changed)
	}

	embedding := &api.SAiModelConfig{Category: api.ModelCategoryEmbedding}
	cfg, changed = withCatalogInputModalities("deepseek-flash", embedding)
	if changed || cfg != embedding {
		t.Fatalf("non-llm category should not receive image: %+v changed=%v", cfg, changed)
	}

	pro := &api.SAiModelConfig{Category: api.ModelCategoryLLM}
	cfg, changed = withCatalogInputModalities("deepseek-v4-pro", pro)
	if changed || cfg != pro {
		t.Fatalf("text-only model should not change: %+v changed=%v", cfg, changed)
	}
}

func TestAiModelEffectiveContextWindow(t *testing.T) {
	m := &SAiModel{ModelKey: "gpt-4o", ContextWindow: 64_000}
	if got := m.EffectiveContextWindow(); got != 64_000 {
		t.Fatalf("persisted override = %d, want 64000", got)
	}
	m.ContextWindow = 0
	if got := m.EffectiveContextWindow(); got != 128_000 {
		t.Fatalf("catalog fallback = %d, want 128000", got)
	}
}
