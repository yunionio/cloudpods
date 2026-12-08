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

package historydataclean

import (
	"fmt"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
)

// HistoryDataCleanManager exposes a database-connected service's
// history-data-clean endpoint through apigateway module dispatch, e.g.
// POST /api/v1/compute-history-data-clean with body {"day": 30}.
type HistoryDataCleanManager struct {
	modulebase.ResourceManager
}

// NewHistoryDataCleanManagers registers a history-data-clean module for one
// service. newManager is the service's module factory (e.g.
// modules.NewComputeManager). The module keyword is derived from the service
// type as <serviceType>-history-data-clean, so each service registers a
// uniquely-keyed module and the gateway module name becomes
// <serviceType>-history-data-clean.
//
// Note: release/3.11 keys modules by keyword only and rejects registering the
// same keyword under different service types, so the keyword must carry the
// service type prefix (unlike master, where modulebase.Register adds the
// service type prefix automatically).
func NewHistoryDataCleanManagers(newManager func(string, string, []string, []string) modulebase.ResourceManager) HistoryDataCleanManager {
	man := HistoryDataCleanManager{
		ResourceManager: newManager("history-data-clean", "history-data-clean", nil, nil),
	}
	keyword := fmt.Sprintf("%s-history-data-clean", man.ServiceType())
	man.Keyword = keyword
	man.KeywordPlural = keyword
	modules.Register(&man)
	return man
}

// Create dispatches POST /api/v1/<service>-history-data-clean to the backend
// service's POST /history-data-clean endpoint. The body (e.g. {"day": 30}) is
// passed through verbatim. The endpoint is registered without a version prefix
// on every service, so the request carries no version segment.
func (man *HistoryDataCleanManager) Create(session *mcclient.ClientSession, params jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	return modulebase.HistoryDataCleanBody(session, man.ServiceType(), params)
}
