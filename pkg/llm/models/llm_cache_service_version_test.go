package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestCacheServiceVersionAttachable(t *testing.T) {
	if err := cacheServiceVersionAttachable(nil); err == nil {
		t.Fatal("expected error for nil service")
	}
	pending := &SLLMCacheService{VersionProbeStatus: api.LLM_CACHE_VERSION_PROBE_PENDING}
	if err := cacheServiceVersionAttachable(pending); err == nil {
		t.Fatal("expected error for pending probe")
	}
	failed := &SLLMCacheService{VersionProbeStatus: api.LLM_CACHE_VERSION_PROBE_FAILED, VersionProbeMessage: "boom"}
	if err := cacheServiceVersionAttachable(failed); err == nil || err.Error() != "boom" {
		t.Fatalf("failed probe: %v", err)
	}
	readyEmpty := &SLLMCacheService{VersionProbeStatus: api.LLM_CACHE_VERSION_PROBE_READY}
	if err := cacheServiceVersionAttachable(readyEmpty); err == nil {
		t.Fatal("expected error for empty version")
	}
	ready := &SLLMCacheService{Version: "0.5.1", VersionProbeStatus: api.LLM_CACHE_VERSION_PROBE_READY}
	if err := cacheServiceVersionAttachable(ready); err != nil {
		t.Fatal(err)
	}
}
