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
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"yunion.io/x/onecloud/pkg/mcclient"
)

type capturedResourceHealthEvent struct {
	scopeType   string
	scopeID     string
	eventType   string
	reasonClass string
	reason      string
	until       time.Time
	requestID   string
}

func TestHealthActionIDLength(t *testing.T) {
	userCred := &mcclient.SSimpleToken{UserId: strings.Repeat("u", 64)}
	prefixes := []string{
		"dis-model", "en-model", "upd-model",
		"dis-provider", "en-provider", "upd-provider",
		"dis-route", "en-route", "upd-route",
		"dis-target", "en-target", "upd-target", "set-target",
		"dis-key", "en-key", "upd-key",
	}
	for _, prefix := range prefixes {
		got := healthActionID(prefix, userCred)
		if len(got) > healthActionIDMaxLen {
			t.Fatalf("action id for %q too long (%d): %s", prefix, len(got), got)
		}
		if !strings.HasPrefix(got, prefix+"-") {
			t.Fatalf("action id %q does not start with prefix %q", got, prefix)
		}
	}
	if got := healthActionID("dis-model", nil); len(got) > healthActionIDMaxLen {
		t.Fatalf("nil user action id too long: %s", got)
	}
}

func TestNextResourceStateEventType(t *testing.T) {
	cases := []struct {
		name       string
		enabled    bool
		latest     string
		wantEvent  string
		wantChange bool
	}{
		{"first disable", false, "", HealthEventDisabled, true},
		{"repeat disable", false, HealthEventDisabled, "", false},
		{"recover after disable", true, HealthEventDisabled, HealthEventRecovered, true},
		{"repeat enabled", true, HealthEventRecovered, "", false},
		{"first enable without event", true, "", "", false},
		{"disable after recovered", false, HealthEventRecovered, HealthEventDisabled, true},
	}
	for _, c := range cases {
		event, changed := nextResourceStateEventType(c.enabled, c.latest)
		if event != c.wantEvent || changed != c.wantChange {
			t.Fatalf("%s: got (%q,%v), want (%q,%v)", c.name, event, changed, c.wantEvent, c.wantChange)
		}
	}
}

func TestSyncResourceEnabledHealthEventTransitions(t *testing.T) {
	origWrite := writeResourceHealthEvent
	origLatest := latestResourceHealthEvent
	defer func() {
		writeResourceHealthEvent = origWrite
		latestResourceHealthEvent = origLatest
	}()

	latest := ""
	latestClassArgs := [][2]string{}
	latestResourceHealthEvent = func(scopeType, scopeID, disabledClass, enabledClass string) (string, error) {
		latestClassArgs = append(latestClassArgs, [2]string{disabledClass, enabledClass})
		return latest, nil
	}
	events := make([]capturedResourceHealthEvent, 0, 4)
	writeResourceHealthEvent = func(scopeType, scopeID, eventType, reasonClass, reason string, until time.Time, requestID string) error {
		events = append(events, capturedResourceHealthEvent{
			scopeType: scopeType, scopeID: scopeID, eventType: eventType,
			reasonClass: reasonClass, reason: reason, until: until, requestID: requestID,
		})
		return nil
	}

	if err := syncResourceEnabledHealthEvent(HealthScopeModel, "m1", false, "model disabled", "act-1"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].eventType != HealthEventDisabled ||
		events[0].scopeType != HealthScopeModel || events[0].scopeID != "m1" ||
		events[0].reasonClass != HealthReasonClassModelDisabled || events[0].requestID != "act-1" {
		t.Fatalf("unexpected disable event: %#v", events)
	}
	if len(latestClassArgs) != 1 || latestClassArgs[0][0] != HealthReasonClassModelDisabled ||
		latestClassArgs[0][1] != HealthReasonClassModelEnabled {
		t.Fatalf("unexpected reason classes queried: %#v", latestClassArgs)
	}

	latest = HealthEventDisabled
	events = events[:0]
	if err := syncResourceEnabledHealthEvent(HealthScopeModel, "m1", false, "repeat", "act-2"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("repeat disable should not write event: %#v", events)
	}

	if err := syncResourceEnabledHealthEvent(HealthScopeModel, "m1", true, "model enabled", "act-3"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].eventType != HealthEventRecovered ||
		events[0].reasonClass != HealthReasonClassModelEnabled || events[0].requestID != "act-3" {
		t.Fatalf("unexpected recovery event: %#v", events)
	}

	latest = HealthEventRecovered
	events = events[:0]
	if err := syncResourceEnabledHealthEvent(HealthScopeModel, "m1", true, "repeat", "act-4"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("repeat enable should not write event: %#v", events)
	}
}

