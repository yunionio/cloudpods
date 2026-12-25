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
	"reflect"
	"strings"
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestVirtualKeyResponseNeverReturnsCiphertext(t *testing.T) {
	manager := &SAiVirtualKeyManager{}
	vk := &SAiVirtualKey{VirtualKey: "aescfb64:ciphertext"}
	vk.Id = "id-1"

	if got := manager.virtualKeyForResponse(vk, false); got != "" || vk.VirtualKey != "" {
		t.Fatalf("get must clear ciphertext, got %q / model %q", got, vk.VirtualKey)
	}
	vk.VirtualKey = "aescfb64:ciphertext"
	if got := manager.virtualKeyForResponse(vk, true); got != "" || vk.VirtualKey != "" {
		t.Fatalf("list must clear ciphertext, got %q / model %q", got, vk.VirtualKey)
	}

	manager.pendingSecrets.Store("id-2", pendingSecret{value: "sk-plain123456", expiresAt: time.Now().Add(time.Minute)})
	vk.Id = "id-2"
	vk.VirtualKey = "aescfb64:ciphertext"
	if got := manager.virtualKeyForResponse(vk, false); got != "sk-plain123456" || vk.VirtualKey != got {
		t.Fatalf("create must return plaintext once, got %q / model %q", got, vk.VirtualKey)
	}
	vk.VirtualKey = "aescfb64:ciphertext"
	if got := manager.virtualKeyForResponse(vk, false); got != "" || vk.VirtualKey != "" {
		t.Fatalf("second read must be empty, got %q / model %q", got, vk.VirtualKey)
	}
}

func TestNormalizeAiRoutingModelWeight(t *testing.T) {
	cases := []struct {
		name    string
		in      *int
		want    int
		wantErr bool
	}{
		{"omitted", nil, 1, false},
		{"zero", intPtr(0), 0, true},
		{"one", intPtr(1), 1, false},
		{"hundred", intPtr(100), 100, false},
		{"negative", intPtr(-1), 0, true},
		{"too_big", intPtr(101), 0, true},
	}
	for _, c := range cases {
		got, err := normalizeAiRoutingModelWeight(c.in)
		if (err != nil) != c.wantErr {
			t.Fatalf("%s: err=%v wantErr=%v", c.name, err, c.wantErr)
		}
		if !c.wantErr && got != c.want {
			t.Fatalf("%s: got %d want %d", c.name, got, c.want)
		}
	}
	if got := normalizeAiRoutingModelPriority(0); got != 100 {
		t.Fatalf("default priority = %d want 100", got)
	}
	if got := normalizeAiRoutingModelPriority(5); got != 5 {
		t.Fatalf("priority = %d want 5", got)
	}
}

func intPtr(v int) *int { return &v }

func TestDisambiguateCandidateLabels(t *testing.T) {
	cands := []aiRoutingModelCandidate{
		{modelName: "gpt-4o", targetID: "target-aaa"},
		{modelName: "gpt-4o", targetID: "target-bbb"},
		{modelName: "qwen", targetID: "target-ccc"},
	}
	disambiguateCandidateLabels(cands)
	seen := map[string]bool{}
	for _, c := range cands {
		key := strings.ToLower(c.modelName)
		if seen[key] {
			t.Fatalf("duplicate candidate label %q", c.modelName)
		}
		seen[key] = true
	}
	if cands[0].modelName != "gpt-4o" {
		t.Fatalf("first candidate label changed: %q", cands[0].modelName)
	}
	if !strings.HasPrefix(cands[1].modelName, "gpt-4o#") {
		t.Fatalf("duplicate candidate should be disambiguated: %q", cands[1].modelName)
	}
	if cands[2].modelName != "qwen" {
		t.Fatalf("unique candidate label changed: %q", cands[2].modelName)
	}
}

func TestAiRoutingModelUpdateWeightValidation(t *testing.T) {
	rm := &SAiRoutingModel{}
	rm.SetModelManager(AiRoutingModelManager, rm)
	query := jsonutils.NewDict()

	zero := 0
	if _, err := rm.ValidateUpdateData(context.Background(), nil, query, &api.AiRoutingModelUpdateInput{Weight: &zero}); err == nil {
		t.Fatal("explicit weight=0 must be rejected on update")
	}
	neg := -1
	if _, err := rm.ValidateUpdateData(context.Background(), nil, query, &api.AiRoutingModelUpdateInput{Weight: &neg}); err == nil {
		t.Fatal("negative weight must be rejected on update")
	}
	tooBig := 101
	if _, err := rm.ValidateUpdateData(context.Background(), nil, query, &api.AiRoutingModelUpdateInput{Weight: &tooBig}); err == nil {
		t.Fatal("weight=101 must be rejected on update")
	}
	ok := 8
	if _, err := rm.ValidateUpdateData(context.Background(), nil, query, &api.AiRoutingModelUpdateInput{Weight: &ok}); err != nil {
		t.Fatalf("weight=8 should be accepted: %v", err)
	}
	if _, err := rm.ValidateUpdateData(context.Background(), nil, query, &api.AiRoutingModelUpdateInput{}); err != nil {
		t.Fatalf("omitted weight should be accepted: %v", err)
	}
}

