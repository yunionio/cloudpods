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
	"strings"
	"sync"
	"time"

	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
)

const (
	aiKeyHealthMaxScore       = 100
	aiKeyHealthFailPenalty    = 25
	aiKeyHealthSuccessBoost   = 10
	aiKeyHealthCooldownAfter  = 3
	aiKeyHealthCooldownPeriod = 60 * time.Second
)

type aiKeyHealthState struct {
	score            int
	consecutiveFails int
	cooldownUntil    time.Time
}

// aiKeyHealthSnapshot is a read-only view for error messages (not exported as API).
type aiKeyHealthSnapshot struct {
	score        int
	inCooldown   bool
	remainingSec int
}

var (
	aiKeyHealthMu sync.RWMutex
	aiKeyHealth   = map[string]*aiKeyHealthState{}
)

func getAiKeyHealth(keyId string) *aiKeyHealthState {
	if keyId == "" {
		return nil
	}
	aiKeyHealthMu.RLock()
	st := aiKeyHealth[keyId]
	aiKeyHealthMu.RUnlock()
	if st != nil {
		return st
	}
	aiKeyHealthMu.Lock()
	defer aiKeyHealthMu.Unlock()
	if st = aiKeyHealth[keyId]; st == nil {
		st = &aiKeyHealthState{score: aiKeyHealthMaxScore}
		aiKeyHealth[keyId] = st
	}
	return st
}

// aiKeyHealthInfo returns a read-only snapshot for diagnostics / error text.
func aiKeyHealthInfo(keyId string) aiKeyHealthSnapshot {
	if keyId == "" {
		return aiKeyHealthSnapshot{score: aiKeyHealthMaxScore}
	}
	st := getAiKeyHealth(keyId)
	now := time.Now()
	aiKeyHealthMu.RLock()
	defer aiKeyHealthMu.RUnlock()
	info := aiKeyHealthSnapshot{score: st.score}
	if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
		info.inCooldown = true
		sec := int(st.cooldownUntil.Sub(now).Seconds())
		if sec < 1 {
			sec = 1
		}
		info.remainingSec = sec
	}
	return info
}

// dynamicAiKeyWeightMultiplier is retained for legacy health diagnostics and
// tests only. Credential selection treats health strictly as a hard filter and
// never applies this multiplier to ai_key.weight.
func dynamicAiKeyWeightMultiplier(keyId string) int {
	if keyId == "" {
		return aiKeyHealthMaxScore
	}
	st := getAiKeyHealth(keyId)
	now := time.Now()
	aiKeyHealthMu.Lock()
	defer aiKeyHealthMu.Unlock()
	if !st.cooldownUntil.IsZero() && now.Before(st.cooldownUntil) {
		return 0
	}
	if !st.cooldownUntil.IsZero() && !now.Before(st.cooldownUntil) {
		st.cooldownUntil = time.Time{}
		if st.score < aiKeyHealthMaxScore/2 {
			st.score = aiKeyHealthMaxScore / 2
		}
	}
	// score<=0 without an active cooldown would permanently exclude the key;
	// start a cooldown so it can recover via the path above after the period.
	if st.score <= 0 {
		if st.cooldownUntil.IsZero() {
			st.cooldownUntil = now.Add(aiKeyHealthCooldownPeriod)
		}
		return 0
	}
	if st.score > aiKeyHealthMaxScore {
		return aiKeyHealthMaxScore
	}
	return st.score
}

func optionalRequestID(requestID []string) string {
	if len(requestID) == 0 {
		return ""
	}
	return strings.TrimSpace(requestID[0])
}

// RecordAiKeySuccess clears persisted credential health after a successful upstream call.
func RecordAiKeySuccess(keyId string, requestID ...string) {
	if keyId == "" {
		return
	}
	if !healthDBReady() {
		recordLegacyAiKeySuccess(keyId)
		return
	}
	if err := markAiKeySuccessDBWithRequest(context.Background(), keyId, time.Now().UTC(), optionalRequestID(requestID)); err != nil {
		// Legacy in-memory fallback keeps tests without a DB usable; production
		// reads health from DB columns.
		recordLegacyAiKeySuccess(keyId)
	}
}

