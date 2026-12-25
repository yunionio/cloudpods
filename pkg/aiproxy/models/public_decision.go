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
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// PublicDecisionRequest is the inbound body for aiproxy's public decisions/systemone API.
// It accepts the native choice payload (state + questions.route.criteria) and a friendlier
// messages/candidates shape used by external agents.
type PublicDecisionRequest struct {
	Model      string          `json:"model,omitempty"`
	RoutingId  string          `json:"routing_id,omitempty"`
	Preference string          `json:"preference,omitempty"`
	TimeoutSec int             `json:"timeout_seconds,omitempty"`
	Messages   json.RawMessage `json:"messages,omitempty"`
	State      json.RawMessage `json:"state,omitempty"`
	Candidates json.RawMessage `json:"candidates,omitempty"`
	Questions  json.RawMessage `json:"questions,omitempty"`
}

// PublicDecisionResult is returned to external callers in a decisions/systemone-compatible shape.
type PublicDecisionResult struct {
	Model   string                          `json:"model,omitempty"`
	Answers map[string]PublicDecisionAnswer `json:"answers"`
	Routing *PublicDecisionRoutingMeta      `json:"routing,omitempty"`
}

// PublicDecisionAnswer mirrors native choice answers.route.
type PublicDecisionAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Confidence    *float64           `json:"confidence,omitempty"`
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
}

// PublicDecisionRoutingMeta exposes which aiproxy routing/backend produced the choice.
type PublicDecisionRoutingMeta struct {
	Id         string `json:"id,omitempty"`
	Name       string `json:"name,omitempty"`
	Backend    string `json:"backend,omitempty"`
	Preference string `json:"preference,omitempty"`
	Reason     string `json:"reason,omitempty"`
	LatencyMs  int64  `json:"latency_ms,omitempty"`
}

type parsedPublicDecisionRequest struct {
	Model                 string
	RoutingId             string
	Preference            string
	TimeoutSec            int
	Messages              jsonutils.JSONObject
	Candidates            []DecisionCandidate
	HasExplicitCandidates bool
}

// RunPublicDecision resolves the virtual key's ai_routing decision backend and selects one candidate.
// Unlike chat completions, failures are returned to the client (no silent priority_fallback).
func RunPublicDecision(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	virtualKey string,
	preferredRoutingId string,
	rawBody []byte,
) (*PublicDecisionResult, error) {
	vk, err := loadEnabledVirtualKey(virtualKey)
	if err != nil {
		return nil, err
	}
	if err := AdmitVirtualKeyRequest(ctx, vk.Id, time.Now().UTC()); err != nil {
		return nil, err
	}
	parsed, err := parsePublicDecisionRequest(rawBody)
	if err != nil {
		return nil, err
	}

	routings, err := listProjectRoutingsForVirtualKey(ctx, userCred, vk)
	if err != nil {
		return nil, err
	}
	routing, err := resolvePublicDecisionRouting(routings, preferredRoutingId, parsed.RoutingId, parsed.Model)
	if err != nil {
		return nil, err
	}
	if routing == nil {
		return nil, errors.Wrap(httperrors.ErrNotFound, "no ai_routing with decision router for this virtual key on this aiproxy node")
	}
	allowed, err := virtualKeyAllowsRoute(vk, routing.Id)
	if err != nil {
		return nil, errors.Wrap(err, "check ai_api_key route authorization")
	}
	if !allowed {
		return nil, errors.Wrap(httperrors.ErrForbidden, "ai_routing not allowed for this virtual key")
	}
	if !routeStrategyIsDecision(routing) {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing decision strategy is not configured")
	}

	cands := parsed.Candidates
	if !parsed.HasExplicitCandidates {
		cands, err = loadRoutingDecisionCandidates(ctx, userCred, routing)
		if err != nil {
			return nil, err
		}
	}
	if len(cands) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision has no candidate models")
	}

	strategy := EffectiveRouteStrategy(routing)
	pref := parsed.Preference
	if pref == "" {
		if p, err := normalizeAiRoutingRouterPreference(strategy.Preference); err == nil {
			pref = p
		} else {
			pref = api.AiRoutingRouterPreferenceBalanced
		}
	} else if p, err := normalizeAiRoutingRouterPreference(pref); err != nil {
		return nil, err
	} else {
		pref = p
	}

	timeoutSec := parsed.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = strategy.TimeoutSeconds
	}

	if !routing.StrategyCooldownUntil.IsZero() && routing.StrategyCooldownUntil.After(time.Now().UTC()) {
		return nil, errors.Wrapf(httperrors.ErrResourceBusy, "route strategy cooldown until %s: %s", routing.StrategyCooldownUntil.UTC().Format(time.RFC3339), routing.StrategyLastError)
	}
	circuitKey := decisionCircuitKey(routing)
	if open, class, msg, remaining := decisionBreakerCheck(circuitKey); open {
		return nil, errors.Wrapf(
			httperrors.ErrResourceBusy,
			"decision circuit open (%s, remaining=%s): %s",
			class,
			remaining.Round(time.Second),
			msg,
		)
	}

	router, err := newDecisionRouterForRouting(ctx, userCred, routing)
	if err != nil {
		return nil, err
	}
	in := DecisionInput{
		Model:      parsed.Model,
		Messages:   parsed.Messages,
		Candidates: cands,
		Preference: pref,
		TimeoutSec: timeoutSec,
	}
	start := time.Now()
	out, err := router.Select(ctx, in)
	latency := time.Since(start).Milliseconds()
	if err != nil {
		errClass := classifyDecisionError(err)
		decisionBreakerTrip(circuitKey, errClass, err.Error())
		return nil, err
	}
	decisionBreakerReset(circuitKey)
	out, err = applyPublicDecisionSelection(out, cands)
	if err != nil {
		_ = markRouteStrategyFailureDB(ctx, routing.Id, err.Error(), fmt.Sprintf("decision-%d", start.UnixNano()))
		return nil, err
	}
	_ = markRouteStrategySuccessDB(ctx, routing.Id, start)
	backend := decisionBackendLabel(ctx, userCred, routing)
	return buildPublicDecisionResult(out, routing, backend, pref, latency), nil
}

