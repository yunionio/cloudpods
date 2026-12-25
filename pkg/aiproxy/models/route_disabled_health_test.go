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

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestCollectAffectedRouteIDsForModels(t *testing.T) {
	bindings := []SAiRoutingModel{
		{AiRoutingId: "route-target", AiModelId: "m1"},
		{AiRoutingId: "route-target", AiModelId: "m1"},
		{AiRoutingId: "route-unrelated", AiModelId: "m2"},
	}
	routings := []SAiRouting{
		{Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypeDecision, ModelID: "dm"}},
		{Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypeDecision, ModelID: "other"}},
	}
	routings[0].Id = "route-strategy"
	routings[1].Id = "route-other-strategy"
	routings = append(routings, SAiRouting{Strategy: &api.AiRouteStrategy{Type: api.AiRouteStrategyTypeDecision, ModelID: "dm"}})
	routings[2].Id = "route-target"

	got := collectAffectedRouteIDsForModels(map[string]bool{"m1": true, "dm": true}, bindings, routings)
	if len(got) != 2 || got[0] != "route-strategy" || got[1] != "route-target" {
		t.Fatalf("affected routes = %#v", got)
	}
	if empty := collectAffectedRouteIDsForModels(map[string]bool{}, bindings, routings); len(empty) != 0 {
		t.Fatalf("expected no routes for empty models, got %#v", empty)
	}
}

type capturedDisabledHealthEvent struct {
	scopeType   string
	scopeID     string
	eventType   string
	reasonClass string
	reason      string
	until       time.Time
	requestID   string
}

func TestRecordDisabledHealthEventsForModelAndProvider(t *testing.T) {
	origWrite := writeRouteDisabledHealthEvent
	origRouteIDs := routeIDsAffectedByModelIDs
	origModelIDs := modelIDsForAiProvider
	defer func() {
		writeRouteDisabledHealthEvent = origWrite
		routeIDsAffectedByModelIDs = origRouteIDs
		modelIDsForAiProvider = origModelIDs
	}()

	events := make([]capturedDisabledHealthEvent, 0, 4)
	writeRouteDisabledHealthEvent = func(scopeType, scopeID, eventType, reasonClass, reason string, until time.Time, requestID string) error {
		events = append(events, capturedDisabledHealthEvent{
			scopeType: scopeType, scopeID: scopeID, eventType: eventType,
			reasonClass: reasonClass, reason: reason, until: until, requestID: requestID,
		})
		return nil
	}
	var queriedRouteModels []string
	routeIDsAffectedByModelIDs = func(modelIDs []string) ([]string, error) {
		queriedRouteModels = append([]string(nil), modelIDs...)
		return []string{"route-1", "route-1"}, nil
	}
	var queriedProviderID string
	modelIDsForAiProvider = func(providerID string) ([]string, error) {
		queriedProviderID = providerID
		return []string{"m1", "m2"}, nil
	}

	model := &SAiModel{ModelKey: "deepseek-chat"}
	model.Id = "m1"
	actionID := disabledHealthActionID("disable-ai-model", nil)
	if !strings.HasPrefix(actionID, "disable-ai-model-") {
		t.Fatalf("unexpected action id %q", actionID)
	}
	if err := recordModelDisabledHealthEvents(model, actionID); err != nil {
		t.Fatalf("record model disabled: %v", err)
	}
	if len(queriedRouteModels) != 1 || queriedRouteModels[0] != "m1" {
		t.Fatalf("queried model ids = %#v", queriedRouteModels)
	}
	if len(events) != 1 {
		t.Fatalf("model events = %#v", events)
	}
	if events[0].scopeType != HealthScopeRouteStrategy || events[0].scopeID != "route-1" ||
		events[0].eventType != HealthEventDisabled || events[0].reasonClass != HealthReasonClassModelDisabled ||
		events[0].requestID != actionID || !strings.Contains(events[0].reason, "deepseek-chat") {
		t.Fatalf("unexpected model event: %#v", events[0])
	}

	events = events[:0]
	provider := &SAiProvider{ProviderKey: "opencode"}
	provider.Id = "provider-1"
	providerActionID := disabledHealthActionID("disable-ai-provider", nil)
	if err := recordProviderDisabledHealthEvents(provider, providerActionID); err != nil {
		t.Fatalf("record provider disabled: %v", err)
	}
	if queriedProviderID != "provider-1" {
		t.Fatalf("queried provider = %q", queriedProviderID)
	}
	if len(queriedRouteModels) != 2 || queriedRouteModels[0] != "m1" || queriedRouteModels[1] != "m2" {
		t.Fatalf("provider model ids = %#v", queriedRouteModels)
	}
	if len(events) != 1 {
		t.Fatalf("provider events = %#v", events)
	}
	if events[0].eventType != HealthEventDisabled || events[0].reasonClass != HealthReasonClassProviderDisabled ||
		events[0].requestID != providerActionID || !strings.Contains(events[0].reason, "opencode") {
		t.Fatalf("unexpected provider event: %#v", events[0])
	}

	events = events[:0]
	target := &SAiRoutingModel{AiRoutingId: "route-1", AiModelId: "m1"}
	target.Id = "target-row-1"
	target.Name = "target-1"
	targetActionID := disabledHealthActionID("disable-ai-routing-target", nil)
	recordRoutingTargetDisabledHealthEvent(target, targetActionID)
	if len(events) != 1 {
		t.Fatalf("target events = %#v", events)
	}
	if events[0].scopeType != HealthScopeRouteStrategy || events[0].scopeID != "route-1" ||
		events[0].eventType != HealthEventDisabled || events[0].reasonClass != HealthReasonClassModelDisabled ||
		events[0].requestID != targetActionID || !strings.Contains(events[0].reason, "target-1") {
		t.Fatalf("unexpected target event: %#v", events[0])
	}

	events = events[:0]
	routing := &SAiRouting{ModelKey: "baidu-deepseek"}
	routing.Id = "route-1"
	routing.Name = "baidu-deepseek"
	routingActionID := disabledHealthActionID("disable-ai-routing", nil)
	recordRoutingDisabledHealthEvent(routing, routingActionID)
	if len(events) != 1 {
		t.Fatalf("routing events = %#v", events)
	}
	if events[0].scopeType != HealthScopeRouteStrategy || events[0].scopeID != "route-1" ||
		events[0].eventType != HealthEventDisabled || events[0].reasonClass != HealthReasonClassRouteDisabled ||
		events[0].requestID != routingActionID || !strings.Contains(events[0].reason, "baidu-deepseek") {
		t.Fatalf("unexpected routing event: %#v", events[0])
	}
}
