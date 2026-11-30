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

package scoperesources

import (
	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/util/printutils"

	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
)

type ScopeResourcesManager struct {
	modulebase.ResourceManager
}

func NewScopeResourcesManagers(newManager func(string, string, []string, []string) modulebase.ResourceManager) ScopeResourcesManager {
	man := ScopeResourcesManager{
		ResourceManager: newManager("scope-resource", "scope-resources",
			[]string{"resource", "tenant_id", "tenant", "domain_id", "domain", "owner_id", "res_count"},
			[]string{}),
	}
	modules.Register(&man)
	return man
}

func (man *ScopeResourcesManager) List(session *mcclient.ClientSession, params jsonutils.JSONObject) (*printutils.ListResult, error) {
	return modulebase.ListScopeResources(session, man.ServiceType(), man.Version())
}