// applyPublicDecisionSelection enforces the decision API contract: the chosen
// model must be one of the candidates offered to the decision backend. The chat
// completions path already validates this and falls back; the public decisions
// API returns the choice directly, so reject an out-of-candidate selection
// instead of handing an unknown model to the caller. The choice is normalized
// to the candidate's canonical name (case-insensitive match).
func applyPublicDecisionSelection(out *DecisionResult, candidates []DecisionCandidate) (*DecisionResult, error) {
	if out == nil || strings.TrimSpace(out.Model) == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision returned empty choice")
	}
	chosen := strings.TrimSpace(out.Model)
	for i := range candidates {
		name := strings.TrimSpace(candidates[i].Name)
		if name == "" {
			continue
		}
		if strings.EqualFold(name, chosen) {
			out.Model = name
			return out, nil
		}
	}
	return nil, errors.Wrapf(httperrors.ErrInvalidStatus, "decision selected model %q outside candidates", chosen)
}

func resolvePublicDecisionRouting(routings []SAiRouting, headerRoutingId, bodyRoutingId, model string) (*SAiRouting, error) {
	for _, rid := range []string{strings.TrimSpace(headerRoutingId), strings.TrimSpace(bodyRoutingId)} {
		if rid == "" {
			continue
		}
		routing, err := pickRoutingById(routings, rid)
		if err != nil {
			return nil, err
		}
		if routing != nil {
			return routing, nil
		}
		return nil, errors.Wrapf(httperrors.ErrNotFound, "ai_routing %q not found for this virtual key", rid)
	}
	if strings.TrimSpace(model) != "" {
		routing, err := pickRoutingForRequest(routings, model)
		if err != nil {
			return nil, err
		}
		if routing != nil {
			return routing, nil
		}
	}
	return nil, nil
}

