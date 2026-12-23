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
	"sort"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// ModelsListEntry is one OpenAI-compatible model object in GET /openai/v1/models.
type ModelsListEntry struct {
	ID              string   `json:"id"`
	Object          string   `json:"object"`
	Created         int64    `json:"created"`
	OwnedBy         string   `json:"owned_by"`
	ContextWindow   int      `json:"context_window,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
	// Category is the model serving task (llm, embedding, reranker, ...). Omitted for legacy rows.
	Category           string   `json:"category,omitempty"`
	SupportedEndpoints []string `json:"supported_endpoints,omitempty"`
	CapabilityTier     string   `json:"capability_tier,omitempty"`
	CostTier           string   `json:"cost_tier,omitempty"`
}

// ListModelsForVirtualKey returns OpenAI-compatible model ids reachable by the virtual key.
// Each authorized, enabled route exposes its model_key (the public client-facing model id);
// capability metadata is taken from the first usable enabled target model.
func ListModelsForVirtualKey(ctx context.Context, userCred mcclient.TokenCredential, virtualKey string) ([]ModelsListEntry, error) {
	vk, err := loadEnabledVirtualKey(virtualKey)
	if err != nil {
		return nil, err
	}
	if err := AdmitVirtualKeyRequest(ctx, vk.Id, time.Now().UTC()); err != nil {
		return nil, err
	}
	routings, err := listProjectRoutingsForVirtualKey(ctx, userCred, vk)
	if err != nil {
		return nil, err
	}
	authorized := make([]SAiRouting, 0, len(routings))
	routingIds := make([]string, 0, len(routings))
	for i := range routings {
		allowed, aerr := virtualKeyAllowsRoute(vk, routings[i].Id)
		if aerr != nil {
			return nil, errors.Wrap(aerr, "check route authorization")
		}
		if !allowed || strings.TrimSpace(routings[i].ModelKey) == "" {
			continue
		}
		authorized = append(authorized, routings[i])
		routingIds = append(routingIds, routings[i].Id)
	}
	if len(authorized) == 0 {
		return nil, nil
	}

	entries := make([]SAiRoutingModel, 0, 16)
	if err := AiRoutingModelManager.Query().
		In("ai_routing_id", routingIds).
		Equals("enabled", true).
		Asc("priority").Asc("id").All(&entries); err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models")
	}
	modelIds := make([]string, 0, len(entries))
	for i := range entries {
		modelIds = append(modelIds, entries[i].AiModelId)
	}
	modelsById, err := fetchEnabledAiModelsByIds(modelIds)
	if err != nil {
		return nil, err
	}
	providerIds := make([]string, 0, len(modelsById))
	for _, mdl := range modelsById {
		providerIds = append(providerIds, mdl.AiProviderId)
	}
	providers, err := fetchEnabledAiProvidersByIds(providerIds)
	if err != nil {
		return nil, err
	}

	entriesByRouting := make(map[string][]*SAiRoutingModel, len(routingIds))
	for i := range entries {
		e := &entries[i]
		entriesByRouting[e.AiRoutingId] = append(entriesByRouting[e.AiRoutingId], e)
	}

	seen := make(map[string]ModelsListEntry, len(authorized))
	created := time.Now().Unix()
	for i := range authorized {
		routing := &authorized[i]
		id := strings.TrimSpace(routing.ModelKey)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		var mdl *SAiModel
		var prov *SAiProvider
		for _, e := range entriesByRouting[routing.Id] {
			m := modelsById[e.AiModelId]
			if m == nil {
				continue
			}
			p := providers[m.AiProviderId]
			if p == nil || !virtualKeyAllowsProvider(vk, p) {
				continue
			}
			mdl, prov = m, p
			break
		}
		if mdl == nil || prov == nil {
			continue
		}
		seen[id] = modelsListEntryFromModel(id, strings.TrimSpace(prov.ProviderKey), created, mdl)
	}
	out := make([]ModelsListEntry, 0, len(seen))
	for _, item := range seen {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// ClientFacingModelIDsForRouting returns the public client-facing model ids for a route.
// With the typed route contract this is exactly route.model_key.
func ClientFacingModelIDsForRouting(
	routing *SAiRouting,
	bindings []SAiRoutingModel,
	modelsById map[string]*SAiModel,
	providers map[string]*SAiProvider,
) []string {
	_, _, _ = bindings, modelsById, providers
	if routing == nil {
		return nil
	}
	id := strings.TrimSpace(routing.ModelKey)
	if id == "" {
		return nil
	}
	return []string{id}
}

func fetchEnabledAiProvidersByIds(ids []string) (map[string]*SAiProvider, error) {
	ids = uniqueNonEmptyStrings(ids)
	if len(ids) == 0 {
		return map[string]*SAiProvider{}, nil
	}
	rows := make([]SAiProvider, 0, len(ids))
	q := AiProviderManager.Query().In("id", ids).Equals("enabled", true)
	if err := q.All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_providers")
	}
	out := make(map[string]*SAiProvider, len(rows))
	for i := range rows {
		out[rows[i].Id] = &rows[i]
	}
	return out, nil
}

func fetchEnabledAiModelsByIds(ids []string) (map[string]*SAiModel, error) {
	ids = uniqueNonEmptyStrings(ids)
	if len(ids) == 0 {
		return map[string]*SAiModel{}, nil
	}
	rows := make([]SAiModel, 0, len(ids))
	q := AiModelManager.Query().In("id", ids).Equals("enabled", true)
	if err := q.All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_models")
	}
	out := make(map[string]*SAiModel, len(rows))
	for i := range rows {
		out[rows[i].Id] = &rows[i]
	}
	return out, nil
}

func uniqueNonEmptyStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func modelsListEntryFromModel(id, ownedBy string, created int64, mdl *SAiModel) ModelsListEntry {
	entry := ModelsListEntry{
		ID:      id,
		Object:  "model",
		Created: created,
		OwnedBy: ownedBy,
	}
	if mdl != nil {
		if cw := mdl.EffectiveContextWindow(); cw > 0 {
			entry.ContextWindow = cw
		}
		if mods := mdl.Config.InputModalitiesForCatalog(); len(mods) > 0 {
			entry.InputModalities = mods
		}
		entry.Category = mdl.Config.NormalizedCategory()
		entry.SupportedEndpoints = mdl.SupportedEndpoints
		if len(entry.SupportedEndpoints) == 0 {
			entry.SupportedEndpoints, _ = api.NormalizeModelEndpoints(nil, entry.Category)
		}
		entry.CostTier = mdl.CostTier
		if entry.CostTier == "" {
			entry.CostTier = api.DeriveModelCostTier(mdl.Pricing)
		}
		entry.CapabilityTier = mdl.CapabilityTier
	}
	return entry
}
