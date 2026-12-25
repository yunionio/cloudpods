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

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const placeholderCatalogModelKey = "default"

func effectiveModelInputModalities(modelKey, category string, explicit []string) []string {
	if mods := (&api.SAiModelConfig{InputModalities: explicit}).NormalizedInputModalities(); len(mods) > 0 {
		return mods
	}
	normalizedCategory := api.NormalizeModelCategory(category)
	if normalizedCategory != "" && normalizedCategory != api.ModelCategoryLLM {
		return nil
	}
	return CatalogSeedInputModalities(modelKey)
}

func providerModelExists(providerId, modelKey string) (bool, error) {
	cnt, err := AiModelManager.Query().
		Equals("ai_provider_id", providerId).
		Equals("model_key", modelKey).
		CountWithError()
	if err != nil {
		return false, errors.Wrap(err, "count ai_model for provider")
	}
	return cnt > 0, nil
}

func createUserProviderModel(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	prov *SAiProvider,
	modelKey, description string,
	contextWindow int,
	config *api.SAiModelConfig,
	source string,
) (bool, error) {
	if prov == nil || strings.TrimSpace(prov.Id) == "" {
		return false, errors.Error("ai_provider is nil or has no id")
	}
	modelKey = strings.TrimSpace(modelKey)
	if modelKey == "" {
		return false, errors.Error("model_key is empty")
	}
	exists, err := providerModelExists(prov.Id, modelKey)
	if err != nil {
		return false, err
	}
	created := false
	if !exists {
		dataDict := jsonutils.NewDict()
		dataDict.Set("ai_provider_id", jsonutils.NewString(prov.Id))
		dataDict.Set("model_key", jsonutils.NewString(modelKey))
		dataDict.Set("enabled", jsonutils.JSONTrue)
		dataDict.Set("generate_name", jsonutils.NewString(defaultAiModelName(prov.Name, modelKey)))
		if desc := strings.TrimSpace(description); desc != "" {
			dataDict.Set("description", jsonutils.NewString(desc))
		}
		if source = strings.ToLower(strings.TrimSpace(source)); source != "" {
			dataDict.Set("source", jsonutils.NewString(source))
		}
		if contextWindow <= 0 {
			contextWindow = CatalogContextWindow(modelKey)
		}
		if contextWindow > 0 {
			dataDict.Set("context_window", jsonutils.NewInt(int64(contextWindow)))
		}
		category := ""
		var explicitModalities []string
		if config != nil {
			category = config.Category
			explicitModalities = config.InputModalities
		}
		cfg := &api.SAiModelConfig{
			Category:        api.NormalizeModelCategory(category),
			InputModalities: effectiveModelInputModalities(modelKey, category, explicitModalities),
		}
		if !cfg.IsZero() {
			dataDict.Set("config", jsonutils.Marshal(cfg))
		}
		if _, err := db.DoCreate(AiModelManager, ctx, userCred, nil, dataDict, ownerId); err != nil {
			return false, errors.Wrapf(err, "create ai_model %q for provider %s", modelKey, prov.Id)
		}
		created = true
	}
	live, err := fetchLiveAiModelByProviderAndKey(prov.Id, modelKey)
	if err != nil {
		return created, err
	}
	if live == nil {
		return created, errors.Wrapf(httperrors.ErrNotFound, "ai_model %q for provider %s", modelKey, prov.Id)
	}
	// Re-bind routings that still point at soft-deleted rows for this model_key.
	if err := remountAiRoutingModelsToModel(ctx, userCred, live); err != nil {
		return created, errors.Wrap(err, "remount ai_routing_models")
	}
	return created, nil
}

func applyProviderModelSpecs(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	prov *SAiProvider,
	specs []api.AiProviderSetModelSpec,
) (added, skipped []string, err error) {
	if prov == nil {
		return nil, nil, nil
	}
	added = make([]string, 0, len(specs))
	skipped = make([]string, 0, len(specs))
	for i := range specs {
		spec := specs[i]
		var cfg *api.SAiModelConfig
		if len(spec.InputModalities) > 0 || strings.TrimSpace(spec.Category) != "" {
			cfg = &api.SAiModelConfig{
				Category:        api.NormalizeModelCategory(spec.Category),
				InputModalities: spec.InputModalities,
			}
		}
		created, err := createUserProviderModel(ctx, userCred, ownerId, prov, spec.ModelKey, spec.Description, spec.ContextWindow, cfg, spec.Source)
		if err != nil {
			return added, skipped, err
		}
		if created {
			added = append(added, spec.ModelKey)
		} else {
			skipped = append(skipped, spec.ModelKey)
		}
	}
	return added, skipped, nil
}

func normalizeProviderModelSpecs(input api.AiProviderSetModelsInput) ([]api.AiProviderSetModelSpec, error) {
	seen := make(map[string]struct{}, len(input.Models))
	out := make([]api.AiProviderSetModelSpec, 0, len(input.Models))
	for i := range input.Models {
		mk, err := validateAiModelKey(input.Models[i].ModelKey)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[mk]; ok {
			continue
		}
		seen[mk] = struct{}{}
		spec := api.AiProviderSetModelSpec{
			ModelKey:      mk,
			Description:   strings.TrimSpace(input.Models[i].Description),
			ContextWindow: input.Models[i].ContextWindow,
		}
		if input.Models[i].ContextWindow < 0 {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "context_window must be >= 0")
		}
		if err := api.ValidateModelCategory(input.Models[i].Category); err != nil {
			return nil, errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
		spec.Category = api.NormalizeModelCategory(input.Models[i].Category)
		source := strings.ToLower(strings.TrimSpace(input.Models[i].Source))
		if source == "" {
			source = api.AiModelSourceManual
		}
		switch source {
		case api.AiModelSourceCatalog, api.AiModelSourceUpstream, api.AiModelSourceManual:
		default:
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "invalid model source %q", input.Models[i].Source)
		}
		spec.Source = source
		if mods := effectiveModelInputModalities(mk, spec.Category, input.Models[i].InputModalities); len(mods) > 0 {
			spec.InputModalities = mods
		}
		out = append(out, spec)
	}
	return out, nil
}