func loadRoutingDecisionCandidates(ctx context.Context, userCred mcclient.TokenCredential, routing *SAiRouting) ([]DecisionCandidate, error) {
	_ = userCred
	entries, err := fetchEnabledAiRoutingModels(routing.Id)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_routing has no ai_routing_models")
	}
	modelIds := make([]string, 0, len(entries))
	ptrs := make([]*SAiRoutingModel, 0, len(entries))
	for i := range entries {
		modelIds = append(modelIds, entries[i].AiModelId)
		ptrs = append(ptrs, &entries[i])
	}
	modelsById, err := fetchEnabledAiModelsByIds(modelIds)
	if err != nil {
		return nil, err
	}
	built := buildAiRoutingModelCandidates(routing, ptrs, modelsById)
	out := make([]DecisionCandidate, 0, len(built))
	for _, c := range built {
		dc := DecisionCandidate{Name: c.modelName, TargetID: c.targetID}
		if c.entry != nil {
			dc.TargetID = c.entry.Id
			dc.Priority = c.entry.Priority
		}
		if c.model != nil {
			dc.CostTier = c.model.CostTier
			if dc.CostTier == "" {
				dc.CostTier = api.DeriveModelCostTier(c.model.Pricing)
			}
			dc.CapabilityTier = c.model.CapabilityTier
		}
		out = append(out, dc)
	}
	return out, nil
}

func parsePublicDecisionRequest(raw []byte) (*parsedPublicDecisionRequest, error) {
	raw = bytesTrimSpace(raw)
	if len(raw) == 0 {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "empty request body")
	}
	var req PublicDecisionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "invalid JSON body")
	}
	out := &parsedPublicDecisionRequest{
		Model:      strings.TrimSpace(req.Model),
		RoutingId:  strings.TrimSpace(req.RoutingId),
		Preference: strings.TrimSpace(req.Preference),
		TimeoutSec: req.TimeoutSec,
	}

	if len(req.Messages) > 0 && string(req.Messages) != "null" {
		msg, err := jsonutils.Parse(req.Messages)
		if err != nil {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "invalid messages")
		}
		out.Messages = msg
	} else if len(req.State) > 0 && string(req.State) != "null" {
		st, err := jsonutils.Parse(req.State)
		if err != nil {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "invalid state")
		}
		// Compact state objects are passed through as messages so decision backends
		// still receive a structured payload via buildCompactDecisionState / Select.
		out.Messages = wrapPublicDecisionState(st)
	}

	cands, explicit, err := parsePublicDecisionCandidates(req.Candidates, req.Questions)
	if err != nil {
		return nil, err
	}
	out.Candidates = cands
	out.HasExplicitCandidates = explicit
	return out, nil
}

func wrapPublicDecisionState(state jsonutils.JSONObject) jsonutils.JSONObject {
	if state == nil {
		return nil
	}
	// If client already sent OpenAI-style messages array, use as-is.
	if _, ok := state.(*jsonutils.JSONArray); ok {
		return state
	}
	// Native decisions state is often a string or compact object. Represent it as a
	// single user message so existing compactDecisionState extraction still works.
	text := strings.TrimSpace(state.String())
	if text == "" {
		return nil
	}
	arr := jsonutils.NewArray()
	msg := jsonutils.NewDict()
	msg.Set("role", jsonutils.NewString("user"))
	msg.Set("content", jsonutils.NewString(text))
	arr.Add(msg)
	return arr
}

func parsePublicDecisionCandidates(candidatesRaw, questionsRaw json.RawMessage) ([]DecisionCandidate, bool, error) {
	if len(candidatesRaw) > 0 && string(candidatesRaw) != "null" {
		cands, err := parseCandidateList(candidatesRaw)
		if err != nil {
			return nil, false, err
		}
		return cands, true, nil
	}
	if len(questionsRaw) == 0 || string(questionsRaw) == "null" {
		return nil, false, nil
	}
	var questions map[string]struct {
		Type     string            `json:"type"`
		Criteria map[string]string `json:"criteria"`
	}
	if err := json.Unmarshal(questionsRaw, &questions); err != nil {
		return nil, false, errors.Wrap(httperrors.ErrInputParameter, "invalid questions")
	}
	route, ok := questions["route"]
	if !ok {
		route, ok = questions["next"]
	}
	if !ok {
		for _, v := range questions {
			route = v
			ok = true
			break
		}
	}
	if !ok || len(route.Criteria) == 0 {
		return nil, false, nil
	}
	out := make([]DecisionCandidate, 0, len(route.Criteria))
	for name := range route.Criteria {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, DecisionCandidate{Name: name})
	}
	if len(out) == 0 {
		return nil, false, nil
	}
	return out, true, nil
}

