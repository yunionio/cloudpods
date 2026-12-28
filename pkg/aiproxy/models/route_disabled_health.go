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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	HealthReasonClassModelDisabled         = "model_disabled"
	HealthReasonClassModelEnabled          = "model_enabled"
	HealthReasonClassProviderDisabled      = "provider_disabled"
	HealthReasonClassProviderEnabled       = "provider_enabled"
	HealthReasonClassRouteDisabled         = "route_disabled"
	HealthReasonClassRouteEnabled          = "route_enabled"
	HealthReasonClassRoutingTargetDisabled = "routing_target_disabled"
	HealthReasonClassRoutingTargetEnabled  = "routing_target_enabled"
	HealthReasonClassKeyDisabled           = "key_disabled"
	HealthReasonClassKeyEnabled            = "key_enabled"

	healthActionIDMaxLen = 64
)

var (
	writeResourceHealthEvent  = WriteAiHealthEvent
	latestResourceHealthEvent = latestResourceStateEventType
)

type resourceHealthStateKey struct {
	scopeType string
	scopeID   string
}

var pendingResourceEnabledBeforeUpdate sync.Map

func healthActionID(prefix string, userCred mcclient.TokenCredential) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		prefix = "health"
	}
	actor := "anon"
	if userCred != nil {
		if actorID := strings.TrimSpace(userCred.GetUserId()); actorID != "" {
			sum := sha256.Sum256([]byte(actorID))
			actor = hex.EncodeToString(sum[:4])
		}
	}
	token := strings.ReplaceAll(db.DefaultUUIDGenerator(), "-", "")
	maxPrefix := healthActionIDMaxLen - len(actor) - len(token) - 2
	if maxPrefix < 1 {
		maxPrefix = 1
	}
	if len(prefix) > maxPrefix {
		prefix = prefix[:maxPrefix]
	}
	id := prefix + "-" + actor + "-" + token
	if len(id) > healthActionIDMaxLen {
		id = id[:healthActionIDMaxLen]
	}
	return id
}

func resourceHealthReasonClasses(scopeType string) (disabledClass, enabledClass string) {
	switch strings.TrimSpace(scopeType) {
	case HealthScopeProvider:
		return HealthReasonClassProviderDisabled, HealthReasonClassProviderEnabled
	case HealthScopeModel:
		return HealthReasonClassModelDisabled, HealthReasonClassModelEnabled
	case HealthScopeRoute:
		return HealthReasonClassRouteDisabled, HealthReasonClassRouteEnabled
	case HealthScopeRouteTarget:
		return HealthReasonClassRoutingTargetDisabled, HealthReasonClassRoutingTargetEnabled
	case HealthScopeKey:
		return HealthReasonClassKeyDisabled, HealthReasonClassKeyEnabled
	default:
		return "", ""
	}
}

func nextResourceStateEventType(enabled bool, latestEventType string) (string, bool) {
	latestEventType = strings.TrimSpace(latestEventType)
	if !enabled {
		if latestEventType == HealthEventDisabled {
			return "", false
		}
		return HealthEventDisabled, true
	}
	if latestEventType == HealthEventDisabled {
		return HealthEventRecovered, true
	}
	return "", false
}

func latestResourceStateEventType(
	scopeType, scopeID, disabledClass, enabledClass string,
) (string, error) {
	if !healthDBReady() {
		return "", nil
	}
	rows := make([]SAiHealthEvent, 0, 1)
	q := AiHealthEventManager.Query("event_type").
		Equals("scope_type", scopeType).
		Equals("scope_id", scopeID).
		In("reason_class", []string{disabledClass, enabledClass}).
		Desc("created_at")
	if err := q.Limit(1).All(&rows); err != nil {
		return "", errors.Wrap(err, "query latest resource health event")
	}
	if len(rows) == 0 {
		return "", nil
	}
	return strings.TrimSpace(rows[0].EventType), nil
}

