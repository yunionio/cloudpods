package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestPDWorkerModelID(t *testing.T) {
	if got := pdWorkerModelID("pd-qwen3-0.6b", "Qwen3-0.6B"); got != "Qwen3-0.6B" {
		t.Fatalf("served model = %s", got)
	}
	if got := pdWorkerModelID("pd-qwen3-0.6b", "  "); got != "pd-qwen3-0.6b" {
		t.Fatalf("fallback = %s", got)
	}
	spec := &api.LLMSpec{Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{PreferredModel: "Qwen/Qwen3-0.6B"}}}
	if got := servedModelIDFromSpec(spec); got != "Qwen3-0.6B" {
		t.Fatalf("spec basename = %s", got)
	}
	if !pdWorkerMatches(pdWorkerEntry{WorkerType: "prefill", ModelID: "Qwen3-0.6B"}, api.LLM_PD_ROLE_PREFILL, "Qwen3-0.6B") {
		t.Fatal("matching worker was rejected")
	}
	if pdWorkerMatches(pdWorkerEntry{WorkerType: "prefill", ModelID: "pd-qwen3-0.6b"}, api.LLM_PD_ROLE_PREFILL, "Qwen3-0.6B") {
		t.Fatal("stale model id should be replaced")
	}
}

func TestGetEffectiveDevicesPDRouterIgnoresSkuGPUs(t *testing.T) {
	sku := &SLLMSku{SLLMSkuBase: SLLMSkuBase{Devices: &api.Devices{{Model: "A100"}}}}
	router := WithMembership(&SLLM{}, api.DistMembership{}, api.PDPlacement{Role: api.LLM_PD_ROLE_ROUTER})
	got := GetEffectiveDevices(router, sku)
	if got == nil || !got.IsZero() {
		t.Fatalf("router devices = %+v, want empty", got)
	}
	engine := WithMembership(&SLLM{}, api.DistMembership{}, api.PDPlacement{Role: api.LLM_PD_ROLE_PREFILL})
	got = GetEffectiveDevices(engine, sku)
	if got == nil || got.IsZero() || (*got)[0].Model != "A100" {
		t.Fatalf("prefill should keep sku devices, got %+v", got)
	}
}

func TestPDRouterImageID(t *testing.T) {
	if got := PDRouterImageID(api.LLM_PD_ROLE_ROUTER, "router-img", "sku-img"); got != "router-img" {
		t.Fatalf("router image = %s", got)
	}
	if got := PDRouterImageID(api.LLM_PD_ROLE_ROUTER, "  ", "sku-img"); got != "sku-img" {
		t.Fatalf("empty router image = %s", got)
	}
	if got := PDRouterImageID(api.LLM_PD_ROLE_PREFILL, "router-img", "sku-img"); got != "sku-img" {
		t.Fatalf("prefill image = %s", got)
	}
}

func TestShouldRegisterAiproxyPDRoles(t *testing.T) {
	cases := []struct {
		role string
		want bool
	}{
		{"", true},
		{api.LLM_PD_ROLE_PREFILL, false},
		{api.LLM_PD_ROLE_DECODE, false},
		{api.LLM_PD_ROLE_ROUTER, true},
	}
	for _, tc := range cases {
		llm := WithMembership(&SLLM{}, api.DistMembership{}, api.PDPlacement{Role: tc.role})
		if got := llm.ShouldRegisterAiproxy(); got != tc.want {
			t.Fatalf("pd_role=%q got %v want %v", tc.role, got, tc.want)
		}
	}
	follower := WithMembership(&SLLM{}, api.DistMembership{Role: api.LLM_DIST_ROLE_FOLLOWER})
	if follower.ShouldRegisterAiproxy() {
		t.Fatal("follower must not register")
	}
}

func TestSummarizePDReplicaGroups(t *testing.T) {
	rows := []distReplicaMemberRow{
		{Id: "r", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_ROUTER},
		{Id: "p", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_PREFILL},
		{Id: "d", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_DECODE},
	}
	sum := summarizePDReplicaGroups(rows)
	if sum.Running != 1 || !sum.HasMembers {
		t.Fatalf("summary = %+v", sum)
	}

	rows[2].Status = api.LLM_STATUS_START_FAIL
	sum = summarizePDReplicaGroups(rows)
	if sum.Running != 0 || !sum.HasStartFailure || !sum.HasMembers {
		t.Fatalf("summary = %+v", sum)
	}

	if sum := summarizePDReplicaGroups(nil); sum.HasMembers || sum.Running != 0 {
		t.Fatalf("empty summary = %+v", sum)
	}
	teardown := summarizePDReplicaGroups([]distReplicaMemberRow{
		{Id: "p", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_PREFILL},
		{Id: "d", Status: api.LLM_STATUS_START_DELETE, PDRole: api.LLM_PD_ROLE_DECODE},
		{Id: "r", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_ROUTER},
	})
	if teardown.Running != 0 || !teardown.HasMembers {
		t.Fatalf("teardown summary = %+v", teardown)
	}
	if got := computeDeploymentReplicaStatus(teardown, 0); got != api.LLM_DEPLOYMENT_STATUS_DEPLOYING {
		t.Fatalf("scale-to-zero with members = %s", got)
	}
}

