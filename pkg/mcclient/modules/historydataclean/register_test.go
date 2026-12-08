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
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/ansible"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/cloudevent"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/cloudid"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/cloudnet"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/cloudproxy"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/devtool"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/identity"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/image"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/logger"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/monitor"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/notify"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/scheduledtask"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/webconsole"
	_ "yunion.io/x/onecloud/pkg/mcclient/modules/yunionconf"
)

// TestHistoryDataCleanModulesRegistered verifies that every database-connected
// service present in this release registers a <serviceType>-history-data-clean
// module, so apigateway can dispatch
// POST /api/v1/<serviceType>-history-data-clean to the backend service.
//
// release/3.11 has no aiproxy or llm service, so those two modules are absent
// here (they are covered on master and release/4.0+).
func TestHistoryDataCleanModulesRegistered(t *testing.T) {
	mods, _ := modulebase.GetRegisterdModules()
	registered := make(map[string]bool, len(mods))
	for _, m := range mods {
		registered[m] = true
	}

	expected := []string{
		"compute-history-data-clean",
		"ansible-history-data-clean",
		"cloudid-history-data-clean",
		"cloudnet-history-data-clean",
		"cloudproxy-history-data-clean",
		"cloudevent-history-data-clean",
		"devtool-history-data-clean",
		"image-history-data-clean",
		"identity-history-data-clean",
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
