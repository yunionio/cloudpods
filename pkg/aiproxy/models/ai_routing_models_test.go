// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package models

import (
	"context"
	"reflect"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestDeleteAiRoutingModelsByModelIdRequiresModelId(t *testing.T) {
	err := deleteAiRoutingModelsByModelId(context.Background(), "")
	if err == nil {
		t.Fatal("expected error for empty ai_model_id")
	}
}

func TestSelectAiRoutingModelsPendingRemount(t *testing.T) {
	bindings := []SAiRoutingModel{
		{AiModelId: "old-deleted"},
		{AiModelId: "live"},
		{AiModelId: "other-old"},
	}
	pending := selectAiRoutingModelsPendingRemount(bindings, "live")
	if len(pending) != 2 {
		t.Fatalf("pending=%d want 2", len(pending))
	}
	if pending[0].AiModelId != "old-deleted" || pending[1].AiModelId != "other-old" {
		t.Fatalf("pending model ids = %s,%s", pending[0].AiModelId, pending[1].AiModelId)
	}
}

func TestPickAiRoutingModelFromEntriesDefaultPriority(t *testing.T) {
	routing := &SAiRouting{ModelKey: "claude"}
	entries := []SAiRoutingModel{
		{Priority: 50, AiModelId: "m1"},
		{Priority: 10, AiModelId: "m2"},
	}
	modelsById := map[string]*SAiModel{
		"m1": {ModelKey: "opus"},
		"m2": {ModelKey: "sonnet"},
	}
	picked, rlog, err := pickAiRoutingModelFromEntriesWithLog(context.Background(), nil, routing, nil, entries, modelsById)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked == nil || picked.AiModelId != "m2" {
		t.Fatalf("expected highest-priority entry m2, got %#v", picked)
	}
	if rlog == nil || rlog.SelectedModel != "sonnet" || rlog.Method != "priority" {
		t.Fatalf("rlog = %#v", rlog)
	}
}

func TestBuildAiRoutingModelCandidatesExcludesStrategyAndDisambiguates(t *testing.T) {
	routing := &SAiRouting{
		ModelKey: "auto",
		Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypeDecision, ModelID: "dm"},
	}
	e1 := &SAiRoutingModel{AiModelId: "m1"}
	e1.Id = "target-aaa"
	e2 := &SAiRoutingModel{AiModelId: "m2"}
	e2.Id = "target-bbb"
	entries := []*SAiRoutingModel{
		{AiModelId: "dm"},
		e1,
		e2,
	}
	modelsById := map[string]*SAiModel{
		"dm": {ModelKey: "decision-model"},
		"m1": {ModelKey: "gpt-4o"},
		"m2": {ModelKey: "gpt-4o"},
	}
	cands := buildAiRoutingModelCandidates(routing, entries, modelsById)
	if len(cands) != 2 {
		t.Fatalf("candidates = %#v", cands)
	}
	if cands[0].modelName != "gpt-4o" || cands[1].modelName != "gpt-4o#target-b" {
		t.Fatalf("labels = %q, %q", cands[0].modelName, cands[1].modelName)
	}
}

func TestRouteAndTargetModelsDropLegacyFields(t *testing.T) {
	rt := reflect.TypeOf(SAiRouting{})
	if _, ok := rt.FieldByName("ModelKey"); !ok {
		t.Fatal("route.model_key must remain as the client-facing model name")
	}
	for _, name := range []string{
		"Priority", "ModelPattern", "AiProxyNodeId", "RouterEnabled", "RouterBackend",
		"RouterAiProviderId", "RouterAiModelId", "RouterOnUnmatched", "RouterUrl",
		"RouterRoutePath", "RouterTimeoutSeconds", "RouterFallbackPolicy", "RouterPreference",
	} {
		if _, ok := rt.FieldByName(name); ok {
			t.Fatalf("SAiRouting must not expose field %s", name)
		}
	}
	target := reflect.TypeOf(SAiRoutingModel{})
	for _, name := range []string{"ModelPattern", "CostTier", "CapabilityTier"} {
		if _, ok := target.FieldByName(name); ok {
			t.Fatalf("SAiRoutingModel must not expose field %s", name)
		}
	}
	if _, ok := target.FieldByName("AiProviderId"); !ok {
		t.Fatal("legacy ai_provider_id column compatibility field should be retained internally")
	}
	model := reflect.TypeOf(SAiModel{})
	for _, name := range []string{"VisualProviderId", "VisualModelKey"} {
		if _, ok := model.FieldByName(name); ok {
			t.Fatalf("SAiModel must not expose field %s", name)
		}
	}
	cfg := reflect.TypeOf(api.SAiModelConfig{})
	if _, ok := cfg.FieldByName("Extensions"); ok {
		t.Fatal("SAiModelConfig must not expose visual extensions")
	}
}

type fixedRouteRand struct {
	values []int
	idx    int
}

func (r *fixedRouteRand) Intn(n int) int {
	if n <= 1 {
		return 0
	}
	if r.idx >= len(r.values) {
		return 0
	}
	v := r.values[r.idx]
	r.idx++
	if v >= n {
		v = n - 1
	}
	return v
}

