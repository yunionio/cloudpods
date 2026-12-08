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

package historydataclean_test

import (
	"testing"

	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/loader"
)

// TestHistoryDataCleanModulesRegistered verifies that every database-connected
// service registers a <serviceType>-history-data-clean module through the
// mcclient module loader, so apigateway can dispatch
// POST /api/v1/<serviceType>-history-data-clean to the backend service.
func TestHistoryDataCleanModulesRegistered(t *testing.T) {
	mods, _ := modulebase.GetRegisterdModules()
	registered := make(map[string]bool, len(mods))
	for _, m := range mods {
		registered[m] = true
	}

	expected := []string{
		"compute-history-data-clean",
		"aiproxy-history-data-clean",
		"ansible-history-data-clean",
		"cloudid-history-data-clean",
		"cloudnet-history-data-clean",
		"cloudproxy-history-data-clean",
		"cloudevent-history-data-clean",
		"devtool-history-data-clean",
		"image-history-data-clean",
		"identity-history-data-clean",
		"llm-history-data-clean",
		"log-history-data-clean",
		"monitor-history-data-clean",
		"notify-history-data-clean",
		"scheduledtask-history-data-clean",
		"webconsole-history-data-clean",
		"yunionconf-history-data-clean",
	}
	for _, name := range expected {
		if !registered[name] {
			t.Errorf("expected module %q is not registered", name)
		}
	}
}
