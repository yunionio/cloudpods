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
	"unicode/utf8"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

const (
	HealthScopeKey           = "key"
	HealthScopeProvider      = "provider"
	HealthScopeModel         = "model"
	HealthScopeRoute         = "route"
	HealthScopeRouteTarget   = "route_target"
	HealthScopeRouteStrategy = "route_strategy"

	HealthStatusActive         = "active"
	HealthStatusCooldown       = "cooldown"
	HealthStatusInvalid        = "invalid"
	HealthStatusQuotaExhausted = "quota_exhausted"

	HealthEventCooldownStarted    = "cooldown_started"
	HealthEventCooldownExtended   = "cooldown_extended"
	HealthEventCooldownExpired    = "cooldown_expired"
	HealthEventInvalidCredentials = "invalid_credentials"
	HealthEventQuotaExhausted     = "quota_exhausted"
	HealthEventFailureThreshold   = "failure_threshold_reached"
	HealthEventRecovered          = "recovered"
	HealthEventDisabled           = "disabled"
	HealthEventCircuitOpen        = "circuit_open"

	healthFailureThreshold = 3
	healthBaseCooldown     = 30 * time.Second
	healthMaxCooldown      = 5 * time.Minute
	healthErrorMaxLen      = 400
)

// AiKeyHealthView is the derived health state of an ai_key.
type AiKeyHealthView struct {
	Status            string
	ReasonClass       string
	CooldownUntil     time.Time
	LastStatusCode    int
	LastError         string
	LastSuccessAt     time.Time
	LastFailureAt     time.Time
	ConsecutiveFailed int
}

// RouteStrategyHealthView is the derived health state of a route strategy.
type RouteStrategyHealthView struct {
	Status            string
	CooldownUntil     time.Time
	LastError         string
	LastFailureAt     time.Time
	ConsecutiveFailed int
}

func deriveAiKeyHealth(k *SAiKey) AiKeyHealthView {
	if k == nil {
		return AiKeyHealthView{Status: HealthStatusInvalid}
	}
	v := AiKeyHealthView{
		Status:            strings.TrimSpace(k.HealthStatus),
		ReasonClass:       strings.TrimSpace(k.HealthReasonClass),
		CooldownUntil:     k.CooldownUntil,
		LastStatusCode:    k.LastStatusCode,
		LastError:         k.LastError,
		LastSuccessAt:     k.LastSuccessAt,
		LastFailureAt:     k.LastFailureAt,
		ConsecutiveFailed: k.ConsecutiveFailures,
	}
	if !k.GetEnabled() {
		v.Status = "disabled"
		return v
	}
	if v.Status == HealthStatusInvalid || v.Status == HealthStatusQuotaExhausted {
		return v
	}
	if !v.CooldownUntil.IsZero() && time.Now().UTC().Before(v.CooldownUntil) {
		v.Status = HealthStatusCooldown
		return v
	}
	if v.Status == "" || v.Status == HealthStatusCooldown {
		v.Status = HealthStatusActive
	}
	return v
}

func sanitizeHealthReason(reason string) string {
	reason = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(reason, "\n", " "), "\r", " "))
	if utf8.RuneCountInString(reason) <= healthErrorMaxLen {
		return reason
	}
	runes := []rune(reason)
	return string(runes[:healthErrorMaxLen])
}

func healthEventDedupeKey(scopeType, scopeID, eventType string, until time.Time, requestID string) string {
	suffix := strings.TrimSpace(requestID)
	switch eventType {
	case HealthEventCooldownStarted, HealthEventCooldownExtended, HealthEventCooldownExpired:
		suffix = fmt.Sprintf("%d", until.UTC().UnixNano())
	}
	if suffix == "" {
		suffix = fmt.Sprintf("%d", time.Now().UTC().UnixNano())
	}
	return fmt.Sprintf("%s|%s|%s|%s", scopeType, scopeID, eventType, suffix)
}

