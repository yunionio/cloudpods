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
	"strings"
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func newTestPriorityKey(id, name string, priority, weight int) *SAiKey {
	k := &SAiKey{
		Secret:   "sk-test-" + id,
		Priority: priority,
		Weight:   weight,
	}
	k.Id = id
	k.Name = name
	k.SetEnabled(true)
	return k
}

func testKeyList(keys ...*SAiKey) []SAiKey {
	out := make([]SAiKey, len(keys))
	for i := range keys {
		out[i] = *keys[i]
	}
	return out
}

func TestAiKeyPriorityDefaultsAndBoundaries(t *testing.T) {
	if got := baseAiKeyPriority(&SAiKey{}); got != AiKeyDefaultPriority {
		t.Fatalf("default priority = %d, want %d", got, AiKeyDefaultPriority)
	}
	if got := baseAiKeyWeight(&SAiKey{}); got != 1 {
		t.Fatalf("default weight = %d, want 1", got)
	}
	if got := effectiveAiKeyWeight(&SAiKey{Priority: 1, Weight: 7}); got != 7 {
		t.Fatalf("effective weight = %d, want 7", got)
	}
	if got := effectiveAiKeyWeight(&SAiKey{Weight: 0}); got != 0 {
		t.Fatalf("zero effective weight = %d, want 0", got)
	}

	cases := []struct {
		in      int
		want    int
		wantErr bool
	}{
		{0, AiKeyDefaultPriority, false},
		{1, 1, false},
		{1000, 1000, false},
		{-1, 0, true},
		{1001, 0, true},
	}
	for _, c := range cases {
		got, err := normalizeAiKeyPriority(c.in)
		if (err != nil) != c.wantErr {
			t.Fatalf("normalize priority %d err=%v wantErr=%v", c.in, err, c.wantErr)
		}
		if !c.wantErr && got != c.want {
			t.Fatalf("normalize priority %d = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestAiKeyUpdatePriorityAndWeightValidation(t *testing.T) {
	k := &SAiKey{}
	k.SetModelManager(AiKeyManager, k)
	query := jsonutils.NewDict()

	// Omitted fields must remain accepted (leave stored values unchanged).
	if _, err := k.ValidateUpdateData(context.Background(), nil, query, &api.AiKeyUpdateInput{}); err != nil {
		t.Fatalf("omitted priority/weight should be accepted: %v", err)
	}
	zero := 0
	neg := -1
	maxPriority := 1000
	tooBigPriority := 1001
	maxWeight := 100
	tooBigWeight := 101
	badPriority := []int{zero, neg, tooBigPriority}
	for _, v := range badPriority {
		val := v
		if _, err := k.ValidateUpdateData(context.Background(), nil, query, &api.AiKeyUpdateInput{Priority: &val}); err == nil {
			t.Fatalf("priority=%d must be rejected on update", v)
		}
	}
	badWeight := []int{zero, neg, tooBigWeight}
	for _, v := range badWeight {
		val := v
		if _, err := k.ValidateUpdateData(context.Background(), nil, query, &api.AiKeyUpdateInput{Weight: &val}); err == nil {
			t.Fatalf("weight=%d must be rejected on update", v)
		}
	}
	one := 1
	if _, err := k.ValidateUpdateData(context.Background(), nil, query, &api.AiKeyUpdateInput{Priority: &one, Weight: &one}); err != nil {
		t.Fatalf("valid priority/weight rejected: %v", err)
	}
	if _, err := k.ValidateUpdateData(context.Background(), nil, query, &api.AiKeyUpdateInput{Priority: &maxPriority, Weight: &maxWeight}); err != nil {
		t.Fatalf("boundary priority/weight rejected: %v", err)
	}
}

func TestSelectUpstreamAPIKeyPriorityTier(t *testing.T) {
	resetAiKeyHealthForTest()
	a := newTestPriorityKey("key-a", "A", 10, 1)
	b := newTestPriorityKey("key-b", "B", 100, 1)
	keys := testKeyList(a, b)
	for _, pick := range []int{0, 99} {
		got, err := selectUpstreamAPIKeyFromKeys(keys, "gpt-4o", nil, func(int) int { return pick })
		if err != nil {
			t.Fatalf("select err: %v", err)
		}
		if got.AiKeyId != "key-a" {
			t.Fatalf("healthy high priority key not picked: %+v", got)
		}
	}

	got, err := selectUpstreamAPIKeyFromKeys(keys, "gpt-4o", map[string]bool{"key-a": true}, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b" {
		t.Fatalf("downgrade after high-priority exclude = %+v err=%v", got, err)
	}
}

func TestSelectUpstreamAPIKeySameTierWeightedWithoutReplacement(t *testing.T) {
	resetAiKeyHealthForTest()
	a := newTestPriorityKey("key-a", "A", 10, 80)
	c := newTestPriorityKey("key-c", "C", 10, 20)
	b := newTestPriorityKey("key-b", "B", 100, 1)
	keys := testKeyList(a, c, b)

	// r=79 falls in A's 0..79 weight range; r=80 falls in C's 80..99 range.
	got, err := selectUpstreamAPIKeyFromKeys(keys, "m", nil, func(int) int { return 79 })
	if err != nil || got.AiKeyId != "key-a" {
		t.Fatalf("weighted pick r=79 = %+v err=%v, want key-a", got, err)
	}
	got, err = selectUpstreamAPIKeyFromKeys(keys, "m", nil, func(int) int { return 80 })
	if err != nil || got.AiKeyId != "key-c" {
		t.Fatalf("weighted pick r=80 = %+v err=%v, want key-c", got, err)
	}

	// Once A is tried, C remains in the current priority tier before backup B.
	got, err = selectUpstreamAPIKeyFromKeys(keys, "m", map[string]bool{"key-a": true}, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-c" {
		t.Fatalf("same-tier retry = %+v err=%v, want key-c", got, err)
	}
	// After both top-tier keys are tried, fall back to B.
	got, err = selectUpstreamAPIKeyFromKeys(keys, "m", map[string]bool{"key-a": true, "key-c": true}, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b" {
		t.Fatalf("downgrade after top tier exhausted = %+v err=%v, want key-b", got, err)
	}

	// Full failover chain order must respect priority tiers.
	exclude := map[string]bool{}
	order := make([]string, 0, 3)
	rng := func(int) int { return 0 }
	for i := 0; i < 3; i++ {
		picked, err := selectUpstreamAPIKeyFromKeys(keys, "m", exclude, rng)
		if err != nil {
			t.Fatalf("chain pick %d: %v", i, err)
		}
		order = append(order, picked.AiKeyId)
		exclude[picked.AiKeyId] = true
	}
	if order[0] != "key-a" || order[1] != "key-c" || order[2] != "key-b" {
		t.Fatalf("failover order = %v, want [key-a key-c key-b]", order)
	}
}

func TestSelectUpstreamAPIKeyHealthAndModelFilters(t *testing.T) {
	resetAiKeyHealthForTest()
	a := newTestPriorityKey("key-a", "A", 10, 1)
	c := newTestPriorityKey("key-c", "C", 10, 1)
	b := newTestPriorityKey("key-b", "B", 100, 1)

	a.HealthStatus = HealthStatusInvalid
	keys := testKeyList(a, c, b)
	got, err := selectUpstreamAPIKeyFromKeys(keys, "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-c" {
		t.Fatalf("invalid top-tier key should be skipped, got %+v err=%v", got, err)
	}

	c.HealthStatus = HealthStatusQuotaExhausted
	got, err = selectUpstreamAPIKeyFromKeys(testKeyList(a, c, b), "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b" {
		t.Fatalf("invalid+quota top tier should downgrade to B, got %+v err=%v", got, err)
	}

	c.HealthStatus = HealthStatusActive
	c.CooldownUntil = time.Now().Add(time.Minute)
	got, err = selectUpstreamAPIKeyFromKeys(testKeyList(a, c, b), "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b" {
		t.Fatalf("cooldown top tier should downgrade to B, got %+v err=%v", got, err)
	}

	// Model allow/block is combined with priority: blocked beats allowed and
	// skips the high-priority key.
	c.CooldownUntil = time.Time{}
	m := newTestPriorityKey("key-m", "M", 10, 1)
	m.AllowedModelKeys = []string{"m"}
	m.BlockedModelKeys = []string{"m"}
	b2 := newTestPriorityKey("key-b2", "B2", 100, 1)
	got, err = selectUpstreamAPIKeyFromKeys(testKeyList(m, b2), "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b2" {
		t.Fatalf("blocked model key should skip high priority key, got %+v err=%v", got, err)
	}
	m.BlockedModelKeys = nil
	m.AllowedModelKeys = []string{"other"}
	got, err = selectUpstreamAPIKeyFromKeys(testKeyList(m, b2), "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != "key-b2" {
		t.Fatalf("non-matching allow list should skip high priority key, got %+v err=%v", got, err)
	}
}

func TestSelectUpstreamAPIKeyLegacyCooldownAndErrors(t *testing.T) {
	resetAiKeyHealthForTest()
	a := newTestPriorityKey("key-cd", "A", 10, 1)
	b := newTestPriorityKey("key-backup", "B", 100, 1)
	for i := 0; i < aiKeyHealthCooldownAfter; i++ {
		RecordAiKeyFailure(a.Id, 429)
	}
	got, err := selectUpstreamAPIKeyFromKeys(testKeyList(a, b), "m", nil, func(int) int { return 0 })
	if err != nil || got.AiKeyId != b.Id {
		t.Fatalf("legacy cooldown should fail over to backup, got %+v err=%v", got, err)
	}

	// All keys unavailable returns the existing no-available-backend error.
	a.HealthStatus = HealthStatusInvalid
	b.HealthStatus = HealthStatusQuotaExhausted
	_, err = selectUpstreamAPIKeyFromKeys(testKeyList(a, b), "m", nil, func(int) int { return 0 })
	if err == nil || !strings.Contains(err.Error(), "no available backend") {
		t.Fatalf("all unavailable err = %v", err)
	}
	if !strings.Contains(err.Error(), "invalid") || !strings.Contains(err.Error(), "quota_exhausted") {
		t.Fatalf("error should include skip reasons: %v", err)
	}

	// No key with secret returns the existing guidance error.
	empty1 := newTestPriorityKey("empty-1", "E1", 10, 1)
	empty1.Secret = ""
	_, err = selectUpstreamAPIKeyFromKeys(testKeyList(empty1), "m", nil, func(int) int { return 0 })
	if err == nil || !strings.Contains(err.Error(), "add an enabled ai_key with secret") {
		t.Fatalf("no secret err = %v", err)
	}
}

type fakePriorityMigrationResult struct {
	affected int64
}

func (r fakePriorityMigrationResult) LastInsertId() (int64, error) { return 0, nil }
func (r fakePriorityMigrationResult) RowsAffected() (int64, error) { return r.affected, nil }

func TestMigrateAiKeyPriorityBackfillsLegacyRows(t *testing.T) {
	var gotQuery string
	var gotArgs []interface{}
	err := runAiKeyPriorityMigration(func(query string, args ...interface{}) (sql.Result, error) {
		gotQuery = query
		gotArgs = args
		return fakePriorityMigrationResult{affected: 3}, nil
	})
	if err != nil {
		t.Fatalf("migrate priority: %v", err)
	}
	if !strings.Contains(gotQuery, "set priority = ? where priority is null or priority <= 0") {
		t.Fatalf("unexpected migration query: %s", gotQuery)
	}
	if len(gotArgs) != 1 || gotArgs[0] != AiKeyDefaultPriority {
		t.Fatalf("migration args = %#v, want [%d]", gotArgs, AiKeyDefaultPriority)
	}
}

func TestSelectUpstreamAPIKeyRecoversAfterPersistedCooldownExpires(t *testing.T) {
	resetAiKeyHealthForTest()
	a := newTestPriorityKey("key-a", "A", 10, 1)
	b := newTestPriorityKey("key-b", "B", 100, 1)
	a.HealthStatus = HealthStatusCooldown
	a.CooldownUntil = time.Now().Add(-time.Second)
	got, err := selectUpstreamAPIKeyFromKeys(testKeyList(a, b), "m", nil, func(int) int { return 0 })
	if err != nil {
		t.Fatalf("select after cooldown expiry: %v", err)
	}
	if got.AiKeyId != "key-a" {
		t.Fatalf("expired cooldown high-priority key should recover, got %+v", got)
	}
	if health := deriveAiKeyHealth(a); health.Status != HealthStatusActive {
		t.Fatalf("expired persisted cooldown status = %q, want active", health.Status)
	}
}
