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

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

type previewKeyStore struct {
	projectID string
}

func (s previewKeyStore) Authenticate(ctx context.Context, secret string) (*engine.APIKeyView, error) {
	_ = ctx
	_ = secret
	return &engine.APIKeyView{ID: "preview", ProjectID: s.projectID, AllowAllRoutes: true}, nil
}

// PerformPreview resolves the route without calling upstream and returns the
// explainable target/credential plan.
func (routing *SAiRouting) PerformPreview(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiRoutingPreviewInput,
) (jsonutils.JSONObject, error) {
	_ = userCred
	endpoint := strings.ToLower(strings.TrimSpace(input.Endpoint))
	if endpoint == "" {
		endpoint = api.ModelEndpointChat
	}
	routeName := strings.TrimSpace(routing.ModelKey)
	if routeName == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "route model_key is required")
	}
	resolver := &engine.Resolver{
		APIKeys:     previewKeyStore{projectID: routing.ProjectId},
		Routes:      DBRouteStore{},
		Credentials: engine.WeightedCredentialPicker{},
	}
	plan, err := resolver.Resolve(ctx, "", engine.RequestView{
		ProjectID: routing.ProjectId,
		RouteName: routeName,
		Endpoint:  endpoint,
	})
	if err != nil {
		return nil, PublicErrorToHTTP(err)
	}
	out := api.AiRoutingPreviewOutput{
		RouteId:   routing.Id,
		RouteName: routeName,
		Strategy:  EffectiveRouteStrategy(routing),
		Targets:   make([]api.AiRoutePreviewTarget, 0, len(plan.Targets)),
	}
	out.EffectiveStatus, out.EffectiveReasons = RouteEffectiveStatus(ctx, routing)
	for _, t := range plan.Targets {
		out.Targets = append(out.Targets, previewTarget(t))
	}
	if plan.SelectedTarget != nil {
		t := previewTarget(*plan.SelectedTarget)
		out.SelectedTarget = &t
		for _, c := range plan.Credentials[plan.SelectedTarget.ID] {
			out.Credentials = append(out.Credentials, api.AiRoutePreviewCredential{
				CredentialId: c.ID,
				Name:         c.Name,
				Priority:     c.Priority,
				Weight:       c.Weight,
				HealthStatus: c.Health.Status,
			})
		}
	}
	for _, s := range plan.SkippedTargets {
		out.SkippedTargets = append(out.SkippedTargets, api.AiRoutePreviewSkipped{
			TargetId: s.TargetID,
			Reason:   s.Reason,
		})
	}
	out.DecisionModel = plan.Selection.DecisionModel
	out.DecisionReason = plan.Selection.Reason
	out.DecisionFallback = plan.Selection.SkippedReason
	return jsonutils.Marshal(out), nil
}

func previewTarget(t engine.TargetView) api.AiRoutePreviewTarget {
	return api.AiRoutePreviewTarget{
		TargetId:   t.ID,
		ModelId:    t.ModelID,
		ModelKey:   t.ModelKey,
		ProviderId: t.ProviderID,
		Priority:   t.Priority,
		Weight:     t.Weight,
	}
}
