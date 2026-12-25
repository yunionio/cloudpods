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
	"time"

	"yunion.io/x/pkg/errors"
)

type aiProviderSummary struct {
	ModelCount        int
	EnabledModelCount int
	KeyCount          int
	UsableKeyCount    int
}

type aiProviderReadiness struct {
	Enabled bool
	Keys    []*SAiKey
}

// keyUsableForProviderSummary reports whether a credential can serve traffic
// from a health/configuration perspective. Model allow/block lists are applied
// separately when evaluating one specific model.
func keyUsableForProviderSummary(k *SAiKey, now time.Time) bool {
	if k == nil || !k.GetEnabled() || k.Weight <= 0 {
		return false
	}
	if strings.TrimSpace(k.GetSecret()) == "" {
		return false
	}
	h := deriveAiKeyHealth(k)
	switch h.Status {
	case HealthStatusInvalid, HealthStatusQuotaExhausted:
		return false
	case HealthStatusCooldown:
		if h.CooldownUntil.After(now) {
			return false
		}
	}
	if !h.CooldownUntil.IsZero() && h.CooldownUntil.After(now) {
		return false
	}
	return true
}

func providerHasUsableCredentialFromKeys(keys []*SAiKey, modelKey string, now time.Time) bool {
	for _, k := range keys {
		if !keyUsableForProviderSummary(k, now) {
			continue
		}
		if !aiKeyAcceptsModel(k, modelKey) {
			continue
		}
		return true
	}
	return false
}

func buildAiProviderSummaries(providerIDs []string) (map[string]aiProviderSummary, error) {
	ids := uniqueNonEmptyStrings(providerIDs)
	out := make(map[string]aiProviderSummary, len(ids))
	for _, id := range ids {
		out[id] = aiProviderSummary{}
	}
	if len(ids) == 0 {
		return out, nil
	}
	models := make([]SAiModel, 0, len(ids)*4)
	if err := AiModelManager.Query().In("ai_provider_id", ids).All(&models); err != nil {
		return nil, errors.Wrap(err, "list ai_models for provider summary")
	}
	for i := range models {
		m := &models[i]
		s := out[m.AiProviderId]
		s.ModelCount++
		if m.GetEnabled() {
			s.EnabledModelCount++
		}
		out[m.AiProviderId] = s
	}
	keys := make([]SAiKey, 0, len(ids)*2)
	if err := AiKeyManager.Query().In("ai_provider_id", ids).All(&keys); err != nil {
		return nil, errors.Wrap(err, "list ai_keys for provider summary")
	}
	now := time.Now().UTC()
	for i := range keys {
		k := &keys[i]
		s := out[k.AiProviderId]
		s.KeyCount++
		if keyUsableForProviderSummary(k, now) {
			s.UsableKeyCount++
		}
		out[k.AiProviderId] = s
	}
	return out, nil
}

func buildAiProviderReadinessMap(providerIDs []string) (map[string]*aiProviderReadiness, error) {
	ids := uniqueNonEmptyStrings(providerIDs)
	out := make(map[string]*aiProviderReadiness, len(ids))
	for _, id := range ids {
		out[id] = &aiProviderReadiness{}
	}
	if len(ids) == 0 {
		return out, nil
	}
	providers := make([]SAiProvider, 0, len(ids))
	if err := AiProviderManager.Query().In("id", ids).All(&providers); err != nil {
		return nil, errors.Wrap(err, "list ai_providers for readiness")
	}
	for i := range providers {
		p := &providers[i]
		out[p.Id] = &aiProviderReadiness{Enabled: p.GetEnabled()}
	}
	keys := make([]SAiKey, 0, len(ids)*2)
	if err := AiKeyManager.Query().In("ai_provider_id", ids).Equals("enabled", true).All(&keys); err != nil {
		return nil, errors.Wrap(err, "list ai_keys for readiness")
	}
	for i := range keys {
		k := &keys[i]
		r := out[k.AiProviderId]
		if r == nil {
			r = &aiProviderReadiness{}
			out[k.AiProviderId] = r
		}
		r.Keys = append(r.Keys, k)
	}
	return out, nil
}
