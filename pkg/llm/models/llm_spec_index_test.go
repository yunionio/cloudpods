package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestProjectLLMSpecIndex(t *testing.T) {
	llm := WithMembership(&SLLM{},
		api.DistMembership{Role: api.LLM_DIST_ROLE_LEADER, Nnodes: 2, Group: 0, Rank: 0},
		api.PDPlacement{Role: api.LLM_PD_ROLE_PREFILL},
	)
	out := ProjectLLMSpecIndex(llm)
	if out["dist_role"].Str != api.LLM_DIST_ROLE_LEADER {
		t.Fatalf("dist_role = %+v", out["dist_role"])
	}
	if !out["dist_group"].IsInt || out["dist_group"].Int != 0 {
		t.Fatalf("dist_group = %+v", out["dist_group"])
	}
	if out["pd_role"].Str != api.LLM_PD_ROLE_PREFILL {
		t.Fatalf("pd_role = %+v", out["pd_role"])
	}
}

func TestParseSpecFilters(t *testing.T) {
	filters, err := ParseSpecFilters([]string{"dist_role:leader", "dist_group=0"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 2 {
		t.Fatalf("filters = %+v", filters)
	}
	if filters[0].Key != "dist_role" || filters[0].Value.Str != "leader" {
		t.Fatalf("string filter = %+v", filters[0])
	}
	if filters[1].Key != "dist_group" || !filters[1].Value.IsInt || filters[1].Value.Int != 0 {
		t.Fatalf("int filter = %+v", filters[1])
	}

	for _, bad := range [][]string{
		{"unknown:value"},
		{"dist_group:not-an-int"},
		{"dist_role"},
		{":leader"},
	} {
		if _, err := ParseSpecFilters(bad); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}
}
