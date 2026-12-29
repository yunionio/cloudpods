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
	"fmt"
	"sort"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	aiRouteStatsHourLayout      = "2006-01-02T15:00:00Z"
	maxAiRouteAttemptRecordScan = 20000
)

type aiRouteTargetRollupRow struct {
	TargetId            string
	ModelId             string
	ProviderId          string
	Requests            int64
	Successes           int64
	Failures            int64
	Attempts            int64
	FallbackCount       int64
	HealthSkippedCount  int64
	UncachedInputTokens int64
	CachedReadTokens    int64
	CacheWriteTokens    int64
	OutputTokens        int64
	ReasoningTokens     int64
	CostMicro           int64
	Currency            string
	LatencyMsSum        int64
	LatencyMsMax        int64
}

type aiRouteTargetAccum struct {
	stat              api.AiRouteTargetStat
	latencySum        int64
	attemptLatencySum int64
}

type aiRouteAttemptAggregate struct {
	TargetId         string
	ModelId          string
	ProviderId       string
	Attempts         int64
	AttemptSuccesses int64
	AttemptFailures  int64
	SkippedCount     int64
	FallbackCount    int64
	LatencyMsSum     int64
	LastErrorClass   string
	LastErrorMessage string
}

const (
	aiRouteHealthStatusAvailable   = "available"
	aiRouteHealthStatusUnavailable = "unavailable"
	aiRouteHealthMessageMaxLen     = 400
)

type aiRouteCredentialIssue struct {
	reason   string
	detail   string
	priority int
	failedAt time.Time
}

func truncateAiRouteHealthMessage(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= aiRouteHealthMessageMaxLen {
		return string(runes)
	}
	return string(runes[:aiRouteHealthMessageMaxLen])
}

func formatAiRouteHealthReason(reason, detail string) string {
	reason = strings.TrimSpace(reason)
	detail = truncateAiRouteHealthMessage(detail)
	if reason == "" {
		return detail
	}
	if detail == "" {
		return reason
	}
	return reason + ": " + detail
}

func aiRouteCredentialIssueFromKey(key *SAiKey, modelKey string, now time.Time) *aiRouteCredentialIssue {
	if key == nil {
		return nil
	}
	if !aiKeyAcceptsModel(key, modelKey) {
		return &aiRouteCredentialIssue{reason: "no_enabled_credential", detail: "no credential allows this model", priority: 0}
	}
	label := strings.TrimSpace(aiKeyLabel(key))
	if label == "?" {
		label = ""
	}
	if !key.GetEnabled() || key.Weight <= 0 || strings.TrimSpace(key.GetSecret()) == "" {
		return &aiRouteCredentialIssue{reason: "no_enabled_credential", detail: label, priority: 0}
	}
	health := deriveAiKeyHealth(key)
	issue := &aiRouteCredentialIssue{failedAt: health.LastFailureAt}
	switch health.Status {
	case HealthStatusInvalid:
		issue.reason = "credential_invalid"
		issue.priority = 3
	case HealthStatusQuotaExhausted:
		issue.reason = "credential_quota_exhausted"
		issue.priority = 2
	case HealthStatusCooldown:
		issue.reason = "credential_cooldown"
		issue.priority = 1
	default:
		if !health.CooldownUntil.IsZero() && health.CooldownUntil.After(now) {
			issue.reason = "credential_cooldown"
			issue.priority = 1
		} else {
			return nil
		}
	}
	parts := make([]string, 0, 2)
	if label != "" {
		parts = append(parts, label)
	}
	errorText := strings.TrimSpace(health.LastError)
	if errorText == "" {
		errorText = strings.TrimSpace(health.ReasonClass)
	}
	if health.LastStatusCode > 0 {
		if errorText != "" {
			parts = append(parts, fmt.Sprintf("HTTP %d: %s", health.LastStatusCode, errorText))
		} else {
			parts = append(parts, fmt.Sprintf("HTTP %d", health.LastStatusCode))
		}
	} else if errorText != "" {
		parts = append(parts, errorText)
	}
	if issue.reason == "credential_cooldown" && !health.CooldownUntil.IsZero() && health.CooldownUntil.After(now) {
		parts = append(parts, "cooldown until "+health.CooldownUntil.UTC().Format(time.RFC3339))
	}
	issue.detail = strings.Join(parts, ": ")
	return issue
}

