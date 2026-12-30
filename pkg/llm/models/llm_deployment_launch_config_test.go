package models

import (
	"strings"
	"testing"

	"yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestNormalizeDeploymentBackendEnvs(t *testing.T) {
	envs, err := normalizeDeploymentBackendEnvs(api.Envs{
		{Key: " VLLM_LOGGING_LEVEL ", Value: "DEBUG"},
		{Key: "EMPTY_VALUE", Value: ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(envs) != 2 || envs[0].Key != "VLLM_LOGGING_LEVEL" || envs[0].Value != "DEBUG" || envs[1].Value != "" {
		t.Fatalf("normalized envs = %#v", envs)
	}

	badCases := []api.Envs{
		{{Key: " ", Value: "x"}},
		{{Key: "1BAD", Value: "x"}},
		{{Key: "BAD-KEY", Value: "x"}},
		{{Key: "DUP", Value: "1"}, {Key: "DUP", Value: "2"}},
	}
	for _, tc := range badCases {
		if _, err := normalizeDeploymentBackendEnvs(tc); err == nil {
			t.Fatalf("expected error for %#v", tc)
		}
	}
}

func TestAppendDeploymentBackendEnvsOverridesSkuEnvs(t *testing.T) {
	primary := &computeapi.PodContainerCreateInput{
		ContainerSpec: computeapi.ContainerSpec{
			ContainerSpec: apis.ContainerSpec{
				Envs: []*apis.ContainerKeyValue{
					{Key: "HF_ENDPOINT", Value: "https://hf.co"},
					{Key: "FOO", Value: "bar"},
				},
			},
		},
	}
	containers := []*computeapi.PodContainerCreateInput{primary}
	skuEnvs := api.Envs{{Key: "HF_ENDPOINT", Value: "https://sku.example"}, {Key: "SKU_ONLY", Value: "1"}}
	AppendLLMSkuEnvs(containers, &SLLMSkuBase{Envs: &skuEnvs})
	deployEnvs := api.Envs{{Key: "HF_ENDPOINT", Value: "https://deploy.example"}, {Key: "DEPLOY_ONLY", Value: "2"}}
	AppendDeploymentBackendEnvs(containers, &deployEnvs)
	got := map[string]string{}
	for _, env := range primary.Envs {
		got[env.Key] = env.Value
	}
	if got["HF_ENDPOINT"] != "https://deploy.example" || got["FOO"] != "bar" || got["SKU_ONLY"] != "1" || got["DEPLOY_ONLY"] != "2" {
		t.Fatalf("envs = %#v", got)
	}
}

func TestBuildDeploymentLaunchConfigUpdateLog(t *testing.T) {
	oldEnvs := api.Envs{
		{Key: "HF_ENDPOINT", Value: "old"},
		{Key: "API_KEY", Value: "old-secret"},
	}
	old := &SLLMDeployment{
		BackendParameters: []string{"--max-model-len=4096", "--dtype=auto"},
		BackendEnvs:       &oldEnvs,
	}
	newParams := []string{"--max-model-len=8192", "--enable-prefix-caching"}
	newEnvs := api.Envs{
		{Key: "HF_ENDPOINT", Value: "new"},
		{Key: "API_KEY", Value: "new-secret"},
		{Key: "EXTRA_ENV", Value: "1"},
	}
	input := &api.LLMDeploymentUpdateInput{
		BackendParameters: &newParams,
		BackendEnvs:       &newEnvs,
	}
	notes := buildDeploymentLaunchConfigUpdateLog(old, input)
	for _, want := range []string{
		"--max-model-len: 4096 -> 8192",
		"add --enable-prefix-caching",
		"remove --dtype=auto",
		"HF_ENDPOINT: old -> new",
		"API_KEY changed ([redacted])",
		"add EXTRA_ENV=1",
	} {
		if !strings.Contains(notes, want) {
			t.Fatalf("notes missing %q: %q", want, notes)
		}
	}
	if strings.Contains(notes, "old-secret") || strings.Contains(notes, "new-secret") {
		t.Fatalf("sensitive env leaked in notes: %q", notes)
	}

	sameEnvs := append(api.Envs(nil), oldEnvs...)
	sameParams := append([]string(nil), old.BackendParameters...)
	sameInput := &api.LLMDeploymentUpdateInput{BackendParameters: &sameParams, BackendEnvs: &sameEnvs}
	if got := buildDeploymentLaunchConfigUpdateLog(old, sameInput); got != "" {
		t.Fatalf("expected no log for unchanged config, got %q", got)
	}

	emptyParams := []string{}
	emptyEnvs := api.Envs{}
	cleared := buildDeploymentLaunchConfigUpdateLog(old, &api.LLMDeploymentUpdateInput{BackendParameters: &emptyParams, BackendEnvs: &emptyEnvs})
	if !strings.Contains(cleared, "remove --max-model-len=4096") || !strings.Contains(cleared, "remove HF_ENDPOINT=old") {
		t.Fatalf("cleared notes = %q", cleared)
	}
}

func TestApplyDeploymentLaunchLLMSpec(t *testing.T) {
	current := &api.LLMSpec{Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
		PreferredModel: "qwen",
		Dist:           api.DistMembership{Role: api.LLM_DIST_ROLE_LEADER, Group: 2},
		CustomizedArgs: []*api.VllmCustomizedArg{
			{Key: "removed-param", Value: "1"},
			{Key: "max-model-len", Value: "4096"},
		},
	}}}
	resolved := &api.LLMSpec{Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
		CustomizedArgs: []*api.VllmCustomizedArg{{Key: "new-param", Value: "2"}},
	}}}
	got := applyDeploymentLaunchLLMSpec(current, resolved, string(api.LLM_CONTAINER_VLLM), false)
	if got == nil || got.Vllm == nil {
		t.Fatalf("got %#v", got)
	}
	if got.Vllm.PreferredModel != "qwen" || got.Vllm.Dist.Group != 2 {
		t.Fatalf("membership/preferred model lost: %#v", got.Vllm.LLMEngineSpec)
	}
	if len(got.Vllm.CustomizedArgs) != 1 || got.Vllm.CustomizedArgs[0].Key != "new-param" || got.Vllm.CustomizedArgs[0].Value != "2" {
		t.Fatalf("args = %#v", got.Vllm.CustomizedArgs)
	}
}

