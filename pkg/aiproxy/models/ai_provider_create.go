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
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

const (
	maxAiKeyNameLen = 128
	// Reserve room for the numeric suffix GenerateName2 appends on name conflicts.
	maxAiKeyGenerateBaseLen = maxAiKeyNameLen - 8
)

func providerDefaultCredentialName(providerName string) string {
	name := strings.TrimSpace(providerName)
	if name == "" {
		return ""
	}
	suffix := "-key"
	maxBaseLen := maxAiKeyGenerateBaseLen - len(suffix)
	if len(name) > maxBaseLen {
		name = name[:maxBaseLen]
	}
	return name + suffix
}

func normalizeProviderCreateKey(key *api.AiProviderCreateKeyInput, defaultName string) (*api.AiProviderCreateKeyInput, error) {
	if key == nil {
		return nil, nil
	}
	secret := strings.TrimSpace(key.Secret)
	if secret == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "key.secret is required")
	}
	name := strings.TrimSpace(key.Name)
	if name == "" {
		name = strings.TrimSpace(defaultName)
	}
	if name == "" {
		name = "default"
	}
	if len(name) > maxAiKeyNameLen {
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "key.name too long (max %d)", maxAiKeyNameLen)
	}
	priority, err := normalizeAiKeyPriority(key.Priority)
	if err != nil {
		return nil, errors.Wrap(err, "key.priority")
	}
	weight := key.Weight
	if weight < 0 {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "key.weight must be >= 0")
	}
	if weight == 0 {
		weight = 1
	}
	if weight > 100 {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "key.weight must be <= 100")
	}
	return &api.AiProviderCreateKeyInput{
		Name:             name,
		Secret:           secret,
		Priority:         priority,
		Weight:           weight,
		AllowedModelKeys: normalizeModelKeyList(key.AllowedModelKeys),
		BlockedModelKeys: normalizeModelKeyList(key.BlockedModelKeys),
	}, nil
}

func normalizeProviderCreateModels(
	models []api.AiProviderSetModelSpec,
	modelKeys []string,
) ([]api.AiProviderSetModelSpec, error) {
	combined := make([]api.AiProviderSetModelSpec, 0, len(models)+len(modelKeys))
	combined = append(combined, models...)
	for _, raw := range modelKeys {
		combined = append(combined, api.AiProviderSetModelSpec{ModelKey: raw})
	}
	if len(combined) == 0 {
		return nil, nil
	}
	return normalizeProviderModelSpecs(api.AiProviderSetModelsInput{Models: combined})
}

func normalizeProviderCreateBundleInput(input *api.AiProviderCreateInput) (*api.AiProviderCreateInput, error) {
	if input == nil {
		return &api.AiProviderCreateInput{}, nil
	}
	out := *input
	if out.Key == nil && strings.TrimSpace(out.Secret) != "" {
		out.Key = &api.AiProviderCreateKeyInput{Secret: out.Secret}
	}
	if out.Key != nil {
		key, err := normalizeProviderCreateKey(out.Key, providerDefaultCredentialName(out.GenerateName))
		if err != nil {
			return nil, err
		}
		out.Key = key
	}
	out.Secret = ""
	models, err := normalizeProviderCreateModels(out.Models, out.ModelKeys)
	if err != nil {
		return nil, err
	}
	out.Models = models
	out.ModelKeys = nil
	return &out, nil
}

func parseProviderCreateBundleInput(data jsonutils.JSONObject) (*api.AiProviderCreateInput, error) {
	input := api.AiProviderCreateInput{}
	if data != nil {
		if err := data.Unmarshal(&input); err != nil {
			return nil, errors.Wrap(err, "unmarshal provider create input")
		}
	}
	return normalizeProviderCreateBundleInput(&input)
}

func providerInitialKeyGenerateName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "default"
	}
	if len(name) > maxAiKeyGenerateBaseLen {
		name = name[:maxAiKeyGenerateBaseLen]
	}
	return name
}

