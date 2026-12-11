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
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/httputils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// DecisionRouter selects one candidate model name for an ai_routing request.
type DecisionRouter interface {
	Select(ctx context.Context, in DecisionInput) (*DecisionResult, error)
}

// DecisionCandidate is one selectable upstream model with optional cost/capability labels.
type DecisionCandidate struct {
	Name           string
	Priority       int
	CostTier       string
	CapabilityTier string
}

// DecisionInput is the shared payload for every decision backend.
type DecisionInput struct {
	Model      string
	Messages   jsonutils.JSONObject
	Candidates []DecisionCandidate
	Preference string
	TimeoutSec int
}

// DecisionResult is the normalized selection output.
type DecisionResult struct {
	Model      string
	Scores     map[string]interface{}
	Confidence *float64
	Reason     string
	// DecisionModel is the router backend model key (systemone/chat), empty for HTTP.
	DecisionModel string
	// RequestBody / ResponseBody are the raw JSON sent to / returned by the decision backend.
	RequestBody  string
	ResponseBody string
}

const decisionBodyMaxBytes = 64 << 10

const (
	decisionLastUserMaxChars   = 1500
	decisionToolResultMaxChars = 240
	decisionRecentToolsMax     = 8
	decisionLargeApproxTokens  = 32_000
	decisionHugeApproxTokens   = 64_000
)

func truncateDecisionBody(s string) string {
	if len(s) <= decisionBodyMaxBytes {
		return s
	}
	return s[:decisionBodyMaxBytes] + "...(truncated)"
}

func attachDecisionIO(out *DecisionResult, decisionModel, reqBody, respBody string) *DecisionResult {
	if out == nil {
		out = &DecisionResult{}
	}
	out.DecisionModel = strings.TrimSpace(decisionModel)
	out.RequestBody = truncateDecisionBody(reqBody)
	out.ResponseBody = truncateDecisionBody(respBody)
	return out
}

// decisionSelectError carries a partial DecisionResult (usually RequestBody) with the failure.
type decisionSelectError struct {
	err    error
	result *DecisionResult
}

func (e *decisionSelectError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *decisionSelectError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func decisionSelectFail(result *DecisionResult, err error) (*DecisionResult, error) {
	if err == nil {
		return result, nil
	}
	return result, &decisionSelectError{err: err, result: result}
}

func decisionResultFromError(err error) *DecisionResult {
	var dse *decisionSelectError
	if stderrors.As(err, &dse) {
		return dse.result
	}
	return nil
}

// classifyDecisionError maps router backend failures to a stable short class for
// Langfuse / chatlog (e.g. insufficient_quota vs timeout).
func classifyDecisionError(err error) string {
	if err == nil {
		return ""
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "insufficient_quota"),
		strings.Contains(s, "quota exhausted"),
		strings.Contains(s, "free quota"),
		strings.Contains(s, "exceeded your current quota"):
		return "insufficient_quota"
	case strings.Contains(s, "rate limit"), strings.Contains(s, "status 429"):
		return "rate_limited"
	case strings.Contains(s, "deadline exceeded"), strings.Contains(s, "context canceled"), strings.Contains(s, "timeout"):
		return "timeout"
	case strings.Contains(s, "status 401"), strings.Contains(s, "unauthorized"), strings.Contains(s, "invalid api key"):
		return "unauthorized"
	case strings.Contains(s, "status 403"):
		return "forbidden"
	default:
		return "decision_failed"
	}
}

// Short cooldowns after sticky decision-backend failures so every auto request
// does not keep hammering a quota-exhausted / auth-broken router.
const (
	decisionCircuitQuotaCooldown = 60 * time.Second
	decisionCircuitRateCooldown  = 30 * time.Second
	decisionCircuitAuthCooldown   = 5 * time.Minute
	decisionCircuitTimeoutCooldown = 5 * time.Second
)

type decisionBreakerEntry struct {
	openUntil time.Time
	class     string
	message   string
}

var decisionBreakerStore = struct {
	mu sync.Mutex
	m  map[string]decisionBreakerEntry
}{m: map[string]decisionBreakerEntry{}}

func decisionCircuitKey(routing *SAiRouting) string {
	if routing == nil {
		return "default"
	}
	if id := strings.TrimSpace(routing.Id); id != "" {
		return id
	}
	parts := []string{
		strings.TrimSpace(routing.RouterBackend),
		strings.TrimSpace(routing.RouterAiProviderId),
		strings.TrimSpace(routing.RouterAiModelId),
		strings.TrimSpace(routing.RouterUrl),
	}
	key := strings.Join(parts, "|")
	if strings.Trim(key, "|") == "" {
		return "default"
	}
	return key
}

