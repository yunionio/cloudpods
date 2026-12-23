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
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/httperrors"
)

const maxAiKeySkipReasonsInError = 8

// baseAiKeyPriority returns the configured credential failover tier within one
// provider (smaller = higher priority, default 100).
func baseAiKeyPriority(k *SAiKey) int {
	if k == nil || k.Priority <= 0 {
		return AiKeyDefaultPriority
	}
	return k.Priority
}

// baseAiKeyWeight returns configured weight (column only, default 1).
func baseAiKeyWeight(k *SAiKey) int {
	if k == nil {
		return 1
	}
	if k.Weight > 0 {
		return k.Weight
	}
	return 1
}

// effectiveAiKeyWeight returns the configured weight used for same-tier load
// balancing. Health is a hard filter only and never dynamically penalizes weight.
func effectiveAiKeyWeight(k *SAiKey) int {
	if k == nil || k.Weight <= 0 {
		return 0
	}
	return k.Weight
}

func aiKeyAcceptsModel(k *SAiKey, reqModel string) bool {
	if k == nil {
		return true
	}
	rm := strings.TrimSpace(reqModel)
	allowed, blocked := k.AllowedModelKeys, k.BlockedModelKeys
	for _, block := range blocked {
		if modelKeyMatches(block, rm) {
			return false
		}
	}
	if len(allowed) > 0 {
		for _, allow := range allowed {
			if modelKeyMatches(allow, rm) {
				return true
			}
		}
		return false
	}
	return true
}

func aiKeyLabel(k *SAiKey) string {
	if k == nil {
		return "?"
	}
	if n := strings.TrimSpace(k.Name); n != "" {
		return n
	}
	if id := strings.TrimSpace(k.Id); id != "" {
		return id
	}
	return "?"
}

// aiKeySkipReason returns why an ai_key cannot be used for modelKey, or "" if usable.
func aiKeySkipReason(k *SAiKey, modelKey string, exclude map[string]bool) string {
	if k == nil {
		return "?: nil ai_key"
	}
	label := aiKeyLabel(k)
	if strings.TrimSpace(k.GetSecret()) == "" {
		return label + ": empty secret"
	}
	if exclude != nil && exclude[k.Id] {
		return label + ": already tried"
	}
	if k.Weight <= 0 {
		return label + ": weight=0"
	}
	health := deriveAiKeyHealth(k)
	switch health.Status {
	case HealthStatusInvalid:
		return label + ": invalid credentials (health_status=invalid)"
	case HealthStatusQuotaExhausted:
		return label + ": upstream quota exhausted (health_status=quota_exhausted)"
	case HealthStatusCooldown:
		remaining := int(time.Until(health.CooldownUntil).Seconds())
		if remaining < 1 {
			remaining = 1
		}
		return fmt.Sprintf("%s: cooldown %ds remaining", label, remaining)
	}
	if !healthDBReady() {
		if info := aiKeyHealthInfo(k.Id); info.inCooldown {
			return fmt.Sprintf("%s: cooldown %ds remaining", label, info.remainingSec)
		}
	}
	if effectiveAiKeyWeight(k) <= 0 {
		return label + ": weight=0"
	}
	if !aiKeyAcceptsModel(k, modelKey) {
		return label + ": model not allowed by allowed_model_keys/blocked_model_keys"
	}
	return ""
}

func formatAiKeySkipReasons(reasons []string) string {
	if len(reasons) == 0 {
		return ""
	}
	if len(reasons) <= maxAiKeySkipReasonsInError {
		return strings.Join(reasons, "; ")
	}
	shown := strings.Join(reasons[:maxAiKeySkipReasonsInError], "; ")
	return fmt.Sprintf("%s; and %d more", shown, len(reasons)-maxAiKeySkipReasonsInError)
}