func TestRecordResourceEnabledHealthEventScopes(t *testing.T) {
	origWrite := writeResourceHealthEvent
	origLatest := latestResourceHealthEvent
	defer func() {
		writeResourceHealthEvent = origWrite
		latestResourceHealthEvent = origLatest
	}()
	latestResourceHealthEvent = func(scopeType, scopeID, disabledClass, enabledClass string) (string, error) {
		return "", nil
	}
	events := make([]capturedResourceHealthEvent, 0, 8)
	writeResourceHealthEvent = func(scopeType, scopeID, eventType, reasonClass, reason string, until time.Time, requestID string) error {
		events = append(events, capturedResourceHealthEvent{
			scopeType: scopeType, scopeID: scopeID, eventType: eventType,
			reasonClass: reasonClass, reason: reason, requestID: requestID,
		})
		return nil
	}

	model := &SAiModel{ModelKey: "deepseek-chat"}
	model.Id = "m1"
	model.Name = "deepseek-chat"
	if err := recordModelEnabledHealthEvent(model, false, "act-1"); err != nil {
		t.Fatal(err)
	}
	provider := &SAiProvider{ProviderKey: "opencode"}
	provider.Id = "p1"
	provider.Name = "OpenCode"
	if err := recordProviderEnabledHealthEvent(provider, false, "act-2"); err != nil {
		t.Fatal(err)
	}
	routing := &SAiRouting{ModelKey: "opencode-test"}
	routing.Id = "r1"
	routing.Name = "opencode-test"
	if err := recordRoutingEnabledHealthEvent(routing, false, "act-3"); err != nil {
		t.Fatal(err)
	}
	target := &SAiRoutingModel{AiRoutingId: "r1", AiModelId: "m1"}
	target.Id = "t1"
	target.Name = "target-1"
	if err := recordRoutingTargetEnabledHealthEvent(target, false, "act-4"); err != nil {
		t.Fatal(err)
	}
	key := &SAiKey{}
	key.Id = "k1"
	key.Name = "key-1"
	if err := recordKeyEnabledHealthEvent(key, false, "act-5"); err != nil {
		t.Fatal(err)
	}

	want := []struct {
		scopeType   string
		scopeID     string
		eventType   string
		reasonClass string
		reasonPart  string
	}{
		{HealthScopeModel, "m1", HealthEventDisabled, HealthReasonClassModelDisabled, "deepseek-chat"},
		{HealthScopeProvider, "p1", HealthEventDisabled, HealthReasonClassProviderDisabled, "OpenCode"},
		{HealthScopeRoute, "r1", HealthEventDisabled, HealthReasonClassRouteDisabled, "opencode-test"},
		{HealthScopeRouteTarget, "t1", HealthEventDisabled, HealthReasonClassRoutingTargetDisabled, "target-1"},
		{HealthScopeKey, "k1", HealthEventDisabled, HealthReasonClassKeyDisabled, "key-1"},
	}
	if len(events) != len(want) {
		t.Fatalf("events = %#v", events)
	}
	for i := range want {
		e := events[i]
		w := want[i]
		if e.scopeType != w.scopeType || e.scopeID != w.scopeID || e.eventType != w.eventType ||
			e.reasonClass != w.reasonClass || !strings.Contains(e.reason, w.reasonPart) {
			t.Fatalf("event %d = %#v, want %#v", i, e, w)
		}
	}
}

func TestSanitizeHealthReasonTruncatesRunes(t *testing.T) {
	reason := strings.Repeat("中", healthErrorMaxLen+20)
	got := sanitizeHealthReason(reason)
	if !utf8.ValidString(got) {
		t.Fatal("sanitized reason is not valid UTF-8")
	}
	if count := utf8.RuneCountInString(got); count != healthErrorMaxLen {
		t.Fatalf("rune count = %d, want %d", count, healthErrorMaxLen)
	}
}