func decisionCircuitCooldown(class string) (time.Duration, bool) {
	switch class {
	case "insufficient_quota":
		return decisionCircuitQuotaCooldown, true
	case "rate_limited":
		return decisionCircuitRateCooldown, true
	case "unauthorized", "forbidden":
		return decisionCircuitAuthCooldown, true
	case "timeout":
		return decisionCircuitTimeoutCooldown, true
	default:
		return 0, false
	}
}

func decisionBreakerCheck(key string) (open bool, class, message string, remaining time.Duration) {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "default"
	}
	now := time.Now()
	decisionBreakerStore.mu.Lock()
	defer decisionBreakerStore.mu.Unlock()
	ent, ok := decisionBreakerStore.m[key]
	if !ok {
		return false, "", "", 0
	}
	if !ent.openUntil.After(now) {
		delete(decisionBreakerStore.m, key)
		return false, "", "", 0
	}
	return true, ent.class, ent.message, ent.openUntil.Sub(now)
}

func decisionBreakerTrip(key, class, message string) {
	cooldown, ok := decisionCircuitCooldown(class)
	if !ok || cooldown <= 0 {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = "default"
	}
	message = strings.TrimSpace(message)
	if len(message) > 512 {
		message = message[:512] + "...(truncated)"
	}
	decisionBreakerStore.mu.Lock()
	defer decisionBreakerStore.mu.Unlock()
	decisionBreakerStore.m[key] = decisionBreakerEntry{
		openUntil: time.Now().Add(cooldown),
		class:     class,
		message:   message,
	}
}

func decisionBreakerReset(key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "default"
	}
	decisionBreakerStore.mu.Lock()
	defer decisionBreakerStore.mu.Unlock()
	delete(decisionBreakerStore.m, key)
}

// decisionBreakerTripForTest sets an explicit open window (unit tests only).
func decisionBreakerTripForTest(key, class, message string, cooldown time.Duration) {
	key = strings.TrimSpace(key)
	if key == "" {
		key = "default"
	}
	decisionBreakerStore.mu.Lock()
	defer decisionBreakerStore.mu.Unlock()
	decisionBreakerStore.m[key] = decisionBreakerEntry{
		openUntil: time.Now().Add(cooldown),
		class:     class,
		message:   message,
	}
}

// compactDecisionState is a bounded harness-friendly summary for the decision model.
// Full transcript stays with the selected execution model only.
type compactDecisionState struct {
	MessageCount   int                    `json:"message_count"`
	ApproxChars    int                    `json:"approx_chars"`
	ApproxTokens   int                    `json:"approx_tokens"`
	SizeClass      string                 `json:"size_class"`
	RoleCounts     map[string]int         `json:"role_counts,omitempty"`
	LastUser       string                 `json:"last_user,omitempty"`
	RecentTools    []compactDecisionTool  `json:"recent_tools,omitempty"`
	HasToolCalls   bool                   `json:"has_tool_calls"`
	HasToolErrors  bool                   `json:"has_tool_errors"`
	PreferenceHint string                 `json:"preference_hint,omitempty"`
}

