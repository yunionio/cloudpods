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

package huawei

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

func ProbeBMCConsoles(ctx context.Context, driver string, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, error) {
	out := api.BMCConsoleSupport{}
	if input == nil || input.Host == "" {
		return out, errors.Errorf("bmc host is empty")
	}
	const tag = "detect-bmc-consoles"
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		support, connected, err := detectAt(ctx, tag, driver, base, input)
		if !connected {
			log.Infof("%s driver=%s host=%s scheme=%s unreachable err=%v", tag, driver, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			return support, err
		}
		log.Infof("%s driver=%s host=%s scheme=%s jnlp=%v h5=%v", tag, driver, input.Host, scheme, support.Jnlp, support.H5)
		return support, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return out, errors.Wrap(last, "bmc web console unreachable")
}

func detectAt(ctx context.Context, tag, driver, base string, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, bool, error) {
	out := api.BMCConsoleSupport{}
	client := bmchttp.NewClient()
	status, _, _, err := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return out, false, err
	}

	sess, loginStatus, err := webLogin(ctx, client, tag, driver, base, input.Username, input.Password)
	if err != nil && loginStatus == 0 {
		return out, true, err
	}
	if err != nil {
		return out, true, err
	}
	webOK := sess != nil
	if webOK {
		if findHTML5Path(ctx, client, tag, driver, base, input.Password, sess.headers()) != "" {
			out.H5 = true
		}
		sess.logout(context.Background(), client, tag, driver, base, input.Password)
	} else if findHTML5Path(ctx, client, tag, driver, base, input.Password, nil) != "" {
		out.H5 = true
	}

	token, sessionPath, redfishStatus, err := openRedfishSession(ctx, client, tag, driver, base, input.Username, input.Password)
	if token == "" {
		if webOK {
			log.Infof("%s driver=%s host=%s redfish status=%d err=%v; keep web detect result", tag, driver, input.Host, redfishStatus, err)
			return out, true, nil
		}
		if err == nil {
			err = errors.Errorf("redfish session status=%d", redfishStatus)
		}
		return out, true, err
	}
	defer closeRedfishSession(context.Background(), client, tag, driver, base, input.Password, token, sessionPath)

	kvmStatus, _, kvmBody, _ := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, ibmcKvmService, redfishHeader(token), nil)
	infoStatus, _, infoBody, _ := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, ibmcKvmExportInfo, redfishHeader(token), nil)
	out.Jnlp = jnlpCapable(kvmStatus, kvmBody, infoStatus, infoBody)
	if !out.H5 {
		if findHTML5Path(ctx, client, tag, driver, base, input.Password, redfishHeader(token)) != "" {
			out.H5 = true
		}
	}
	return out, true, nil
}

func jnlpCapable(kvmStatus int, kvmBody []byte, infoStatus int, infoBody []byte) bool {
	if infoStatus >= 200 && infoStatus < 300 && len(infoBody) > 0 {
		return true
	}
	if kvmStatus >= 200 && kvmStatus < 300 && strings.Contains(strings.ToLower(string(kvmBody)), "exportkvmstartupfile") {
		return true
	}
	return false
}
