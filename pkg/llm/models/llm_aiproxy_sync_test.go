package models

import (
	"encoding/json"
	"testing"

	"yunion.io/x/jsonutils"

	apapi "yunion.io/x/onecloud/pkg/apis/aiproxy"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestNewAiRoutingModelItem(t *testing.T) {
	item := newAiRoutingModelItem(" model-1 ", 20)
	if item.AiModelId != "model-1" || item.Priority != 20 || item.Enabled == nil || !*item.Enabled {
		t.Fatalf("unexpected item: %+v", item)
	}
	if item.Weight != nil {
		t.Fatalf("weight should default on server, got %v", *item.Weight)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal([]byte(jsonutils.Marshal(item).String()), &wire); err != nil {
		t.Fatalf("marshal item: %v", err)
	}
	if wire["ai_model_id"] != "model-1" || wire["priority"] != float64(20) || wire["enabled"] != true {
		t.Fatalf("unexpected routing item payload: %#v", wire)
	}
	if _, ok := wire["ai_provider_id"]; ok {
		t.Fatalf("routing item must not include removed ai_provider_id: %#v", wire)
	}
}

func TestNewAiRoutingParams(t *testing.T) {
	dep := &SLLMDeployment{}
	dep.Id = "dep-1"
	dep.Name = "my-qwen"
	cases := []struct {
		name      string
		dep       *SLLMDeployment
		modelKey  string
		wantKey   string
		routeName string
	}{
		{name: "explicit model key", dep: dep, modelKey: " my-qwen-qwen3 ", wantKey: "my-qwen-qwen3", routeName: "llm-dep-my-qwen"},
		{name: "fallback to deployment name", dep: dep, modelKey: "", wantKey: "my-qwen", routeName: "llm-dep-my-qwen"},
		{name: "fallback to name when deployment nil", dep: nil, modelKey: "", wantKey: "llm-dep-fallback", routeName: "llm-dep-fallback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			params := newAiRoutingParams(tc.routeName, tc.dep, tc.modelKey)
			var wire map[string]interface{}
			if err := json.Unmarshal([]byte(params.String()), &wire); err != nil {
				t.Fatalf("marshal params: %v", err)
			}
			if wire["name"] != tc.routeName || wire["model_key"] != tc.wantKey {
				t.Fatalf("unexpected routing params: %#v", wire)
			}
			if _, ok := wire["model_pattern"]; ok {
				t.Fatalf("routing params must not include removed model_pattern: %#v", wire)
			}
			if _, ok := wire["priority"]; ok {
				t.Fatalf("routing params must not include removed top-level priority: %#v", wire)
			}
		})
	}
}

func TestAiproxyModelConfigForCategories(t *testing.T) {
	cases := []struct {
		name string
		cats []string
		want string
	}{
		{name: "embedding", cats: []string{api.LLM_MODEL_CATEGORY_EMBEDDING}, want: apapi.ModelCategoryEmbedding},
		{name: "reranker", cats: []string{api.LLM_MODEL_CATEGORY_RERANKER}, want: apapi.ModelCategoryReranker},
		{name: "speech_to_text", cats: []string{api.LLM_MODEL_CATEGORY_SPEECH_TO_TEXT}, want: apapi.ModelCategorySpeechToText},
		{name: "text_to_speech", cats: []string{api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH}, want: apapi.ModelCategoryTextToSpeech},
		{name: "image", cats: []string{api.LLM_MODEL_CATEGORY_IMAGE}, want: apapi.ModelCategoryImage},
		{name: "llm returns nil", cats: []string{api.LLM_MODEL_CATEGORY_LLM}, want: ""},
		{name: "empty returns nil", cats: nil, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := aiproxyModelConfigForCategories(tc.cats)
			if tc.want == "" {
				if cfg != nil {
					t.Fatalf("got %#v, want nil", cfg)
				}
				return
			}
			if cfg == nil {
				t.Fatal("expected config, got nil")
			}
			if cfg.Category != tc.want {
				t.Fatalf("category=%q want %q", cfg.Category, tc.want)
			}
		})
	}
}

