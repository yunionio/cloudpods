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
	"math"
	"testing"
	"time"

	"yunion.io/x/pkg/tristate"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestNormalizeAiRouteTargetStatsWindow(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 34, 56, 0, time.UTC)
	since, until, err := normalizeAiRouteTargetStatsWindow(api.AiRouteTargetStatsInput{}, now)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got := until.Format(aiRouteStatsHourLayout); got != "2026-12-22T13:00:00Z" {
		t.Fatalf("until = %s", got)
	}
	if got := since.Format(aiRouteStatsHourLayout); got != "2026-12-21T13:00:00Z" {
		t.Fatalf("since = %s", got)
	}

	since, until, err = normalizeAiRouteTargetStatsWindow(api.AiRouteTargetStatsInput{
		SinceHour: "2026-12-22T00:00:00Z",
		UntilHour: "2026-12-22T06:00:00Z",
	}, now)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if since.Hour() != 0 || until.Hour() != 6 {
		t.Fatalf("window = %s ~ %s", since, until)
	}

	if _, _, err := normalizeAiRouteTargetStatsWindow(api.AiRouteTargetStatsInput{
		SinceHour: "2026-12-22T06:00:00Z",
		UntilHour: "2026-12-22T06:00:00Z",
	}, now); err == nil {
		t.Fatal("expected error for empty window")
	}
	if _, _, err := normalizeAiRouteTargetStatsWindow(api.AiRouteTargetStatsInput{
		SinceHour: "not-a-time",
	}, now); err == nil {
		t.Fatal("expected error for invalid hour")
	}
}

