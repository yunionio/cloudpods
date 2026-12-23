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

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// normalizeRouteStrategy resolves and validates a typed route strategy.
// targetModelIDs are the route targets known for this route (create models or stored rows).
func normalizeRouteStrategy(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	projectID, routingID string,
	in *api.AiRouteStrategy,
	targetModelIDs []string,
) (*api.AiRouteStrategy, *SAiModel, error) {
	strategy, err := api.NormalizeAiRouteStrategy(in)
	if err != nil {
		return nil, nil, errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	if strategy.EffectiveType() != api.AiRouteStrategyTypeDecision {
		return strategy, nil, nil
	}
	mdl, err := resolveRouteStrategyDecisionModel(ctx, userCred, projectID, routingID, strategy.ModelID, targetModelIDs)
	if err != nil {
		return nil, nil, err
	}
	strategy.ModelID = mdl.Id
	return strategy, mdl, nil
}

func resolveRouteStrategyDecisionModel(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	projectID, routingID, modelRef string,
	targetModelIDs []string,
) (*SAiModel, error) {
	ref := strings.TrimSpace(modelRef)
	if ref == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id is required")
	}
	mdl, err := fetchAiModelRef(ctx, userCred, "", ref)
	if err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id: "+err.Error())
	}
	if !mdl.GetEnabled() {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id refers to a disabled ai_model")
	}
	if projectID != "" && strings.TrimSpace(mdl.ProjectId) != "" && mdl.ProjectId != projectID {
		return nil, errors.Wrap(httperrors.ErrForbidden, "strategy.model_id must belong to the same project")
	}
	pObj, err := AiProviderManager.FetchById(mdl.AiProviderId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch strategy ai_provider")
	}
	prov := pObj.(*SAiProvider)
	if !prov.GetEnabled() {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id provider is disabled")
	}
	if projectID != "" && strings.TrimSpace(prov.ProjectId) != "" && prov.ProjectId != projectID {
		return nil, errors.Wrap(httperrors.ErrForbidden, "strategy.model_id provider must belong to the same project")
	}
	for _, id := range targetModelIDs {
		if strings.TrimSpace(id) == mdl.Id {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id cannot also be a target of the same route")
		}
	}
	if strings.TrimSpace(routingID) != "" {
		n, err := AiRoutingModelManager.Query().Equals("ai_routing_id", routingID).Equals("ai_model_id", mdl.Id).CountWithError()
		if err != nil {
			return nil, errors.Wrap(err, "check strategy model not a route target")
		}
		if n > 0 {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "strategy.model_id cannot also be a target of the same route")
		}
	}
	return mdl, nil
}

func targetModelIDsFromItems(items []api.AiRoutingModelItem) []string {
	out := make([]string, 0, len(items))
	for i := range items {
		if id := strings.TrimSpace(items[i].AiModelId); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func storedTargetModelIDs(routingID string) ([]string, error) {
	if strings.TrimSpace(routingID) == "" {
		return nil, nil
	}
	rows := make([]SAiRoutingModel, 0)
	if err := AiRoutingModelManager.Query().Equals("ai_routing_id", routingID).All(&rows); err != nil {
		return nil, errors.Wrap(err, "list route targets for strategy validation")
	}
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].AiModelId)
	}
	return out, nil
}