func evaluateAiRouteTargetHealth(entry *SAiRoutingModel, model *SAiModel, provider *SAiProvider, readiness *aiProviderReadiness, now time.Time) (string, string) {
	if entry == nil || !entry.Enabled.IsTrue() {
		return aiRouteHealthStatusUnavailable, "target_disabled"
	}
	if model == nil {
		return aiRouteHealthStatusUnavailable, "target_model_missing"
	}
	if !model.GetEnabled() {
		return aiRouteHealthStatusUnavailable, "target_model_disabled"
	}
	if provider == nil {
		return aiRouteHealthStatusUnavailable, "target_provider_missing"
	}
	providerEnabled := provider.GetEnabled()
	if readiness != nil {
		providerEnabled = readiness.Enabled
	}
	if !providerEnabled {
		return aiRouteHealthStatusUnavailable, "target_provider_disabled"
	}
	var keys []*SAiKey
	if readiness != nil {
		keys = readiness.Keys
	}
	if providerHasUsableCredentialFromKeys(keys, model.ModelKey, now) {
		return aiRouteHealthStatusAvailable, ""
	}
	if len(keys) == 0 {
		return aiRouteHealthStatusUnavailable, "no_enabled_credential"
	}
	var best *aiRouteCredentialIssue
	hasModelRejectedKey := false
	for _, key := range keys {
		if key == nil {
			continue
		}
		if !aiKeyAcceptsModel(key, model.ModelKey) {
			hasModelRejectedKey = true
			continue
		}
		issue := aiRouteCredentialIssueFromKey(key, model.ModelKey, now)
		if issue == nil {
			// A usable key should have been caught above; keep fallback for safety.
			return aiRouteHealthStatusAvailable, ""
		}
		if best == nil || issue.priority > best.priority || (issue.priority == best.priority && issue.failedAt.After(best.failedAt)) {
			best = issue
		}
	}
	if best == nil {
		if hasModelRejectedKey {
			return aiRouteHealthStatusUnavailable, formatAiRouteHealthReason("no_enabled_credential", "no credential allows this model")
		}
		return aiRouteHealthStatusUnavailable, "no_enabled_credential"
	}
	return aiRouteHealthStatusUnavailable, formatAiRouteHealthReason(best.reason, best.detail)
}

func queryAiRouteAttemptRecords(ctx context.Context, routeID string, since, until time.Time, limit int) ([]chatlog.Record, bool, error) {
	if limit <= 0 {
		limit = maxAiRouteAttemptRecordScan
	}
	isTest := false
	ret, err := requestlog.Read(ctx, requestlog.Query{
		Start:          since,
		End:            until,
		RouteID:        routeID,
		IsTest:         &isTest,
		AllInstances:   true,
		OrderDesc:      true,
		IncludePayload: false,
		Limit:          limit,
		MaxScanRecords: limit,
	})
	if err != nil {
		return nil, false, errors.Wrap(err, "query request logs attempt stats")
	}
	return ret.Records, ret.Truncated, nil
}