type compactDecisionTool struct {
	Name    string `json:"name,omitempty"`
	Role    string `json:"role,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

func buildCompactDecisionState(messages jsonutils.JSONObject, preference string) *compactDecisionState {
	out := &compactDecisionState{
		RoleCounts: map[string]int{},
		SizeClass:  "small",
	}
	if messages == nil {
		out.PreferenceHint = buildSizeAwarePreferenceHint(out.SizeClass, preference)
		return out
	}
	raw := strings.TrimSpace(messages.String())
	out.ApproxChars = len(raw)
	out.ApproxTokens = (len(raw) + 3) / 4
	out.SizeClass = classifyDecisionSize(out.ApproxTokens)

	arr, ok := messages.(*jsonutils.JSONArray)
	if !ok || arr == nil || arr.Length() == 0 {
		// Non-array messages: keep a short preview as last_user.
		out.LastUser = truncateRunes(raw, decisionLastUserMaxChars)
		out.PreferenceHint = buildSizeAwarePreferenceHint(out.SizeClass, preference)
		return out
	}
	out.MessageCount = arr.Length()
	tools := make([]compactDecisionTool, 0, decisionRecentToolsMax)
	for i := 0; i < arr.Length(); i++ {
		item, _ := arr.GetAt(i)
		if item == nil {
			continue
		}
		role, _ := item.GetString("role")
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "" {
			role = "unknown"
		}
		out.RoleCounts[role]++
		content := extractDecisionMessageText(item)
		if role == "user" && strings.TrimSpace(content) != "" {
			out.LastUser = truncateRunes(content, decisionLastUserMaxChars)
		}
		toolName := firstNonEmpty(
			jsonStringField(item, "name"),
			jsonStringField(item, "tool_name"),
		)
		if role == "tool" || role == "function" {
			out.HasToolCalls = true
			snippet := truncateRunes(content, decisionToolResultMaxChars)
			if looksLikeToolError(content) {
				out.HasToolErrors = true
			}
			tools = append(tools, compactDecisionTool{Name: toolName, Role: role, Snippet: snippet})
		}
		if toolCalls, err := item.Get("tool_calls"); err == nil && toolCalls != nil {
			out.HasToolCalls = true
			for _, name := range extractToolCallNames(toolCalls) {
				tools = append(tools, compactDecisionTool{Name: name, Role: "assistant_tool_call"})
			}
		}
	}
	if n := len(tools); n > decisionRecentToolsMax {
		tools = tools[n-decisionRecentToolsMax:]
	}
	out.RecentTools = tools
	out.PreferenceHint = buildSizeAwarePreferenceHint(out.SizeClass, preference)
	return out
}

func classifyDecisionSize(approxTokens int) string {
	switch {
	case approxTokens >= decisionHugeApproxTokens:
		return "huge"
	case approxTokens >= decisionLargeApproxTokens:
		return "large"
	case approxTokens >= 8_000:
		return "medium"
	default:
		return "small"
	}
}

func buildSizeAwarePreferenceHint(sizeClass, preference string) string {
	pref := strings.ToLower(strings.TrimSpace(preference))
	switch sizeClass {
	case "large", "huge":
		if pref == api.AiRoutingRouterPreferenceCost {
			return "Input is very large (agent/harness style). Prefer lower cost_tier when the latest user ask looks routine; escalate when it needs deep reasoning, multi-file design, or recovering from tool failures."
		}
		if pref == api.AiRoutingRouterPreferenceCapability {
			return "Input is very large (agent/harness style). Prefer higher capability_tier unless the latest ask is clearly trivial."
		}
		return "Input is very large (agent/harness style). Balance cost and capability; escalate on hard reasoning, design, or tool-error recovery."
	default:
		return ""
	}
}

func extractDecisionMessageText(msg jsonutils.JSONObject) string {
	if msg == nil {
		return ""
	}
	if s, err := msg.GetString("content"); err == nil {
		return strings.TrimSpace(s)
	}
	content, err := msg.Get("content")
	if err != nil || content == nil {
		return ""
	}
	if arr, ok := content.(*jsonutils.JSONArray); ok && arr != nil {
		parts := make([]string, 0, arr.Length())
		for i := 0; i < arr.Length(); i++ {
			p, _ := arr.GetAt(i)
			if p == nil {
				continue
			}
			if t, _ := p.GetString("text"); strings.TrimSpace(t) != "" {
				parts = append(parts, strings.TrimSpace(t))
				continue
			}
			if t, _ := p.GetString("content"); strings.TrimSpace(t) != "" {
				parts = append(parts, strings.TrimSpace(t))
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return strings.TrimSpace(content.String())
}

func extractToolCallNames(toolCalls jsonutils.JSONObject) []string {
	if toolCalls == nil {
		return nil
	}
	arr, ok := toolCalls.(*jsonutils.JSONArray)
	if !ok || arr == nil {
		return nil
	}
	names := make([]string, 0, arr.Length())
	for i := 0; i < arr.Length(); i++ {
		tc, _ := arr.GetAt(i)
		if tc == nil {
			continue
		}
		name := firstNonEmpty(
			jsonStringField(tc, "name"),
			jsonNestedString(tc, "function", "name"),
		)
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func jsonStringField(obj jsonutils.JSONObject, key string) string {
	if obj == nil {
		return ""
	}
	s, _ := obj.GetString(key)
	return strings.TrimSpace(s)
}

func jsonNestedString(obj jsonutils.JSONObject, key, nested string) string {
	if obj == nil {
		return ""
	}
	child, err := obj.Get(key)
	if err != nil || child == nil {
		return ""
	}
	return jsonStringField(child, nested)
}

func looksLikeToolError(content string) bool {
	s := strings.ToLower(content)
	for _, needle := range []string{"error", "failed", "traceback", "exception", "panic:", "errno"} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, max int) string {
	if max <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "...(truncated)"
}

func compactDecisionStateJSON(state *compactDecisionState) jsonutils.JSONObject {
	if state == nil {
		state = &compactDecisionState{SizeClass: "small"}
	}
	return jsonutils.Marshal(state)
}

type decisionBoundProvider struct {
	BaseURL string
	APIKey  string
	Model   string
}

func normalizeAiRoutingRouterBackend(backend, routerUrl, routerAiModelKey string) (string, error) {
	backend = strings.ToLower(strings.TrimSpace(backend))
	switch backend {
	case api.AiRoutingRouterBackendSystemOne, api.AiRoutingRouterBackendDecisions, api.AiRoutingRouterBackendChat, api.AiRoutingRouterBackendHTTP:
		return backend, nil
	case "":
		url := strings.ToLower(strings.TrimSpace(routerUrl))
		if strings.Contains(url, "/decisions") {
			return api.AiRoutingRouterBackendDecisions, nil
		}
		if strings.TrimSpace(routerUrl) != "" {
			return api.AiRoutingRouterBackendHTTP, nil
		}
		key := strings.ToLower(strings.TrimSpace(routerAiModelKey))
		if key == "decision-model" || key == "decision-model-preview" || strings.Contains(key, "decision") {
			return api.AiRoutingRouterBackendSystemOne, nil
		}
		return api.AiRoutingRouterBackendChat, nil
	default:
		return "", errors.Wrapf(httperrors.ErrInputParameter, "unsupported router_backend %q", backend)
	}
}

func newDecisionRouterForRouting(ctx context.Context, userCred mcclient.TokenCredential, routing *SAiRouting) (DecisionRouter, error) {
	if routing == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "nil ai_routing")
	}
	backendHint, _ := normalizeAiRoutingRouterBackend(routing.RouterBackend, routing.RouterUrl, "")
	allowEmptyKey := backendHint == api.AiRoutingRouterBackendDecisions
	bound, err := resolveDecisionBoundProvider(ctx, userCred, routing, allowEmptyKey)
	if err != nil {
		return nil, err
	}
	modelKey := ""
	if bound != nil {
		modelKey = bound.Model
	}
	backend, err := normalizeAiRoutingRouterBackend(routing.RouterBackend, routing.RouterUrl, modelKey)
	if err != nil {
		return nil, err
	}
	switch backend {
	case api.AiRoutingRouterBackendHTTP:
		return &httpDecisionRouter{
			routerURL:  routing.RouterUrl,
			routePath:  routing.RouterRoutePath,
			timeoutSec: routing.RouterTimeoutSeconds,
		}, nil
	case api.AiRoutingRouterBackendSystemOne:
		if bound == nil {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "router_ai_provider_id and router_ai_model_id are required for systemone backend")
		}
		return &systemOneDecisionRouter{bound: *bound, timeoutSec: routing.RouterTimeoutSeconds}, nil
	case api.AiRoutingRouterBackendDecisions:
		endpoint := strings.TrimSpace(routing.RouterUrl)
		label := "decisions"
		apiKey := ""
		if bound != nil {
			if endpoint == "" {
				endpoint = decisionsURL(bound.BaseURL)
			}
			apiKey = bound.APIKey
			if strings.TrimSpace(bound.Model) != "" {
				label = bound.Model
			}
		}
		if endpoint == "" {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "router_url or router_ai_provider_id+router_ai_model_id are required for decisions backend")
		}
		if u, err := url.Parse(endpoint); err != nil || u.Scheme == "" || u.Host == "" {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "decisions router endpoint must be an absolute URL")
		}
		return &decisionsDecisionRouter{
			endpoint:   endpoint,
			apiKey:     apiKey,
			label:      label,
			timeoutSec: routing.RouterTimeoutSeconds,
		}, nil
	case api.AiRoutingRouterBackendChat:
		if bound == nil {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "router_ai_provider_id and router_ai_model_id are required for chat backend")
		}
		return &chatDecisionRouter{bound: *bound, timeoutSec: routing.RouterTimeoutSeconds}, nil
	default:
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "unsupported router_backend %q", backend)
	}
}

func resolveDecisionBoundProvider(ctx context.Context, userCred mcclient.TokenCredential, routing *SAiRouting, allowEmptyKey bool) (*decisionBoundProvider, error) {
	if routing == nil {
		return nil, nil
	}
	providerId := strings.TrimSpace(routing.RouterAiProviderId)
	modelId := strings.TrimSpace(routing.RouterAiModelId)
	if providerId == "" && modelId == "" {
		return nil, nil
	}
	if providerId == "" || modelId == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "router_ai_provider_id and router_ai_model_id must be set together")
	}
	provId, mdlId, err := resolveAiRoutingModelRefs(ctx, userCred, providerId, modelId)
	if err != nil {
		return nil, errors.Wrap(err, "resolve decision ai_provider/ai_model")
	}
	pObj, err := AiProviderManager.FetchById(provId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch decision ai_provider")
	}
	prov := pObj.(*SAiProvider)
	if prov.Config == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision ai_provider.config is empty")
	}
	baseURL := prov.Config.EffectiveBaseURL(prov.ProviderKey)
	if baseURL == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision ai_provider.config must include base_url")
	}
	mObj, err := AiModelManager.FetchById(mdlId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch decision ai_model")
	}
	mdl := mObj.(*SAiModel)
	modelKey := strings.TrimSpace(mdl.ModelKey)
	if modelKey == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision ai_model.model_key is empty")
	}
	keyRes, err := resolveUpstreamAPIKey(prov, modelKey)
	if err != nil {
		return nil, errors.Wrap(err, "resolve decision ai_key")
	}
	secret := ""
	if keyRes != nil {
		secret = strings.TrimSpace(keyRes.Secret)
	}
	if secret == "" && !allowEmptyKey {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "add an enabled ai_key with secret for the decision provider")
	}
	return &decisionBoundProvider{
		BaseURL: baseURL,
		APIKey:  secret,
		Model:   modelKey,
	}, nil
}

func decisionTimeout(timeoutSec int) time.Duration {
	if timeoutSec <= 0 {
		timeoutSec = api.AiRoutingRouterDefaultTimeoutSeconds
	}
	return time.Duration(timeoutSec) * time.Second
}

func decisionHTTPClient(timeout time.Duration) *http.Client {
	return httputils.GetTimeoutClient(timeout)
}

type httpDecisionRouter struct {
	routerURL  string
	routePath  string
	timeoutSec int
}

func (r *httpDecisionRouter) Select(ctx context.Context, in DecisionInput) (*DecisionResult, error) {
	endpoint, err := aiRoutingRouterEndpoint(r.routerURL, r.routePath)
	if err != nil {
		return nil, err
	}
	pref := firstNonEmpty(in.Preference, api.AiRoutingRouterPreferenceBalanced)
	state := buildCompactDecisionState(in.Messages, pref)
	payload := jsonutils.NewDict()
	if strings.TrimSpace(in.Model) != "" {
		payload.Set("model", jsonutils.NewString(in.Model))
	}
	payload.Set("state", compactDecisionStateJSON(state))
	payload.Set("candidates", jsonutils.Marshal(decisionCandidateNames(in.Candidates)))
	payload.Set("preference", jsonutils.NewString(pref))
	payload.Set("candidate_meta", jsonutils.Marshal(in.Candidates))
	reqBody := payload.String()

	timeout := decisionTimeout(in.TimeoutSec)
	if r.timeoutSec > 0 {
		timeout = decisionTimeout(r.timeoutSec)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader([]byte(reqBody)))
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, "http-router", reqBody, ""), errors.Wrap(err, "new router request"))
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := decisionHTTPClient(timeout).Do(req)
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, "http-router", reqBody, ""), errors.Wrap(err, "call ai routing router"))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decisionSelectFail(
			attachDecisionIO(nil, "http-router", reqBody, string(data)),
			errors.Errorf("router status %d: %s", resp.StatusCode, strings.TrimSpace(string(data))),
		)
	}
	var out struct {
		Model         string                 `json:"model"`
		SelectedModel string                 `json:"selected_model"`
		Scores        map[string]interface{} `json:"scores"`
		Confidence    *float64               `json:"confidence"`
		Reason        string                 `json:"reason"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return decisionSelectFail(
			attachDecisionIO(nil, "http-router", reqBody, string(data)),
			errors.Wrap(err, "decode router response"),
		)
	}
	model := strings.TrimSpace(out.Model)
	if model == "" {
		model = strings.TrimSpace(out.SelectedModel)
	}
	if model == "" {
		return decisionSelectFail(
			attachDecisionIO(nil, "http-router", reqBody, string(data)),
			errors.Wrap(httperrors.ErrInvalidStatus, "router response missing model"),
		)
	}
	return attachDecisionIO(&DecisionResult{
		Model:      model,
		Scores:     out.Scores,
		Confidence: out.Confidence,
		Reason:     out.Reason,
	}, "http-router", reqBody, string(data)), nil
}

