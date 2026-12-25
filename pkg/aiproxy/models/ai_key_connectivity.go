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
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// PerformTestConnectivity probes the provider upstream using this specific
// credential secret.
func (k *SAiKey) PerformTestConnectivity(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiKeyTestConnectivityInput,
) (api.AiProviderTestConnectivityOutput, error) {
	out := api.AiProviderTestConnectivityOutput{}
	if k == nil || strings.TrimSpace(k.AiProviderId) == "" {
		return out, errors.Wrap(httperrors.ErrInvalidStatus, "ai_key has no ai_provider_id")
	}
	secret := strings.TrimSpace(k.GetSecret())
	if secret == "" {
		return out, errors.Wrap(httperrors.ErrInvalidStatus, "ai_key secret is empty")
	}
	pObj, err := AiProviderManager.FetchById(k.AiProviderId)
	if err != nil {
		return out, errors.Wrap(err, "fetch ai_provider for key connectivity test")
	}
	prov := pObj.(*SAiProvider)
	models, fromCatalog, err := listProviderModels(ctx, prov.ProviderKey, secret, prov.Config, providerTestConnectivityTimeout)
	if err != nil {
		return out, err
	}
	return connectivityTestOutput(models, fromCatalog), nil
}