// RecordAiKeyFailure updates persisted credential health from a legacy HTTP status.
func RecordAiKeyFailure(keyId string, statusCode int, requestID ...string) {
	RecordAiKeyFailureWithReason(keyId, statusCode, optionalRequestID(requestID), "")
}

// RecordAiKeyFailureWithReason updates persisted credential health and stores
// the upstream error detail in the health event reason field.
func RecordAiKeyFailureWithReason(keyId string, statusCode int, requestID, reason string) {
	if keyId == "" || !IsRetryableAiKeyUpstreamStatus(statusCode) {
		return
	}
	class := classifyAiKeyStatus(statusCode)
	if !healthDBReady() {
		recordLegacyAiKeyFailure(keyId, statusCode)
		return
	}
	_, err := markAiKeyFailureDB(context.Background(), keyId, class, time.Time{}, strings.TrimSpace(requestID), statusCode, reason)
	if err != nil {
		recordLegacyAiKeyFailure(keyId, statusCode)
	}
}

// RecordAiKeyFailureClass updates persisted health with an explicit normalized class.
func RecordAiKeyFailureClass(keyId string, class engine.ErrorClass, statusCode int, until time.Time, requestID string) error {
	if keyId == "" {
		return nil
	}
	_, err := markAiKeyFailureDB(context.Background(), keyId, class, until, requestID, statusCode)
	return err
}

func classifyAiKeyStatus(statusCode int) engine.ErrorClass {
	switch {
	case statusCode == 401 || statusCode == 403:
		return engine.ErrorClassAuth
	case statusCode == 429:
		return engine.ErrorClassRateLimit
	case statusCode == 402:
		return engine.ErrorClassQuota
	case statusCode >= 500 && statusCode <= 599:
		return engine.ErrorClassServer
	case statusCode == 0:
		return engine.ErrorClassTimeout
	default:
		return engine.ErrorClassClient
	}
}

func recordLegacyAiKeySuccess(keyId string) {
	st := getAiKeyHealth(keyId)
	aiKeyHealthMu.Lock()
	defer aiKeyHealthMu.Unlock()
	st.consecutiveFails = 0
	st.cooldownUntil = time.Time{}
	st.score += aiKeyHealthSuccessBoost
	if st.score > aiKeyHealthMaxScore {
		st.score = aiKeyHealthMaxScore
	}
}

func recordLegacyAiKeyFailure(keyId string, statusCode int) {
	if keyId == "" || !IsRetryableAiKeyUpstreamStatus(statusCode) {
		return
	}
	st := getAiKeyHealth(keyId)
	aiKeyHealthMu.Lock()
	defer aiKeyHealthMu.Unlock()
	st.consecutiveFails++
	st.score -= aiKeyHealthFailPenalty
	if st.score < 0 {
		st.score = 0
	}
	if st.consecutiveFails >= aiKeyHealthCooldownAfter || st.score <= 0 {
		st.cooldownUntil = time.Now().Add(aiKeyHealthCooldownPeriod)
		st.score = 0
	}
}

// IsRetryableAiKeyUpstreamStatus reports HTTP statuses that imply the api_key may be bad or overloaded.
func IsRetryableAiKeyUpstreamStatus(statusCode int) bool {
	if statusCode <= 0 {
		return true
	}
	switch {
	case statusCode == 401, statusCode == 402, statusCode == 403, statusCode == 429:
		return true
	case statusCode >= 500 && statusCode <= 599:
		return true
	default:
		return false
	}
}

func healthDBReady() (ready bool) {
	defer func() {
		if recover() != nil {
			ready = false
		}
	}()
	return sqlchemy.GetDB() != nil
}
