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
	"strings"
	"time"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

// SAiUsageLedger is the idempotent settlement record keyed by server request_id.
type SAiUsageLedger struct {
	db.SModelBase

	RequestId       string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ClientRequestId string `width:"128" charset:"utf8" nullable:"true" list:"user"`
	TraceId         string `width:"128" charset:"utf8" nullable:"true" list:"user"`
	ProjectId       string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	ApiKeyId        string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	RouteId         string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	TargetId        string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	ModelId         string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	ProviderId      string `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	IsTest          bool   `nullable:"false" default:"false" list:"user"`
	Status          string `width:"16" charset:"ascii" nullable:"true" list:"user"`
	Success         bool   `nullable:"false" default:"false" list:"user"`
	ErrorCode       string `width:"64" charset:"ascii" nullable:"true" list:"user"`
	Hour            string `width:"32" charset:"ascii" nullable:"false" list:"user"`

	DecisionRequests          int    `nullable:"false" default:"0" list:"user"`
	DecisionOutcome           string `width:"32" charset:"ascii" nullable:"true" list:"user"`
	DecisionFailures          int    `nullable:"false" default:"0" list:"user"`
	DecisionTimeouts          int    `nullable:"false" default:"0" list:"user"`
	DecisionPriorityFallbacks int    `nullable:"false" default:"0" list:"user"`
	DecisionTokens            int    `nullable:"false" default:"0" list:"user"`
	DecisionCostMicro         int64  `nullable:"false" default:"0" list:"user"`
	AttemptsCount             int    `nullable:"false" default:"0" list:"user"`
	FallbackCount             int    `nullable:"false" default:"0" list:"user"`
	HealthSkippedCount        int    `nullable:"false" default:"0" list:"user"`

	InputTokens         int       `nullable:"false" default:"0" list:"user"`
	UncachedInputTokens int       `nullable:"false" default:"0" list:"user"`
	CachedReadTokens    int       `nullable:"false" default:"0" list:"user"`
	CacheWriteTokens    int       `nullable:"false" default:"0" list:"user"`
	OutputTokens        int       `nullable:"false" default:"0" list:"user"`
	ReasoningTokens     int       `nullable:"false" default:"0" list:"user"`
	CostMicro           int64     `nullable:"false" default:"0" list:"user"`
	Currency            string    `width:"8" charset:"ascii" nullable:"true" list:"user"`
	UsageSource         string    `width:"16" charset:"ascii" nullable:"true" list:"user"`
	LatencyMs           int       `nullable:"false" default:"0" list:"user"`
	TTFTMs              int       `nullable:"false" default:"0" list:"user"`
	StartedAt           time.Time `nullable:"true" list:"user"`
	SettledAt           time.Time `nullable:"true" list:"user"`
}

type SAiUsageLedgerManager struct {
	db.SModelBaseManager
}

var AiUsageLedgerManager *SAiUsageLedgerManager

func init() {
	AiUsageLedgerManager = &SAiUsageLedgerManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiUsageLedger{},
			"ai_usage_ledgers_tbl",
			"ai_usage_ledger",
			"ai_usage_ledgers",
		),
	}
	AiUsageLedgerManager.SetVirtualObject(AiUsageLedgerManager)
}

func normalizeUsageHour(t time.Time) string {
	if t.IsZero() {
		t = time.Now().UTC()
	}
	return t.UTC().Format("2006-01-02T15:00:00Z")
}

// SettleUsageLedger inserts one ledger row and (for non-test requests) adds its
// rollup in one transaction. Replaying the same request_id is a no-op.
func SettleUsageLedger(ctx context.Context, e engine.LedgerEntry) error {
	if strings.TrimSpace(e.RequestID) == "" {
		return errors.Error("settle usage: empty request_id")
	}
	hour := normalizeUsageHour(firstNonZeroTime(e.Hour, e.StartedAt))
	startedAt := e.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now().UTC()
	}
	settledAt := e.SettledAt
	if settledAt.IsZero() {
		settledAt = time.Now().UTC()
	}

	tx, err := sqlchemy.GetDB().Begin()
	if err != nil {
		return errors.Wrap(err, "begin usage settlement transaction")
	}
	rollback := func(e error) error {
		_ = tx.Rollback()
		return e
	}

	ledgerTable := AiUsageLedgerManager.TableSpec().Name()
	cols := []string{
		"request_id", "client_request_id", "trace_id", "project_id", "api_key_id",
		"route_id", "target_id", "model_id", "provider_id", "is_test", "status",
		"success", "error_code", "hour", "decision_requests", "decision_outcome",
		"decision_failures", "decision_timeouts", "decision_priority_fallbacks",
		"decision_tokens", "decision_cost_micro", "attempts_count", "fallback_count",
		"health_skipped_count", "input_tokens", "uncached_input_tokens",
		"cached_read_tokens", "cache_write_tokens", "output_tokens", "reasoning_tokens",
		"cost_micro", "currency", "usage_source", "latency_ms", "ttft_ms",
		"started_at", "settled_at",
	}
	args := []interface{}{
		e.RequestID, e.ClientRequestID, e.TraceID, e.ProjectID, e.APIKeyID, e.RouteID,
		e.TargetID, e.ModelID, e.ProviderID, e.IsTest, e.Status, e.Success,
		e.ErrorCode, hour, e.DecisionRequests, e.DecisionOutcome, e.DecisionFailures,
		e.DecisionTimeouts, e.DecisionPriorityFallbacks, e.DecisionTokens,
		e.DecisionCostMicro, e.AttemptsCount, e.FallbackCount, e.HealthSkippedCount,
		e.InputTokens, e.UncachedInputTokens, e.CachedReadTokens, e.CacheWriteTokens,
		e.OutputTokens, e.ReasoningTokens, e.CostMicro, e.Currency, e.UsageSource,
		e.LatencyMs, e.TTFTMs, startedAt, settledAt,
	}

	marks := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
	insertSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", ledgerTable, strings.Join(cols, ","), marks)
	if _, err := tx.Exec(insertSQL, args...); err != nil {
		// Duplicate request_id means it was already settled by this or another replica.
		n, cerr := AiUsageLedgerManager.Query("request_id").Equals("request_id", e.RequestID).CountWithError()
		if cerr == nil && n > 0 {
			_ = tx.Rollback()
			return nil
		}
		return rollback(errors.Wrap(err, "insert ai_usage_ledger"))
	}
	if !e.IsTest {
		if err := addRollupWithExec(tx, e, hour); err != nil {
			return rollback(err)
		}
		if err := addKeyCountersWithExec(tx, e, startedAt); err != nil {
			return rollback(err)
		}
		if err := addLatencyHistWithExec(tx, e, hour); err != nil {
			return rollback(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.Wrap(err, "commit usage settlement transaction")
	}
	return nil
}

func firstNonZeroTime(values ...time.Time) time.Time {
	for _, v := range values {
		if !v.IsZero() {
			return v
		}
	}
	return time.Time{}
}