// aiKeyRandIntn is injectable so tests can assert deterministic weighted selection.
var aiKeyRandIntn = func(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func pickWeightedAiKeyWithRand(candidates []*SAiKey, intn func(int) int) *SAiKey {
	if len(candidates) == 0 {
		return nil
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	total := 0
	for _, k := range candidates {
		total += effectiveAiKeyWeight(k)
	}
	if total <= 0 {
		return candidates[0]
	}
	if intn == nil {
		intn = aiKeyRandIntn
	}
	n := intn(total)
	if n < 0 || n >= total {
		n = n % total
		if n < 0 {
			n += total
		}
	}
	threshold := n + 1
	acc := 0
	for _, k := range candidates {
		acc += effectiveAiKeyWeight(k)
		if acc >= threshold {
			return k
		}
	}
	return candidates[len(candidates)-1]
}

func pickWeightedAiKey(candidates []*SAiKey) *SAiKey {
	return pickWeightedAiKeyWithRand(candidates, aiKeyRandIntn)
}

// pickAiKeyByPriority picks one key from the highest-priority (lowest numeric
// priority) tier, using weighted random selection within that tier.
func pickAiKeyByPriority(candidates []*SAiKey, intn func(int) int) *SAiKey {
	if len(candidates) == 0 {
		return nil
	}
	minPriority := baseAiKeyPriority(candidates[0])
	for _, k := range candidates[1:] {
		if p := baseAiKeyPriority(k); p < minPriority {
			minPriority = p
		}
	}
	tier := make([]*SAiKey, 0, len(candidates))
	for _, k := range candidates {
		if baseAiKeyPriority(k) == minPriority {
			tier = append(tier, k)
		}
	}
	return pickWeightedAiKeyWithRand(tier, intn)
}

type resolvedUpstreamAPIKey struct {
	Secret    string
	AiKeyId   string
	AiKeyName string
	Priority  int
	Weight    int
	FromRows  bool
}

// MaxAiKeyFailoverAttempts is how many alternate ai_key rows to try per chat request.
const MaxAiKeyFailoverAttempts = 8

func selectUpstreamAPIKeyFromKeys(
	keys []SAiKey,
	modelKey string,
	exclude map[string]bool,
	intn func(int) int,
) (*resolvedUpstreamAPIKey, error) {
	candidates := make([]*SAiKey, 0, len(keys))
	hasSecretKey := false
	skipReasons := make([]string, 0, len(keys))
	for i := range keys {
		k := &keys[i]
		if strings.TrimSpace(k.GetSecret()) == "" {
			continue
		}
		hasSecretKey = true
		if reason := aiKeySkipReason(k, modelKey, exclude); reason != "" {
			skipReasons = append(skipReasons, reason)
			continue
		}
		candidates = append(candidates, k)
	}
	if len(candidates) > 0 {
		chosen := pickAiKeyByPriority(candidates, intn)
		if chosen == nil {
			return nil, errors.Wrap(httperrors.ErrInvalidStatus, "failed to pick ai_key")
		}
		return &resolvedUpstreamAPIKey{
			Secret:    strings.TrimSpace(chosen.GetSecret()),
			AiKeyId:   chosen.Id,
			AiKeyName: strings.TrimSpace(chosen.Name),
			Priority:  baseAiKeyPriority(chosen),
			Weight:    effectiveAiKeyWeight(chosen),
			FromRows:  true,
		}, nil
	}
	if hasSecretKey {
		detail := formatAiKeySkipReasons(skipReasons)
		if detail != "" {
			return nil, errors.Wrapf(httperrors.ErrInvalidStatus, "no available backend for model %q: %s", modelKey, detail)
		}
		return nil, errors.Wrapf(httperrors.ErrInvalidStatus, "no available backend for model %q", modelKey)
	}
	return nil, errors.Wrap(httperrors.ErrInvalidStatus, "add an enabled ai_key with secret for this provider")
}

// resolveUpstreamAPIKey picks an enabled ai_key for the provider using
// credential priority tiers, then weighted random selection within a tier.
func resolveUpstreamAPIKey(prov *SAiProvider, modelKey string) (*resolvedUpstreamAPIKey, error) {
	return resolveUpstreamAPIKeyExcluding(prov, modelKey, nil)
}

func resolveUpstreamAPIKeyExcluding(prov *SAiProvider, modelKey string, exclude map[string]bool) (*resolvedUpstreamAPIKey, error) {
	return resolveUpstreamAPIKeyExcludingWithRand(prov, modelKey, exclude, aiKeyRandIntn)
}

func resolveUpstreamAPIKeyExcludingWithRand(prov *SAiProvider, modelKey string, exclude map[string]bool, intn func(int) int) (*resolvedUpstreamAPIKey, error) {
	if prov == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider is nil")
	}
	pid := strings.TrimSpace(prov.Id)
	if pid == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "ai_provider id is empty")
	}

	keys := make([]SAiKey, 0, 32)
	q := AiKeyManager.Query().Equals("ai_provider_id", pid).Equals("enabled", true)
	err := q.All(&keys)
	if err != nil {
		return nil, errors.Wrap(err, "list ai_key for provider")
	}
	return selectUpstreamAPIKeyFromKeys(keys, modelKey, exclude, intn)
}

// RepickUpstreamAPIKey selects another ai_key for the same provider/model,
// excluding already tried ids while honoring priority tiers and same-tier weights.
func RepickUpstreamAPIKey(up *ChatUpstream, tried map[string]bool) error {
	if up == nil || strings.TrimSpace(up.AiProviderId) == "" {
		return errors.Wrap(httperrors.ErrInvalidStatus, "missing ai_provider on upstream")
	}
	provObj, err := AiProviderManager.FetchById(up.AiProviderId)
	if err != nil {
		return errors.Wrap(err, "fetch ai_provider for key repick")
	}
	prov := provObj.(*SAiProvider)
	resolved, err := resolveUpstreamAPIKeyExcluding(prov, up.UpstreamModel, tried)
	if err != nil {
		return err
	}
	up.APIKey = resolved.Secret
	up.AiKeyId = resolved.AiKeyId
	up.AiKeyName = resolved.AiKeyName
	up.AiKeyPriority = resolved.Priority
	up.AiKeyWeight = resolved.Weight
	up.FallbackCount++
	if up.FallbackReason == "" {
		up.FallbackReason = "key_failover"
	}
	return nil
}

// RepickUpstreamCredentialOrTarget tries another credential in the current
// target/provider first, then advances to the next ordered route target.
func RepickUpstreamCredentialOrTarget(up *ChatUpstream, tried map[string]bool) error {
	if up == nil {
		return errors.Wrap(httperrors.ErrInvalidStatus, "nil upstream")
	}
	if err := RepickUpstreamAPIKey(up, tried); err == nil {
		return nil
	}
	switched, err := up.SwitchToNextTarget(tried)
	if err != nil {
		return err
	}
	if switched {
		return nil
	}
	return errors.Wrap(httperrors.ErrInvalidStatus, "no available upstream credential or target")
}
