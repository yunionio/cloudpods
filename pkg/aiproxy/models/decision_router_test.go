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
	"encoding/json"
	stderrors "errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestDecisionBackendKindUsesProviderAdapterKey(t *testing.T) {
	if got := decisionBackendKind("systemone"); got != decisionBackendSystemOne {
		t.Fatalf("systemone kind = %q", got)
	}
	if got := decisionBackendKind("my-decisions-adapter"); got != decisionBackendDecisions {
		t.Fatalf("decisions kind = %q", got)
	}
	if got := decisionBackendKind("openai"); got != decisionBackendChat {
		t.Fatalf("chat kind = %q", got)
	}
}

func TestSystemOneURL(t *testing.T) {
	if got := systemOneURL("https://example.com/compatible-mode"); got != "https://example.com/compatible-mode/v1/systemone" {
		t.Fatalf("got %q", got)
	}
	if got := systemOneURL("https://example.com/compatible-mode/v1"); got != "https://example.com/compatible-mode/v1/systemone" {
		t.Fatalf("got %q", got)
	}
	if got := systemOneURL("https://example.com/compatible-mode/v1/systemone"); got != "https://example.com/compatible-mode/v1/systemone" {
		t.Fatalf("got %q", got)
	}
}

func TestDecisionsURL(t *testing.T) {
	if got := decisionsURL("http://192.168.123.111:8090"); got != "http://192.168.123.111:8090/v1/decisions" {
		t.Fatalf("got %q", got)
	}
	if got := decisionsURL("http://192.168.123.111:8090/v1"); got != "http://192.168.123.111:8090/v1/decisions" {
		t.Fatalf("got %q", got)
	}
	if got := decisionsURL("http://192.168.123.111:8090/v1/decisions"); got != "http://192.168.123.111:8090/v1/decisions" {
		t.Fatalf("got %q", got)
	}
}

func TestParseSystemOneDecision(t *testing.T) {
	body := []byte(`{
		"answers": {
			"route": {
				"type": "choice",
				"choice": "fast",
				"confidence": 0.91,
				"probabilities": {"fast": 0.7, "slow": 0.3}
			}
		}
	}`)
	out, err := parseSystemOneDecision(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Model != "fast" {
		t.Fatalf("model=%q", out.Model)
	}
	if out.Confidence == nil || *out.Confidence != 0.91 {
		t.Fatalf("confidence=%v", out.Confidence)
	}
	if out.Scores["fast"] != 0.7 {
		t.Fatalf("scores=%v", out.Scores)
	}
}

func TestParseChoiceDecisionNextKey(t *testing.T) {
	body := []byte(`{
		"answers": {
			"next": {
				"type": "choice",
				"choice": "a",
				"decision": "a",
				"confidence": 0.6,
				"probabilities": {"a": 0.6, "b": 0.4}
			}
		},
		"model": "Intern-Decision-4B"
	}`)
	out, err := parseChoiceDecision(body, "decisions")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Model != "a" || out.Reason != "decisions" {
		t.Fatalf("out=%#v", out)
	}
}

func TestDecisionsDecisionRouterSelect(t *testing.T) {
	var gotBody map[string]interface{}
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/decisions" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"answers": map[string]interface{}{
				"route": map[string]interface{}{
					"type":       "choice",
					"choice":     "Qwen4-35B-A3B",
					"confidence": 0.7,
				},
			},
			"model": "Intern-Decision-4B",
		})
	}))
	defer srv.Close()

	router := &decisionsDecisionRouter{
		endpoint:   srv.URL + "/v1/decisions",
		label:      "decisions",
		timeoutSec: 2,
	}
	out, err := router.Select(context.Background(), DecisionInput{
		Candidates: []DecisionCandidate{
			{Name: "Qwen4-35B-A3B", CostTier: "low", CapabilityTier: "medium"},
			{Name: "deepseek-flash", CostTier: "high", CapabilityTier: "high"},
		},
		Preference: api.AiRoutingRouterPreferenceCost,
		Messages:   jsonutils.Marshal([]map[string]string{{"role": "user", "content": "hi"}}),
	})
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if out.Model != "Qwen4-35B-A3B" {
		t.Fatalf("model=%q", out.Model)
	}
	if out.DecisionModel != "Intern-Decision-4B" {
		t.Fatalf("decision model=%q", out.DecisionModel)
	}
	if gotAuth != "" {
		t.Fatalf("expected no auth, got %q", gotAuth)
	}
	if _, ok := gotBody["model"]; ok {
		t.Fatalf("decisions payload should omit model, body=%v", gotBody)
	}
	if _, ok := gotBody["state"]; !ok {
		t.Fatalf("missing state: %v", gotBody)
	}
	questions, _ := gotBody["questions"].(map[string]interface{})
	if questions == nil || questions["route"] == nil {
		t.Fatalf("missing questions.route: %v", gotBody)
	}
}

