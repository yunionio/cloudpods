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
	"database/sql"
	"fmt"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

const (
	counterMetricTokensDay   = "tokens_day"
	counterMetricTokensMonth = "tokens_month"
	counterMetricTokensTotal = "tokens_total"
	counterMetricCostDay     = "cost_day"
	counterMetricCostMonth   = "cost_month"
	counterMetricCostTotal   = "cost_total"
)

// ApiKeyLimitError is a typed admission failure carrying public error code and reset info.
type ApiKeyLimitError struct {
	Code              string
	HTTPStatus        int
	RetryAfterSeconds int
	ResetAt           time.Time
	Message           string
}

func (e *ApiKeyLimitError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// CounterWindow describes the fixed window row and reset instant for a metric.
type CounterWindow struct {
	Metric      string
	WindowStart string
	WindowEnd   time.Time
	ResetAt     time.Time
}

func minuteStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
}

func dayStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// ResolveCounterWindow builds the fixed window key for a metric and UTC time.
func ResolveCounterWindow(metric, quotaWindow string, now time.Time) CounterWindow {
	now = now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	switch metric {
	case CounterMetricRPM, CounterMetricTPM:
		start := minuteStart(now)
		end := start.Add(time.Minute)
		return CounterWindow{
			Metric:      metric,
			WindowStart: start.Format("2006-01-02T15:04Z"),
			WindowEnd:   end,
			ResetAt:     end,
		}
	case counterMetricTokensDay, counterMetricCostDay:
		start := dayStart(now)
		end := start.AddDate(0, 0, 1)
		return CounterWindow{Metric: metric, WindowStart: start.Format("2006-01-02"), WindowEnd: end, ResetAt: end}
	case counterMetricTokensMonth, counterMetricCostMonth:
		start := monthStart(now)
		end := start.AddDate(0, 1, 0)
		return CounterWindow{Metric: metric, WindowStart: start.Format("2006-01"), WindowEnd: end, ResetAt: end}
	case counterMetricTokensTotal, counterMetricCostTotal:
		return CounterWindow{Metric: metric, WindowStart: "total"}
	default:
		_ = quotaWindow
		return CounterWindow{Metric: metric, WindowStart: now.Format("2006-01-02T15:04Z"), WindowEnd: now.Add(time.Minute), ResetAt: now.Add(time.Minute)}
	}
}

func quotaCounterMetric(unit, window string) string {
	prefix := "tokens"
	if unit == api.VirtualKeyQuotaUnitCost {
		prefix = "cost"
	}
	switch window {
	case api.VirtualKeyQuotaWindowDay:
		return prefix + "_day"
	case api.VirtualKeyQuotaWindowMonth:
		return prefix + "_month"
	default:
		return prefix + "_total"
	}
}

// IncrementCounterAndGet increments a counter atomically and returns the new value.
func IncrementCounterAndGet(ctx context.Context, apiKeyId, metric, windowStart string, windowEnd time.Time, delta int64) (int64, error) {
	_ = ctx
	if apiKeyId == "" || metric == "" || windowStart == "" {
		return 0, fmt.Errorf("increment counter: missing key")
	}
	tx, err := sqlchemy.GetDB().Begin()
	if err != nil {
		return 0, errors.Wrap(err, "begin counter transaction")
	}
	defer func() { _ = tx.Rollback() }()
	if err := incrementCounterWithExec(tx, apiKeyId, metric, windowStart, windowEnd, delta); err != nil {
		return 0, err
	}
	var value int64
	row := tx.QueryRow(
		fmt.Sprintf("SELECT value FROM %s WHERE api_key_id = ? AND metric = ? AND window_start = ?", AiApiKeyCounterManager.TableSpec().Name()),
		apiKeyId, metric, windowStart,
	)
	if err := row.Scan(&value); err != nil {
		if err == sql.ErrNoRows {
			return delta, nil
		}
		return 0, errors.Wrap(err, "select counter value")
	}
	if err := tx.Commit(); err != nil {
		return 0, errors.Wrap(err, "commit counter transaction")
	}
	return value, nil
}