func TestValidatePDCreateRejectsDistributed(t *testing.T) {
	tTrue := true
	input := &api.LLMDeploymentCreateInput{
		PDConfig: &api.PDDisaggregationConfig{
			Enabled: true,
			Mode:    api.LLM_PD_MODE_VLLM_NIXL,
			Prefill: api.PDRoleSpec{Replicas: 1, Nnodes: 2},
			Decode:  api.PDRoleSpec{Replicas: 1},
		},
		DistributedInference: &tTrue,
		Nnodes:               2,
		Replicas:             1,
	}
	if err := validatePDCreateInput(input, string(api.LLM_CONTAINER_VLLM), 1); err == nil {
		t.Fatal("PD must not combine with deployment distributed fields")
	}
}

func TestSummarizePDReplicaGroupsIgnoresFollowers(t *testing.T) {
	rows := []distReplicaMemberRow{
		{Id: "r", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_ROUTER},
		{Id: "pl", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_PREFILL, DistRole: api.LLM_DIST_ROLE_LEADER},
		{Id: "pf", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_PREFILL, DistRole: api.LLM_DIST_ROLE_FOLLOWER},
		{Id: "d", Status: api.LLM_STATUS_RUNNING, PDRole: api.LLM_PD_ROLE_DECODE},
	}
	sum := summarizePDReplicaGroups(rows)
	if sum.Running != 1 {
		t.Fatalf("running = %d", sum.Running)
	}
}

func TestEffectivePDRoleNnodes(t *testing.T) {
	deploy := &SLLMDeployment{
		Nnodes: 4,
		PDConfig: &api.PDDisaggregationConfig{
			Enabled: true,
			Prefill: api.PDRoleSpec{Nnodes: 2},
			Decode:  api.PDRoleSpec{},
		},
	}
	if got := deploy.EffectivePDRoleNnodes(api.LLM_PD_ROLE_PREFILL); got != 2 {
		t.Fatalf("prefill nnodes = %d", got)
	}
	if got := deploy.EffectivePDRoleNnodes(api.LLM_PD_ROLE_DECODE); got != 0 {
		t.Fatalf("decode must not inherit deployment nnodes, got %d", got)
	}
	deploy.PDConfig.Prefill.PP = 3
	if got := deploy.EffectivePDRoleNnodes(api.LLM_PD_ROLE_PREFILL); got != 3 {
		t.Fatalf("prefill pp = %d", got)
	}
	deploy.PDConfig.Decode.PP = 1
	if got := deploy.EffectivePDRoleNnodes(api.LLM_PD_ROLE_DECODE); got != 0 {
		t.Fatalf("decode pp=1 nnodes = %d", got)
	}
}

func TestManualPDReplicaPlanPinsDevices(t *testing.T) {
	devs := api.Devices{{Model: "A10", DevType: "GPU"}}
	sku := &SLLMSku{}
	sku.Devices = &devs
	plan, err := ManualPDReplicaPlan(sku, api.PDUnitPin{
		HostId:    "h1",
		DeviceIds: []string{"dev-1"},
		Followers: []api.PDRankPin{{HostId: "h2", DeviceIds: []string{"dev-2"}}},
	}, 1, 2)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if !plan.Distributed || len(plan.Members) != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Members[0].HostId != "h1" || plan.Members[0].Devices[0].Id != "dev-1" {
		t.Fatalf("leader = %+v", plan.Members[0])
	}
	if plan.Members[1].HostId != "h2" || plan.Members[1].Devices[0].Id != "dev-2" {
		t.Fatalf("follower = %+v", plan.Members[1])
	}
}

func TestValidatePDManualAndTPDirection(t *testing.T) {
	ok := &api.LLMDeploymentCreateInput{
		PlacementMode: api.LLM_PD_PLACEMENT_MANUAL,
		PDConfig: &api.PDDisaggregationConfig{
			Enabled:   true,
			Placement: api.LLM_PD_PLACEMENT_MANUAL,
			Prefill: api.PDRoleSpec{
				Replicas: 1,
				TP:       1,
				Units:    []api.PDUnitPin{{HostId: "h1", DeviceIds: []string{"d1"}}},
			},
			Decode: api.PDRoleSpec{
				Replicas: 1,
				TP:       1,
				Units:    []api.PDUnitPin{{HostId: "h2", DeviceIds: []string{"d2"}}},
			},
		},
		Replicas: 1,
	}
	if err := validatePDCreateInput(ok, string(api.LLM_CONTAINER_VLLM), 1); err != nil {
		t.Fatalf("manual 1P1D: %v", err)
	}

	overlap := *ok.PDConfig
	overlap.Decode.Units = []api.PDUnitPin{{HostId: "h2", DeviceIds: []string{"d1"}}}
	if err := validatePDCreateInput(&api.LLMDeploymentCreateInput{PlacementMode: api.LLM_PD_PLACEMENT_MANUAL, PDConfig: &overlap, Replicas: 1}, string(api.LLM_CONTAINER_VLLM), 1); err == nil {
		t.Fatal("expected overlapping device ids to fail")
	}

	direction := &api.PDDisaggregationConfig{
		Enabled: true,
		Prefill: api.PDRoleSpec{Replicas: 1, TP: 2},
		Decode:  api.PDRoleSpec{Replicas: 1},
	}
	if err := validatePDParallelAndPlacement(direction, 1, false); err == nil {
		t.Fatal("expected decode tp below prefill tp to fail")
	}

	mismatch := &api.PDDisaggregationConfig{
		Enabled: true,
		Prefill: api.PDRoleSpec{Replicas: 1, PP: 2, Nnodes: 4},
		Decode:  api.PDRoleSpec{Replicas: 1},
	}
	if err := mismatch.Validate(); err == nil {
		t.Fatal("expected pp/nnodes mismatch to fail")
	}
}