func aggregateAiRouteAttempts(records []chatlog.Record) []aiRouteAttemptAggregate {
	byKey := make(map[string]*aiRouteAttemptAggregate)
	order := make([]string, 0, 8)
	setLastError := func(acc *aiRouteAttemptAggregate, att chatlog.AttemptRecord) {
		class := strings.TrimSpace(att.ErrorClass)
		message := strings.TrimSpace(att.ErrorMessage)
		if class != "" {
			acc.LastErrorClass = class
		}
		if message != "" {
			acc.LastErrorMessage = message
		}
	}
	// Records arrive newest-first; process oldest-first so the latest error wins.
	for i := len(records) - 1; i >= 0; i-- {
		for _, att := range records[i].Attempts {
			targetID := strings.TrimSpace(att.TargetId)
			modelID := strings.TrimSpace(att.ModelId)
			providerID := strings.TrimSpace(att.ProviderId)
			key := aiRouteStatsTargetKey(targetID, modelID, providerID)
			acc := byKey[key]
			if acc == nil {
				acc = &aiRouteAttemptAggregate{
					TargetId:   targetID,
					ModelId:    modelID,
					ProviderId: providerID,
				}
				byKey[key] = acc
				order = append(order, key)
			}
			stage := strings.TrimSpace(att.Stage)
			if stage == "" {
				stage = "business"
			}
			outcome := strings.ToLower(strings.TrimSpace(att.Outcome))
			if stage == "resolve" && outcome == "skipped" {
				acc.SkippedCount++
				setLastError(acc, att)
				continue
			}
			if stage != "business" {
				continue
			}
			acc.Attempts++
			acc.LatencyMsSum += att.LatencyMs
			if outcome == "success" {
				acc.AttemptSuccesses++
			} else if outcome == "failure" || att.ErrorCode != "" || att.ErrorClass != "" || att.HttpStatus >= 400 {
				acc.AttemptFailures++
				setLastError(acc, att)
			}
			switch strings.TrimSpace(att.FallbackReason) {
			case "target_failover", "key_failover":
				acc.FallbackCount++
			}
		}
	}
	out := make([]aiRouteAttemptAggregate, 0, len(order))
	for _, key := range order {
		out = append(out, *byKey[key])
	}
	return out
}

func parseAiRouteStatsHour(value string) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, errors.Wrapf(httperrors.ErrInputParameter, "invalid hour %q, expected RFC3339 UTC hour", value)
	}
	return t.UTC().Truncate(time.Hour), nil
}

func normalizeAiRouteTargetStatsWindow(input api.AiRouteTargetStatsInput, now time.Time) (time.Time, time.Time, error) {
	since, err := parseAiRouteStatsHour(input.SinceHour)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	until, err := parseAiRouteStatsHour(input.UntilHour)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if until.IsZero() {
		until = now.UTC().Truncate(time.Hour).Add(time.Hour)
	}
	if since.IsZero() {
		since = until.Add(-24 * time.Hour)
	}
	if !since.Before(until) {
		return time.Time{}, time.Time{}, errors.Wrap(httperrors.ErrInputParameter, "since_hour must be earlier than until_hour")
	}
	return since, until, nil
}