func TestAiKeyWeightColumnOnly(t *testing.T) {
	k := &SAiKey{}
	if got := baseAiKeyWeight(k); got != 1 {
		t.Fatalf("default weight = %d want 1", got)
	}
	k.Weight = 7
	if got := baseAiKeyWeight(k); got != 7 {
		t.Fatalf("column weight = %d want 7", got)
	}
}

func TestAiKeyAcceptsModelExplicitAndExact(t *testing.T) {
	k := &SAiKey{
		AllowedModelKeys: []string{"gpt-4o"},
		BlockedModelKeys: []string{"gpt-4o"},
	}
	if aiKeyAcceptsModel(k, "gpt-4o") {
		t.Fatal("blocked model must be rejected even when allowed")
	}
	k.BlockedModelKeys = []string{"gpt-4o*"}
	if !aiKeyAcceptsModel(k, "gpt-4o") {
		t.Fatal("blocked entries are exact, not glob patterns")
	}
	k.BlockedModelKeys = []string{"other"}
	if !aiKeyAcceptsModel(k, "GPT-4O") {
		t.Fatal("allowed model should match case-insensitively")
	}
	if aiKeyAcceptsModel(k, "gpt-3.5") {
		t.Fatal("unlisted model should be rejected when allow list is set")
	}
}

func TestNormalizeModelKeyList(t *testing.T) {
	got := normalizeModelKeyList([]string{" a ", "A", "", "b"})
	want := []string{"a", "b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeModelKeyList = %v want %v", got, want)
	}
}

func TestVirtualKeyPrefixAndOneTimeSecret(t *testing.T) {
	vk := &SAiVirtualKey{VirtualKey: "sk-abcdefghijk"}
	if err := vk.sealVirtualKey(); err != nil {
		t.Fatalf("sealVirtualKey: %v", err)
	}
	if vk.SecretPrefix != "sk-abcde" {
		t.Fatalf("secret prefix = %q", vk.SecretPrefix)
	}
	if vk.VirtualKeyHash == "" || strings.HasPrefix(vk.VirtualKey, "sk-") {
		t.Fatalf("virtual key not sealed/hashed: %+v", vk)
	}
	if got := vk.GetVirtualKey(); got != "sk-abcdefghijk" {
		t.Fatalf("decrypted virtual key = %q", got)
	}

	manager := &SAiVirtualKeyManager{}
	manager.pendingSecrets.Store(vk.Id, pendingSecret{value: "sk-abcdefghijk", expiresAt: time.Now().Add(time.Minute)})
	if got := manager.createResponseSecret(vk.Id, true); got != "" {
		t.Fatalf("list must not return secret, got %q", got)
	}
	if got := manager.createResponseSecret(vk.Id, false); got != "sk-abcdefghijk" {
		t.Fatalf("create response secret = %q", got)
	}
	if got := manager.createResponseSecret(vk.Id, false); got != "" {
		t.Fatalf("secret must be one-time, got %q", got)
	}
}

func TestLegacyRouteMigrationHelpers(t *testing.T) {
	if !legacyRoutePatternOnly("", "claude-*") {
		t.Fatal("pattern-only legacy route should be detected")
	}
	if legacyRoutePatternOnly("claude", "claude-*") {
		t.Fatal("route with model_key must be preserved")
	}
	strategy, err := legacyRouteRouterStrategy(" m1 ", " Cost ", 8, api.AiRoutingRouterFallbackFailClosed)
	if err != nil {
		t.Fatalf("legacy strategy migration failed: %v", err)
	}
	if strategy.Type != api.AiRouteStrategyTypeDecision || strategy.ModelID != "m1" ||
		strategy.Preference != api.AiRoutingRouterPreferenceCost || strategy.TimeoutSeconds != 8 ||
		strategy.OnError != api.AiRouteStrategyOnErrorFail {
		t.Fatalf("strategy = %+v", strategy)
	}
	if _, err := legacyRouteRouterStrategy("", "", 0, ""); err == nil {
		t.Fatal("legacy router without decision model must fail migration")
	}
}

func TestLegacyAiKeyRoutingMigrationParser(t *testing.T) {
	allowed, blocked := parseLegacyAiKeyRouting(`{"allowed_model_keys":["gpt-4o"," qwen "],"blocked_model_keys":["bad"],"weight":9}`)
	if !reflect.DeepEqual(allowed, []string{"gpt-4o", " qwen "}) || !reflect.DeepEqual(blocked, []string{"bad"}) {
		t.Fatalf("parsed legacy routing = %v / %v", allowed, blocked)
	}
	if a, b := parseLegacyAiKeyRouting("not-json"); a != nil || b != nil {
		t.Fatalf("invalid legacy routing should be skipped: %v / %v", a, b)
	}
	if got, want := normalizeModelKeyList([]string{"gpt-4o", " GPT-4O ", "qwen"}), []string{"gpt-4o", "qwen"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeModelKeyList = %v want %v", got, want)
	}
}