type systemOneDecisionRouter struct {
	bound      decisionBoundProvider
	timeoutSec int
}

func systemOneURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/systemone") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/systemone"
	}
	return base + "/v1/systemone"
}

func decisionsURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/decisions") {
		return base
	}
	if strings.HasSuffix(base, "/v1") {
		return base + "/decisions"
	}
	return base + "/v1/decisions"
}

func decisionCandidateNames(cands []DecisionCandidate) []string {
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		out = append(out, name)
	}
	return out
}

func fillDecisionCandidateTiers(cands []DecisionCandidate) {
	n := len(cands)
	if n == 0 {
		return
	}
	idxs := make([]int, n)
	for i := range idxs {
		idxs[i] = i
	}
	// Lower Priority number = preferred fallback; use as relative rank when tiers are unset.
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if cands[idxs[j]].Priority < cands[idxs[i]].Priority {
				idxs[i], idxs[j] = idxs[j], idxs[i]
			}
		}
	}
	for rank, idx := range idxs {
		cost := strings.TrimSpace(cands[idx].CostTier)
		cap := strings.TrimSpace(cands[idx].CapabilityTier)
		if cost == "" || cap == "" {
			inferredCost, inferredCap := inferRouterTiersByRank(rank, n)
			if cost == "" {
				cost = inferredCost
			}
			if cap == "" {
				cap = inferredCap
			}
		}
		cands[idx].CostTier = cost
		cands[idx].CapabilityTier = cap
	}
}