func writeResourceHealthEventWithRetry(
	scopeType, scopeID, eventType, reasonClass, reason string,
	until time.Time, requestID string,
) error {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		err = writeResourceHealthEvent(scopeType, scopeID, eventType, reasonClass, reason, until, requestID)
		if err == nil {
			return nil
		}
	}
	return err
}

func syncResourceEnabledHealthEvent(
	scopeType, scopeID string,
	enabled bool,
	reason string,
	actionID string,
) error {
	scopeType = strings.TrimSpace(scopeType)
	scopeID = strings.TrimSpace(scopeID)
	if scopeType == "" || scopeID == "" {
		return nil
	}
	disabledClass, enabledClass := resourceHealthReasonClasses(scopeType)
	if disabledClass == "" {
		return nil
	}
	latest, err := latestResourceHealthEvent(scopeType, scopeID, disabledClass, enabledClass)
	if err != nil {
		return err
	}
	eventType, changed := nextResourceStateEventType(enabled, latest)
	if !changed {
		return nil
	}
	reasonClass := disabledClass
	if enabled {
		reasonClass = enabledClass
	}
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		actionID = healthActionID("health", nil)
	}
	return writeResourceHealthEventWithRetry(
		scopeType,
		scopeID,
		eventType,
		reasonClass,
		reason,
		time.Time{},
		actionID,
	)
}

func queryResourceEnabled(scopeType, scopeID string) (bool, error) {
	scopeID = strings.TrimSpace(scopeID)
	if scopeID == "" {
		return false, fmt.Errorf("empty resource id")
	}
	switch strings.TrimSpace(scopeType) {
	case HealthScopeProvider:
		obj := &SAiProvider{}
		if err := AiProviderManager.Query("enabled").Equals("id", scopeID).First(obj); err != nil {
			return false, err
		}
		return obj.GetEnabled(), nil
	case HealthScopeModel:
		obj := &SAiModel{}
		if err := AiModelManager.Query("enabled").Equals("id", scopeID).First(obj); err != nil {
			return false, err
		}
		return obj.GetEnabled(), nil
	case HealthScopeRoute:
		obj := &SAiRouting{}
		if err := AiRoutingManager.Query("enabled").Equals("id", scopeID).First(obj); err != nil {
			return false, err
		}
		return obj.GetEnabled(), nil
	case HealthScopeRouteTarget:
		obj := &SAiRoutingModel{}
		if err := AiRoutingModelManager.Query("enabled").Equals("id", scopeID).First(obj); err != nil {
			return false, err
		}
		return obj.GetEnabled(), nil
	case HealthScopeKey:
		obj := &SAiKey{}
		if err := AiKeyManager.Query("enabled").Equals("id", scopeID).First(obj); err != nil {
			return false, err
		}
		return obj.GetEnabled(), nil
	default:
		return false, nil
	}
}

// setResourceEnabled reloads the persisted enabled state under the caller's
// object lock before changing it, so concurrent disable/enable requests cannot
// both observe the stale pre-lock snapshot and emit duplicate transitions.
func setResourceEnabled(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	model db.IEnabledBase,
	scopeType, scopeID string,
	enabled bool,
) (bool, error) {
	current, err := queryResourceEnabled(scopeType, scopeID)
	if err != nil {
		return false, errors.Wrap(err, "query resource enabled state")
	}
	if current == enabled {
		model.SetEnabled(enabled)
		return false, nil
	}
	// Make sure EnabledPerformEnable sees the persisted state before updating.
	model.SetEnabled(current)
	if err := db.EnabledPerformEnable(model, ctx, userCred, enabled); err != nil {
		return false, errors.Wrap(err, "EnabledPerformEnable")
	}
	return true, nil
}

func rememberResourceEnabledBeforeUpdate(scopeType, scopeID string) {
	scopeID = strings.TrimSpace(scopeID)
	if scopeID == "" {
		return
	}
	enabled, err := queryResourceEnabled(scopeType, scopeID)
	if err != nil {
		log.Warningf("query %s %s enabled state before update: %v", scopeType, scopeID, err)
		return
	}
	pendingResourceEnabledBeforeUpdate.Store(resourceHealthStateKey{scopeType: scopeType, scopeID: scopeID}, enabled)
}

