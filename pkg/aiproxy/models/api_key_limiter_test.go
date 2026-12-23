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
	"testing"
	"time"
)

func TestResolveCounterWindowUTC(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 35, 42, 0, time.UTC)
	minute := ResolveCounterWindow(CounterMetricRPM, "", now)
	if minute.WindowStart != "2026-12-18T10:35Z" || !minute.ResetAt.Equal(time.Date(2026, 12, 18, 10, 36, 0, 0, time.UTC)) {
		t.Fatalf("minute window = %+v", minute)
	}
	day := ResolveCounterWindow(counterMetricTokensDay, "day", now)
	if day.WindowStart != "2026-12-18" || !day.ResetAt.Equal(time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("day window = %+v", day)
	}
	month := ResolveCounterWindow(counterMetricCostMonth, "month", now)
	if month.WindowStart != "2026-12" || !month.ResetAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("month window = %+v", month)
	}
	total := ResolveCounterWindow(counterMetricTokensTotal, "total", now)
	if total.WindowStart != "total" || !total.ResetAt.IsZero() {
		t.Fatalf("total window = %+v", total)
	}
}

func TestQuotaCounterMetricAndBackoff(t *testing.T) {
	if got := quotaCounterMetric("cost", "day"); got != counterMetricCostDay {
		t.Fatalf("cost day = %q", got)
	}
	if got := quotaCounterMetric("tokens", "month"); got != counterMetricTokensMonth {
		t.Fatalf("tokens month = %q", got)
	}
	if d := backoffCooldown(3); d != 30*time.Second {
		t.Fatalf("backoff(3) = %v", d)
	}
	if d := backoffCooldown(10); d != healthMaxCooldown {
		t.Fatalf("backoff(10) = %v", d)
	}
}

func TestHealthEventDedupeKey(t *testing.T) {
	until := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	a := healthEventDedupeKey("key", "k1", HealthEventCooldownStarted, until, "req1")
	b := healthEventDedupeKey("key", "k1", HealthEventCooldownStarted, until, "req2")
	if a != b {
		t.Fatalf("cooldown dedupe should ignore request id: %q vs %q", a, b)
	}
	c := healthEventDedupeKey("key", "k1", HealthEventRecovered, time.Time{}, "req1")
	d := healthEventDedupeKey("key", "k1", HealthEventRecovered, time.Time{}, "req2")
	if c == d {
		t.Fatalf("recovered dedupe should include request id: %q", c)
	}
}

func TestLatencyBucketLabel(t *testing.T) {
	if got := LatencyBucketLabel(0); got != "le_50ms" {
		t.Fatalf("bucket 0 = %q", got)
	}
	if got := LatencyBucketLabel(100); got != "le_100ms" {
		t.Fatalf("bucket 100 = %q", got)
	}
	if got := LatencyBucketLabel(60001); got != "gt_60000ms" {
		t.Fatalf("bucket 60001 = %q", got)
	}
}
