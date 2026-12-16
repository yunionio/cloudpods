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

func TestNormalizeAiRoutingRouterBackend(t *testing.T) {
	got, err := normalizeAiRoutingRouterBackend("", "http://127.0.0.1:9", "")
	if err != nil || got != api.AiRoutingRouterBackendHTTP {
		t.Fatalf("url default = %q err=%v", got, err)
	}
	got, err = normalizeAiRoutingRouterBackend("", "http://127.0.0.1:8090/v1/decisions", "")
	if err != nil || got != api.AiRoutingRouterBackendDecisions {
		t.Fatalf("decisions url default = %q err=%v", got, err)
	}
	got, err = normalizeAiRoutingRouterBackend("", "", "decision-model")
	if err != nil || got != api.AiRoutingRouterBackendSystemOne {
		t.Fatalf("decision-model default = %q err=%v", got, err)
	}
	got, err = normalizeAiRoutingRouterBackend("", "", "qwen-flash")
	if err != nil || got != api.AiRoutingRouterBackendChat {
		t.Fatalf("chat default = %q err=%v", got, err)
	}
	if _, err := normalizeAiRoutingRouterBackend("weird", "", ""); err == nil {
		t.Fatal("expected unsupported backend error")
	}
}

func TestValidateAiRoutingRouterConfig(t *testing.T) {
	if err := validateAiRoutingRouterConfig(false, api.AiRoutingRouterBackendHTTP, "", "", ""); err != nil {
		t.Fatalf("disabled should skip: %v", err)
	}
	if err := validateAiRoutingRouterConfig(true, api.AiRoutingRouterBackendHTTP, "", "", ""); err == nil {
		t.Fatal("http requires router_url")
	}
	if err := validateAiRoutingRouterConfig(true, api.AiRoutingRouterBackendChat, "", "p1", ""); err == nil {
		t.Fatal("chat requires provider+model")
	}
	if err := validateAiRoutingRouterConfig(true, api.AiRoutingRouterBackendSystemOne, "", "p1", "m1"); err != nil {
		t.Fatalf("systemone ok: %v", err)
	}
	if err := validateAiRoutingRouterConfig(true, api.AiRoutingRouterBackendDecisions, "", "", ""); err == nil {
		t.Fatal("decisions requires url or provider+model")
	}
	if err := validateAiRoutingRouterConfig(true, api.AiRoutingRouterBackendDecisions, "http://127.0.0.1:8090/v1/decisions", "", ""); err != nil {
		t.Fatalf("decisions url ok: %v", err)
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

func TestHttpDecisionRouterSelect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/route" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		var req map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		cands, _ := req["candidates"].([]interface{})
		if len(cands) != 2 {
			t.Fatalf("candidates=%v", cands)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"model":      "a",
			"confidence": 0.66,
			"reason":     "pick-a",
		})
	}))
	defer srv.Close()

	router := &httpDecisionRouter{routerURL: srv.URL, routePath: "/v1/route", timeoutSec: 2}
	out, err := router.Select(context.Background(), DecisionInput{
		Model:      "auto",
		Candidates: []DecisionCandidate{{Name: "a"}, {Name: "b"}},
		Messages:   jsonutils.Marshal([]map[string]string{{"role": "user", "content": "hi"}}),
	})
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if out.Model != "a" || out.Reason != "pick-a" {
		t.Fatalf("out=%#v", out)
	}
	if out.DecisionModel != "http-router" || out.RequestBody == "" || out.ResponseBody == "" {
		t.Fatalf("missing decision io: %#v", out)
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

func TestPickUnmatchedDecisionRouting(t *testing.T) {
	routings := []SAiRouting{
		{Priority: 5, RouterEnabled: true, RouterOnUnmatched: false},
		{Priority: 20, RouterEnabled: true, RouterOnUnmatched: true, AiProxyNodeId: "primary"},
		{Priority: 10, RouterEnabled: true, RouterOnUnmatched: true, AiProxyNodeId: "primary"},
	}
	picked := pickUnmatchedDecisionRouting(routings, "primary")
	if picked == nil || picked.Priority != 10 {
		t.Fatalf("picked=%#v", picked)
	}
	if pickUnmatchedDecisionRouting(routings, "other") != nil {
		t.Fatal("expected nil for other node without unbound routing")
	}
}

func TestRouterFallbackPick(t *testing.T) {
	first := &SAiRoutingModel{AiModelId: "m1"}
	routing := &SAiRouting{RouterFallbackPolicy: api.AiRoutingRouterFallbackPriority}
	got, err := routerFallbackPick(routing, first, context.Canceled)
	if err != nil || got != first {
		t.Fatalf("priority fallback got=%v err=%v", got, err)
	}
	routing.RouterFallbackPolicy = api.AiRoutingRouterFallbackFailClosed
	got, err = routerFallbackPick(routing, first, context.Canceled)
	if err == nil || got != nil {
		t.Fatalf("fail_closed got=%v err=%v", got, err)
	}
}

func TestPickAiRoutingModelOutsideCandidateFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"model": "not-in-pool"})
	}))
	defer srv.Close()

	routing := &SAiRouting{
		RouterEnabled:        true,
		RouterBackend:        api.AiRoutingRouterBackendHTTP,
		RouterUrl:            srv.URL,
		RouterRoutePath:      "/v1/route",
		RouterFallbackPolicy: api.AiRoutingRouterFallbackPriority,
		RouterTimeoutSeconds: 2,
	}
	routing.Id = "routing-outside-cand"
	decisionBreakerReset(decisionCircuitKey(routing))
	entries := []SAiRoutingModel{
		{Priority: 20, AiModelId: "m1", ModelPattern: "slow"},
		{Priority: 5, AiModelId: "m2", ModelPattern: "fast"},
	}
	modelsById := map[string]*SAiModel{
		"m1": {ModelKey: "slow"},
		"m2": {ModelKey: "fast"},
	}
	picked, rlog, err := pickAiRoutingModelFromEntriesWithLog(
		context.Background(),
		nil,
		routing,
		"",
		"auto",
		false,
		nil,
		entries,
		modelsById,
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if picked == nil || picked.AiModelId != "m2" {
		t.Fatalf("expected priority fallback m2, got %#v", picked)
	}
	if rlog == nil || rlog.Method != "priority_fallback" {
		t.Fatalf("rlog=%#v", rlog)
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
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "should not be called", http.StatusBadGateway)
	}))
	defer srv.Close()

	routing := &SAiRouting{
		RouterEnabled:        true,
		RouterBackend:        api.AiRoutingRouterBackendHTTP,
		RouterUrl:            srv.URL,
		RouterRoutePath:      "/v1/route",
		RouterFallbackPolicy: api.AiRoutingRouterFallbackPriority,
		RouterTimeoutSeconds: 2,
	}
	routing.Id = "routing-circuit-open"
	key := decisionCircuitKey(routing)
	decisionBreakerReset(key)
	decisionBreakerTripForTest(key, "insufficient_quota", "Free quota exhausted", time.Minute)

	entries := []SAiRoutingModel{
		{Priority: 20, AiModelId: "m1", ModelPattern: "slow"},
		{Priority: 5, AiModelId: "m2", ModelPattern: "fast"},
	}
	modelsById := map[string]*SAiModel{
		"m1": {ModelKey: "slow"},
		"m2": {ModelKey: "fast"},
	}
	picked, rlog, err := pickAiRoutingModelFromEntriesWithLog(
		context.Background(),
		nil,
		routing,
		"",
		"auto",
		false,
		nil,
		entries,
		modelsById,
	)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if hits != 0 {
		t.Fatalf("router should be skipped while circuit open, hits=%d", hits)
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

func TestPickAiRoutingModelTripsCircuitOnQuota(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"code":"insufficient_quota","message":"Free quota exhausted"}}`, http.StatusForbidden)
	}))
	defer srv.Close()

	routing := &SAiRouting{
		RouterEnabled:        true,
		RouterBackend:        api.AiRoutingRouterBackendHTTP,
		RouterUrl:            srv.URL,
		RouterRoutePath:      "/v1/route",
		RouterFallbackPolicy: api.AiRoutingRouterFallbackPriority,
		RouterTimeoutSeconds: 2,
	}
	routing.Id = "routing-trip-quota"
	key := decisionCircuitKey(routing)
	decisionBreakerReset(key)

	entries := []SAiRoutingModel{{Priority: 1, AiModelId: "m2", ModelPattern: "fast"}}
	modelsById := map[string]*SAiModel{"m2": {ModelKey: "fast"}}
	_, rlog, err := pickAiRoutingModelFromEntriesWithLog(
		context.Background(), nil, routing, "", "auto", false, nil, entries, modelsById,
	)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if rlog.Method != "priority_fallback" || rlog.Reason != "priority_fallback:insufficient_quota" {
		t.Fatalf("rlog=%#v", rlog)
	}
	open, class, _, _ := decisionBreakerCheck(key)
	if !open || class != "insufficient_quota" {
		t.Fatalf("expected circuit open after quota failure, open=%v class=%q", open, class)
	}

	hits := 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		_ = json.NewEncoder(w).Encode(map[string]string{"model": "fast"})
	}))
	defer srv2.Close()
	routing.RouterUrl = srv2.URL
	_, rlog2, err := pickAiRoutingModelFromEntriesWithLog(
		context.Background(), nil, routing, "", "auto", false, nil, entries, modelsById,
	)
	if err != nil {
		t.Fatalf("second err: %v", err)
	}
	if hits != 0 || rlog2.Method != "circuit_open" {
		t.Fatalf("second call should use circuit, hits=%d rlog=%#v", hits, rlog2)
	}
}

func TestNormalizeAiRoutingRouterUpdatePartialEnableKeepsStoredConfig(t *testing.T) {
	routing := &SAiRouting{
		RouterEnabled: false,
		RouterBackend: api.AiRoutingRouterBackendHTTP,
		RouterUrl:     "http://127.0.0.1:20000",
	}
	enabled := true
	input := &api.AiRoutingUpdateInput{RouterEnabled: &enabled}
	if err := normalizeAiRoutingRouterUpdate(context.Background(), nil, routing, input); err != nil {
		t.Fatalf("enabling router must keep the stored backend/url: %v", err)
	}
	if input.RouterUrl != nil || input.RouterBackend != nil ||
		input.RouterAiProviderId != nil || input.RouterAiModelId != nil {
		t.Fatalf("omitted router fields must stay nil so stored values are preserved: %+v", input)
	}
	// Explicitly recompute the stored effective routing to make sure the update enables it.
	if err := validateAiRoutingRouterConfig(*input.RouterEnabled, routing.RouterBackend, routing.RouterUrl, "", ""); err != nil {
		t.Fatalf("stored config should still validate: %v", err)
	}
}

func TestNormalizeAiRoutingRouterUpdateClearsUrl(t *testing.T) {
	routing := &SAiRouting{
		RouterEnabled: true,
		RouterBackend: api.AiRoutingRouterBackendHTTP,
		RouterUrl:     "http://127.0.0.1:20000",
	}
	empty := ""
	input := &api.AiRoutingUpdateInput{RouterUrl: &empty}
	if err := normalizeAiRoutingRouterUpdate(context.Background(), nil, routing, input); err == nil {
		t.Fatal("clearing router_url on an enabled http routing must be rejected")
	}
}

func TestNormalizeAiRoutingRouterUpdatePreferenceOnly(t *testing.T) {
	routing := &SAiRouting{
		RouterEnabled: true,
		RouterBackend: api.AiRoutingRouterBackendHTTP,
		RouterUrl:     "http://127.0.0.1:20000",
	}
	pref := " Cost "
	input := &api.AiRoutingUpdateInput{RouterPreference: &pref}
	if err := normalizeAiRoutingRouterUpdate(context.Background(), nil, routing, input); err != nil {
		t.Fatalf("preference-only update: %v", err)
	}
	if input.RouterPreference == nil || *input.RouterPreference != api.AiRoutingRouterPreferenceCost {
		t.Fatalf("preference should be normalized, got %v", input.RouterPreference)
	}
	if input.RouterUrl != nil || input.RouterBackend != nil {
		t.Fatalf("omitted fields must stay nil: %+v", input)
	}
}

func TestNormalizeAiRoutingRouterUpdateBackendRequiresBoundModel(t *testing.T) {
	routing := &SAiRouting{
		RouterEnabled: true,
		RouterBackend: api.AiRoutingRouterBackendHTTP,
		RouterUrl:     "http://127.0.0.1:20000",
	}
	backend := api.AiRoutingRouterBackendSystemOne
	input := &api.AiRoutingUpdateInput{RouterBackend: &backend}
	err := normalizeAiRoutingRouterUpdate(context.Background(), nil, routing, input)
	if err == nil {
		t.Fatal("switching to systemone without router_ai_provider_id/router_ai_model_id must fail")
	}
}

func TestNormalizeAiRoutingRouterCreateWithoutRouterConfig(t *testing.T) {
	input := &api.AiRoutingCreateInput{}
	if err := normalizeAiRoutingRouterCreate(context.Background(), nil, input); err != nil {
		t.Fatalf("plain create: %v", err)
	}
	if input.RouterBackend != "" {
		t.Fatalf("a routing without any router config must not stamp a default backend, got %q", input.RouterBackend)
	}
	if input.RouterPreference != api.AiRoutingRouterPreferenceBalanced {
		t.Fatalf("preference should default to balanced, got %q", input.RouterPreference)
	}
}