// WriteAiHealthEvent records a health transition; duplicate keys are ignored.
func WriteAiHealthEvent(
	scopeType, scopeID, eventType, reasonClass, reason string,
	until time.Time, requestID string,
) error {
	if !healthDBReady() {
		return nil
	}
	scopeID = strings.TrimSpace(scopeID)
	if scopeID == "" || eventType == "" {
		return nil
	}
	projectID := healthScopeProjectID(scopeType, scopeID)
	event := &SAiHealthEvent{
		Id:          db.DefaultUUIDGenerator(),
		ProjectId:   projectID,
		ScopeType:   scopeType,
		ScopeId:     scopeID,
		EventType:   eventType,
		ReasonClass: reasonClass,
		Reason:      sanitizeHealthReason(reason),
		Until:       until,
		RequestId:   strings.TrimSpace(requestID),
		DedupeKey:   healthEventDedupeKey(scopeType, scopeID, eventType, until, requestID),
		CreatedAt:   time.Now().UTC(),
	}
	table := AiHealthEventManager.TableSpec().Name()
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("INSERT IGNORE INTO %s (id, project_id, scope_type, scope_id, event_type, reason_class, reason, until, request_id, dedupe_key, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", table),
		event.Id, event.ProjectId, event.ScopeType, event.ScopeId, event.EventType, event.ReasonClass, event.Reason, event.Until, event.RequestId, event.DedupeKey, event.CreatedAt,
	)
	if err != nil {
		return errors.Wrap(err, "insert ai_health_event")
	}
	return nil
}

func markAiKeySuccessDB(ctx context.Context, keyID string, attemptStartedAt time.Time) error {
	return markAiKeySuccessDBWithRequest(ctx, keyID, attemptStartedAt, "")
}

func markAiKeySuccessDBWithRequest(ctx context.Context, keyID string, attemptStartedAt time.Time, requestID string) error {
	_ = ctx
	if !healthDBReady() {
		return nil
	}
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return nil
	}
	now := time.Now().UTC()
	if attemptStartedAt.IsZero() {
		attemptStartedAt = now
	}
	key := &SAiKey{}
	if err := AiKeyManager.Query().Equals("id", keyID).First(key); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return errors.Wrap(err, "load ai_key for success health")
	}
	status := deriveAiKeyHealth(key).Status
	if status == HealthStatusInvalid || status == HealthStatusQuotaExhausted {
		// Invalid/quota keys only recover via explicit recover/rotation.
		return nil
	}
	if status == HealthStatusActive && key.ConsecutiveFailures == 0 && key.CooldownUntil.IsZero() {
		return nil
	}
	if !key.CooldownUntil.IsZero() && key.CooldownUntil.After(now) {
		// Still cooling down; do not clear a newer failure's cooldown.
		return nil
	}
	if !key.LastFailureAt.IsZero() && !key.LastFailureAt.Before(attemptStartedAt) {
		// A failure happened after this attempt started; do not clear it.
		return nil
	}
	table := AiKeyManager.TableSpec().Name()
	res, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET consecutive_failures = 0, cooldown_until = NULL, health_status = ?, health_reason_class = '', last_success_at = ? WHERE id = ? AND (last_failure_at IS NULL OR last_failure_at < ?) AND (cooldown_until IS NULL OR cooldown_until <= ?) AND (health_status IS NULL OR health_status = '' OR health_status = ?)", table),
		HealthStatusActive, now, keyID, attemptStartedAt, now, HealthStatusCooldown,
	)
	if err != nil {
		return errors.Wrap(err, "update ai_key success health")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if key.ConsecutiveFailures > 0 || !key.CooldownUntil.IsZero() {
			eventRequestID := strings.TrimSpace(requestID)
			if eventRequestID == "" {
				eventRequestID = fmt.Sprintf("success-%d", attemptStartedAt.UTC().UnixNano())
			}
			_ = WriteAiHealthEvent(HealthScopeKey, keyID, HealthEventRecovered, "success", "upstream success", time.Time{}, eventRequestID)
		}
		return nil
	}
	// Even when already healthy, update last_success_at best-effort.
	_, err = sqlchemy.GetDB().Exec(fmt.Sprintf("UPDATE %s SET last_success_at = ? WHERE id = ?", table), now, keyID)
	if err != nil {
		return errors.Wrap(err, "update ai_key last_success_at")
	}
	return nil
}

