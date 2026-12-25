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
	"fmt"
	"strings"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

// SAiApiKeyRoute authorizes one API key (ai_virtual_key) to call one ai_routing.
type SAiApiKeyRoute struct {
	db.SModelBase

	ApiKeyId string `width:"64" charset:"ascii" nullable:"false" primary:"true" index:"true"`
	RouteId  string `width:"64" charset:"ascii" nullable:"false" primary:"true" index:"true"`
}

type SAiApiKeyRouteManager struct {
	db.SModelBaseManager
}

var AiApiKeyRouteManager *SAiApiKeyRouteManager

func init() {
	AiApiKeyRouteManager = &SAiApiKeyRouteManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiApiKeyRoute{},
			"ai_api_key_routes_tbl",
			"ai_api_key_route",
			"ai_api_key_routes",
		),
	}
	AiApiKeyRouteManager.SetVirtualObject(AiApiKeyRouteManager)
}

func ApiKeyAuthorizedRouteIds(ctx context.Context, apiKeyId string) ([]string, error) {
	rows := make([]SAiApiKeyRoute, 0, 8)
	if err := AiApiKeyRouteManager.Query("route_id").Equals("api_key_id", apiKeyId).All(&rows); err != nil {
		return nil, errors.Wrap(err, "list ai_api_key_routes")
	}
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].RouteId)
	}
	return out, nil
}

func ApiKeyHasRoute(ctx context.Context, apiKeyId, routeId string) (bool, error) {
	n, err := AiApiKeyRouteManager.Query().Equals("api_key_id", apiKeyId).Equals("route_id", routeId).CountWithError()
	if err != nil {
		return false, errors.Wrap(err, "count ai_api_key_route")
	}
	return n > 0, nil
}

func deleteApiKeyRoutesByApiKey(apiKeyId string) error {
	apiKeyId = strings.TrimSpace(apiKeyId)
	if apiKeyId == "" {
		return nil
	}
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("DELETE FROM %s WHERE api_key_id = ?", AiApiKeyRouteManager.TableSpec().Name()),
		apiKeyId,
	)
	if err != nil {
		return errors.Wrap(err, "delete ai_api_key_routes by api_key_id")
	}
	return nil
}

func deleteApiKeyRoutesByRoute(routeId string) error {
	routeId = strings.TrimSpace(routeId)
	if routeId == "" {
		return nil
	}
	_, err := sqlchemy.GetDB().Exec(
		fmt.Sprintf("DELETE FROM %s WHERE route_id = ?", AiApiKeyRouteManager.TableSpec().Name()),
		routeId,
	)
	if err != nil {
		return errors.Wrap(err, "delete ai_api_key_routes by route_id")
	}
	return nil
}
