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
	"errors"
	"testing"
	"time"
)

type fakeKeyStore struct {
	key *APIKeyView
	err error
}

func (f fakeKeyStore) Authenticate(ctx context.Context, secret string) (*APIKeyView, error) {
	return f.key, f.err
}

type fakeRouteStore struct {
	route     *RouteView
	targets   []TargetView
	creds     map[string][]CredentialView
	findErr   error
	targetErr error
}

func (f fakeRouteStore) FindRoute(ctx context.Context, projectID, name string) (*RouteView, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if f.route == nil {
		return nil, nil
	}
	return f.route, nil
}

func (f fakeRouteStore) ListTargets(ctx context.Context, routeID string) ([]TargetView, error) {
	return f.targets, f.targetErr
}

func (f fakeRouteStore) ListCredentials(ctx context.Context, providerID, modelKey string) ([]CredentialView, error) {
	return f.creds[providerID], nil
}

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type fakeLimiter struct{ err error }

func (f fakeLimiter) Admit(ctx context.Context, apiKeyID string, now time.Time) error {
	return f.err
}

func TestResolverHappyPath(t *testing.T) {
	route := &RouteView{ID: "r1", ProjectID: "p1", Name: "chat", Enabled: true, Strategy: Strategy{Type: StrategyTypePriority}}
	targets := []TargetView{
		{ID: "t1", ProviderID: "prov1", ModelKey: "m1", Priority: 10, Weight: 1, Enabled: true, Endpoints: []string{ModelEndpoint("chat")}},
	}
	store := fakeRouteStore{route: route, targets: targets, creds: map[string][]CredentialView{
		"prov1": {{ID: "k1", Weight: 1, Enabled: true}},
	}}
	r := &Resolver{
		APIKeys: fakeKeyStore{key: &APIKeyView{ID: "ak1", ProjectID: "p1", AuthorizedRouteIDs: []string{"r1"}}},
		Routes:  store,
	}
	plan, err := r.Resolve(context.Background(), "sk", RequestView{RouteName: "chat", Endpoint: "chat"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if plan.SelectedTarget == nil || plan.SelectedTarget.ID != "t1" {
		t.Fatalf("selected = %+v", plan.SelectedTarget)
	}
	if len(plan.Credentials["t1"]) != 1 {
		t.Fatalf("credentials = %+v", plan.Credentials)
	}
}

func TestResolverHidesUnauthorizedRoute(t *testing.T) {
	route := &RouteView{ID: "r1", ProjectID: "p1", Enabled: true}
	r := &Resolver{
		APIKeys: fakeKeyStore{key: &APIKeyView{ID: "ak1", ProjectID: "p1"}},
		Routes:  fakeRouteStore{route: route},
	}
	_, err := r.Resolve(context.Background(), "sk", RequestView{RouteName: "chat"})
	var pe *PublicError
	if !errors.As(err, &pe) || pe.Code != ErrCodeModelNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestResolverEndpointFilterAndLimiter(t *testing.T) {
	route := &RouteView{ID: "r1", ProjectID: "p1", Enabled: true}
	store := fakeRouteStore{
		route: route,
		targets: []TargetView{
			{ID: "t1", ProviderID: "prov1", ModelKey: "m1", Enabled: true, Weight: 1, Endpoints: []string{"embeddings"}},
		},
		creds: map[string][]CredentialView{"prov1": {{ID: "k1", Weight: 1, Enabled: true}}},
	}
	r := &Resolver{
		APIKeys: fakeKeyStore{key: &APIKeyView{ID: "ak1", ProjectID: "p1", AllowAllRoutes: true}},
		Routes:  store,
	}
	_, err := r.Resolve(context.Background(), "sk", RequestView{RouteName: "chat", Endpoint: "chat"})
	var pe *PublicError
	if !errors.As(err, &pe) || pe.Code != ErrCodeEndpointNotSupported {
		t.Fatalf("err = %v", err)
	}

	limitErr := &PublicError{Code: ErrCodeRateLimitExceeded, RetryAfter: 5}
	r.Limiter = fakeLimiter{err: limitErr}
	_, err = r.Resolve(context.Background(), "sk", RequestView{RouteName: "chat", Endpoint: "chat"})
	if !errors.As(err, &pe) || pe.Code != ErrCodeRateLimitExceeded {
		t.Fatalf("limit err = %v", err)
	}
}

func ModelEndpoint(v string) string { return v }

type fakeInvoker struct {
	results []*AttemptResult
	calls   int
}

func (f *fakeInvoker) Invoke(ctx context.Context, attempt AttemptRequest) (*AttemptResult, error) {
	f.calls++
	if f.calls-1 < len(f.results) {
		return f.results[f.calls-1], nil
	}
	return &AttemptResult{StatusCode: 200}, nil
}

type recordingHealth struct {
	success int
	failure int
}

func (h *recordingHealth) MarkSuccess(ctx context.Context, scopeType, scopeID string, attemptStartedAt time.Time) error {
	h.success++
	return nil
}

func (h *recordingHealth) MarkFailure(ctx context.Context, scopeType, scopeID string, class ErrorClass, until time.Time, requestID string) (HealthEvent, error) {
	h.failure++
	return HealthEvent{EventType: "cooldown_started"}, nil
}

func TestExecutorRetriesAcrossCredentialAndTargetWithinMaxAttempts(t *testing.T) {
	route := RouteView{ID: "r1", Strategy: Strategy{MaxAttempts: 3}}
	t1 := TargetView{ID: "t1"}
	t2 := TargetView{ID: "t2"}
	plan := &RequestPlan{
		Route:   route,
		Targets: []TargetView{t1, t2},
		Credentials: map[string][]CredentialView{
			"t1": {{ID: "k1", Enabled: true, Weight: 1}, {ID: "k2", Enabled: true, Weight: 1}},
			"t2": {{ID: "k3", Enabled: true, Weight: 1}},
		},
	}
	inv := &fakeInvoker{results: []*AttemptResult{
		{StatusCode: 500, ErrorClass: ErrorClassServer},
		{StatusCode: 200},
	}}
	health := &recordingHealth{}
	ex := &Executor{Upstream: inv, Health: health}
	res, err := ex.Execute(context.Background(), plan, AttemptRequest{RequestID: "req1"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Result.StatusCode != 200 {
		t.Fatalf("result = %+v", res.Result)
	}
	if res.Credential.ID != "k2" || res.Target.ID != "t1" {
		t.Fatalf("selected %s/%s", res.Target.ID, res.Credential.ID)
	}
	if res.AttemptsCount != 2 || health.failure != 1 || health.success != 1 {
		t.Fatalf("attempts=%d health=%+v", res.AttemptsCount, health)
	}
}

func TestExecutorStopsOnClientError(t *testing.T) {
	route := RouteView{ID: "r1", Strategy: Strategy{MaxAttempts: 3}}
	plan := &RequestPlan{
		Route:   route,
		Targets: []TargetView{{ID: "t1"}},
		Credentials: map[string][]CredentialView{
			"t1": {{ID: "k1", Enabled: true, Weight: 1}, {ID: "k2", Enabled: true, Weight: 1}},
		},
	}
	inv := &fakeInvoker{results: []*AttemptResult{{StatusCode: 400, ErrorClass: ErrorClassClient}}}
	ex := &Executor{Upstream: inv}
	res, err := ex.Execute(context.Background(), plan, AttemptRequest{RequestID: "req2"})
	if err == nil || res.AttemptsCount != 1 || inv.calls != 1 {
		t.Fatalf("err=%v attempts=%d calls=%d", err, res.AttemptsCount, inv.calls)
	}
}

func TestExecutorMaxAttemptsCountsCredentialSwitch(t *testing.T) {
	route := RouteView{ID: "r1", Strategy: Strategy{MaxAttempts: 2}}
	plan := &RequestPlan{
		Route:   route,
		Targets: []TargetView{{ID: "t1"}},
		Credentials: map[string][]CredentialView{
			"t1": {{ID: "k1", Enabled: true, Weight: 1}, {ID: "k2", Enabled: true, Weight: 1}},
		},
	}
	inv := &fakeInvoker{results: []*AttemptResult{
		{StatusCode: 500, ErrorClass: ErrorClassServer},
		{StatusCode: 500, ErrorClass: ErrorClassServer},
	}}
	ex := &Executor{Upstream: inv}
	res, err := ex.Execute(context.Background(), plan, AttemptRequest{RequestID: "req-max"})
	if err == nil {
		t.Fatalf("expected error after max_attempts")
	}
	if inv.calls != 2 || res.AttemptsCount != 2 || len(res.Attempts) != 2 {
		t.Fatalf("calls=%d attempts=%d records=%d, want 2", inv.calls, res.AttemptsCount, len(res.Attempts))
	}
	if res.Attempts[0].CredentialID != "k1" || res.Attempts[1].CredentialID != "k2" {
		t.Fatalf("credential switch attempts = %+v", res.Attempts)
	}
}