func TestParseChatDecisionContent(t *testing.T) {
	out, err := parseChatDecisionContent("```json\n{\"model\":\"qwen-plus\",\"confidence\":0.8,\"reason\":\"ok\"}\n```")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out.Model != "qwen-plus" || out.Reason != "ok" {
		t.Fatalf("out=%#v", out)
	}
}

func TestClassifyDecisionError(t *testing.T) {
	cases := []struct {
		err  string
		want string
	}{
		{`systemone status 403: {"error":{"code":"insufficient_quota","message":"Free quota exhausted"}}`, "insufficient_quota"},
		{"call systemone decision model: context deadline exceeded", "timeout"},
		{"router status 429: rate limit", "rate_limited"},
		{"something else", "decision_failed"},
	}
	for _, c := range cases {
		got := classifyDecisionError(stderrors.New(c.err))
		if got != c.want {
			t.Fatalf("classify(%q)=%q want %q", c.err, got, c.want)
		}
	}
}

func TestBuildCompactDecisionState(t *testing.T) {
	huge := strings.Repeat("x", decisionHugeApproxTokens*4)
	msgs := jsonutils.Marshal([]map[string]interface{}{
		{"role": "system", "content": "sys"},
		{"role": "user", "content": "first"},
		{"role": "assistant", "content": "ok", "tool_calls": []map[string]interface{}{
			{"id": "1", "function": map[string]string{"name": "Read", "arguments": "{}"}},
		}},
		{"role": "tool", "name": "Read", "content": "error: file not found"},
		{"role": "user", "content": "please fix " + huge},
	})
	st := buildCompactDecisionState(msgs, api.AiRoutingRouterPreferenceCost)
	if st.SizeClass != "huge" {
		t.Fatalf("size_class=%q", st.SizeClass)
	}
	if !strings.HasPrefix(st.LastUser, "please fix ") {
		t.Fatalf("last_user=%q", st.LastUser)
	}
	if len(st.LastUser) > decisionLastUserMaxChars+len("...(truncated)") {
		t.Fatalf("last_user not truncated: %d", len(st.LastUser))
	}
	if !st.HasToolCalls || !st.HasToolErrors {
		t.Fatalf("tool flags: calls=%v errors=%v", st.HasToolCalls, st.HasToolErrors)
	}
	if len(st.RecentTools) == 0 {
		t.Fatal("expected recent tools")
	}
	if !strings.Contains(st.PreferenceHint, "very large") {
		t.Fatalf("hint=%q", st.PreferenceHint)
	}
	raw := compactDecisionStateJSON(st).String()
	if strings.Contains(raw, huge) {
		t.Fatal("compact state must not embed full huge content")
	}
}