func TestBuildAiRouteTargetStats(t *testing.T) {
	routing := &SAiRouting{ModelKey: "refact"}
	routing.Id = "route-1"
	routing.Name = "test-refactor"

	m1 := &SAiModel{ModelKey: "Qwen3-0.6B", AiProviderId: "prov-vllm"}
	m1.Name = "Qwen"
	m2 := &SAiModel{ModelKey: "moonshot-v1-128k", AiProviderId: "prov-moon"}
	m2.Name = "Moonshot"
	m3 := &SAiModel{ModelKey: "backup-model", AiProviderId: "prov-vllm"}
	m3.Name = "Backup"
	m4 := &SAiModel{ModelKey: "disabled-model", AiProviderId: "prov-moon"}
	m4.Name = "Disabled"
	m5 := &SAiModel{ModelKey: "removed-model", AiProviderId: "prov-vllm"}
	m5.Name = "Removed"
	modelsById := map[string]*SAiModel{
		"m-qwen": m1,
		"m-moon": m2,
		"m-back": m3,
		"m-off":  m4,
		"m-old":  m5,
	}

	p1 := &SAiProvider{ProviderKey: "vllm"}
	p1.Name = "vllm"
	p2 := &SAiProvider{ProviderKey: "moonshot"}
	p2.Name = "moonshot"
	providersById := map[string]*SAiProvider{
		"prov-vllm": p1,
		"prov-moon": p2,
	}

	entries := make([]SAiRoutingModel, 0, 4)
	e1 := SAiRoutingModel{AiModelId: "m-qwen", Priority: 100, Weight: 1}
	e1.Id = "target-qwen"
	e1.Enabled = tristate.True
	e2 := SAiRoutingModel{AiModelId: "m-moon", Priority: 100, Weight: 1}
	e2.Id = "target-moonshot"
	e2.Enabled = tristate.True
	e3 := SAiRoutingModel{AiModelId: "m-back", Priority: 200, Weight: 5}
	e3.Id = "target-backup"
	e3.Enabled = tristate.True
	e4 := SAiRoutingModel{AiModelId: "m-off", Priority: 100, Weight: 10}
	e4.Id = "target-disabled"
	e4.Enabled = tristate.False
	entries = append(entries, e1, e2, e3, e4)

	rollups := []aiRouteTargetRollupRow{
		{
			TargetId: "target-qwen", ModelId: "m-qwen", ProviderId: "prov-vllm",
			Requests: 6, Successes: 5, Failures: 1, Attempts: 7, FallbackCount: 2,
			UncachedInputTokens: 100, OutputTokens: 50, CostMicro: 300, Currency: "USD",
			LatencyMsSum: 600, LatencyMsMax: 250,
		},
		{
			TargetId: "target-moonshot", ModelId: "m-moon", ProviderId: "prov-moon",
			Requests: 4, Successes: 4, Attempts: 4,
			UncachedInputTokens: 80, OutputTokens: 40, CostMicro: 200, Currency: "USD",
			LatencyMsSum: 1200, LatencyMsMax: 500,
		},
		{
			TargetId: "target-history", ModelId: "m-old", ProviderId: "prov-vllm",
			Requests: 2, Successes: 1, Failures: 1, Attempts: 2,
			UncachedInputTokens: 20, OutputTokens: 10, CostMicro: 50, Currency: "USD",
			LatencyMsSum: 200, LatencyMsMax: 150,
		},
	}

	since := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	out := buildAiRouteTargetStats(routing, entries, modelsById, providersById, rollups, nil, since, until)

	if out.RouteId != "route-1" || out.RouteName != "test-refactor" || out.ModelKey != "refact" {
		t.Fatalf("route meta = %#v", out)
	}
	if out.TotalRequests != 12 || out.TotalSuccesses != 10 || out.TotalFailures != 2 {
		t.Fatalf("totals requests/success/failures = %d/%d/%d", out.TotalRequests, out.TotalSuccesses, out.TotalFailures)
	}
	if out.TotalAttempts != 13 || out.TotalFallbackCount != 2 || out.TotalCostMicro != 550 {
		t.Fatalf("totals attempts/fallback/cost = %d/%d/%d", out.TotalAttempts, out.TotalFallbackCount, out.TotalCostMicro)
	}
	if len(out.Targets) != 5 {
		t.Fatalf("targets len = %d", len(out.Targets))
	}

	byTarget := map[string]api.AiRouteTargetStat{}
	for _, st := range out.Targets {
		byTarget[st.TargetId] = st
	}
	qwen := byTarget["target-qwen"]
	if qwen.ModelKey != "Qwen3-0.6B" || qwen.ProviderName != "vllm" || !qwen.Enabled {
		t.Fatalf("qwen meta = %#v", qwen)
	}
	if math.Abs(qwen.ConfiguredShare-50) > 0.001 || math.Abs(qwen.Share-50) > 0.001 {
		t.Fatalf("qwen shares configured=%v actual=%v", qwen.ConfiguredShare, qwen.Share)
	}
	if math.Abs(qwen.LatencyAvgMs-100) > 0.001 || qwen.LatencyMaxMs != 250 {
		t.Fatalf("qwen latency avg=%v max=%d", qwen.LatencyAvgMs, qwen.LatencyMaxMs)
	}

	moonshot := byTarget["target-moonshot"]
	if math.Abs(moonshot.ConfiguredShare-50) > 0.001 || math.Abs(moonshot.Share-(400.0/12.0)) > 0.001 {
		t.Fatalf("moonshot shares configured=%v actual=%v", moonshot.ConfiguredShare, moonshot.Share)
	}
	backup := byTarget["target-backup"]
	if backup.Requests != 0 || math.Abs(backup.ConfiguredShare-100) > 0.001 || backup.Share != 0 {
		t.Fatalf("backup = %#v", backup)
	}
	disabled := byTarget["target-disabled"]
	if disabled.ConfiguredShare != 0 || disabled.Enabled {
		t.Fatalf("disabled = %#v", disabled)
	}
	history := byTarget["target-history"]
	if !history.IsHistoryOnly || history.Requests != 2 || math.Abs(history.Share-(200.0/12.0)) > 0.001 {
		t.Fatalf("history = %#v", history)
	}
	if out.Targets[len(out.Targets)-1].TargetId != "target-history" {
		t.Fatalf("history target should sort after configured targets: %#v", out.Targets)
	}
}

func TestBuildAiRouteTargetStatsMergesRecreatedTargetByModelProvider(t *testing.T) {
	routing := &SAiRouting{ModelKey: "refact"}
	routing.Id = "route-1"
	routing.Name = "test-refactor"
	m1 := &SAiModel{ModelKey: "Qwen3-0.6B", AiProviderId: "prov-vllm"}
	modelsById := map[string]*SAiModel{"m-qwen": m1}
	providersById := map[string]*SAiProvider{"prov-vllm": {ProviderKey: "vllm"}}
	e1 := SAiRoutingModel{AiModelId: "m-qwen", Priority: 100, Weight: 1}
	e1.Id = "target-current"
	e1.Enabled = tristate.True
	rollups := []aiRouteTargetRollupRow{
		{TargetId: "target-old", ModelId: "m-qwen", ProviderId: "prov-vllm", Requests: 3, Successes: 2, Failures: 1, Attempts: 3},
	}
	attemptAggs := []aiRouteAttemptAggregate{
		{TargetId: "target-old", ModelId: "m-qwen", ProviderId: "prov-vllm", Attempts: 2, AttemptSuccesses: 1, AttemptFailures: 1},
	}
	since := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	out := buildAiRouteTargetStats(routing, []SAiRoutingModel{e1}, modelsById, providersById, rollups, attemptAggs, since, until)
	if len(out.Targets) != 1 {
		t.Fatalf("targets = %#v, want old target merged into current target", out.Targets)
	}
	st := out.Targets[0]
	if st.TargetId != "target-current" || st.IsHistoryOnly || st.Requests != 3 || st.Attempts != 2 || st.AttemptFailures != 1 {
		t.Fatalf("merged target = %#v", st)
	}
}