func inferRouterTiersByRank(rank, n int) (costTier, capabilityTier string) {
	if n <= 1 {
		return api.AiRoutingRouterTierMedium, api.AiRoutingRouterTierMedium
	}
	// rank 0 (highest priority): cheaper + stronger defaults; last: expensive + weaker.
	switch {
	case rank == 0:
		return api.AiRoutingRouterTierLow, api.AiRoutingRouterTierHigh
	case rank == n-1:
		return api.AiRoutingRouterTierHigh, api.AiRoutingRouterTierLow
	default:
		return api.AiRoutingRouterTierMedium, api.AiRoutingRouterTierMedium
	}
}

func buildRouterPreferenceInstructions(preference string) string {
	switch strings.ToLower(strings.TrimSpace(preference)) {
	case api.AiRoutingRouterPreferenceCost:
		return "Prefer lower cost_tier when the request can be handled adequately. Only choose higher cost_tier / higher capability_tier when the task clearly needs stronger reasoning, coding, or quality."
	case api.AiRoutingRouterPreferenceCapability:
		return "Prefer higher capability_tier for best quality. Cost is secondary; escalate to the strongest suitable candidate when unsure."
	default:
		return "Balance quality and cost. Prefer adequate capability_tier without overspending; choose higher capability only when the request is complex."
	}
}

