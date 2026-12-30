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

package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/appctx"
	"yunion.io/x/pkg/util/printutils"
	"yunion.io/x/pkg/util/rbacscope"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	common_policy "yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
)

const (
	maxRequestRecordQueryRange = 366 * 24 * time.Hour
	defaultRequestRecordRange  = 24 * time.Hour
)

type aiRequestRecordScopedManager struct{}

func (m aiRequestRecordScopedManager) KeywordPlural() string {
	return "ai_request_records"
}

func (m aiRequestRecordScopedManager) ResourceScope() rbacscope.TRbacScope {
	return rbacscope.ScopeProject
}

func (m aiRequestRecordScopedManager) FetchOwnerId(ctx context.Context, data jsonutils.JSONObject) (mcclient.IIdentityProvider, error) {
	return db.FetchProjectInfo(ctx, data)
}

func resolveRequestRecordAccess(ctx context.Context, w http.ResponseWriter, query jsonutils.JSONObject, action string) (mcclient.IIdentityProvider, rbacscope.TRbacScope, bool) {
	userCred := auth.FetchUserCredential(ctx, common_policy.FilterPolicyCredential)
	if query == nil {
		query = jsonutils.NewDict()
	}
	ownerId, scope, err, _ := db.FetchCheckQueryOwnerScope(ctx, userCred, query, aiRequestRecordScopedManager{}, action, true)
	if err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewGeneralError(err))
		return nil, rbacscope.ScopeNone, false
	}
	return ownerId, scope, true
}

func queryStringValue(query jsonutils.JSONObject, keys ...string) string {
	if query == nil {
		return ""
	}
	for _, key := range keys {
		if value, err := query.GetString(key); err == nil {
			if v := strings.TrimSpace(value); v != "" {
				return v
			}
		}
	}
	return ""
}

func queryBoolPtr(query jsonutils.JSONObject, keys ...string) (*bool, error) {
	if query == nil {
		return nil, nil
	}
	for _, key := range keys {
		raw, err := query.Get(key)
		if err != nil || raw == nil {
			continue
		}
		if b, err := raw.Bool(); err == nil {
			return &b, nil
		}
		rawText := raw.String()
		if str, err := raw.GetString(); err == nil {
			rawText = str
		}
		s := strings.ToLower(strings.Trim(strings.TrimSpace(rawText), `"`))
		switch s {
		case "true", "1", "yes":
			v := true
			return &v, nil
		case "false", "0", "no":
			v := false
			return &v, nil
		case "", "null":
			continue
		default:
			return nil, fmt.Errorf("invalid boolean for %s: %q", key, s)
		}
	}
	return nil, nil
}

func parseRequestRecordTime(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, value); err == nil {
			return ts.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q, expected RFC3339", value)
}