func buildProviderInitialKeyCreateData(providerID string, key *api.AiProviderCreateKeyInput) *jsonutils.JSONDict {
	if key == nil {
		return nil
	}
	dict := jsonutils.NewDict()
	dict.Set("ai_provider_id", jsonutils.NewString(providerID))
	// Use generate_name so onecloud appends a suffix when a credential with the
	// requested name already exists instead of failing the whole provider create.
	dict.Set("generate_name", jsonutils.NewString(providerInitialKeyGenerateName(key.Name)))
	dict.Set("secret", jsonutils.NewString(key.Secret))
	dict.Set("priority", jsonutils.NewInt(int64(key.Priority)))
	dict.Set("weight", jsonutils.NewInt(int64(key.Weight)))
	dict.Set("source", jsonutils.NewString(api.AiKeySourceProviderCreate))
	dict.Set("enabled", jsonutils.JSONTrue)
	if len(key.AllowedModelKeys) > 0 {
		dict.Set("allowed_model_keys", jsonutils.Marshal(key.AllowedModelKeys))
	}
	if len(key.BlockedModelKeys) > 0 {
		dict.Set("blocked_model_keys", jsonutils.Marshal(key.BlockedModelKeys))
	}
	return dict
}

func createProviderInitialKey(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	prov *SAiProvider,
	key *api.AiProviderCreateKeyInput,
) (*SAiKey, error) {
	if key == nil {
		return nil, nil
	}
	dict := buildProviderInitialKeyCreateData(prov.Id, key)
	obj, err := db.DoCreate(AiKeyManager, ctx, userCred, nil, dict, ownerId)
	if err != nil {
		return nil, errors.Wrap(err, "create provider initial ai_key")
	}
	created, ok := obj.(*SAiKey)
	if !ok {
		return nil, errors.Wrap(httperrors.ErrInternalError, "provider initial ai_key create returned unexpected type")
	}
	return created, nil
}

// cleanupFailedProviderCreate removes partially created provider children and
// the provider row itself so a failed one-shot create never leaves a half-ready
// provider configuration behind.
func cleanupFailedProviderCreate(ctx context.Context, userCred mcclient.TokenCredential, prov *SAiProvider) {
	if prov == nil || strings.TrimSpace(prov.Id) == "" {
		return
	}
	keys := make([]SAiKey, 0, 4)
	if err := AiKeyManager.Query().Equals("ai_provider_id", prov.Id).All(&keys); err == nil {
		for i := range keys {
			k := &keys[i]
			k.SetModelManager(AiKeyManager, k)
			if err := db.DeleteModel(ctx, userCred, k); err != nil {
				log.Errorf("provider create cleanup ai_key %s: %v", k.Id, err)
			}
		}
	}
	models := make([]SAiModel, 0, 8)
	if err := AiModelManager.Query().Equals("ai_provider_id", prov.Id).All(&models); err == nil {
		for i := range models {
			m := &models[i]
			m.SetModelManager(AiModelManager, m)
			if err := db.DeleteModel(ctx, userCred, m); err != nil {
				log.Errorf("provider create cleanup ai_model %s: %v", m.Id, err)
			}
		}
	}
	prov.SetModelManager(AiProviderManager, prov)
	if err := db.DeleteModel(ctx, userCred, prov); err != nil {
		log.Errorf("provider create cleanup ai_provider %s: %v", prov.Id, err)
	}
}

func createProviderBundleResources(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	prov *SAiProvider,
	input *api.AiProviderCreateInput,
) error {
	if prov == nil || input == nil {
		return nil
	}
	if _, err := createProviderInitialKey(ctx, userCred, ownerId, prov, input.Key); err != nil {
		return errors.Wrap(err, "create provider initial key")
	}
	if len(input.Models) > 0 {
		if _, _, err := applyProviderModelSpecs(ctx, userCred, ownerId, prov, input.Models); err != nil {
			return errors.Wrap(err, "create provider models")
		}
	}
	return nil
}