func TestApplyDeploymentLaunchLLMSpecOmniStripsGlobalFlags(t *testing.T) {
	resolved := &api.LLMSpec{Vllm: &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{
		CustomizedArgs: []*api.VllmCustomizedArg{
			{Key: "max-model-len", Value: "4096"},
			{Key: "gpu-memory-utilization", Value: "0.9"},
			{Key: "stage-overrides", Value: "{}"},
		},
	}}}
	got := applyDeploymentLaunchLLMSpec(nil, resolved, string(api.LLM_CONTAINER_VLLM), true)
	if got == nil || got.Vllm == nil || len(got.Vllm.CustomizedArgs) != 1 || got.Vllm.CustomizedArgs[0].Key != "stage-overrides" {
		t.Fatalf("omni args = %#v", got)
	}
}

func TestPreviewDeploymentDraftFromExisting(t *testing.T) {
	dist := true
	envs := api.Envs{{Key: "KEEP", Value: "1"}}
	deploy := &SLLMDeployment{
		DistributedInference: &dist,
		Nnodes:               2,
		BackendParameters:    []string{"--max-model-len=4096"},
		BackendEnvs:          &envs,
	}
	deploy.LLMSkuId = "sku-1"
	input := &api.LLMDeploymentLaunchPreviewInput{
		LLMDeploymentId: "dep-1",
		LLMDeploymentCreateInput: api.LLMDeploymentCreateInput{
			BackendParameters: []string{"--dtype=auto"},
			BackendEnvs:       api.Envs{{Key: "NEW", Value: "2"}},
		},
	}
	draft := previewDeploymentDraftFromExisting(deploy, input)
	if draft.LLMSkuId != "sku-1" || draft.DistributedInference == nil || !*draft.DistributedInference || draft.Nnodes != 2 {
		t.Fatalf("deployment context lost: %#v", draft)
	}
	if len(draft.BackendParameters) != 1 || draft.BackendParameters[0] != "--dtype=auto" {
		t.Fatalf("override params = %#v", draft.BackendParameters)
	}
	if len(draft.BackendEnvs) != 1 || draft.BackendEnvs[0].Key != "NEW" {
		t.Fatalf("override envs = %#v", draft.BackendEnvs)
	}

	empty := &api.LLMDeploymentLaunchPreviewInput{
		LLMDeploymentId: "dep-1",
		LLMDeploymentCreateInput: api.LLMDeploymentCreateInput{
			BackendEnvs: api.Envs{},
		},
	}
	cleared := previewDeploymentDraftFromExisting(deploy, empty)
	if len(cleared.BackendEnvs) != 0 {
		t.Fatalf("empty env list should clear overrides: %#v", cleared.BackendEnvs)
	}
	if len(cleared.BackendParameters) != 1 || cleared.BackendParameters[0] != "--max-model-len=4096" {
		t.Fatalf("unsent params should keep deployment values: %#v", cleared.BackendParameters)
	}
}