func markAiKeyFailureDB(
	ctx context.Context,
	keyID string,
	class engine.ErrorClass,
	until time.Time,
	requestID string,
	statusCode int,
	reasonMessage ...string,
) (engine.HealthEvent, error) {
	_ = ctx
	if !healthDBReady() {
		return engine.HealthEvent{}, nil
	}
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return engine.HealthEvent{}, nil
	}
	now := time.Now().UTC()
	key := &SAiKey{}
	if err := AiKeyManager.Query().Equals("id", keyID).First(key); err != nil {
		if err == sql.ErrNoRows {
			return engine.HealthEvent{}, nil
		}
		return engine.HealthEvent{}, errors.Wrap(err, "load ai_key for failure health")
	}
	table := AiKeyManager.TableSpec().Name()
	reason := sanitizeHealthReason(string(class))
	if len(reasonMessage) > 0 {
		if detail := sanitizeHealthReason(reasonMessage[0]); detail != "" {
			reason = detail
		}
	}
	httpStatus := statusCode
	if httpStatus == 0 {
		httpStatus = statusCodeForClass(class)
	}
	event := engine.HealthEvent{ScopeType: HealthScopeKey, ScopeID: keyID, RequestID: requestID}
	switch class {
	case engine.ErrorClassAuth:
		_, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("UPDATE %s SET health_status = ?, health_reason_class = ?, last_status_code = ?, last_error = ?, last_failure_at = ?, consecutive_failures = 0, cooldown_until = NULL WHERE id = ?", table),
			HealthStatusInvalid, string(class), httpStatus, reason, now, keyID,
		)
		if err != nil {
			return event, errors.Wrap(err, "update ai_key invalid health")
		}
		event.EventType = HealthEventInvalidCredentials
		event.Reason = reason
	case engine.ErrorClassQuota:
		_, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("UPDATE %s SET health_status = ?, health_reason_class = ?, last_status_code = ?, last_error = ?, last_failure_at = ?, consecutive_failures = 0, cooldown_until = NULL WHERE id = ?", table),
			HealthStatusQuotaExhausted, string(class), httpStatus, reason, now, keyID,
		)
		if err != nil {
			return event, errors.Wrap(err, "update ai_key quota health")
		}
		event.EventType = HealthEventQuotaExhausted
		event.Reason = reason
	case engine.ErrorClassRateLimit, engine.ErrorClassTimeout, engine.ErrorClassServer:
		failures := key.ConsecutiveFailures + 1
		nextUntil := until
		if class == engine.ErrorClassRateLimit {
			if nextUntil.IsZero() || !nextUntil.After(now) {
				nextUntil = now.Add(healthBaseCooldown)
			}
		} else {
			if failures >= healthFailureThreshold {
				if nextUntil.IsZero() || !nextUntil.After(now) {
					nextUntil = now.Add(backoffCooldown(failures))
				}
			} else {
				nextUntil = time.Time{}
			}
		}
		if class == engine.ErrorClassRateLimit {
			// 429 counts toward consecutive failures too, but the cooldown comes from Retry-After.
		}
		_, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("UPDATE %s SET consecutive_failures = ?, last_status_code = ?, last_error = ?, last_failure_at = ?, cooldown_until = CASE WHEN ? > COALESCE(cooldown_until, '1970-01-01') THEN ? ELSE cooldown_until END, health_status = CASE WHEN ? IS NOT NULL AND ? > ? THEN ? ELSE health_status END WHERE id = ?", table),
			failures, httpStatus, reason, now, nextUntil, nextUntil, nextUntil, nextUntil, now, HealthStatusCooldown, keyID,
		)
		if err != nil {
			return event, errors.Wrap(err, "update ai_key failure health")
		}
		if !nextUntil.IsZero() {
			if !key.CooldownUntil.IsZero() && key.CooldownUntil.After(now) {
				if nextUntil.After(key.CooldownUntil) {
					event.EventType = HealthEventCooldownExtended
				} else {
					event.EventType = HealthEventCooldownExtended
				}
			} else {
				event.EventType = HealthEventCooldownStarted
			}
			if failures == healthFailureThreshold && event.EventType == HealthEventCooldownStarted {
				_ = WriteAiHealthEvent(HealthScopeKey, keyID, HealthEventFailureThreshold, string(class), reason, nextUntil, requestID)
			}
			event.Until = nextUntil
			event.Reason = reason
		} else {
			// below threshold: no state transition event
			return engine.HealthEvent{}, nil
		}
	default:
		return engine.HealthEvent{}, nil
	}
	if event.EventType != "" {
		if err := WriteAiHealthEvent(event.ScopeType, event.ScopeID, event.EventType, string(class), event.Reason, event.Until, requestID); err != nil {
			return event, err
		}
	}
	return event, nil
}

