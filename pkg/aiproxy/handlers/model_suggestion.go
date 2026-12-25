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

package handlers

import (
	"context"
	"net/http"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/util/rbacscope"

	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	common_policy "yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

type aiModelSuggestionScopedManager struct{}

func (aiModelSuggestionScopedManager) KeywordPlural() string {
	return "ai_models"
}

func (aiModelSuggestionScopedManager) ResourceScope() rbacscope.TRbacScope {
	return rbacscope.ScopeProject
}

func (aiModelSuggestionScopedManager) FetchOwnerId(ctx context.Context, data jsonutils.JSONObject) (mcclient.IIdentityProvider, error) {
	return db.FetchProjectInfo(ctx, data)
}

func aiModelSuggestionHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	_, query, _ := appsrv.FetchEnv(ctx, w, r)
	if query == nil {
		query = jsonutils.NewDict()
	}
	userCred := auth.FetchUserCredential(ctx, common_policy.FilterPolicyCredential)
	if _, _, err, _ := db.FetchCheckQueryOwnerScope(ctx, userCred, query, aiModelSuggestionScopedManager{}, common_policy.PolicyActionGet, true); err != nil {
		httperrors.JsonClientError(ctx, w, httperrors.NewGeneralError(err))
		return
	}
	modelKey := strings.TrimSpace(queryStringValue(query, "model_key"))
	if modelKey == "" {
		httperrors.JsonClientError(ctx, w, httperrors.NewMissingParameterError("model_key"))
		return
	}
	suggestion := map[string]interface{}{
		"model_key":      modelKey,
		"context_window": models.CatalogContextWindow(modelKey),
		"description":    models.CatalogSeedDescription(modelKey),
	}
	body := jsonutils.NewDict()
	body.Set("ai_proxy_model_suggestion", jsonutils.Marshal(suggestion))
	appsrv.SendJSON(w, body)
}