func buildSystemOneCriteria(candidates []DecisionCandidate) map[string]string {
	out := make(map[string]string, len(candidates))
	for _, c := range candidates {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		out[name] = fmt.Sprintf(
			"candidate model %s; cost_tier=%s; capability_tier=%s",
			name,
			firstNonEmpty(c.CostTier, api.AiRoutingRouterTierMedium),
			firstNonEmpty(c.CapabilityTier, api.AiRoutingRouterTierMedium),
		)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func parseSystemOneDecision(body []byte) (*DecisionResult, error) {
	return parseChoiceDecision(body, "systemone")
}

func parseChoiceDecision(body []byte, reason string) (*DecisionResult, error) {
	var out struct {
		Answers map[string]struct {
			Type          string             `json:"type"`
			Choice        string             `json:"choice"`
			Decision      string             `json:"decision"`
			Confidence    *float64           `json:"confidence"`
			Probabilities map[string]float64 `json:"probabilities"`
		} `json:"answers"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, errors.Wrap(err, "decode choice decision response")
	}
	if len(out.Answers) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision response missing answers")
	}
	ans, ok := out.Answers["route"]
	if !ok {
		ans, ok = out.Answers["next"]
	}
	if !ok {
		for _, v := range out.Answers {
			ans = v
			ok = true
			break
		}
	}
	if !ok {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision response missing choice answer")
	}
	choice := firstNonEmpty(ans.Choice, ans.Decision)
	if choice == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision response missing choice")
	}
	scores := make(map[string]interface{}, len(ans.Probabilities))
	for k, v := range ans.Probabilities {
		scores[k] = v
	}
	return &DecisionResult{
		Model:      choice,
		Scores:     scores,
		Confidence: ans.Confidence,
		Reason:     firstNonEmpty(reason, "choice"),
	}, nil
}

func buildChoiceDecisionPayload(in DecisionInput, includeModel string) (map[string]interface{}, error) {
	cands := append([]DecisionCandidate(nil), in.Candidates...)
	fillDecisionCandidateTiers(cands)
	criteria := buildSystemOneCriteria(cands)
	if len(criteria) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "decision has no candidate models")
	}
	pref := firstNonEmpty(in.Preference, api.AiRoutingRouterPreferenceBalanced)
	compact := buildCompactDecisionState(in.Messages, pref)
	var state interface{} = compact
	if in.Messages == nil && strings.TrimSpace(in.Model) != "" {
		state = in.Model
	}
	instructions := fmt.Sprintf(
		"Select exactly one candidate model. Preference=%s. %s",
		pref,
		buildRouterPreferenceInstructions(pref),
	)
	if hint := strings.TrimSpace(compact.PreferenceHint); hint != "" {
		instructions += " " + hint
	}
	if compact.HasToolErrors {
		instructions += " Recent tool results look like failures; prefer higher capability_tier when recovering."
	}
	payload := map[string]interface{}{
		"state": state,
		"questions": map[string]interface{}{
			"route": map[string]interface{}{
				"type":         "choice",
				"instructions": instructions,
				"criteria":     criteria,
			},
		},
	}
	if strings.TrimSpace(includeModel) != "" {
		payload["model"] = strings.TrimSpace(includeModel)
	}
	return payload, nil
}

func (r *systemOneDecisionRouter) Select(ctx context.Context, in DecisionInput) (*DecisionResult, error) {
	payload, err := buildChoiceDecisionPayload(in, r.bound.Model)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.Wrap(err, "marshal systemone request")
	}
	reqBody := string(body)
	timeout := decisionTimeout(in.TimeoutSec)
	if r.timeoutSec > 0 {
		timeout = decisionTimeout(r.timeoutSec)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	endpoint := systemOneURL(r.bound.BaseURL)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, ""), errors.Wrap(err, "new systemone request"))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.bound.APIKey)
	resp, err := decisionHTTPClient(timeout).Do(req)
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, ""), errors.Wrap(err, "call systemone decision model"))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decisionSelectFail(
			attachDecisionIO(nil, r.bound.Model, reqBody, string(data)),
			errors.Errorf("systemone status %d: %s", resp.StatusCode, strings.TrimSpace(string(data))),
		)
	}
	out, err := parseChoiceDecision(data, "systemone")
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, string(data)), err)
	}
	return attachDecisionIO(out, r.bound.Model, reqBody, string(data)), nil
}

type decisionsDecisionRouter struct {
	endpoint   string
	apiKey     string
	label      string
	timeoutSec int
}

func (r *decisionsDecisionRouter) Select(ctx context.Context, in DecisionInput) (*DecisionResult, error) {
	payload, err := buildChoiceDecisionPayload(in, "")
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.Wrap(err, "marshal decisions request")
	}
	reqBody := string(body)
	label := firstNonEmpty(r.label, "decisions")
	timeout := decisionTimeout(in.TimeoutSec)
	if r.timeoutSec > 0 {
		timeout = decisionTimeout(r.timeoutSec)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, r.endpoint, bytes.NewReader(body))
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, label, reqBody, ""), errors.Wrap(err, "new decisions request"))
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(r.apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+r.apiKey)
	}
	resp, err := decisionHTTPClient(timeout).Do(req)
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, label, reqBody, ""), errors.Wrap(err, "call decisions endpoint"))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decisionSelectFail(
			attachDecisionIO(nil, label, reqBody, string(data)),
			errors.Errorf("decisions status %d: %s", resp.StatusCode, strings.TrimSpace(string(data))),
		)
	}
	out, err := parseChoiceDecision(data, "decisions")
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, label, reqBody, string(data)), err)
	}
	// Prefer upstream reported model name for Langfuse when present.
	var meta struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(data, &meta)
	decisionModel := firstNonEmpty(meta.Model, label)
	return attachDecisionIO(out, decisionModel, reqBody, string(data)), nil
}

type chatDecisionRouter struct {
	bound      decisionBoundProvider
	timeoutSec int
}

func buildChatDecisionPrompt(candidates []DecisionCandidate, preference string, messages jsonutils.JSONObject) string {
	cands := append([]DecisionCandidate(nil), candidates...)
	fillDecisionCandidateTiers(cands)
	pref := firstNonEmpty(preference, api.AiRoutingRouterPreferenceBalanced)
	compact := buildCompactDecisionState(messages, pref)
	var b strings.Builder
	b.WriteString("You are a model router. Choose exactly one candidate for the user request.\n")
	b.WriteString("Preference=")
	b.WriteString(pref)
	b.WriteString(". ")
	b.WriteString(buildRouterPreferenceInstructions(pref))
	if hint := strings.TrimSpace(compact.PreferenceHint); hint != "" {
		b.WriteByte(' ')
		b.WriteString(hint)
	}
	if compact.HasToolErrors {
		b.WriteString(" Recent tool results look like failures; prefer higher capability_tier when recovering.")
	}
	b.WriteByte('\n')
	b.WriteString("Candidates:\n")
	for _, c := range cands {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		b.WriteString("- ")
		b.WriteString(name)
		b.WriteString(" (cost_tier=")
		b.WriteString(firstNonEmpty(c.CostTier, api.AiRoutingRouterTierMedium))
		b.WriteString(", capability_tier=")
		b.WriteString(firstNonEmpty(c.CapabilityTier, api.AiRoutingRouterTierMedium))
		b.WriteString(")\n")
	}
	b.WriteString("\nReturn ONLY JSON: {\"model\":\"<one candidate>\",\"confidence\":0.0,\"reason\":\"short reason\"}\n")
	b.WriteString("\nCompact request state (full transcript is NOT included):\n")
	b.WriteString(compactDecisionStateJSON(compact).String())
	return b.String()
}

func parseChatDecisionContent(content string) (*DecisionResult, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "chat decision response empty")
	}
	// Strip optional markdown fences.
	if strings.HasPrefix(content, "```") {
		content = strings.TrimPrefix(content, "```json")
		content = strings.TrimPrefix(content, "```")
		content = strings.TrimSuffix(content, "```")
		content = strings.TrimSpace(content)
	}
	var out struct {
		Model      string   `json:"model"`
		Confidence *float64 `json:"confidence"`
		Reason     string   `json:"reason"`
	}
	if err := json.Unmarshal([]byte(content), &out); err != nil {
		return nil, errors.Wrap(err, "decode chat decision JSON")
	}
	model := strings.TrimSpace(out.Model)
	if model == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "chat decision response missing model")
	}
	return &DecisionResult{
		Model:      model,
		Confidence: out.Confidence,
		Reason:     out.Reason,
	}, nil
}

