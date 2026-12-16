package llm

import "testing"

func TestValidateExtendedKVCacheShared(t *testing.T) {
	cfg := &ExtendedKVCacheConfig{Enabled: true}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error without cache_service_id")
	}
	cfg.CacheServiceId = "svc-1"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != LLM_CACHE_MODE_SHARED {
		t.Fatalf("mode = %q", cfg.Mode)
	}
}

func TestNormalizeLLMCacheServiceCreate(t *testing.T) {
	in := &LLMCacheServiceCreateInput{LLMImageId: "img"}
	NormalizeLLMCacheServiceCreate(in)
	if in.Memory != LLM_CACHE_DEFAULT_MEMORY_MB {
		t.Fatalf("memory = %d", in.Memory)
	}
	if in.EvictionPolicy != "LRU" {
		t.Fatalf("policy = %s", in.EvictionPolicy)
	}
	if err := ValidateLLMCacheServiceCreate(in); err != nil {
		t.Fatal(err)
	}
}