func TestAggregateAiRouteAttemptsAndMergeIntoStats(t *testing.T) {
	attemptRecords := []chatlog.Record{
		{
			Attempts: []chatlog.AttemptRecord{
				{Seq: 1, Stage: "resolve", Outcome: "skipped", TargetId: "target-moonshot", ModelId: "m-moon", ProviderId: "prov-moon", ModelKey: "moonshot-v1-128k", ProviderKey: "moonshot", ErrorClass: "credential_cooldown", ErrorMessage: "moonshot-key: cooldown 20s remaining", FallbackReason: "target_skip"},
			},
		},
		{
			Attempts: []chatlog.AttemptRecord{
				{Seq: 1, Stage: "business", Outcome: "failure", TargetId: "target-moonshot", ModelId: "m-moon", ProviderId: "prov-moon", ModelKey: "moonshot-v1-128k", ProviderKey: "moonshot", HttpStatus: 429, ErrorCode: "rate_limit", ErrorClass: "rate_limit", ErrorMessage: "insufficient balance", FallbackReason: "target_failover", LatencyMs: 400},
				{Seq: 2, Stage: "business", Outcome: "success", TargetId: "target-qwen", ModelId: "m-qwen", ProviderId: "prov-vllm", ModelKey: "Qwen3-0.6B", ProviderKey: "vllm", LatencyMs: 100},
			},
		},
	}
	aggs := aggregateAiRouteAttempts(attemptRecords)
	routing := &SAiRouting{ModelKey: "refact"}
	routing.Id = "route-1"
	e1 := SAiRoutingModel{AiModelId: "m-qwen", Priority: 100, Weight: 1}
	e1.Id = "target-qwen"
	e1.Enabled = tristate.True
	e2 := SAiRoutingModel{AiModelId: "m-moon", Priority: 100, Weight: 1}
	e2.Id = "target-moonshot"
	e2.Enabled = tristate.True
	modelsById := map[string]*SAiModel{
		"m-qwen": {ModelKey: "Qwen3-0.6B", AiProviderId: "prov-vllm"},
		"m-moon": {ModelKey: "moonshot-v1-128k", AiProviderId: "prov-moon"},
	}
	providersById := map[string]*SAiProvider{
		"prov-vllm": {ProviderKey: "vllm"},
		"prov-moon": {ProviderKey: "moonshot"},
	}
	rollups := []aiRouteTargetRollupRow{
		{TargetId: "target-qwen", ModelId: "m-qwen", ProviderId: "prov-vllm", Requests: 1, Successes: 1, Attempts: 2, FallbackCount: 1},
	}
	since := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	out := buildAiRouteTargetStats(routing, []SAiRoutingModel{e1, e2}, modelsById, providersById, rollups, aggs, since, until)
	rowByTarget := map[string]api.AiRouteTargetStat{}
	for _, st := range out.Targets {
		rowByTarget[st.TargetId] = st
	}
	ms := rowByTarget["target-moonshot"]
	if ms.Requests != 0 || ms.Attempts != 1 || ms.AttemptFailures != 1 || ms.AttemptSuccesses != 0 || ms.SkippedCount != 1 || ms.FallbackCount != 1 {
		t.Fatalf("moonshot stat = %#v", ms)
	}
	if ms.LastErrorClass == "" || ms.LastErrorMessage == "" {
		t.Fatalf("moonshot error fields missing: %#v", ms)
	}
	qw := rowByTarget["target-qwen"]
	if qw.Requests != 1 || qw.Attempts != 1 || qw.AttemptSuccesses != 1 || qw.AttemptFailures != 0 || qw.FallbackCount != 0 {
		t.Fatalf("qwen stat = %#v", qw)
	}
	if out.TotalAttempts != 2 || out.TotalAttemptFailures != 1 || out.TotalAttemptSuccesses != 1 || out.TotalSkippedCount != 1 || out.TotalFallbackCount != 1 {
		t.Fatalf("totals = %#v", out)
	}
}