func TestPickAiRoutingModelCandidatesUsesWeightWithinPriorityTier(t *testing.T) {
	oldRand := aiRoutingRandSource
	defer func() { aiRoutingRandSource = oldRand }()

	routing := &SAiRouting{ModelKey: "refact", Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypePriority}}
	e1 := &SAiRoutingModel{Priority: 100, Weight: 1, AiModelId: "m-qwen"}
	e1.Id = "target-qwen"
	e2 := &SAiRoutingModel{Priority: 100, Weight: 1, AiModelId: "m-moonshot"}
	e2.Id = "target-moonshot"
	entries := []*SAiRoutingModel{e1, e2}
	qwenModel := &SAiModel{ModelKey: "Qwen3-0.6B"}
	qwenModel.SetEnabled(true)
	moonshotModel := &SAiModel{ModelKey: "moonshot-v1-128k"}
	moonshotModel.SetEnabled(true)
	modelsById := map[string]*SAiModel{
		"m-qwen":     qwenModel,
		"m-moonshot": moonshotModel,
	}

	// Rand returns 1 -> the second target is picked first, with the first as fallback.
	aiRoutingRandSource = &fixedRouteRand{values: []int{1, 0}}
	selected, rest, rlog, err := pickAiRoutingModelCandidates(context.Background(), nil, routing, nil, entries, modelsById)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if selected == nil || selected.Id != "target-moonshot" {
		t.Fatalf("selected = %#v, want target-moonshot", selected)
	}
	if len(rest) != 1 || rest[0].Id != "target-qwen" {
		t.Fatalf("rest = %#v, want target-qwen", rest)
	}
	if rlog == nil || rlog.Method != "priority" {
		t.Fatalf("rlog = %#v", rlog)
	}

	// Rand returns 0 -> the first target is picked first, with the second as fallback.
	aiRoutingRandSource = &fixedRouteRand{values: []int{0, 0}}
	selected, rest, _, err = pickAiRoutingModelCandidates(context.Background(), nil, routing, nil, entries, modelsById)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if selected == nil || selected.Id != "target-qwen" {
		t.Fatalf("selected = %#v, want target-qwen", selected)
	}
	if len(rest) != 1 || rest[0].Id != "target-moonshot" {
		t.Fatalf("rest = %#v, want target-moonshot", rest)
	}
	_ = engine.DefaultRandSource{}
}

func TestOrderAiRoutingEntriesExcludesDecisionModel(t *testing.T) {
	oldRand := aiRoutingRandSource
	defer func() { aiRoutingRandSource = oldRand }()
	aiRoutingRandSource = &fixedRouteRand{values: []int{0, 0, 0}}

	e1 := &SAiRoutingModel{Priority: 10, Weight: 1, AiModelId: "dm"}
	e1.Id = "target-dm"
	e2 := &SAiRoutingModel{Priority: 100, Weight: 1, AiModelId: "m1"}
	e2.Id = "target-m1"
	entries := []*SAiRoutingModel{e1, e2}
	dmModel := &SAiModel{ModelKey: "decision"}
	dmModel.SetEnabled(true)
	m1Model := &SAiModel{ModelKey: "serving"}
	m1Model.SetEnabled(true)
	modelsById := map[string]*SAiModel{
		"dm": dmModel,
		"m1": m1Model,
	}
	ordered := orderAiRoutingEntriesByPriority(entries, modelsById, nil, map[string]bool{"dm": true})
	if len(ordered) != 1 || ordered[0].AiModelId != "m1" {
		t.Fatalf("ordered = %#v, want only m1", ordered)
	}
}

func TestOrderAiRoutingEntriesWeightedTierAndPriority(t *testing.T) {
	oldRand := aiRoutingRandSource
	defer func() { aiRoutingRandSource = oldRand }()

	heavy := &SAiRoutingModel{Priority: 100, Weight: 3, AiModelId: "m-heavy"}
	heavy.Id = "target-heavy"
	light := &SAiRoutingModel{Priority: 100, Weight: 1, AiModelId: "m-light"}
	light.Id = "target-light"
	entries := []*SAiRoutingModel{heavy, light}
	heavyModel := &SAiModel{ModelKey: "heavy"}
	heavyModel.SetEnabled(true)
	lightModel := &SAiModel{ModelKey: "light"}
	lightModel.SetEnabled(true)
	modelsById := map[string]*SAiModel{
		"m-heavy": heavyModel,
		"m-light": lightModel,
	}

	// total weight = 4: r=0..2 selects heavy, r=3 selects light.
	aiRoutingRandSource = &fixedRouteRand{values: []int{2}}
	ordered := orderAiRoutingEntriesByPriority(entries, modelsById, nil, nil)
	if len(ordered) != 2 || ordered[0].Id != "target-heavy" || ordered[1].Id != "target-light" {
		t.Fatalf("ordered = %#v, want heavy then light", ordered)
	}
	aiRoutingRandSource = &fixedRouteRand{values: []int{3}}
	ordered = orderAiRoutingEntriesByPriority(entries, modelsById, nil, nil)
	if len(ordered) != 2 || ordered[0].Id != "target-light" || ordered[1].Id != "target-heavy" {
		t.Fatalf("ordered = %#v, want light then heavy", ordered)
	}

	// Lower priority value always wins regardless of weight.
	preferred := &SAiRoutingModel{Priority: 10, Weight: 1, AiModelId: "m-preferred"}
	preferred.Id = "target-preferred"
	preferredModel := &SAiModel{ModelKey: "preferred"}
	preferredModel.SetEnabled(true)
	modelsById["m-preferred"] = preferredModel
	aiRoutingRandSource = &fixedRouteRand{values: []int{3}}
	ordered = orderAiRoutingEntriesByPriority(append(entries, preferred), modelsById, nil, nil)
	if len(ordered) != 3 || ordered[0].Id != "target-preferred" {
		t.Fatalf("ordered = %#v, want preferred first", ordered)
	}
}

func TestAiRoutingModelGetSetEnabled(t *testing.T) {
	rm := &SAiRoutingModel{}
	rm.SetEnabled(true)
	if !rm.GetEnabled() {
		t.Fatal("expected target enabled")
	}
	rm.SetEnabled(false)
	if rm.GetEnabled() {
		t.Fatal("expected target disabled")
	}
}