func buildRequestRecordQuery(
	query jsonutils.JSONObject,
	owner mcclient.IIdentityProvider,
	scope rbacscope.TRbacScope,
	forceRequestID string,
	includePayload bool,
) (requestlog.Query, int, int, error) {
	now := time.Now().UTC()
	start, err := parseRequestRecordTime(queryStringValue(query, "since", "start", "started_at_ge"))
	if err != nil {
		return requestlog.Query{}, 0, 0, err
	}
	end, err := parseRequestRecordTime(queryStringValue(query, "until", "end", "started_at_le"))
	if err != nil {
		return requestlog.Query{}, 0, 0, err
	}
	if end.IsZero() {
		end = now
	}
	if start.IsZero() {
		start = end.Add(-defaultRequestRecordRange)
	}
	if end.Before(start) {
		return requestlog.Query{}, 0, 0, fmt.Errorf("until must be after since")
	}
	if end.Sub(start) > maxRequestRecordQueryRange {
		return requestlog.Query{}, 0, 0, fmt.Errorf("time range exceeds maximum %s", maxRequestRecordQueryRange)
	}

	limit := 50
	if v, err := query.Int("limit"); err == nil && v > 0 {
		limit = int(v)
	} else if v, err := query.Int("page_size"); err == nil && v > 0 {
		limit = int(v)
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := 0
	if v, err := query.Int("offset"); err == nil && v >= 0 {
		offset = int(v)
	} else if v, err := query.Int("page"); err == nil && v > 1 {
		offset = (int(v) - 1) * limit
	}

	isTest, err := queryBoolPtr(query, "is_test")
	if err != nil {
		return requestlog.Query{}, 0, 0, err
	}
	hasFallback, err := queryBoolPtr(query, "has_fallback")
	if err != nil {
		return requestlog.Query{}, 0, 0, err
	}

	q := requestlog.Query{
		Start:             start,
		End:               end,
		AllInstances:      true,
		RequestID:         queryStringValue(query, "request_id"),
		ClientRequestID:   queryStringValue(query, "client_request_id"),
		TraceID:           queryStringValue(query, "trace_id"),
		UpstreamRequestID: queryStringValue(query, "upstream_request_id"),
		RouteID:           queryStringValue(query, "route_id"),
		TargetID:          queryStringValue(query, "target_id"),
		AttemptTargetID:   queryStringValue(query, "attempt_target_id"),
		ModelID:           queryStringValue(query, "model_id"),
		ProviderID:        queryStringValue(query, "provider_id"),
		CredentialID:      queryStringValue(query, "credential_id", "auth_index"),
		APIKeyID:          queryStringValue(query, "api_key_id", "api_key"),
		Model:             queryStringValue(query, "model", "model_key"),
		Provider:          queryStringValue(query, "provider", "provider_key"),
		Source:            queryStringValue(query, "source", "endpoint", "path"),
		ProjectID:         queryStringValue(query, "project_id", "project"),
		DomainID:          queryStringValue(query, "domain_id", "domain"),
		Status:            queryStringValue(query, "status"),
		Result:            queryStringValue(query, "result"),
		ErrorCode:         queryStringValue(query, "error_code"),
		IsTest:            isTest,
		HasFallback:       hasFallback,
		Limit:             limit,
		Offset:            offset,
		IncludePayload:    includePayload,
		OrderDesc:         true,
	}
	if forceRequestID != "" {
		q.RequestID = forceRequestID
	}
	applyRequestRecordOwner(&q, owner, scope)
	return q, limit, offset, nil
}

func applyRequestRecordOwner(q *requestlog.Query, owner mcclient.IIdentityProvider, scope rbacscope.TRbacScope) {
	if q == nil || owner == nil {
		return
	}
	switch scope {
	case rbacscope.ScopeProject:
		if pid := strings.TrimSpace(owner.GetProjectId()); pid != "" {
			q.ProjectID = pid
		}
	case rbacscope.ScopeDomain:
		if did := strings.TrimSpace(owner.GetProjectDomainId()); did != "" {
			q.DomainID = did
		}
	}
}

func resolveRequestRouteNames(records []chatlog.Record) map[string]string {
	ids := make([]string, 0, len(records))
	for i := range records {
		if strings.TrimSpace(records[i].RouteId) == "" || strings.TrimSpace(records[i].RouteName) != "" {
			continue
		}
		ids = appendUsageNameId(ids, records[i].RouteId)
	}
	return fetchUsageNameMapIncludingDeleted(models.AiRoutingManager, ids, "ai_routing")
}

func protocolForRequestPath(path string) string {
	if strings.Contains(path, "/anthropic/") {
		return "anthropic"
	}
	if strings.Contains(path, "/gemini/") {
		return "gemini"
	}
	return "openai"
}

func requestRecordUncachedInput(rec *chatlog.Record) int {
	uncached, _ := normalizedInputTokens(rec)
	return uncached
}

func requestRecordAttemptsJSON(rec *chatlog.Record, status string) string {
	if rec != nil && len(rec.Attempts) > 0 {
		if data, err := json.Marshal(rec.Attempts); err == nil {
			return string(data)
		}
	}
	if rec == nil {
		return "[]"
	}
	synthOutcome := status
	if synthOutcome == requestlog.StatusDegraded {
		synthOutcome = "success"
	}
	attempts := []chatlog.AttemptRecord{{
		Seq:                1,
		Stage:              "business",
		Outcome:            synthOutcome,
		TargetId:           rec.TargetId,
		ModelId:            rec.AiModelId,
		ModelKey:           rec.ModelFinal,
		ProviderId:         rec.AiProviderId,
		ProviderKey:        rec.Provider,
		CredentialId:       rec.AiKey,
		CredentialName:     rec.AiKeyName,
		CredentialPriority: rec.AiKeyPriority,
		CredentialWeight:   rec.AiKeyWeight,
		HttpStatus:         rec.StatusCode,
		ErrorCode:          rec.ErrorCode,
		ErrorClass:         rec.ErrorClass,
		ErrorMessage:       rec.ErrorMessage,
		FallbackReason:     rec.FallbackReason,
		LatencyMs:          rec.LatencyMs,
		InputTokens:        rec.PromptTokens,
		OutputTokens:       rec.CompletionTokens,
		CacheRead:          rec.CacheReadTokens,
		CacheWrite:         rec.CacheCreationTokens,
		Reasoning:          rec.ReasoningTokens,
	}}
	data, err := json.Marshal(attempts)
	if err != nil {
		return "[]"
	}
	return string(data)
}

func requestRecordDecisionJSON(rec *chatlog.Record) string {
	if rec == nil {
		return "{}"
	}
	decision := map[string]interface{}{
		"model":          rec.DecisionModel,
		"method":         rec.RoutingMethod,
		"reason":         rec.RoutingReason,
		"latency_ms":     rec.RoutingLatencyMs,
		"error":          rec.RoutingError,
		"selected_model": rec.RoutingSelectedModel,
		"candidates":     rec.RoutingCandidates,
		"confidence":     rec.RoutingConfidence,
	}
	data, err := json.Marshal(decision)
	if err != nil {
		return "{}"
	}
	return string(data)
}

func flattenRequestRecord(
	rec *chatlog.Record,
	names usageNames,
	routeNames map[string]string,
	includePayload bool,
) map[string]interface{} {
	enriched := *rec
	enriched.EnrichDerived()
	status := enriched.Status()
	apiKeyName := firstNonEmptyStr(
		enriched.ApiKeyName,
		names.VirtualKeys[enriched.VirtualKey],
		enriched.VirtualKey,
	)
	credentialName := firstNonEmptyStr(
		enriched.AiKeyName,
		names.AiKeys[enriched.AiKey],
		enriched.AiKey,
	)
	routeName := firstNonEmptyStr(
		enriched.RouteName,
		routeNames[enriched.RouteId],
		enriched.RouteId,
	)
	projectName := firstNonEmptyStr(names.Projects[enriched.ProjectID], enriched.ProjectID)
	domainName := firstNonEmptyStr(names.Domains[enriched.DomainID], enriched.DomainID)
	providerID := recordProviderID(enriched)
	providerKey := recordProviderKey(enriched)
	providerName := recordProviderName(enriched, names)
	providerDeleted := recordProviderDeleted(enriched, names)
	modelID := recordModelID(enriched)
	modelKeyValue := recordModel(enriched)
	requestMethod := requestRecordMethod(&enriched)
	uncachedInput, totalInput := normalizedInputTokens(&enriched)
	cacheReadTokens := recordCacheReadTokens(enriched)
	totalTokens := recordTotalTokens(enriched)
	if totalTokens == 0 {
		totalTokens = totalInput + enriched.CompletionTokens
	}
	cacheRate := cacheHitRate(cacheReadTokens, totalInput)
	completedAt := enriched.CompletedAt
	if completedAt.IsZero() && !enriched.Timestamp.IsZero() && enriched.LatencyMs > 0 {
		completedAt = enriched.Timestamp.Add(time.Duration(enriched.LatencyMs) * time.Millisecond)
	}
	out := map[string]interface{}{
		"request_id":                  enriched.RequestID,
		"client_request_id":           enriched.ClientRequestID,
		"trace_id":                    enriched.TraceID,
		"upstream_request_id":         enriched.UpstreamRequestID,
		"started_at":                  enriched.Timestamp,
		"completed_at":                completedAt,
		"project_id":                  enriched.ProjectID,
		"project_name":                projectName,
		"domain_id":                   enriched.DomainID,
		"domain_name":                 domainName,
		"api_key_id":                  enriched.VirtualKey,
		"api_key_name":                apiKeyName,
		"route_id":                    enriched.RouteId,
		"route_name":                  routeName,
		"target_id":                   enriched.TargetId,
		"model_id":                    modelID,
		"model_key":                   modelKeyValue,
		"provider_id":                 providerID,
		"provider_key":                providerKey,
		"provider_name":               providerName,
		"provider_deleted":            providerDeleted,
		"credential_id":               enriched.AiKey,
		"credential_name":             credentialName,
		"method":                      requestMethod,
		"path":                        enriched.Path,
		"forward_mode":                enriched.ForwardMode,
		"forward_adapter":             enriched.ForwardAdapter,
		"endpoint":                    enriched.Path,
		"source":                      enriched.Path,
		"protocol":                    protocolForRequestPath(enriched.Path),
		"stream":                      enriched.Stream,
		"status":                      status,
		"success":                     enriched.Success,
		"http_status":                 enriched.StatusCode,
		"status_code":                 enriched.StatusCode,
		"error_code":                  enriched.ErrorCode,
		"error_class":                 enriched.ErrorClass,
		"error_message":               enriched.ErrorMessage,
		"is_test":                     enriched.IsTest,
		"latency_ms":                  enriched.LatencyMs,
		"ttft_ms":                     enriched.TTFTMs,
		"input_tokens":                enriched.PromptTokens,
		"total_input_tokens":          totalInput,
		"output_tokens":               enriched.CompletionTokens,
		"total_tokens":                totalTokens,
		"cached_tokens":               enriched.CachedTokens,
		"cached_read_tokens":          cacheReadTokens,
		"cache_read_tokens":           cacheReadTokens,
		"cache_write_tokens":          enriched.CacheCreationTokens,
		"cache_creation_tokens":       enriched.CacheCreationTokens,
		"cache_hit_rate":              cacheRate,
		"reasoning_tokens":            enriched.ReasoningTokens,
		"uncached_input_tokens":       uncachedInput,
		"usage_missing":               enriched.UsageMissing,
		"usage_source":                enriched.UsageSource,
		"cost_micro":                  enriched.CostMicro,
		"currency":                    enriched.Currency,
		"has_fallback":                enriched.HasFallback || enriched.FallbackCount > 0,
		"fallback_count":              enriched.FallbackCount,
		"fallback_reason":             enriched.FallbackReason,
		"attempts_count":              enriched.AttemptsCount,
		"health_skipped_count":        enriched.HealthSkippedCount,
		"decision_requests":           enriched.DecisionRequests,
		"decision_failures":           enriched.DecisionFailures,
		"decision_outcome":            enriched.DecisionOutcome,
		"decision_priority_fallbacks": enriched.DecisionPriorityFallbacks,
		"routing_enabled":             enriched.RoutingEnabled,
		"routing_method":              enriched.RoutingMethod,
		"routing_selected_model":      enriched.RoutingSelectedModel,
		"routing_reason":              enriched.RoutingReason,
		"routing_error":               enriched.RoutingError,
		"attempts_json":               requestRecordAttemptsJSON(&enriched, status),
		"decision_json":               requestRecordDecisionJSON(&enriched),
	}
	if includePayload {
		out["request_input"] = enriched.RequestInput
		out["response_output"] = enriched.ResponseOutput
	}
	return out
}

func requestRecordMethod(rec *chatlog.Record) string {
	if rec == nil {
		return ""
	}
	method := strings.ToUpper(strings.TrimSpace(rec.Method))
	if method != "" {
		return method
	}
	// Historical request logs stored only path; the logged AI endpoints are POST.
	if strings.TrimSpace(rec.Path) != "" {
		return "POST"
	}
	return ""
}

func aiRequestRecordsListHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	_, query, _ := appsrv.FetchEnv(ctx, w, r)
	owner, scope, ok := resolveRequestRecordAccess(ctx, w, query, common_policy.PolicyActionList)
	if !ok {
		return
	}
	q, limit, offset, err := buildRequestRecordQuery(query, owner, scope, "", false)
	if err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewInputParameterError("%v", err))
		return
	}
	result, err := requestlog.Read(ctx, q)
	if err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewGeneralError(err))
		return
	}
	names := resolveUsageNames(result.Records)
	routeNames := resolveRequestRouteNames(result.Records)
	items := make([]jsonutils.JSONObject, 0, len(result.Records))
	for i := range result.Records {
		items = append(items, jsonutils.Marshal(flattenRequestRecord(&result.Records[i], names, routeNames, false)))
	}
	list := &printutils.ListResult{
		Data:   items,
		Total:  result.Total,
		Limit:  limit,
		Offset: offset,
	}
	body := modulebase.ListResult2JSONWithKey(list, "ai_request_records").(*jsonutils.JSONDict)
	if result.Truncated {
		body.Set("truncated", jsonutils.JSONTrue)
	}
	appsrv.SendJSON(w, body)
}

func aiRequestRecordsGetHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	params := appctx.AppContextParams(ctx)
	_, query, _ := appsrv.FetchEnv(ctx, w, r)
	id := strings.TrimSpace(params["<id>"])
	if id == "" {
		httperrors.JsonClientError(ctx, w, httperrors.NewMissingParameterError("id"))
		return
	}
	owner, scope, ok := resolveRequestRecordAccess(ctx, w, query, common_policy.PolicyActionGet)
	if !ok {
		return
	}
	q, _, _, err := buildRequestRecordQuery(query, owner, scope, id, true)
	if err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewInputParameterError("%v", err))
		return
	}
	q.Limit = 1
	q.Offset = 0
	result, err := requestlog.Read(ctx, q)
	if err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewGeneralError(err))
		return
	}
	if len(result.Records) == 0 {
		httperrors.JsonClientError(ctx, w, httperrors.NewResourceNotFoundError2("ai_request_record", id))
		return
	}
	names := resolveUsageNames(result.Records)
	routeNames := resolveRequestRouteNames(result.Records)
	body := jsonutils.NewDict()
	body.Set("ai_request_record", jsonutils.Marshal(flattenRequestRecord(&result.Records[0], names, routeNames, true)))
	appsrv.SendJSON(w, body)
}