func parseCandidateList(raw json.RawMessage) ([]DecisionCandidate, error) {
	var asStrings []string
	if err := json.Unmarshal(raw, &asStrings); err == nil {
		out := make([]DecisionCandidate, 0, len(asStrings))
		for _, name := range asStrings {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			out = append(out, DecisionCandidate{Name: name})
		}
		if len(out) == 0 {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "candidates is empty")
		}
		return out, nil
	}
	var asObjs []struct {
		Name           string `json:"name"`
		Model          string `json:"model"`
		Priority       int    `json:"priority"`
		CostTier       string `json:"cost_tier"`
		CapabilityTier string `json:"capability_tier"`
	}
	if err := json.Unmarshal(raw, &asObjs); err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "invalid candidates")
	}
	out := make([]DecisionCandidate, 0, len(asObjs))
	for _, o := range asObjs {
		name := firstNonEmpty(o.Name, o.Model)
		if name == "" {
			continue
		}
		out = append(out, DecisionCandidate{
			Name:           name,
			Priority:       o.Priority,
			CostTier:       o.CostTier,
			CapabilityTier: o.CapabilityTier,
		})
	}
	if len(out) == 0 {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "candidates is empty")
	}
	return out, nil
}

func buildPublicDecisionResult(out *DecisionResult, routing *SAiRouting, backend, preference string, latencyMs int64) *PublicDecisionResult {
	probs := map[string]float64{}
	if out != nil {
		for k, v := range out.Scores {
			switch n := v.(type) {
			case float64:
				probs[k] = n
			case float32:
				probs[k] = float64(n)
			case int:
				probs[k] = float64(n)
			case json.Number:
				if f, err := n.Float64(); err == nil {
					probs[k] = f
				}
			}
		}
	}
	choice := ""
	var conf *float64
	decisionModel := ""
	reason := ""
	if out != nil {
		choice = strings.TrimSpace(out.Model)
		conf = out.Confidence
		decisionModel = strings.TrimSpace(out.DecisionModel)
		reason = strings.TrimSpace(out.Reason)
	}
	res := &PublicDecisionResult{
		Model: decisionModel,
		Answers: map[string]PublicDecisionAnswer{
			"route": {
				Type:          "choice",
				Choice:        choice,
				Confidence:    conf,
				Probabilities: probs,
			},
		},
	}
	if routing != nil {
		res.Routing = &PublicDecisionRoutingMeta{
			Id:         routing.Id,
			Name:       routing.Name,
			Backend:    backend,
			Preference: preference,
			Reason:     reason,
			LatencyMs:  latencyMs,
		}
	}
	return res
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

// PublicDecisionErrorPayload builds an OpenAI-ish error object for proxy clients.
func PublicDecisionErrorPayload(err error) map[string]interface{} {
	msg := "decision failed"
	if err != nil {
		msg = err.Error()
	}
	code := classifyDecisionError(err)
	if code == "" {
		code = "decision_failed"
	}
	return map[string]interface{}{
		"error": map[string]interface{}{
			"message": msg,
			"type":    code,
			"code":    code,
		},
	}
}

// PublicDecisionHTTPStatus maps decision errors to HTTP status codes.
func PublicDecisionHTTPStatus(err error) int {
	if err == nil {
		return 200
	}
	switch classifyDecisionError(err) {
	case "insufficient_quota", "rate_limited":
		return 429
	case "unauthorized":
		return 401
	case "forbidden":
		return 403
	case "timeout":
		return 504
	}
	cause := errors.Cause(err)
	switch cause {
	case httperrors.ErrInputParameter, httperrors.ErrBadRequest:
		return 400
	case httperrors.ErrNotFound:
		return 404
	case httperrors.ErrForbidden:
		return 403
	case httperrors.ErrResourceBusy:
		return 503
	case httperrors.ErrInvalidStatus:
		return 409
	}
	return 502
}