func backoffCooldown(failures int) time.Duration {
	d := healthBaseCooldown
	for i := healthFailureThreshold; i < failures; i++ {
		d *= 2
		if d >= healthMaxCooldown {
			return healthMaxCooldown
		}
	}
	if d > healthMaxCooldown {
		return healthMaxCooldown
	}
	return d
}

func statusCodeForClass(class engine.ErrorClass) int {
	switch class {
	case engine.ErrorClassAuth:
		return 401
	case engine.ErrorClassRateLimit:
		return 429
	case engine.ErrorClassQuota:
		return 402
	case engine.ErrorClassTimeout:
		return 504
	case engine.ErrorClassServer:
		return 502
	case engine.ErrorClassClient:
		return 400
	default:
		return 500
	}
}

// RecoverAiKey clears invalid/quota/cooldown state (manual action or secret rotation).
func RecoverAiKey(keyID, actorID string) error {
	if !healthDBReady() {
		return nil
	}
	keyID = strings.TrimSpace(keyID)
	if keyID == "" {
		return nil
	}
	table := AiKeyManager.TableSpec().Name()
	res, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET health_status = ?, health_reason_class = '', consecutive_failures = 0, cooldown_until = NULL, last_error = '' WHERE id = ?", table),
		HealthStatusActive, keyID,
	)
	if err != nil {
		return errors.Wrap(err, "recover ai_key health")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		_ = WriteAiHealthEvent(HealthScopeKey, keyID, HealthEventRecovered, "manual", "manual recover", time.Time{}, actorID)
	}
	return nil
}

func markRouteStrategyFailureDB(ctx context.Context, routeID, reason, requestID string) error {
	_ = ctx
	if !healthDBReady() {
		return nil
	}
	routeID = strings.TrimSpace(routeID)
	if routeID == "" {
		return nil
	}
	now := time.Now().UTC()
	route := &SAiRouting{}
	if err := AiRoutingManager.Query().Equals("id", routeID).First(route); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return errors.Wrap(err, "load ai_routing for strategy health")
	}
	failures := route.StrategyConsecutiveFailures + 1
	until := time.Time{}
	if failures >= healthFailureThreshold {
		until = now.Add(backoffCooldown(failures))
	}
	table := AiRoutingManager.TableSpec().Name()
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET strategy_consecutive_failures = ?, strategy_last_error = ?, strategy_last_failure_at = ?, strategy_cooldown_until = CASE WHEN ? > COALESCE(strategy_cooldown_until, '1970-01-01') THEN ? ELSE strategy_cooldown_until END WHERE id = ?", table),
		failures, sanitizeHealthReason(reason), now, until, until, routeID,
	)
	if err != nil {
		return errors.Wrap(err, "update route strategy failure health")
	}
	if !until.IsZero() {
		eventType := HealthEventCooldownStarted
		if !route.StrategyCooldownUntil.IsZero() && route.StrategyCooldownUntil.After(now) {
			eventType = HealthEventCooldownExtended
		}
		if err := WriteAiHealthEvent(HealthScopeRouteStrategy, routeID, eventType, "invalid_output", reason, until, requestID); err != nil {
			return err
		}
	}
	return nil
}

