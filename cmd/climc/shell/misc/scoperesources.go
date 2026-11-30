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

package misc

import (
	"fmt"

	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
	"yunion.io/x/onecloud/pkg/mcclient/modules/aiproxy"
	"yunion.io/x/onecloud/pkg/mcclient/modules/cloudid"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/mcclient/modules/image"
	"yunion.io/x/onecloud/pkg/mcclient/modules/notify"
	"yunion.io/x/onecloud/pkg/mcclient/modules/scheduledtask"
	"yunion.io/x/onecloud/pkg/mcclient/modules/yunionconf"
)

func RegisterScopeResourceCmds(service string, manager modulebase.Manager) {
	R(&struct{}{}, fmt.Sprintf("%s-scope-resource-list", service), fmt.Sprintf("List scope resource counts on %s server via apigateway", service), func(s *mcclient.ClientSession, args *struct{}) error {
		result, err := manager.List(s, nil)
		if err != nil {
			return err
		}
		printList(result, manager.GetColumns(s))
		return nil
	})
}

func init() {
	cmds := []struct {
		service string
		manager modulebase.Manager
	}{
		{service: "region", manager: &compute.ScopeResources},
		{service: "image", manager: &image.ScopeResources},
		{service: "notify", manager: &notify.ScopeResources},
		{service: "cloudid", manager: &cloudid.ScopeResources},
		{service: "yunionconf", manager: &yunionconf.ScopeResources},
		{service: "scheduledtask", manager: &scheduledtask.ScopeResources},
		{service: "aiproxy", manager: &aiproxy.ScopeResources},
	}
	for i := range cmds {
		c := cmds[i]
		RegisterScopeResourceCmds(c.service, c.manager)
	}

	type ScopeResourceOptions struct {
		SERVICE string `help:"Service type, e.g. compute/image/notify/cloudid"`
	}
	R(&ScopeResourceOptions{}, "scope-resource-show", "query backend service for its scope resource count", func(s *mcclient.ClientSession, args *ScopeResourceOptions) error {
		service := args.SERVICE
		if service == "region" || service == "compute_v2" {
			service = "compute"
		}
		modName := fmt.Sprintf("%s-scope-resources", service)
		if man, err := modulebase.GetModule(s, modName); err == nil {
			result, err := man.List(s, nil)
			if err != nil {
				return err
			}
			printList(result, man.GetColumns(s))
			return nil
		}
		body, err := modules.GetScopeResources(s, args.SERVICE)
		if err != nil {
			return err
		}
		fmt.Println(body.PrettyString())
		return nil
	})
}