func TestSystemOneDecisionRouterSelect(t *testing.T) {
	var gotBody map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/systemone") {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Fatalf("auth=%q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"answers": map[string]interface{}{
				"route": map[string]interface{}{
					"type":       "choice",
					"choice":     "complex",
					"confidence": 0.55,
				},
			},
		})
	}))
	defer srv.Close()

	router := &systemOneDecisionRouter{
		bound: decisionBoundProvider{
			BaseURL: srv.URL + "/compatible-mode",
			APIKey:  "secret",
			Model:   "decision-model",
		},
		timeoutSec: 2,
	}
	pad := strings.Repeat("context ", 2000)
	out, err := router.Select(context.Background(), DecisionInput{
		Candidates: []DecisionCandidate{
			{Name: "simple", CostTier: "low", CapabilityTier: "low"},
			{Name: "complex", CostTier: "high", CapabilityTier: "high"},
		},
		Preference: api.AiRoutingRouterPreferenceCapability,
		Messages: jsonutils.Marshal([]map[string]string{
			{"role": "user", "content": "write a service " + pad},
		}),
	})
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if out.Model != "complex" {
		t.Fatalf("model=%q", out.Model)
	}
	if out.DecisionModel != "decision-model" || !strings.Contains(out.RequestBody, "decision-model") || !strings.Contains(out.ResponseBody, "complex") {
		t.Fatalf("missing decision io: %#v", out)
	}
	if !strings.Contains(out.RequestBody, "Preference=capability") || !strings.Contains(out.RequestBody, "cost_tier=high") {
		t.Fatalf("missing preference/criteria in request: %s", out.RequestBody)
	}
	state, _ := gotBody["state"].(map[string]interface{})
	if state == nil {
		t.Fatalf("expected compact state object, body=%v", gotBody)
	}
	if _, ok := state["last_user"]; !ok {
		t.Fatalf("state missing last_user: %v", state)
	}
	if strings.Contains(out.RequestBody, pad) {
		t.Fatal("decision request must not include full padded user content")
	}
}

func TestSystemOneDecisionRouterKeepsRequestOnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()

	router := &systemOneDecisionRouter{
		bound: decisionBoundProvider{
			BaseURL: srv.URL + "/compatible-mode",
			APIKey:  "secret",
			Model:   "decision-model",
		},
		timeoutSec: 2,
	}
	out, err := router.Select(context.Background(), DecisionInput{
		Candidates: []DecisionCandidate{{Name: "a"}, {Name: "b"}},
		Messages:   jsonutils.Marshal([]map[string]string{{"role": "user", "content": "hi"}}),
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if out == nil || out.RequestBody == "" || out.DecisionModel != "decision-model" {
		t.Fatalf("expected partial decision io on error: %#v", out)
	}
	if decisionResultFromError(err) == nil {
		t.Fatal("expected decisionSelectError wrapper")
	}
}

func TestChatDecisionRouterSelect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			t.Fatalf("path=%s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"choices": []map[string]interface{}{
				{"message": map[string]string{"content": `{"model":"m2","confidence":0.9,"reason":"better"}`}},
			},
		})
	}))
	defer srv.Close()

	router := &chatDecisionRouter{
		bound: decisionBoundProvider{
			BaseURL: srv.URL,
			APIKey:  "k",
			Model:   "router-llm",
		},
		timeoutSec: 2,
	}
	out, err := router.Select(context.Background(), DecisionInput{
		Candidates: []DecisionCandidate{{Name: "m1"}, {Name: "m2"}},
		Preference: api.AiRoutingRouterPreferenceCost,
	})
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if out.Model != "m2" {
		t.Fatalf("model=%q", out.Model)
	}
	if out.DecisionModel != "router-llm" || !strings.Contains(out.RequestBody, "router-llm") || !strings.Contains(out.ResponseBody, "m2") {
		t.Fatalf("missing decision io: %#v", out)
	}
	if !strings.Contains(out.RequestBody, "Preference=cost") {
		t.Fatalf("missing preference in request: %s", out.RequestBody)
	}
}

func TestRouterFallbackPick(t *testing.T) {
	first := &SAiRoutingModel{AiModelId: "m1"}
	routing := &SAiRouting{Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypeDecision, ModelID: "dm", OnError: api.AiRouteStrategyOnErrorPriority}}
	got, err := routerFallbackPick(routing, first, context.Canceled)
	if err != nil || got != first {
		t.Fatalf("priority fallback got=%v err=%v", got, err)
	}
	routing.Strategy.OnError = api.AiRouteStrategyOnErrorFail
	got, err = routerFallbackPick(routing, first, context.Canceled)
	if err == nil || got != nil {
		t.Fatalf("fail_closed got=%v err=%v", got, err)
	}
}

