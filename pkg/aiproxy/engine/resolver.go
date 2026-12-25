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
	"strings"
	"time"

	"yunion.io/x/pkg/errors"
)

// Resolver executes the fixed resolve pipeline described in design §4:
// authenticate API key -> authorize route -> find route -> limits -> select target.
type Resolver struct {
	APIKeys     APIKeyStore
	Routes      RouteStore
	Credentials CredentialPicker
	Limiter     Limiter
	Clock       Clock
}

// Resolve runs steps 1-5 and returns an explainable RequestPlan.
func (r *Resolver) Resolve(ctx context.Context, secret string, req RequestView) (*RequestPlan, error) {
	if r == nil || r.APIKeys == nil || r.Routes == nil {
		return nil, NewPublicError(ErrCodeInternalError, "resolver is not configured")
	}
	now := time.Now().UTC()
	if r.Clock != nil {
		now = r.Clock.Now().UTC()
	}
	// Step 1: authenticate API key.
	key, err := r.APIKeys.Authenticate(ctx, secret)
	if err != nil {
		if _, ok := err.(*PublicError); ok {
			return nil, err
		}
		return nil, errors.Wrap(err, "Resolver.Authenticate")
	}
	if key == nil {
		return nil, NewPublicError(ErrCodeInvalidAPIKey, "invalid api key")
	}
	// Step 2-3: find route in key's project and check authorization.
	routeName := strings.TrimSpace(req.RouteName)
	if routeName == "" {
		return nil, NewPublicError(ErrCodeInvalidRequest, "model is required")
	}
	route, err := r.Routes.FindRoute(ctx, key.ProjectID, routeName)
	if err != nil {
		if _, ok := err.(*PublicError); ok {
			return nil, err
		}
		return nil, errors.Wrap(err, "Resolver.FindRoute")
	}
	if route == nil || !route.Enabled || route.ProjectID != key.ProjectID || !key.RouteAllowed(route.ID) {
		return nil, NewPublicError(ErrCodeModelNotFound, "model not found")
	}
	// Step 4: admission limits.
	if r.Limiter != nil {
		if err := r.Limiter.Admit(ctx, key.ID, now); err != nil {
			return nil, err
		}
	}
	// Step 5: filter targets by endpoint/protocol and credentials, then select.
	targets, err := r.Routes.ListTargets(ctx, route.ID)
	if err != nil {
		return nil, errors.Wrap(err, "Resolver.ListTargets")
	}
	if len(targets) == 0 && len(route.Targets) > 0 {
		targets = route.Targets
	}
	eligible, skipped, credsByTarget, err := r.filterTargets(ctx, route, req, targets)
	if err != nil {
		return nil, err
	}
	if len(eligible) == 0 {
		if hasTargetsCompatibleWithEndpoint(targets, req) == false && len(targets) > 0 {
			return nil, NewPublicError(ErrCodeEndpointNotSupported, "endpoint not supported by route targets")
		}
		return nil, NewPublicError(ErrCodeModelUnavailable, "no available target")
	}
	strategyType := strings.TrimSpace(route.Strategy.Type)
	if strategyType == "" {
		strategyType = StrategyTypePriority
	}
	selector, err := GetTargetSelector(strategyType)
	if err != nil {
		return nil, errors.Wrap(err, "Resolver.GetTargetSelector")
	}
	selection, err := selector.Select(ctx, *route, req, eligible)
	if err != nil {
		if pe, ok := err.(*PublicError); ok {
			return nil, pe
		}
		if route.Strategy.OnError == StrategyOnErrorFail && strategyType == StrategyTypeDecision {
			return nil, NewPublicError(ErrCodeDecisionFailed, "decision selection failed")
		}
		return nil, errors.Wrap(err, "Resolver.Select")
	}
	ordered := make([]TargetView, 0, len(selection.Targets))
	ordered = append(ordered, selection.Targets...)
	plan := &RequestPlan{
		Route:          *route,
		Targets:        ordered,
		Selection:      selection,
		Credentials:    credsByTarget,
		SkippedTargets: skipped,
	}
	if len(ordered) > 0 {
		t := ordered[0]
		plan.SelectedTarget = &t
	}
	return plan, nil
}

func (r *Resolver) filterTargets(
	ctx context.Context,
	route *RouteView,
	req RequestView,
	targets []TargetView,
) ([]TargetView, []SkippedTarget, map[string][]CredentialView, error) {
	eligible := make([]TargetView, 0, len(targets))
	skipped := make([]SkippedTarget, 0)
	credsByTarget := make(map[string][]CredentialView, len(targets))
	for i := range targets {
		t := targets[i]
		if !t.Enabled {
			skipped = append(skipped, SkippedTarget{TargetID: t.ID, Reason: "target_disabled"})
			continue
		}
		if !targetSupportsEndpoint(&t, req.Endpoint) {
			skipped = append(skipped, SkippedTarget{TargetID: t.ID, Reason: "endpoint_not_supported"})
			continue
		}
		creds, err := r.Routes.ListCredentials(ctx, t.ProviderID, t.ModelKey)
		if err != nil {
			return nil, nil, nil, errors.Wrap(err, "Resolver.ListCredentials")
		}
		usable := filterUsableCredentials(creds)
		if len(usable) == 0 {
			skipped = append(skipped, SkippedTarget{TargetID: t.ID, Reason: "no_usable_credential"})
			continue
		}
		if t.Health.Status != "" && (t.Health.Status == "invalid" || t.Health.Status == "unavailable") {
			skipped = append(skipped, SkippedTarget{TargetID: t.ID, Reason: "target_unavailable"})
			continue
		}
		picker := r.Credentials
		if picker == nil {
			picker = WeightedCredentialPicker{}
		}
		credsByTarget[t.ID] = picker.Order(usable)
		eligible = append(eligible, t)
	}
	_ = route
	return eligible, skipped, credsByTarget, nil
}

func targetSupportsEndpoint(t *TargetView, endpoint string) bool {
	endpoint = strings.ToLower(strings.TrimSpace(endpoint))
	if endpoint == "" || len(t.Endpoints) == 0 {
		return true
	}
	for _, v := range t.Endpoints {
		if strings.EqualFold(strings.TrimSpace(v), endpoint) {
			return true
		}
	}
	return false
}

func hasTargetsCompatibleWithEndpoint(targets []TargetView, req RequestView) bool {
	for i := range targets {
		if targetSupportsEndpoint(&targets[i], req.Endpoint) {
			return true
		}
	}
	return false
}

func filterUsableCredentials(cands []CredentialView) []CredentialView {
	out := make([]CredentialView, 0, len(cands))
	for _, c := range cands {
		if !c.Enabled {
			continue
		}
		if c.Weight <= 0 {
			continue
		}
		switch c.Health.Status {
		case "invalid", "quota_exhausted":
			continue
		}
		if !c.Health.CooldownUntil.IsZero() && c.Health.CooldownUntil.After(time.Now().UTC()) {
			continue
		}
		out = append(out, c)
	}
	return out
}