func markRouteStrategySuccessDB(ctx context.Context, routeID string, attemptStartedAt time.Time) error {
	_ = ctx
	if !healthDBReady() {
		return nil
	}
	routeID = strings.TrimSpace(routeID)
	if routeID == "" {
		return nil
	}
	now := time.Now().UTC()
	if attemptStartedAt.IsZero() {
		attemptStartedAt = now
	}
	route := &SAiRouting{}
	if err := AiRoutingManager.Query().Equals("id", routeID).First(route); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return errors.Wrap(err, "load ai_routing for strategy success")
	}
	if route.StrategyConsecutiveFailures == 0 && route.StrategyCooldownUntil.IsZero() && route.StrategyLastError == "" {
		return nil
	}
	if !route.StrategyCooldownUntil.IsZero() && route.StrategyCooldownUntil.After(now) {
		return nil
	}
	if !route.StrategyLastFailureAt.IsZero() && !route.StrategyLastFailureAt.Before(attemptStartedAt) {
		return nil
	}
	table := AiRoutingManager.TableSpec().Name()
	res, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET strategy_consecutive_failures = 0, strategy_cooldown_until = NULL, strategy_last_error = '' WHERE id = ? AND (strategy_last_failure_at IS NULL OR strategy_last_failure_at < ?) AND (strategy_cooldown_until IS NULL OR strategy_cooldown_until <= ?)", table),
		routeID, attemptStartedAt, now,
	)
	if err != nil {
		return errors.Wrap(err, "clear route strategy health")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		_ = WriteAiHealthEvent(HealthScopeRouteStrategy, routeID, HealthEventRecovered, "success", "upstream success", time.Time{}, fmt.Sprintf("route-strategy-%d", attemptStartedAt.UTC().UnixNano()))
	}
	return nil
}

// RecoverRouteStrategy clears a route strategy cooldown (manual action).
func RecoverRouteStrategy(routeID, actorID string) error {
	if !healthDBReady() {
		return nil
	}
	routeID = strings.TrimSpace(routeID)
	if routeID == "" {
		return nil
	}
	table := AiRoutingManager.TableSpec().Name()
	res, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("UPDATE %s SET strategy_consecutive_failures = 0, strategy_cooldown_until = NULL, strategy_last_error = '' WHERE id = ?", table),
		routeID,
	)
	if err != nil {
		return errors.Wrap(err, "recover route strategy")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		_ = WriteAiHealthEvent(HealthScopeRouteStrategy, routeID, HealthEventRecovered, "manual", "manual recover", time.Time{}, actorID)
	}
	return nil
}

// DBHealthStore implements engine.HealthStore against shared DB health columns.
type DBHealthStore struct{}

func (DBHealthStore) MarkSuccess(ctx context.Context, scopeType, scopeID string, attemptStartedAt time.Time) error {
	switch scopeType {
	case HealthScopeKey:
		return markAiKeySuccessDB(ctx, scopeID, attemptStartedAt)
	case HealthScopeRouteStrategy:
		return markRouteStrategySuccessDB(ctx, scopeID, attemptStartedAt)
	default:
		return nil
	}
}

func (DBHealthStore) MarkFailure(ctx context.Context, scopeType, scopeID string, class engine.ErrorClass, until time.Time, requestID string) (engine.HealthEvent, error) {
	switch scopeType {
	case HealthScopeKey:
		return markAiKeyFailureDB(ctx, scopeID, class, until, requestID, 0)
	case HealthScopeRouteStrategy:
		err := markRouteStrategyFailureDB(ctx, scopeID, string(class), requestID)
		return engine.HealthEvent{ScopeType: scopeType, ScopeID: scopeID, EventType: HealthEventCooldownStarted, RequestID: requestID}, err
	default:
		return engine.HealthEvent{}, nil
	}
}

func healthScopeProjectID(scopeType, scopeID string) string {
	if !healthDBReady() {
		return ""
	}
	switch scopeType {
	case HealthScopeKey:
		key := &SAiKey{}
		if err := AiKeyManager.Query("tenant_id").Equals("id", scopeID).First(key); err == nil {
			return key.ProjectId
		}
	case HealthScopeProvider:
		provider := &SAiProvider{}
		if err := AiProviderManager.Query("tenant_id").Equals("id", scopeID).First(provider); err == nil {
			return provider.ProjectId
		}
	case HealthScopeModel:
		model := &SAiModel{}
		if err := AiModelManager.Query("tenant_id").Equals("id", scopeID).First(model); err == nil {
			return model.ProjectId
		}
	case HealthScopeRoute, HealthScopeRouteStrategy:
		route := &SAiRouting{}
		if err := AiRoutingManager.Query("tenant_id").Equals("id", scopeID).First(route); err == nil {
			return route.ProjectId
		}
	case HealthScopeRouteTarget:
		target := &SAiRoutingModel{}
		if err := AiRoutingModelManager.Query("tenant_id").Equals("id", scopeID).First(target); err == nil {
			return target.ProjectId
		}
	}
	return ""
}