func TestDecisionBreakerTripAndExpire(t *testing.T) {
	key := "breaker-unit-test"
	decisionBreakerReset(key)
	decisionBreakerTrip(key, "insufficient_quota", "quota done")
	open, class, msg, rem := decisionBreakerCheck(key)
	if !open || class != "insufficient_quota" || msg == "" || rem <= 0 {
		t.Fatalf("open=%v class=%q msg=%q rem=%v", open, class, msg, rem)
	}
	decisionBreakerTripForTest(key, "insufficient_quota", "quota done", 20*time.Millisecond)
	time.Sleep(40 * time.Millisecond)
	open, _, _, _ = decisionBreakerCheck(key)
	if open {
		t.Fatal("expected circuit to expire")
	}
}

func TestPickAiRoutingModelCircuitOpenSkipsRouter(t *testing.T) {
	routing := &SAiRouting{
		Strategy: &api.AiRouteStrategy{
			Type:    api.AiRouteStrategyTypeDecision,
			ModelID: "dm",
			OnError: api.AiRouteStrategyOnErrorPriority,
		},
	}
	routing.Id = "routing-circuit-open"
	key := decisionCircuitKey(routing)
	decisionBreakerReset(key)
	decisionBreakerTripForTest(key, "insufficient_quota", "Free quota exhausted", time.Minute)

	entries := []SAiRoutingModel{
		{Priority: 20, AiModelId: "m1"},
		{Priority: 5, AiModelId: "m2"},
	}
	modelsById := map[string]*SAiModel{
		"m1": {ModelKey: "slow"},
		"m2": {ModelKey: "fast"},
	}
	picked, rlog, err := pickAiRoutingModelFromEntriesWithLog(
		context.Background(),
		nil,
		routing,
		nil,
		entries,
		modelsById,
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked == nil || picked.AiModelId != "m2" {
		t.Fatalf("expected priority pick m2, got %#v", picked)
	}
	if rlog == nil || rlog.Method != "circuit_open" || rlog.Reason != "circuit_open:insufficient_quota" {
		t.Fatalf("rlog=%#v", rlog)
	}
	if !strings.Contains(rlog.Error, "decision circuit open") {
		t.Fatalf("error=%q", rlog.Error)
	}
}

func TestPickAiRoutingModelCooldownFallbackAndFailClosed(t *testing.T) {
	routing := &SAiRouting{
		Strategy: &api.AiRouteStrategy{
			Type:    api.AiRouteStrategyTypeDecision,
			ModelID: "dm",
			OnError: api.AiRouteStrategyOnErrorPriority,
		},
		StrategyCooldownUntil: time.Now().UTC().Add(time.Minute),
		StrategyLastError:     "quota done",
	}
	routing.Id = "routing-cooldown"
	entries := []SAiRoutingModel{{Priority: 1, AiModelId: "m1"}}
	modelsById := map[string]*SAiModel{"m1": {ModelKey: "fast"}}

	picked, rlog, err := pickAiRoutingModelFromEntriesWithLog(context.Background(), nil, routing, nil, entries, modelsById)
	if err != nil || picked == nil || picked.AiModelId != "m1" {
		t.Fatalf("priority fallback picked=%v err=%v", picked, err)
	}
	if rlog == nil || rlog.Reason != "strategy_cooldown" {
		t.Fatalf("rlog=%#v", rlog)
	}

	routing.Strategy.OnError = api.AiRouteStrategyOnErrorFail
	picked, rlog, err = pickAiRoutingModelFromEntriesWithLog(context.Background(), nil, routing, nil, entries, modelsById)
	if err == nil || picked != nil {
		t.Fatalf("fail_closed must not pick, picked=%v err=%v", picked, err)
	}
	if rlog == nil || rlog.Reason != "fail_closed:strategy_cooldown" {
		t.Fatalf("rlog=%#v", rlog)
	}
}