func (r *chatDecisionRouter) Select(ctx context.Context, in DecisionInput) (*DecisionResult, error) {
	if len(decisionCandidateNames(in.Candidates)) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "chat decision has no candidate models")
	}
	payload := jsonutils.NewDict()
	payload.Set("model", jsonutils.NewString(r.bound.Model))
	payload.Set("temperature", jsonutils.NewFloat(0))
	msgs := jsonutils.NewArray()
	msgs.Add(jsonutils.Marshal(map[string]string{
		"role":    "system",
		"content": "You are a model router. Reply with JSON only.",
	}))
	msgs.Add(jsonutils.Marshal(map[string]string{
		"role":    "user",
		"content": buildChatDecisionPrompt(in.Candidates, in.Preference, in.Messages),
	}))
	payload.Set("messages", msgs)
	reqBody := payload.String()

	timeout := decisionTimeout(in.TimeoutSec)
	if r.timeoutSec > 0 {
		timeout = decisionTimeout(r.timeoutSec)
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	endpoint := upstream.ChatCompletionsURL(r.bound.BaseURL)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader([]byte(reqBody)))
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, ""), errors.Wrap(err, "new chat decision request"))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.bound.APIKey)
	resp, err := decisionHTTPClient(timeout).Do(req)
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, ""), errors.Wrap(err, "call chat decision model"))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return decisionSelectFail(
			attachDecisionIO(nil, r.bound.Model, reqBody, string(data)),
			errors.Errorf("chat decision status %d: %s", resp.StatusCode, strings.TrimSpace(string(data))),
		)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return decisionSelectFail(
			attachDecisionIO(nil, r.bound.Model, reqBody, string(data)),
			errors.Wrap(err, "decode chat decision response"),
		)
	}
	if len(out.Choices) == 0 {
		return decisionSelectFail(
			attachDecisionIO(nil, r.bound.Model, reqBody, string(data)),
			errors.Wrap(httperrors.ErrInvalidStatus, "chat decision response has no choices"),
		)
	}
	parsed, err := parseChatDecisionContent(out.Choices[0].Message.Content)
	if err != nil {
		return decisionSelectFail(attachDecisionIO(nil, r.bound.Model, reqBody, string(data)), err)
	}
	return attachDecisionIO(parsed, r.bound.Model, reqBody, string(data)), nil
}

func aiRoutingRouterEndpoint(routerUrl, routePath string) (string, error) {
	routerUrl = strings.TrimSpace(routerUrl)
	if routerUrl == "" {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "router_url is required when router is enabled")
	}
	u, err := url.Parse(routerUrl)
	if err != nil {
		return "", errors.Wrap(err, "parse router_url")
	}
	if u.Scheme == "" || u.Host == "" {
		return "", errors.Wrap(httperrors.ErrInputParameter, "router_url must be absolute")
	}
	routePath = strings.TrimSpace(routePath)
	if routePath == "" {
		routePath = api.AiRoutingRouterDefaultRoutePath
	}
	if !strings.HasPrefix(routePath, "/") {
		routePath = "/" + routePath
	}
	basePath := strings.TrimRight(u.Path, "/")
	cleanRoutePath := strings.TrimRight(routePath, "/")
	if basePath == cleanRoutePath {
		return u.String(), nil
	}
	u.Path = basePath + routePath
	return u.String(), nil
}
