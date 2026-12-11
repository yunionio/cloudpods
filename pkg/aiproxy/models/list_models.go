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
	Category string `json:"category,omitempty"`
}

// ListModelsForVirtualKey returns OpenAI-compatible model ids reachable by the virtual key
// on the current aiproxy node (project ai_routing -> ai_routing_model -> ai_model).
func ListModelsForVirtualKey(ctx context.Context, userCred mcclient.TokenCredential, virtualKey string) ([]ModelsListEntry, error) {
	vk, err := loadEnabledVirtualKey(virtualKey)
	if err != nil {
		return nil, err
	}
	rpm := 0
	if vk.Limits != nil {
		rpm = vk.Limits.RequestsPerMinute
	}
	if err := TakeVirtualKeyRequestsPerMinute(vk.Id, rpm); err != nil {
		return nil, err
	}
	routings, err := listProjectRoutingsForVirtualKey(ctx, userCred, vk)
	if err != nil {
		return nil, err
	}
	currentNode := CurrentProxyNodeId()
	routingById := make(map[string]*SAiRouting, len(routings))
	routingIds := make([]string, 0, len(routings))
	for i := range routings {
		routingById[routings[i].Id] = &routings[i]
		if proxyNodeScopeMatches(routings[i].AiProxyNodeId, currentNode) {
			routingIds = append(routingIds, routings[i].Id)
		}
	}
	if len(routingIds) == 0 {
		return nil, nil
	}

	entries := make([]SAiRoutingModel, 0, 16)
	q := AiRoutingModelManager.Query().In("ai_routing_id", routingIds).Equals("enabled", true)
	if err := q.All(&entries); err != nil {
		return nil, errors.Wrap(err, "list ai_routing_models")
	}

	providerIds := make([]string, 0, len(entries))
	modelIds := make([]string, 0, len(entries))
	for i := range entries {
		providerIds = append(providerIds, entries[i].AiProviderId)
		modelIds = append(modelIds, entries[i].AiModelId)
	}

	providers, err := fetchEnabledAiProvidersByIds(providerIds)
	if err != nil {
		return nil, err
	}
	modelsById, err := fetchEnabledAiModelsByIds(modelIds)
	if err != nil {
		return nil, err
	}

	firstProviderByRouting := make(map[string]string, len(routingIds))
	for i := range entries {
		routingId := entries[i].AiRoutingId
		if _, ok := firstProviderByRouting[routingId]; ok {
			continue
		}
		if prov := providers[entries[i].AiProviderId]; prov != nil {
			firstProviderByRouting[routingId] = strings.TrimSpace(prov.ProviderKey)
		}
	}

	seen := make(map[string]ModelsListEntry, len(entries)+len(routingIds))
	created := time.Now().Unix()

	// Pass 1: ai_routing.model_key is itself a client-facing model id.
	for i := range routings {
		routing := &routings[i]
		if !proxyNodeScopeMatches(routing.AiProxyNodeId, currentNode) {
			continue
		}
		id := strings.TrimSpace(routing.ModelKey)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = modelsListEntryFromModel(
			id,
			firstProviderByRouting[routing.Id],
			created,
			firstBoundModelForRouting(routing.Id, entries, modelsById),
		)
	}

	// Pass 2: ai_routing_model entries as flat or hierarchical client-facing ids.
	// Decision-enabled routings only expose model_key (e.g. "auto"); candidates stay internal.
	for i := range entries {
		e := &entries[i]
		routing := routingById[e.AiRoutingId]
		if routing == nil {
			continue
		}
		if routing.RouterEnabled {
			continue
		}
		prov := providers[e.AiProviderId]
		mdl := modelsById[e.AiModelId]
		if prov == nil || mdl == nil {
			continue
		}
		if !virtualKeyAllowsProvider(vk, prov) {
			continue
		}
		routeKey := strings.TrimSpace(routing.ModelKey)
		if routeKey != "" {
			part := clientFacingModelID(routing, e, mdl)
			// Same string as the flat route key is already listed in pass 1; skip
			// redundant "route/route" when catalog part equals the route key.
			if part == "" || part == routeKey {
				continue
			}
			id := routeKey + "/" + part
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = modelsListEntryFromModel(id, strings.TrimSpace(prov.ProviderKey), created, mdl)
			continue
		}
		id := clientFacingModelID(routing, e, mdl)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = modelsListEntryFromModel(id, strings.TrimSpace(prov.ProviderKey), created, mdl)
	}
	if len(seen) == 0 {
		return nil, nil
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

// ClientFacingModelIDsForRouting returns client-facing model ids for one ai_routing and its bindings.
func ClientFacingModelIDsForRouting(
	routing *SAiRouting,
	bindings []SAiRoutingModel,
	modelsById map[string]*SAiModel,
	providers map[string]*SAiProvider,
) []string {
	if routing == nil {
		return nil
	}
	seen := make(map[string]struct{})
	if id := strings.TrimSpace(routing.ModelKey); id != "" {
		seen[id] = struct{}{}
	}
	// Decision router: client only sees the routing model_key (e.g. auto).
	if routing.RouterEnabled {
		if len(seen) == 0 {
			return nil
		}
		out := make([]string, 0, len(seen))
		for id := range seen {
			out = append(out, id)
		}
		sort.Strings(out)
		return out
	}
	routeKey := strings.TrimSpace(routing.ModelKey)
	for i := range bindings {
		e := &bindings[i]
		prov := providers[e.AiProviderId]
		mdl := modelsById[e.AiModelId]
		if prov == nil || mdl == nil {
			continue
		}
		var id string
		if routeKey != "" {
			part := clientFacingModelID(routing, e, mdl)
			if part == "" || part == routeKey {
				continue
			}
			id = routeKey + "/" + part
		} else {
			id = clientFacingModelID(routing, e, mdl)
		}
		if id == "" {
			continue
		}
		seen[id] = struct{}{}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// VisualActiveClientModelIDsForRouting returns client-facing model ids whose
// bound ai_model has VisualActive() (enabled visual extension + provider/model columns).
func VisualActiveClientModelIDsForRouting(
	routing *SAiRouting,
	bindings []SAiRoutingModel,
	modelsById map[string]*SAiModel,
	providers map[string]*SAiProvider,
) map[string]struct{} {
	out := make(map[string]struct{})
	if routing == nil {
		return out
	}
	routeKey := strings.TrimSpace(routing.ModelKey)
	for i := range bindings {
		e := &bindings[i]
		prov := providers[e.AiProviderId]
		mdl := modelsById[e.AiModelId]
		if prov == nil || mdl == nil || !mdl.VisualActive() {
			continue
		}
		var id string
		if routeKey != "" {
			part := clientFacingModelID(routing, e, mdl)
			if part == "" {
				continue
			}
			if part == routeKey {
				id = routeKey
			} else {
				id = routeKey + "/" + part
			}
		} else {
			id = clientFacingModelID(routing, e, mdl)
		}
		if id == "" {
			continue
		}
		out[id] = struct{}{}
	}
	return out
}

func hierarchicalClientModelID(routing *SAiRouting, entry *SAiRoutingModel, mdl *SAiModel) string {
	if routing == nil {
		return ""
	}
	routeKey := strings.TrimSpace(routing.ModelKey)
	if routeKey == "" {
		return ""
	}
	part := clientFacingModelID(routing, entry, mdl)
	if part == "" {
		return ""
	}
	return routeKey + "/" + part
}

func clientFacingModelID(routing *SAiRouting, entry *SAiRoutingModel, mdl *SAiModel) string {
	if entry != nil {
		if mp := strings.TrimSpace(entry.ModelPattern); mp != "" && !strings.Contains(mp, "*") {
			return mp
		}
	}
	if routing != nil {
		if mp := strings.TrimSpace(routing.ModelPattern); mp != "" && !strings.Contains(mp, "*") {
			return mp
		}
	}
	if mdl != nil {
		return strings.TrimSpace(mdl.ModelKey)
	}
	return ""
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

func firstBoundModelForRouting(
	routingId string,
	entries []SAiRoutingModel,
	modelsById map[string]*SAiModel,
) *SAiModel {
	routingId = strings.TrimSpace(routingId)
	if routingId == "" {
		return nil
	}
	for i := range entries {
		if entries[i].AiRoutingId != routingId {
			continue
		}
		if mdl := modelsById[entries[i].AiModelId]; mdl != nil {
			return mdl
		}
	}
	return nil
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
	}
	return entry
}
