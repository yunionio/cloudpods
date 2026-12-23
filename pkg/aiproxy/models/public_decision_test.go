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
	"encoding/json"
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
)

func TestParsePublicDecisionRequestMessagesCandidates(t *testing.T) {
	raw := []byte(`{
		"model":"auto",
		"preference":"cost",
		"messages":[{"role":"user","content":"hello"}],
		"candidates":["Qwen","deepseek-flash"]
	}`)
	got, err := parsePublicDecisionRequest(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.Model != "auto" || got.Preference != "cost" {
		t.Fatalf("model/pref = %q/%q", got.Model, got.Preference)
	}
	if !got.HasExplicitCandidates || len(got.Candidates) != 2 {
		t.Fatalf("candidates = %+v explicit=%v", got.Candidates, got.HasExplicitCandidates)
	}
	if got.Messages == nil {
		t.Fatal("messages missing")
	}
}

func TestParsePublicDecisionRequestNativeCriteria(t *testing.T) {
	raw := []byte(`{
		"state":"pick a model",
		"questions":{
			"route":{
				"type":"choice",
				"instructions":"Select one",
				"criteria":{"gpt-4o":"strong","Qwen":"cheap"}
			}
		}
	}`)
	got, err := parsePublicDecisionRequest(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !got.HasExplicitCandidates || len(got.Candidates) != 2 {
		t.Fatalf("candidates = %+v", got.Candidates)
	}
	names := map[string]bool{}
	for _, c := range got.Candidates {
		names[c.Name] = true
	}
	if !names["gpt-4o"] || !names["Qwen"] {
		t.Fatalf("unexpected names: %v", names)
	}
	if got.Messages == nil || !strings.Contains(got.Messages.String(), "pick a model") {
		t.Fatalf("state not wrapped into messages: %v", got.Messages)
	}
}

func TestParsePublicDecisionRequestCandidateObjects(t *testing.T) {
	raw := []byte(`{
		"candidates":[
			{"name":"a","cost_tier":"low","capability_tier":"high","priority":0},
			{"model":"b","cost_tier":"high","capability_tier":"medium","priority":1}
		]
	}`)
	got, err := parsePublicDecisionRequest(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(got.Candidates) != 2 {
		t.Fatalf("len=%d", len(got.Candidates))
	}
	if got.Candidates[0].Name != "a" || got.Candidates[0].CostTier != api.AiRoutingRouterTierLow {
		t.Fatalf("cand0=%+v", got.Candidates[0])
	}
	raw2 := []byte(`{"candidates":["a","b"]}`)
	got2, err := parsePublicDecisionRequest(raw2)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got2.Candidates[0].CostTier != "" || got2.Candidates[0].CapabilityTier != "" {
		t.Fatalf("tiers must not be inferred by priority rank: %+v", got2.Candidates[0])
	}
	if got.Candidates[1].Name != "b" {
		t.Fatalf("cand1=%+v", got.Candidates[1])
	}
}

func TestBuildPublicDecisionResult(t *testing.T) {
	conf := 0.88
	out := &DecisionResult{
		Model:         "deepseek-flash",
		DecisionModel: "decision-model",
		Confidence:    &conf,
		Reason:        "systemone",
		Scores:        map[string]interface{}{"deepseek-flash": 0.7, "Qwen": 0.3},
	}
	routing := &SAiRouting{}
	routing.Id = "rid"
	routing.Name = "default"
	res := buildPublicDecisionResult(out, routing, decisionBackendSystemOne, api.AiRoutingRouterPreferenceCost, 12)
	if res.Model != "decision-model" {
		t.Fatalf("model=%q", res.Model)
	}
	ans := res.Answers["route"]
	if ans.Choice != "deepseek-flash" || ans.Type != "choice" {
		t.Fatalf("answer=%+v", ans)
	}
	if ans.Probabilities["deepseek-flash"] != 0.7 {
		t.Fatalf("probs=%v", ans.Probabilities)
	}
	if res.Routing == nil || res.Routing.Backend != decisionBackendSystemOne || res.Routing.LatencyMs != 12 {
		t.Fatalf("routing=%+v", res.Routing)
	}
	payload, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"choice":"deepseek-flash"`) {
		t.Fatalf("payload=%s", payload)
	}
}

func TestResolvePublicDecisionRoutingPrefersHeader(t *testing.T) {
	r1 := SAiRouting{ModelKey: "other"}
	r1.Id = "r1"
	r1.Name = "one"
	r2 := SAiRouting{ModelKey: "auto"}
	r2.Id = "r2"
	r2.Name = "two"
	got, err := resolvePublicDecisionRouting([]SAiRouting{r1, r2}, "r2", "", "auto")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if got == nil || got.Id != "r2" {
		t.Fatalf("got=%+v", got)
	}
	got, err = resolvePublicDecisionRouting([]SAiRouting{r1, r2}, "", "", "auto")
	if err != nil || got == nil || got.Id != "r2" {
		t.Fatalf("model_key match got=%+v err=%v", got, err)
	}
}

func TestPublicDecisionHTTPStatus(t *testing.T) {
	if PublicDecisionHTTPStatus(httperrors.ErrInputParameter) != 400 {
		t.Fatal("input")
	}
	if PublicDecisionHTTPStatus(httperrors.ErrNotFound) != 404 {
		t.Fatal("notfound")
	}
	if PublicDecisionHTTPStatus(httperrors.ErrResourceBusy) != 503 {
		t.Fatal("busy")
	}
}

func TestApplyPublicDecisionSelection(t *testing.T) {
	candidates := []DecisionCandidate{{Name: "fast"}, {Name: "quality"}}

	out, err := applyPublicDecisionSelection(&DecisionResult{Model: " FAST "}, candidates)
	if err != nil {
		t.Fatalf("case-insensitive candidate match should pass: %v", err)
	}
	if out.Model != "fast" {
		t.Fatalf("choice should be normalized to the candidate name, got %q", out.Model)
	}

	if _, err := applyPublicDecisionSelection(&DecisionResult{Model: "unknown"}, candidates); err == nil {
		t.Fatal("a model outside the candidates must be rejected")
	}
	if _, err := applyPublicDecisionSelection(&DecisionResult{Model: "  "}, candidates); err == nil {
		t.Fatal("an empty choice must be rejected")
	}
	if _, err := applyPublicDecisionSelection(nil, candidates); err == nil {
		t.Fatal("a nil decision result must be rejected")
	}
}
