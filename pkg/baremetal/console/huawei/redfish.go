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
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

const (
	ibmcKvmService    = "/redfish/v1/Managers/1/KvmService"
	ibmcKvmExport     = "/redfish/v1/Managers/1/KvmService/Actions/KvmService.ExportKvmStartupFile"
	ibmcKvmExportInfo = "/redfish/v1/Managers/1/KvmService/ExportKvmStartupFileActionInfo"
)

// RunRedfishConsole logs into iBMC over Redfish and exports the KVM startup file.
func RunRedfishConsole(ctx context.Context, driver string, input *api.ConsoleJNLPInput, kind string) (string, error) {
	tag := "console-" + kind
	log.Infof("%s start driver=%s host=%s model=%q sn=%q username=%q", tag, driver, input.Host, input.Model, input.SerialNumber, input.Username)
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		result, connected, err := ibmcRedfishAt(ctx, driver, base, input, kind)
		if !connected {
			log.Infof("%s driver=%s host=%s scheme=%s unreachable err=%v", tag, driver, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			log.Infof("%s done driver=%s host=%s scheme=%s result=error err=%s", tag, driver, input.Host, scheme, err)
			return "", err
		}
		log.Infof("%s done driver=%s host=%s scheme=%s result=ok bytes=%d", tag, driver, input.Host, scheme, len(result))
		return result, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return "", errors.Wrap(last, "bmc web console unreachable")
}

func ibmcRedfishAt(ctx context.Context, driver, base string, input *api.ConsoleJNLPInput, kind string) (string, bool, error) {
	tag := "console-" + kind
	client := bmchttp.NewClient()
	token, _, status, err := openRedfishSession(ctx, client, tag, driver, base, input.Username, input.Password)
	if err != nil && status == 0 {
		return "", false, err
	}
	if token == "" {
		return "", true, errors.Errorf("%s redfish session for %s failed status=%d", tag, driver, status)
	}
	hdr := redfishHeader(token)
	bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, ibmcKvmService, hdr, nil)
	_, _, infoBody, err := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, ibmcKvmExportInfo, hdr, nil)
	modes := exportModes(infoBody)
	if len(modes) == 0 {
		modes = []string{"Shared", "Private"}
	}
	log.Infof("%s driver=%s host=%s export modes=%s", tag, driver, input.Host, strings.Join(modes, ","))
	var last error
	for _, mode := range modes {
		body, _ := json.Marshal(map[string]string{"Mode": mode})
		postHdr := redfishHeader(token)
		status, _, respBody, reqErr := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodPost, ibmcKvmExport, postHdr, body)
		if reqErr != nil && status == 0 {
			last = reqErr
			continue
		}
		if found := exportedConsole(kind, base, status, respBody); found != "" {
			log.Infof("%s driver=%s host=%s export mode=%s status=%d matched=true bytes=%d", tag, driver, input.Host, mode, status, len(found))
			return found, true, nil
		}
		last = errors.Errorf("export mode %s status %d", mode, status)
	}
	if err != nil && last == nil {
		last = err
	}
	if last == nil {
		last = errors.Error("export returned no console")
	}
	return "", true, errors.Wrapf(last, "%s probe for %s finished without console", tag, driver)
}

func openRedfishSession(ctx context.Context, client *http.Client, tag, driver, base, user, password string) (string, string, int, error) {
	body, _ := json.Marshal(map[string]string{"UserName": user, "Password": password})
	hdr := redfishHeader("")
	status, respHdr, respBody, err := bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodPost, "/redfish/v1/SessionService/Sessions", hdr, body)
	if err != nil || status < 200 || status >= 300 {
		log.Infof("%s driver=%s host=%s redfish session status=%d, stop further redfish login", tag, driver, bmchttp.HostOf(base), status)
		return "", "", status, err
	}
	_, got := bmchttp.SessionFromResponse(respHdr, respBody)
	token := respHdr.Get("X-Auth-Token")
	if token == "" {
		token = got.Get("X-Auth-Token")
	}
	if token == "" {
		token = got.Get("Token")
	}
	log.Infof("%s driver=%s host=%s redfish session status=%d", tag, driver, bmchttp.HostOf(base), status)
	return token, redfishSessionPath(respHdr, respBody), status, nil
}

func redfishSessionPath(header http.Header, body []byte) string {
	loc := ""
	if header != nil {
		loc = header.Get("Location")
	}
	if i := strings.Index(loc, "/redfish/"); i >= 0 {
		return loc[i:]
	}
	var doc map[string]interface{}
	if json.Unmarshal(body, &doc) == nil {
		if id, ok := doc["@odata.id"].(string); ok && strings.HasPrefix(id, "/") {
			return id
		}
	}
	return ""
}

func closeRedfishSession(ctx context.Context, client *http.Client, tag, driver, base, password, token, sessionPath string) {
	if client == nil || token == "" || sessionPath == "" {
		return
	}
	if !strings.HasPrefix(sessionPath, "/") {
		sessionPath = "/redfish/v1/SessionService/Sessions/" + sessionPath
	}
	bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodDelete, sessionPath, redfishHeader(token), nil)
}

func redfishHeader(token string) http.Header {
	hdr := http.Header{}
	hdr.Set("Accept", "application/json")
	hdr.Set("Content-Type", "application/json")
	hdr.Set("OData-Version", "4.0")
	if token != "" {
		hdr.Set("X-Auth-Token", token)
	}
	return hdr
}

func exportModes(body []byte) []string {
	var doc interface{}
	if len(body) == 0 || json.Unmarshal(body, &doc) != nil {
		return nil
	}
	modes := make([]string, 0)
	var walk func(interface{})
	walk = func(v interface{}) {
		m, ok := v.(map[string]interface{})
		if !ok {
			return
		}
		if name, _ := m["Name"].(string); strings.EqualFold(name, "Mode") {
			if vals, ok := m["AllowableValues"].([]interface{}); ok {
				for _, item := range vals {
					if s, ok := item.(string); ok && s != "" {
						modes = append(modes, s)
					}
				}
			}
		}
		for _, child := range m {
			walk(child)
		}
	}
	walk(doc)
	if len(modes) > 4 {
		modes = modes[:4]
	}
	return modes
}

func exportedConsole(kind, base string, status int, body []byte) string {
	if status < 200 || status >= 300 {
		return ""
	}
	if kind == bmchttp.KindHTML5 {
		return bmchttp.HTML5AccessURL(base, ibmcKvmExport, status, body)
	}
	if api.LooksLikeJNLP(body) {
		if text := jsonJNLP(body); text != "" {
			return text
		}
		if json.Valid(body) {
			return ""
		}
		return string(body)
	}
	return ""
}

func jsonJNLP(body []byte) string {
	var doc interface{}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	var found string
	var walk func(interface{})
	walk = func(v interface{}) {
		if found != "" {
			return
		}
		switch n := v.(type) {
		case string:
			if api.LooksLikeJNLP([]byte(n)) {
				found = n
			}
		case map[string]interface{}:
			for _, child := range n {
				walk(child)
			}
		case []interface{}:
			for _, child := range n {
				walk(child)
			}
		}
	}
	walk(doc)
	return found
}
