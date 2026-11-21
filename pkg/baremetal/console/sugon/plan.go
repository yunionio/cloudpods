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

package sugon

import (
	"net/http"

	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

func defaultDiscoverPaths() []string {
	return []string{
		"/",
		"/index.html",
		"/login.html",
		"/view/home",
		"/UI/Rest/Login",
		"/api/session",
		"/bmc/php/processparameter.php",
		"/page/login.html",
	}
}

func defaultJNLPPaths() []string {
	return []string{
		"/bmc/pages/kvm.jnlp",
		"/bmc/pages/remote/kvm.jnlp",
		"/UI/Rest/KvmService/GenerateJNLP",
		"/viewer.jnlp",
		"/Java/jviewer.jnlp",
		"/api/kvmjnlp",
		"/api/kvm/jnlp",
		"/page/jviewer.jnlp",
	}
}

func amiHTML5Calls() []bmchttp.Call {
	return []bmchttp.Call{
		{Method: http.MethodGet, Path: "/api/kvm/token"},
		{Method: http.MethodGet, Path: "/api/settings/media/remote/kvm"},
		{Method: http.MethodGet, Path: "/viewer.html"},
		{Method: http.MethodGet, Path: "/page/kvm.html"},
		{Method: http.MethodGet, Path: "/novnc/vnc.html"},
		{Method: http.MethodGet, Path: "/api/remote_control/get/kvm/launch"},
	}
}

func amiPlan() bmchttp.Plan {
	// Do not guess a password login: AMI MegaRAC HTML5/JNLP discovery is unauthenticated.
	return bmchttp.Plan{
		Discover: defaultDiscoverPaths(),
		JNLP:     defaultJNLPPaths(),
		HTML5:    amiHTML5Calls(),
	}
}