func takeResourceEnabledBeforeUpdate(scopeType, scopeID string) (bool, bool) {
	key := resourceHealthStateKey{scopeType: scopeType, scopeID: strings.TrimSpace(scopeID)}
	value, ok := pendingResourceEnabledBeforeUpdate.LoadAndDelete(key)
	if !ok {
		return false, false
	}
	enabled, ok := value.(bool)
	return enabled, ok
}

func resourceEnabledLabel(label, fallbackID string) string {
	label = strings.TrimSpace(label)
	if label != "" {
		return label
	}
	return strings.TrimSpace(fallbackID)
}

func enabledStateWord(enabled bool) string {
	if enabled {
		return "enabled"
	}
	return "disabled"
}

func recordModelEnabledHealthEvent(model *SAiModel, enabled bool, actionID string) error {
	if model == nil || strings.TrimSpace(model.Id) == "" {
		return nil
	}
	label := resourceEnabledLabel(model.ModelKey, model.Id)
	if strings.TrimSpace(label) == strings.TrimSpace(model.Id) {
		label = resourceEnabledLabel(model.Name, model.Id)
	}
	reason := fmt.Sprintf("ai_model %s (%s) %s", label, model.Id, enabledStateWord(enabled))
	return syncResourceEnabledHealthEvent(HealthScopeModel, model.Id, enabled, reason, actionID)
}

func recordProviderEnabledHealthEvent(provider *SAiProvider, enabled bool, actionID string) error {
	if provider == nil || strings.TrimSpace(provider.Id) == "" {
		return nil
	}
	label := resourceEnabledLabel(provider.Name, provider.Id)
	if strings.TrimSpace(label) == strings.TrimSpace(provider.Id) {
		label = resourceEnabledLabel(provider.ProviderKey, provider.Id)
	}
	reason := fmt.Sprintf("ai_provider %s (%s) %s", label, provider.Id, enabledStateWord(enabled))
	return syncResourceEnabledHealthEvent(HealthScopeProvider, provider.Id, enabled, reason, actionID)
}

func recordRoutingEnabledHealthEvent(routing *SAiRouting, enabled bool, actionID string) error {
	if routing == nil || strings.TrimSpace(routing.Id) == "" {
		return nil
	}
	label := resourceEnabledLabel(routing.Name, routing.Id)
	if strings.TrimSpace(label) == strings.TrimSpace(routing.Id) {
		label = resourceEnabledLabel(routing.ModelKey, routing.Id)
	}
	reason := fmt.Sprintf("ai_routing %s (%s) %s", label, routing.Id, enabledStateWord(enabled))
	return syncResourceEnabledHealthEvent(HealthScopeRoute, routing.Id, enabled, reason, actionID)
}

func recordRoutingTargetEnabledHealthEvent(target *SAiRoutingModel, enabled bool, actionID string) error {
	if target == nil || strings.TrimSpace(target.Id) == "" {
		return nil
	}
	label := resourceEnabledLabel(target.Name, target.Id)
	if strings.TrimSpace(label) == strings.TrimSpace(target.Id) {
		label = resourceEnabledLabel(target.AiModelId, target.Id)
	}
	reason := fmt.Sprintf(
		"ai_routing_model %s (%s) for ai_model %s %s",
		label, target.Id, target.AiModelId, enabledStateWord(enabled),
	)
	return syncResourceEnabledHealthEvent(HealthScopeRouteTarget, target.Id, enabled, reason, actionID)
}

func recordKeyEnabledHealthEvent(key *SAiKey, enabled bool, actionID string) error {
	if key == nil || strings.TrimSpace(key.Id) == "" {
		return nil
	}
	label := resourceEnabledLabel(key.Name, key.Id)
	reason := fmt.Sprintf("ai_key %s (%s) %s", label, key.Id, enabledStateWord(enabled))
	return syncResourceEnabledHealthEvent(HealthScopeKey, key.Id, enabled, reason, actionID)
}