// AdmitVirtualKeyRequest performs admission checks: soft TPM/quota based on settled
// usage, then atomic fixed-window RPM increment.
func AdmitVirtualKeyRequest(ctx context.Context, apiKeyId string, now time.Time) error {
	apiKeyId = strings.TrimSpace(apiKeyId)
	if apiKeyId == "" {
		return nil
	}
	vk := &SAiVirtualKey{}
	if err := AiVirtualKeyManager.Query().Equals("id", apiKeyId).First(vk); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return errors.Wrap(err, "load ai_virtual_key for limiter")
	}
	lim := vk.Limits
	if lim == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if lim.TokensPerMinute > 0 {
		win := ResolveCounterWindow(CounterMetricTPM, "", now)
		used, err := GetCounterValue(ctx, apiKeyId, win.Metric, win.WindowStart)
		if err != nil {
			return errors.Wrap(err, "read tpm counter")
		}
		if used >= int64(lim.TokensPerMinute) {
			retry := int(time.Until(win.ResetAt).Seconds())
			if retry < 1 {
				retry = 1
			}
			return &ApiKeyLimitError{
				Code:              engine.ErrCodeRateLimitExceeded,
				HTTPStatus:        429,
				RetryAfterSeconds: retry,
				Message:           fmt.Sprintf("tokens per minute limit exceeded (settled usage %d/%d)", used, lim.TokensPerMinute),
			}
		}
	}
	if lim.Quota != nil && lim.Quota.Amount > 0 {
		quota, err := api.NormalizeVirtualKeyQuota(lim.Quota)
		if err != nil {
			return errors.Wrap(err, "normalize quota")
		}
		if quota != nil {
			metric := quotaCounterMetric(quota.Unit, quota.Window)
			win := ResolveCounterWindow(metric, quota.Window, now)
			used, err := GetCounterValue(ctx, apiKeyId, win.Metric, win.WindowStart)
			if err != nil {
				return errors.Wrap(err, "read quota counter")
			}
			if used >= quota.Amount {
				resetAt := win.ResetAt
				if quota.Window == api.VirtualKeyQuotaWindowTotal {
					resetAt = time.Time{}
				}
				return &ApiKeyLimitError{
					Code:       engine.ErrCodeQuotaExceeded,
					HTTPStatus: 429,
					ResetAt:    resetAt,
					Message:    fmt.Sprintf("%s quota exceeded (%d/%d)", quota.Unit, used, quota.Amount),
				}
			}
		}
	}
	if lim.RequestsPerMinute > 0 {
		win := ResolveCounterWindow(CounterMetricRPM, "", now)
		value, err := IncrementCounterAndGet(ctx, apiKeyId, win.Metric, win.WindowStart, win.WindowEnd, 1)
		if err != nil {
			return errors.Wrap(err, "increment rpm counter")
		}
		if value > int64(lim.RequestsPerMinute) {
			retry := int(time.Until(win.ResetAt).Seconds())
			if retry < 1 {
				retry = 1
			}
			return &ApiKeyLimitError{
				Code:              engine.ErrCodeRateLimitExceeded,
				HTTPStatus:        429,
				RetryAfterSeconds: retry,
				Message:           fmt.Sprintf("requests per minute limit exceeded (%d/%d)", value, lim.RequestsPerMinute),
			}
		}
	}
	return nil
}

// addKeyCountersWithExec advances settled token/cost counters inside the ledger transaction.
func addKeyCountersWithExec(tx *sql.Tx, e engine.LedgerEntry, now time.Time) error {
	if e.IsTest || strings.TrimSpace(e.APIKeyID) == "" {
		return nil
	}
	tokens := int64(e.InputTokens + e.OutputTokens)
	if e.InputTokens == 0 && e.UncachedInputTokens+e.CachedReadTokens+e.CacheWriteTokens > 0 {
		tokens = int64(e.UncachedInputTokens + e.CachedReadTokens + e.CacheWriteTokens + e.OutputTokens)
	}
	cost := e.CostMicro + e.DecisionCostMicro
	if tokens != 0 {
		win := ResolveCounterWindow(CounterMetricTPM, "", now)
		if err := incrementCounterWithExec(tx, e.APIKeyID, win.Metric, win.WindowStart, win.WindowEnd, tokens); err != nil {
			return errors.Wrap(err, "increment tpm counter")
		}
		for _, metric := range []string{counterMetricTokensDay, counterMetricTokensMonth, counterMetricTokensTotal} {
			w := ResolveCounterWindow(metric, "", now)
			if err := incrementCounterWithExec(tx, e.APIKeyID, w.Metric, w.WindowStart, w.WindowEnd, tokens); err != nil {
				return errors.Wrap(err, "increment tokens counter")
			}
		}
	}
	if cost != 0 {
		for _, metric := range []string{counterMetricCostDay, counterMetricCostMonth, counterMetricCostTotal} {
			w := ResolveCounterWindow(metric, "", now)
			if err := incrementCounterWithExec(tx, e.APIKeyID, w.Metric, w.WindowStart, w.WindowEnd, cost); err != nil {
				return errors.Wrap(err, "increment cost counter")
			}
		}
	}
	return nil
}

// DBLimiter implements engine.Limiter against the shared counters table.
type DBLimiter struct{}

func (DBLimiter) Admit(ctx context.Context, apiKeyID string, now time.Time) error {
	return AdmitVirtualKeyRequest(ctx, apiKeyID, now)
}

// VirtualKeyQuotaUsage returns current settled usage and window reset for an API key quota.
func VirtualKeyQuotaUsage(vk *SAiVirtualKey, now time.Time) (used int64, amount int64, resetAt time.Time, err error) {
	if vk == nil || vk.Limits == nil || vk.Limits.Quota == nil {
		return 0, 0, time.Time{}, nil
	}
	quota, err := api.NormalizeVirtualKeyQuota(vk.Limits.Quota)
	if err != nil || quota == nil {
		return 0, 0, time.Time{}, err
	}
	metric := quotaCounterMetric(quota.Unit, quota.Window)
	win := ResolveCounterWindow(metric, quota.Window, now)
	used, err = GetCounterValue(context.Background(), vk.Id, metric, win.WindowStart)
	if err != nil {
		return 0, 0, time.Time{}, err
	}
	resetAt = win.ResetAt
	if quota.Window == api.VirtualKeyQuotaWindowTotal {
		resetAt = time.Time{}
	}
	return used, quota.Amount, resetAt, nil
}
