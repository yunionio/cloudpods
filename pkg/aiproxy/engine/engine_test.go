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

package engine

import (
	"context"
	"testing"
	"time"
)

func TestErrorCodeMapping(t *testing.T) {
	if got := HTTPStatus(ErrCodeModelNotFound); got != 404 {
		t.Fatalf("model_not_found status = %d", got)
	}
	if got := HTTPStatus(ErrCodeQuotaExceeded); got != 429 {
		t.Fatalf("quota_exceeded status = %d", got)
	}
	if !Retryable(ErrCodeRateLimitExceeded) || Retryable(ErrCodeInvalidRequest) {
		t.Fatal("unexpected retryable flags")
	}
	if got := HTTPStatus("unknown-code"); got != 500 {
		t.Fatalf("unknown status = %d", got)
	}
}

type fixedRand struct {
	values []int
	idx    int
}

func (r *fixedRand) Intn(n int) int {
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

func TestWeightedCredentialPickerOrder(t *testing.T) {
	cands := []CredentialView{
		{ID: "a", Weight: 1},
		{ID: "b", Weight: 3},
		{ID: "c", Weight: 2},
	}
	p := WeightedCredentialPicker{Rand: &fixedRand{values: []int{1, 0}}}
	got := p.Order(cands)
	if len(got) != 3 {
		t.Fatalf("len = %d", len(got))
	}
	if got[0].ID != "b" {
		t.Fatalf("first pick = %q, want b (rand=1 lands in weight 3 range)", got[0].ID)
	}
	seen := map[string]bool{}
	for _, c := range got {
		if seen[c.ID] {
			t.Fatalf("duplicate id %q", c.ID)
		}
		seen[c.ID] = true
	}
	// Original slice must not be mutated.
	if cands[0].ID != "a" {
		t.Fatalf("input reordered: %+v", cands)
	}

	allZero := []CredentialView{{ID: "x", Weight: 0}, {ID: "y", Weight: 0}}
	ordered := WeightedCredentialPicker{}.Order(allZero)
	if len(ordered) != 2 {
		t.Fatalf("all-zero len = %d", len(ordered))
	}
}

type noopSelector struct{}

func (noopSelector) Select(ctx context.Context, route RouteView, req RequestView, targets []TargetView) (Selection, error) {
	return Selection{Targets: targets}, nil
}

func TestTargetSelectorRegistry(t *testing.T) {
	if err := RegisterTargetSelector("priority-test", noopSelector{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	got, err := GetTargetSelector("PRIORITY-TEST")
	if err != nil || got == nil {
		t.Fatalf("get: %v", err)
	}
	if _, err := GetTargetSelector("missing-strategy"); err == nil {
		t.Fatal("expected unknown strategy error")
	}
	if err := RegisterTargetSelector("", noopSelector{}); err == nil {
		t.Fatal("empty strategy type must be rejected")
	}
}

func TestPrioritySelectorOrder(t *testing.T) {
	targets := []TargetView{
		{ID: "low", Priority: 20, Weight: 1, Enabled: true},
		{ID: "hi1", Priority: 10, Weight: 1, Enabled: true},
		{ID: "hi2", Priority: 10, Weight: 1, Enabled: true},
		{ID: "off", Priority: 1, Weight: 1, Enabled: false},
	}
	sel, err := (PrioritySelector{Rand: &fixedRand{}}).Select(context.Background(), RouteView{}, RequestView{}, targets)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	if len(sel.Targets) != 3 || sel.Targets[2].ID != "low" {
		t.Fatalf("unexpected order: %+v", sel.Targets)
	}
}

type fakeDecisionBackend struct {
	out *DecisionOutput
	err error
	in  DecisionInput
}

func (f *fakeDecisionBackend) Decide(ctx context.Context, in DecisionInput) (*DecisionOutput, error) {
	f.in = in
	return f.out, f.err
}

func TestDecisionSelectorExcludesDecisionModelAndFallsBack(t *testing.T) {
	route := RouteView{Strategy: Strategy{Type: StrategyTypeDecision, ModelID: "dm", OnError: StrategyOnErrorPriority}}
	targets := []TargetView{
		{ID: "dm", ModelID: "dm", Priority: 1, Weight: 1, Enabled: true},
		{ID: "a", ModelID: "a", Priority: 10, Weight: 1, Enabled: true},
		{ID: "b", ModelID: "b", Priority: 20, Weight: 1, Enabled: true},
	}
	backend := &fakeDecisionBackend{out: &DecisionOutput{TargetID: "b", Reason: "cheap"}}
	sel, err := (DecisionSelector{Backend: backend}).Select(context.Background(), route, RequestView{}, targets)
	if err != nil {
		t.Fatalf("select: %v", err)
	}
	for _, c := range backend.in.Candidates {
		if c.TargetID == "dm" {
			t.Fatal("decision model must be excluded from candidates")
		}
	}
	if sel.Targets[0].ID != "b" {
		t.Fatalf("selected target should be first: %+v", sel.Targets)
	}
	if len(sel.Targets) != 2 || sel.Targets[1].ID != "a" {
		t.Fatalf("remaining targets should follow priority: %+v", sel.Targets)
	}

	// Backend failure with on_error=priority falls back to priority order.
	failBackend := &fakeDecisionBackend{err: context.DeadlineExceeded}
	sel, err = (DecisionSelector{Backend: failBackend}).Select(context.Background(), route, RequestView{}, targets)
	if err != nil {
		t.Fatalf("fallback select: %v", err)
	}
	if sel.Targets[0].ID != "a" || len(sel.Targets) != 2 {
		t.Fatalf("priority fallback order: %+v", sel.Targets)
	}
}

func TestFailureMatrix(t *testing.T) {
	if a := FailureActionFor(ErrorClassAuth); !a.MarkInvalid || !a.Retry {
		t.Fatalf("auth action = %+v", a)
	}
	if a := FailureActionFor(ErrorClassQuota); !a.MarkInvalid || !a.Retry {
		t.Fatalf("quota action = %+v", a)
	}
	if a := FailureActionFor(ErrorClassRateLimit); a.Cooldown != 30*time.Second || !a.Retry {
		t.Fatalf("rate limit action = %+v", a)
	}
	if a := FailureActionFor(ErrorClassClient); a.Retry || a.MarkInvalid {
		t.Fatalf("client action = %+v", a)
	}
}

func TestWeightedCredentialPickerOrdersByPriorityThenWeight(t *testing.T) {
	cands := []CredentialView{
		{ID: "low", Priority: 100, Weight: 1, Enabled: true},
		{ID: "hi1", Priority: 10, Weight: 1, Enabled: true},
		{ID: "hi2", Priority: 10, Weight: 3, Enabled: true},
	}
	got := (WeightedCredentialPicker{Rand: &fixedRand{values: []int{1, 0}}}).Order(cands)
	if len(got) != 3 || got[0].ID != "hi2" || got[1].ID != "hi1" || got[2].ID != "low" {
		t.Fatalf("priority order = %+v", got)
	}
}

func TestResolverOrdersCredentialsByPriorityTiers(t *testing.T) {
	route := &RouteView{ID: "r1", ProjectID: "p1", Name: "chat", Enabled: true, Strategy: Strategy{Type: StrategyTypePriority}}
	targets := []TargetView{
		{ID: "t1", ProviderID: "prov1", ModelKey: "m1", Priority: 10, Weight: 1, Enabled: true, Endpoints: []string{ModelEndpoint("chat")}},
	}
	store := fakeRouteStore{route: route, targets: targets, creds: map[string][]CredentialView{
		"prov1": {
			{ID: "low", Priority: 100, Weight: 1, Enabled: true},
			{ID: "hi-a", Priority: 10, Weight: 1, Enabled: true},
			{ID: "hi-b", Priority: 10, Weight: 1, Enabled: true},
		},
	}}
	r := &Resolver{
		APIKeys:     fakeKeyStore{key: &APIKeyView{ID: "ak1", ProjectID: "p1", AuthorizedRouteIDs: []string{"r1"}}},
		Routes:      store,
		Credentials: WeightedCredentialPicker{Rand: &fixedRand{values: []int{0, 0}}},
	}
	plan, err := r.Resolve(context.Background(), "sk", RequestView{RouteName: "chat", Endpoint: "chat"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	creds := plan.Credentials["t1"]
	if len(creds) != 3 || creds[0].Priority != 10 || creds[1].Priority != 10 || creds[2].Priority != 100 {
		t.Fatalf("credentials = %+v", creds)
	}
}
