package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestEffectiveOwner(t *testing.T) {
	legacy := &SLLM{LLMDeploymentId: "dep-1"}
	if kind, id := legacy.EffectiveOwner(); kind != api.LLMOwnerKindDeployment || id != "dep-1" {
		t.Fatalf("legacy owner = %q/%q", kind, id)
	}
	if legacy.DeploymentId() != "dep-1" || legacy.IsCacheOwner() {
		t.Fatal("legacy row must resolve as deployment owner")
	}

	cache := &SLLM{OwnerKind: api.LLMOwnerKindCacheService, OwnerId: "cache-1"}
	if !cache.IsCacheOwner() || cache.DeploymentId() != "" {
		t.Fatal("cache owner mis-detected")
	}

	// owner_id without owner_kind defaults to deployment.
	partial := &SLLM{OwnerId: "dep-2"}
	if kind, _ := partial.EffectiveOwner(); kind != api.LLMOwnerKindDeployment {
		t.Fatalf("partial owner kind = %q", kind)
	}
}

func TestDistRoleDerivation(t *testing.T) {
	single := &SLLM{}
	if single.DistRole() != "" || single.IsDistributedMember() {
		t.Fatal("single pod must not be a distributed member")
	}
	leader := WithMembership(&SLLM{}, api.DistMembership{Role: api.LLM_DIST_ROLE_LEADER, Nnodes: 2})
	if leader.DistRole() != api.LLM_DIST_ROLE_LEADER || !leader.IsDistLeader() {
		t.Fatalf("leader role = %q", leader.DistRole())
	}
	follower := WithMembership(&SLLM{}, api.DistMembership{Role: api.LLM_DIST_ROLE_FOLLOWER, Nnodes: 2, Rank: 1, LeaderId: "leader"})
	if follower.DistRole() != api.LLM_DIST_ROLE_FOLLOWER || !follower.IsDistFollower() {
		t.Fatalf("follower role = %q", follower.DistRole())
	}
	// PD and distributed roles coexist in separate dimensions.
	pdFollower := WithMembership(&SLLM{}, api.DistMembership{Role: api.LLM_DIST_ROLE_FOLLOWER, Nnodes: 2, Rank: 1, LeaderId: "leader"}, api.PDPlacement{Role: api.LLM_PD_ROLE_PREFILL})
	if !pdFollower.IsPDEngine() || !pdFollower.IsDistFollower() {
		t.Fatal("PD engine must be able to be a distributed follower")
	}
}

func TestOwnerKindMatchesManagerKeyword(t *testing.T) {
	if got := GetLLMDeploymentManager().Keyword(); got != api.LLMOwnerKindDeployment {
		t.Fatalf("deployment keyword = %q, want %q", got, api.LLMOwnerKindDeployment)
	}
	if got := GetLLMCacheServiceManager().Keyword(); got != api.LLMOwnerKindCacheService {
		t.Fatalf("cache keyword = %q, want %q", got, api.LLMOwnerKindCacheService)
	}
}

func TestCacheConfigRebuildFields(t *testing.T) {
	svc := &SLLMCacheService{Memory: 20480, ChunkSize: 256, EvictionRatio: 0.1}
	changed := svc.cacheConfigRebuildFields(&api.LLMCacheServiceUpdateInput{
		LLMCacheConfigUpdate: api.LLMCacheConfigUpdate{
			Memory:    intPtr(20480),
			ChunkSize: intPtr(256),
		},
	})
	if len(changed) != 0 {
		t.Fatalf("same values must not require rebuild: %v", changed)
	}
	changed = svc.cacheConfigRebuildFields(&api.LLMCacheServiceUpdateInput{
		LLMCacheConfigUpdate: api.LLMCacheConfigUpdate{
			Memory:    intPtr(40960),
			EnableP2P: boolPtr(true),
		},
	})
	if len(changed) != 2 {
		t.Fatalf("expected memory and enable_p2p, got %v", changed)
	}
}
