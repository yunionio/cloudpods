package models

import "testing"

func TestDefaultLMCacheImageNameStable(t *testing.T) {
	a := defaultLMCacheImageName("registry.cn-beijing.aliyuncs.com/cloudpods/lmcache-standalone", "nightly-2026-12-11")
	b := defaultLMCacheImageName("registry.cn-beijing.aliyuncs.com/cloudpods/lmcache-standalone", "nightly-2026-12-11")
	if a != b {
		t.Fatalf("name not stable: %q vs %q", a, b)
	}
	if a == defaultLMCacheImageName("registry.cn-beijing.aliyuncs.com/cloudpods/lmcache-standalone", "other") {
		t.Fatal("different labels should produce different names")
	}
}
