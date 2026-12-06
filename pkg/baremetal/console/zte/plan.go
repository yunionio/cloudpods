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

package zte

import (
	"net/http"
	"net/url"

	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

func formLogin(user, pass string) []byte {
	values := url.Values{}
	values.Set("username", user)
	values.Set("password", pass)
	return []byte(values.Encode())
}

func ztePlan() bmchttp.Plan {
	// Form login plus GET /api/remote_control/get/kvm/launch returns the JViewer JNLP.
	return bmchttp.Plan{
		Discover: []string{"/", "/index.html"},
		Logins: []bmchttp.Login{
			{Path: "/api/session", ContentType: "application/x-www-form-urlencoded", Build: formLogin},
		},
		JNLPCall: []bmchttp.Call{
			{Method: http.MethodGet, Path: "/api/remote_control/get/kvm/launch"},
		},
		HTML5: []bmchttp.Call{
			{Method: http.MethodGet, Path: "/api/kvm/token"},
			{Method: http.MethodGet, Path: "/api/settings/media/h5viewercfg"},
		},
	}
}
