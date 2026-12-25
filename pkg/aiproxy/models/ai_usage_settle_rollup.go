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
	"fmt"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
)

type rollupDelta struct {
	col   string
	value int64
}

// addRollupWithExec adds one ledger entry into the hourly rollup inside the
// settlement transaction. The caller guarantees request_id uniqueness.
func addRollupWithExec(exec sqlExecer, e engine.LedgerEntry, hour string) error {
	table := AiUsageRollupManager.TableSpec().Name()
	deltas := []rollupDelta{
		{"requests", 1},
		{"successes", boolToInt64(e.Success)},
		{"failures", boolToInt64(!e.Success)},
		{"attempts", int64(e.AttemptsCount)},
		{"fallback_count", int64(e.FallbackCount)},
		{"health_skipped_count", int64(e.HealthSkippedCount)},
		{"decision_requests", int64(e.DecisionRequests)},
		{"decision_failures", int64(e.DecisionFailures)},
		{"decision_timeouts", int64(e.DecisionTimeouts)},
		{"decision_priority_fallbacks", int64(e.DecisionPriorityFallbacks)},
		{"decision_tokens", int64(e.DecisionTokens)},
		{"decision_cost_micro", e.DecisionCostMicro},
		{"uncached_input_tokens", int64(e.UncachedInputTokens)},
		{"cached_read_tokens", int64(e.CachedReadTokens)},
		{"cache_write_tokens", int64(e.CacheWriteTokens)},
		{"output_tokens", int64(e.OutputTokens)},
		{"reasoning_tokens", int64(e.ReasoningTokens)},
		{"cost_micro", e.CostMicro},
		{"latency_ms_sum", int64(e.LatencyMs)},
		{"latency_ms_max", int64(e.LatencyMs)},
		{"ttft_ms_sum", int64(e.TTFTMs)},
	}

	setParts := make([]string, 0, len(deltas)+1)
	updateArgs := make([]interface{}, 0, len(deltas)+2+7)
	for _, d := range deltas {
		setParts = append(setParts, fmt.Sprintf("%s = %s + ?", d.col, d.col))
		updateArgs = append(updateArgs, d.value)
	}
	setParts = append(setParts, "updated_at = ?")
	updateArgs = append(updateArgs, time.Now().UTC())

	dims := []string{"hour", "project_id", "api_key_id", "route_id", "target_id", "model_id", "provider_id"}
	dimVals := []interface{}{hour, e.ProjectID, e.APIKeyID, e.RouteID, e.TargetID, e.ModelID, e.ProviderID}
	whereParts := make([]string, 0, len(dims))
	for _, d := range dims {
		whereParts = append(whereParts, fmt.Sprintf("%s = ?", d))
	}
	updateArgs = append(updateArgs, dimVals...)
	updateSQL := fmt.Sprintf("UPDATE %s SET %s WHERE %s", table, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
	res, err := exec.Exec(updateSQL, updateArgs...)
	if err != nil {
		return errors.Wrap(err, "update ai_usage_rollup")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}

	cols := append([]string{}, dims...)
	vals := append([]interface{}{}, dimVals...)
	for _, d := range deltas {
		cols = append(cols, d.col)
		vals = append(vals, d.value)
	}
	cols = append(cols, "currency", "updated_at")
	vals = append(vals, e.Currency, time.Now().UTC())
	marks := strings.TrimSuffix(strings.Repeat("?,", len(cols)), ",")
	insertSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", table, strings.Join(cols, ","), marks)
	if _, err := exec.Exec(insertSQL, vals...); err != nil {
		// Concurrent insert of the same dimension row: retry the additive update.
		res2, err2 := exec.Exec(updateSQL, updateArgs...)
		if err2 == nil {
			if n2, _ := res2.RowsAffected(); n2 > 0 {
				return nil
			}
		}
		return errors.Wrap(err, "insert ai_usage_rollup")
	}
	return nil
}

func boolToInt64(v bool) int64 {
	if v {
		return 1
	}
	return 0
}