func TestPickReusableAiProviderID(t *testing.T) {
	same := jsonutils.NewDict()
	same.Set("id", jsonutils.NewString("provider-old"))
	same.Set("name", jsonutils.NewString("llm-qj-qwen-0"))
	same.Set("llm_deployment_id", jsonutils.NewString("dep-1"))
	same.Set("llm_id", jsonutils.NewString("llm-old"))

	otherReplica := jsonutils.NewDict()
	otherReplica.Set("id", jsonutils.NewString("provider-other"))
	otherReplica.Set("name", jsonutils.NewString("llm-qj-qwen-1"))
	otherReplica.Set("llm_deployment_id", jsonutils.NewString("dep-1"))

	otherDep := jsonutils.NewDict()
	otherDep.Set("id", jsonutils.NewString("provider-foreign"))
	otherDep.Set("name", jsonutils.NewString("llm-qj-qwen-0"))
	otherDep.Set("llm_deployment_id", jsonutils.NewString("dep-2"))

	rows := []jsonutils.JSONObject{otherReplica, otherDep, same}
	if got := pickReusableAiProviderID(rows, "llm-qj-qwen-0", "dep-1"); got != "provider-old" {
		t.Fatalf("got %q, want provider-old", got)
	}
	if got := pickReusableAiProviderID(rows, "llm-qj-qwen-0", "dep-2"); got != "provider-foreign" {
		t.Fatalf("got %q, want provider-foreign", got)
	}
	if got := pickReusableAiProviderID(rows, "llm-missing", "dep-1"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestShouldUnsyncAiproxyOnLeaveRunning(t *testing.T) {
	if shouldUnsyncAiproxyOnLeaveRunning() {
		t.Fatal("leaving running must not unsync aiproxy; catalog is removed only on deployment delete or unregister")
	}
}

func TestUnsyncKeepsDeploymentRouting(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "keeps existing id on last replica", in: "routing-abc", want: "routing-abc"},
		{name: "trims space", in: "  routing-abc  ", want: "routing-abc"},
		{name: "empty stays empty", in: "", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, deleteRouting := unsyncKeepsDeploymentRouting(tc.in)
			if deleteRouting {
				t.Fatalf("deleteRouting = true, want false (routing must survive unsync)")
			}
			if got != tc.want {
				t.Fatalf("keepRoutingId = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAiproxyStatusWhenNoRunningReplicas(t *testing.T) {
	synced, syncedMsg := aiproxyStatusWhenNoRunningReplicas(&SLLMDeployment{Replicas: 0})
	if synced != api.AIPROXY_SYNC_STATUS_SYNCED {
		t.Fatalf("replicas=0 status = %q, want %q", synced, api.AIPROXY_SYNC_STATUS_SYNCED)
	}
	if syncedMsg != "scaled to zero, routing disabled" {
		t.Fatalf("replicas=0 message = %q, want the routing-disabled explanation", syncedMsg)
	}

	pending, pendingMsg := aiproxyStatusWhenNoRunningReplicas(&SLLMDeployment{Replicas: 2})
	if pending != api.AIPROXY_SYNC_STATUS_PENDING {
		t.Fatalf("replicas>0 status = %q, want %q", pending, api.AIPROXY_SYNC_STATUS_PENDING)
	}
	if pendingMsg != "waiting for running replicas" {
		t.Fatalf("replicas>0 message = %q", pendingMsg)
	}

	if got := inferAiproxySyncStatus(&SLLMDeployment{AutoRegisterAiproxy: true, Replicas: 0}); got != api.AIPROXY_SYNC_STATUS_SYNCED {
		t.Fatalf("infer replicas=0 = %q, want synced", got)
	}
	if got := inferAiproxySyncStatus(&SLLMDeployment{AutoRegisterAiproxy: true, Replicas: 1}); got != api.AIPROXY_SYNC_STATUS_PENDING {
		t.Fatalf("infer replicas>0 = %q, want pending", got)
	}
}

func TestShouldDisableAiRouting(t *testing.T) {
	cases := []struct {
		name string
		dep  *SLLMDeployment
		want bool
	}{
		{name: "nil deployment", dep: nil, want: false},
		{name: "auto register off", dep: &SLLMDeployment{Replicas: 0}, want: false},
		{name: "scaled to zero", dep: &SLLMDeployment{AutoRegisterAiproxy: true, Replicas: 0}, want: true},
		{name: "negative replicas", dep: &SLLMDeployment{AutoRegisterAiproxy: true, Replicas: -1}, want: true},
		{name: "replicas>0 keeps routing enabled", dep: &SLLMDeployment{AutoRegisterAiproxy: true, Replicas: 2}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldDisableAiRouting(tc.dep); got != tc.want {
				t.Fatalf("shouldDisableAiRouting = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAiproxyCatalogDeleteEntrypoints(t *testing.T) {
	if api.AIPROXY_SYNC_STATUS_DISABLED == "" {
		t.Fatal("disabled status must remain the unregister/delete end state")
	}
	if shouldUnsyncAiproxyOnLeaveRunning() {
		t.Fatal("status leave-running is not a catalog delete entrypoint")
	}
	_, deleteRouting := unsyncKeepsDeploymentRouting("keep-me")
	if deleteRouting {
		t.Fatal("UnsyncLlmInstance must not delete deployment routing")
	}
}