func queryAiRouteTargetRollups(routeID string, since, until time.Time) ([]aiRouteTargetRollupRow, error) {
	table := AiUsageRollupManager.TableSpec().Name()
	query := fmt.Sprintf(
		`SELECT target_id, model_id, provider_id,
			COALESCE(SUM(requests), 0),
			COALESCE(SUM(successes), 0),
			COALESCE(SUM(failures), 0),
			COALESCE(SUM(attempts), 0),
			COALESCE(SUM(fallback_count), 0),
			COALESCE(SUM(health_skipped_count), 0),
			COALESCE(SUM(uncached_input_tokens), 0),
			COALESCE(SUM(cached_read_tokens), 0),
			COALESCE(SUM(cache_write_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(reasoning_tokens), 0),
			COALESCE(SUM(cost_micro), 0),
			COALESCE(MAX(currency), ''),
			COALESCE(SUM(latency_ms_sum), 0),
			COALESCE(MAX(latency_ms_max), 0)
		FROM %s
		WHERE route_id = ? AND hour >= ? AND hour < ?
		GROUP BY target_id, model_id, provider_id`,
		table,
	)
	rows, err := sqlchemy.GetDB().Query(
		query,
		routeID,
		since.UTC().Format(aiRouteStatsHourLayout),
		until.UTC().Format(aiRouteStatsHourLayout),
	)
	if err != nil {
		return nil, errors.Wrap(err, "query ai_usage_rollups target stats")
	}
	defer rows.Close()
	out := make([]aiRouteTargetRollupRow, 0, 8)
	for rows.Next() {
		var row aiRouteTargetRollupRow
		if err := rows.Scan(
			&row.TargetId,
			&row.ModelId,
			&row.ProviderId,
			&row.Requests,
			&row.Successes,
			&row.Failures,
			&row.Attempts,
			&row.FallbackCount,
			&row.HealthSkippedCount,
			&row.UncachedInputTokens,
			&row.CachedReadTokens,
			&row.CacheWriteTokens,
			&row.OutputTokens,
			&row.ReasoningTokens,
			&row.CostMicro,
			&row.Currency,
			&row.LatencyMsSum,
			&row.LatencyMsMax,
		); err != nil {
			return nil, errors.Wrap(err, "scan ai_usage_rollups target stats")
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.Wrap(err, "iterate ai_usage_rollups target stats")
	}
	return out, nil
}

func fetchAiRouteStatsModels(modelIDs []string) (map[string]*SAiModel, error) {
	ids := uniqueNonEmptyStrings(modelIDs)
	out := make(map[string]*SAiModel, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows := make([]SAiModel, 0, len(ids))
	if err := AiModelManager.RawQuery("id", "name", "model_key", "ai_provider_id", "enabled").In("id", ids).All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_models for route stats")
	}
	for i := range rows {
		out[rows[i].Id] = &rows[i]
	}
	return out, nil
}

func fetchAiRouteStatsProviders(providerIDs []string) (map[string]*SAiProvider, error) {
	ids := uniqueNonEmptyStrings(providerIDs)
	out := make(map[string]*SAiProvider, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows := make([]SAiProvider, 0, len(ids))
	if err := AiProviderManager.RawQuery("id", "name", "provider_key", "enabled").In("id", ids).All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_providers for route stats")
	}
	for i := range rows {
		out[rows[i].Id] = &rows[i]
	}
	return out, nil
}

func aiRouteStatsTargetKey(targetID, modelID, providerID string) string {
	if id := strings.TrimSpace(targetID); id != "" {
		return id
	}
	return strings.TrimSpace(modelID) + "|" + strings.TrimSpace(providerID)
}

func buildAiRouteTargetStats(
	routing *SAiRouting,
	entries []SAiRoutingModel,
	modelsById map[string]*SAiModel,
	providersById map[string]*SAiProvider,
	providerReadiness map[string]*aiProviderReadiness,
	rollups []aiRouteTargetRollupRow,
	attemptAggs []aiRouteAttemptAggregate,
	since, until time.Time,
) api.AiRouteTargetStatsOutput {
	out := api.AiRouteTargetStatsOutput{
		SinceHour: since.UTC().Format(aiRouteStatsHourLayout),
		UntilHour: until.UTC().Format(aiRouteStatsHourLayout),
		Targets:   make([]api.AiRouteTargetStat, 0, len(entries)+len(rollups)),
	}
	if routing != nil {
		out.RouteId = routing.Id
		out.RouteName = routing.Name
		out.ModelKey = routing.ModelKey
	}

	now := time.Now().UTC()
	accumByKey := make(map[string]*aiRouteTargetAccum, len(entries)+len(rollups))
	tierWeightSums := make(map[int]int)
	for i := range entries {
		entry := &entries[i]
		modelID := strings.TrimSpace(entry.AiModelId)
		mdl := modelsById[modelID]
		providerID := ""
		if mdl != nil {
			providerID = strings.TrimSpace(mdl.AiProviderId)
		}
		key := aiRouteStatsTargetKey(entry.Id, modelID, providerID)
		if _, ok := accumByKey[key]; ok {
			continue
		}
		weight := entry.Weight
		if weight <= 0 {
			weight = 1
		}
		enabled := entry.Enabled.IsTrue()
		stat := api.AiRouteTargetStat{
			TargetId:   strings.TrimSpace(entry.Id),
			ModelId:    modelID,
			ProviderId: providerID,
			Priority:   entry.Priority,
			Weight:     weight,
			Enabled:    enabled,
		}
		if mdl != nil {
			stat.ModelKey = strings.TrimSpace(mdl.ModelKey)
			stat.ModelName = strings.TrimSpace(mdl.Name)
		}
		prov := providersById[providerID]
		if prov != nil {
			stat.ProviderKey = strings.TrimSpace(prov.ProviderKey)
			stat.ProviderName = strings.TrimSpace(prov.Name)
		}
		healthStatus, healthReason := evaluateAiRouteTargetHealth(entry, mdl, prov, providerReadiness[providerID], now)
		stat.HealthStatus = healthStatus
		stat.HealthReason = healthReason
		accumByKey[key] = &aiRouteTargetAccum{stat: stat}
		if enabled {
			tierWeightSums[entry.Priority] += weight
		}
	}
	byModelProvider := make(map[string]string, len(accumByKey))
	for key, acc := range accumByKey {
		mpKey := strings.TrimSpace(acc.stat.ModelId) + "|" + strings.TrimSpace(acc.stat.ProviderId)
		if mpKey != "|" {
			if _, exists := byModelProvider[mpKey]; !exists {
				byModelProvider[mpKey] = key
			}
		}
	}

	for i := range rollups {
		row := &rollups[i]
		key := aiRouteStatsTargetKey(row.TargetId, row.ModelId, row.ProviderId)
		acc := accumByKey[key]
		if acc == nil && strings.TrimSpace(row.TargetId) != "" {
			// A route target may have been recreated with a new id while keeping the
			// same model/provider; fold its historical traffic into the current target.
			if mapped, ok := byModelProvider[strings.TrimSpace(row.ModelId)+"|"+strings.TrimSpace(row.ProviderId)]; ok {
				key = mapped
				acc = accumByKey[key]
			}
		}
		if acc == nil {
			modelID := strings.TrimSpace(row.ModelId)
			providerID := strings.TrimSpace(row.ProviderId)
			stat := api.AiRouteTargetStat{
				TargetId:      strings.TrimSpace(row.TargetId),
				ModelId:       modelID,
				ProviderId:    providerID,
				Enabled:       false,
				IsHistoryOnly: true,
			}
			if mdl := modelsById[modelID]; mdl != nil {
				stat.ModelKey = strings.TrimSpace(mdl.ModelKey)
				stat.ModelName = strings.TrimSpace(mdl.Name)
				if stat.ProviderId == "" {
					stat.ProviderId = strings.TrimSpace(mdl.AiProviderId)
				}
			}
			if prov := providersById[stat.ProviderId]; prov != nil {
				stat.ProviderKey = strings.TrimSpace(prov.ProviderKey)
				stat.ProviderName = strings.TrimSpace(prov.Name)
			}
			acc = &aiRouteTargetAccum{stat: stat}
			accumByKey[key] = acc
		}
		acc.stat.Requests += row.Requests
		acc.stat.Successes += row.Successes
		acc.stat.Failures += row.Failures
		// Legacy fallback values from rollups; attempt records override these when present.
		acc.stat.Attempts += row.Attempts
		acc.stat.AttemptSuccesses += row.Successes
		acc.stat.AttemptFailures += row.Failures
		acc.stat.FallbackCount += row.FallbackCount
		acc.stat.HealthSkippedCount += row.HealthSkippedCount
		acc.stat.UncachedInputTokens += row.UncachedInputTokens
		acc.stat.CachedReadTokens += row.CachedReadTokens
		acc.stat.CacheWriteTokens += row.CacheWriteTokens
		acc.stat.OutputTokens += row.OutputTokens
		acc.stat.ReasoningTokens += row.ReasoningTokens
		acc.stat.CostMicro += row.CostMicro
		if strings.TrimSpace(row.Currency) != "" && acc.stat.Currency == "" {
			acc.stat.Currency = strings.TrimSpace(row.Currency)
		}
		acc.latencySum += row.LatencyMsSum
		if row.LatencyMsMax > acc.stat.LatencyMaxMs {
			acc.stat.LatencyMaxMs = row.LatencyMsMax
		}
	}

	attemptApplied := make(map[string]bool, len(attemptAggs))
	for i := range attemptAggs {
		agg := &attemptAggs[i]
		key := aiRouteStatsTargetKey(agg.TargetId, agg.ModelId, agg.ProviderId)
		if _, exists := accumByKey[key]; !exists {
			// Legacy rows may lack target_id or carry an old target id for the same
			// model/provider; match them to the current route target when possible.
			if mapped, ok := byModelProvider[strings.TrimSpace(agg.ModelId)+"|"+strings.TrimSpace(agg.ProviderId)]; ok {
				key = mapped
			}
		}
		acc := accumByKey[key]
		if acc == nil {
			modelID := strings.TrimSpace(agg.ModelId)
			providerID := strings.TrimSpace(agg.ProviderId)
			stat := api.AiRouteTargetStat{
				TargetId:      strings.TrimSpace(agg.TargetId),
				ModelId:       modelID,
				ProviderId:    providerID,
				Enabled:       false,
				IsHistoryOnly: true,
			}
			if mdl := modelsById[modelID]; mdl != nil {
				stat.ModelKey = strings.TrimSpace(mdl.ModelKey)
				stat.ModelName = strings.TrimSpace(mdl.Name)
				if stat.ProviderId == "" {
					stat.ProviderId = strings.TrimSpace(mdl.AiProviderId)
				}
			}
			if prov := providersById[stat.ProviderId]; prov != nil {
				stat.ProviderKey = strings.TrimSpace(prov.ProviderKey)
				stat.ProviderName = strings.TrimSpace(prov.Name)
			}
			acc = &aiRouteTargetAccum{stat: stat}
			accumByKey[key] = acc
		}
		if !attemptApplied[key] {
			// Attempt records are authoritative over legacy rollup attempt/fallback fields.
			acc.stat.Attempts = 0
			acc.stat.AttemptSuccesses = 0
			acc.stat.AttemptFailures = 0
			acc.stat.SkippedCount = 0
			acc.stat.FallbackCount = 0
			acc.stat.AttemptLatencyAvgMs = 0
			acc.stat.LastErrorClass = ""
			acc.stat.LastErrorMessage = ""
			acc.attemptLatencySum = 0
			attemptApplied[key] = true
		}
		acc.stat.Attempts += agg.Attempts
		acc.stat.AttemptSuccesses += agg.AttemptSuccesses
		acc.stat.AttemptFailures += agg.AttemptFailures
		acc.stat.SkippedCount += agg.SkippedCount
		acc.stat.FallbackCount += agg.FallbackCount
		acc.attemptLatencySum += agg.LatencyMsSum
		if agg.LastErrorClass != "" {
			acc.stat.LastErrorClass = agg.LastErrorClass
		}
		if agg.LastErrorMessage != "" {
			acc.stat.LastErrorMessage = agg.LastErrorMessage
		}
	}

	for key, acc := range accumByKey {
		if acc.stat.Enabled && acc.stat.ConfiguredShare == 0 {
			if total := tierWeightSums[acc.stat.Priority]; total > 0 {
				acc.stat.ConfiguredShare = float64(acc.stat.Weight) * 100 / float64(total)
			}
		}
		if acc.stat.Requests > 0 {
			acc.stat.LatencyAvgMs = float64(acc.latencySum) / float64(acc.stat.Requests)
		}
		if acc.stat.Attempts > 0 && acc.attemptLatencySum > 0 {
			acc.stat.AttemptLatencyAvgMs = float64(acc.attemptLatencySum) / float64(acc.stat.Attempts)
		}
		accumByKey[key] = acc
	}

	out.Targets = make([]api.AiRouteTargetStat, 0, len(accumByKey))
	for _, acc := range accumByKey {
		out.Targets = append(out.Targets, acc.stat)
	}
	sort.Slice(out.Targets, func(i, j int) bool {
		a, b := out.Targets[i], out.Targets[j]
		if a.IsHistoryOnly != b.IsHistoryOnly {
			return !a.IsHistoryOnly
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		if a.Weight != b.Weight {
			return a.Weight > b.Weight
		}
		if a.TargetId != b.TargetId {
			return a.TargetId < b.TargetId
		}
		return a.ModelId < b.ModelId
	})
	for i := range out.Targets {
		st := &out.Targets[i]
		out.TotalRequests += st.Requests
		out.TotalSuccesses += st.Successes
		out.TotalFailures += st.Failures
		out.TotalAttempts += st.Attempts
		out.TotalAttemptSuccesses += st.AttemptSuccesses
		out.TotalAttemptFailures += st.AttemptFailures
		out.TotalSkippedCount += st.SkippedCount
		out.TotalFallbackCount += st.FallbackCount
		out.TotalHealthSkippedCount += st.HealthSkippedCount
		out.TotalUncachedInputTokens += st.UncachedInputTokens
		out.TotalCachedReadTokens += st.CachedReadTokens
		out.TotalCacheWriteTokens += st.CacheWriteTokens
		out.TotalOutputTokens += st.OutputTokens
		out.TotalReasoningTokens += st.ReasoningTokens
		out.TotalCostMicro += st.CostMicro
	}
	if out.TotalRequests > 0 {
		for i := range out.Targets {
			st := &out.Targets[i]
			st.Share = float64(st.Requests) * 100 / float64(out.TotalRequests)
		}
	}
	return out
}

// PerformTargetStats returns final traffic distribution by route target for a
// time window, including configured targets with zero traffic and historical
// targets that still exist in usage rollups.
func (routing *SAiRouting) PerformTargetStats(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiRouteTargetStatsInput,
) (jsonutils.JSONObject, error) {
	_ = userCred
	_ = query
	since, until, err := normalizeAiRouteTargetStatsWindow(input, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	entries, err := fetchAiRoutingModels(routing.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "fetch ai_routing_models for stats")
	}
	rollups, err := queryAiRouteTargetRollups(routing.Id, since, until)
	if err != nil {
		return nil, err
	}
	attemptRecords, truncated, err := queryAiRouteAttemptRecords(ctx, routing.Id, since, until, maxAiRouteAttemptRecordScan)
	if err != nil {
		return nil, err
	}
	attemptAggs := aggregateAiRouteAttempts(attemptRecords)
	modelIDs := make([]string, 0, len(entries)+len(rollups)+len(attemptAggs))
	providerIDs := make([]string, 0, len(entries)+len(rollups)+len(attemptAggs))
	for i := range entries {
		modelIDs = append(modelIDs, entries[i].AiModelId)
	}
	for i := range rollups {
		modelIDs = append(modelIDs, rollups[i].ModelId)
		providerIDs = append(providerIDs, rollups[i].ProviderId)
	}
	for i := range attemptAggs {
		modelIDs = append(modelIDs, attemptAggs[i].ModelId)
		providerIDs = append(providerIDs, attemptAggs[i].ProviderId)
	}
	modelsById, err := fetchAiRouteStatsModels(modelIDs)
	if err != nil {
		return nil, err
	}
	for _, mdl := range modelsById {
		providerIDs = append(providerIDs, mdl.AiProviderId)
	}
	providersById, err := fetchAiRouteStatsProviders(providerIDs)
	if err != nil {
		return nil, err
	}
	providerReadiness, err := buildAiProviderReadinessMap(providerIDs)
	if err != nil {
		return nil, errors.Wrap(err, "build provider readiness for route stats")
	}
	out := buildAiRouteTargetStats(routing, entries, modelsById, providersById, providerReadiness, rollups, attemptAggs, since, until)
	out.Truncated = truncated
	return jsonutils.Marshal(out), nil
}
