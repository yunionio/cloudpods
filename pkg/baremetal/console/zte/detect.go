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
	zteLoginPath = "/api/session"
	zteJNLPPath  = "/api/remote_control/get/kvm/launch"
)

var zteH5Paths = []string{
	"/api/settings/media/h5viewercfg",
	"/viewer.html",
	"/page/kvm.html",
}

func detectBMCConsoles(ctx context.Context, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, error) {
	out := api.BMCConsoleSupport{}
	if input == nil || input.Host == "" {
		return out, errors.Errorf("bmc host is empty")
	}
	const tag = "detect-bmc-consoles"
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		support, connected, err := detectAt(ctx, tag, base, input)
		if !connected {
			log.Infof("%s driver=zte host=%s scheme=%s unreachable err=%v", tag, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			return support, err
		}
		log.Infof("%s driver=zte host=%s scheme=%s jnlp=%v h5=%v", tag, input.Host, scheme, support.Jnlp, support.H5)
		return support, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return out, errors.Wrap(last, "bmc web console unreachable")
}

func detectAt(ctx context.Context, tag, base string, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, bool, error) {
	out := api.BMCConsoleSupport{}
	client := bmchttp.NewClient()

	status, _, _, err := bmchttp.Exchange(ctx, client, tag, "zte", input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return out, false, err
	}

	sess, err := loginSession(ctx, client, tag, base, input)
	if err != nil {
		return out, true, err
	}
	if _, ok := readJNLP(ctx, client, tag, base, input.Password, sess); ok {
		out.Jnlp = true
	}

	out.H5 = detectHTML5(ctx, client, tag, base, input.Password, sess.header(base, "application/json, text/html, */*"))

	sess.logout(ctx, client, tag, base, input.Password)
	return out, true, nil
}

func readJNLP(ctx context.Context, client *http.Client, tag, base, password string, sess *bmcSession) (string, bool) {
	session := sess.jnlpHeader(base)
	if body, ok := readJNLPOnce(ctx, client, tag, base, password, session, "session"); ok {
		return body, true
	}
	ajax := session.Clone()
	ajax.Set("X-Requested-With", "XMLHttpRequest")
	return readJNLPOnce(ctx, client, tag, base, password, ajax, "ajax")
}

func readJNLPOnce(ctx context.Context, client *http.Client, tag, base, password string, hdr http.Header, mode string) (string, bool) {
	status, respHdr, body, err := bmchttp.Exchange(ctx, client, tag, "zte", password, base, http.MethodGet, zteJNLPPath, hdr, nil)
	if err != nil && status == 0 {
		log.Infof("%s driver=zte host=%s jnlp %s: %v", tag, bmchttp.HostOf(base), mode, err)
		return "", false
	}
	ok := jnlpDocument(status, respHdr, body)
	log.Infof("%s driver=zte host=%s jnlp %s %s status=%d matched=%v bytes=%d", tag, bmchttp.HostOf(base), mode, zteJNLPPath, status, ok, len(body))
	if !ok {
		return "", false
	}
	return string(body), true
}

func openJNLP(ctx context.Context, input *api.ConsoleJNLPInput) (string, error) {
	if input == nil || input.Host == "" {
		return "", errors.Errorf("bmc host is empty")
	}
	const tag = "console-jnlp"
	log.Infof("%s start driver=zte host=%s model=%q sn=%q username=%q", tag, input.Host, input.Model, input.SerialNumber, input.Username)
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		body, connected, err := openJNLPAt(ctx, tag, base, input)
		if !connected {
			log.Infof("%s driver=zte host=%s scheme=%s unreachable err=%v", tag, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			log.Infof("%s done driver=zte host=%s scheme=%s result=error err=%s", tag, input.Host, scheme, err)
			return "", err
		}
		log.Infof("%s done driver=zte host=%s scheme=%s result=ok bytes=%d", tag, input.Host, scheme, len(body))
		return body, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return "", errors.Wrap(last, "bmc web console unreachable")
}

func openJNLPAt(ctx context.Context, tag, base string, input *api.ConsoleJNLPInput) (string, bool, error) {
	client := bmchttp.NewClient()
	status, _, _, err := bmchttp.Exchange(ctx, client, tag, "zte", input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return "", false, err
	}
	sess, err := loginSession(ctx, client, tag, base, input)
	if err != nil {
		return "", true, err
	}
	body, ok := readJNLP(ctx, client, tag, base, input.Password, sess)
	if !ok {
		return "", true, errors.Errorf("%s probe for zte finished without jnlp", tag)
	}
	return body, true, nil
}

func jnlpDocument(status int, hdr http.Header, body []byte) bool {
	if status < 200 || status >= 300 || len(body) == 0 {
		return false
	}
	if api.LooksLikeJNLP(body) {
		return true
	}
	if hdr == nil {
		return false
	}
	return strings.Contains(strings.ToLower(hdr.Get("Content-Type")), "jnlp")
}

func detectHTML5(ctx context.Context, client *http.Client, tag, base, password string, session http.Header) bool {
	for _, path := range zteH5Paths {
		hdr := session.Clone()
		hdr.Set("Accept", "application/json, text/html, */*")
		status, _, body, err := bmchttp.Exchange(ctx, client, tag, "zte", password, base, http.MethodGet, path, hdr, nil)
		if err != nil || status < 200 || status >= 400 {
			continue
		}
		if bmchttp.HTML5AccessURL(base, path, status, body) != "" {
			return true
		}
		if looksLikeZTEHTML5(body, path) {
			return true
		}
	}
	return false
}

func looksLikeZTEHTML5(body []byte, path string) bool {
	text := strings.ToLower(string(body))
	if zteViewerScript(text) {
		return true
	}
	for _, marker := range []string{
		"novnc", "h5viewer", "h5_kvm", "h5kvm", "html5viewer", "rfb.js",
		"websockify", "kvm_h5", "starth5kvm", "html5kvm", "starthtml5", "jviewer",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	if strings.HasSuffix(path, "h5viewercfg") {
		return strings.Contains(text, "h5") || strings.Contains(text, "novnc") ||
			strings.Contains(text, "websocket") || strings.Contains(text, "kvm")
	}
	if strings.Contains(path, "viewer.html") || strings.Contains(path, "kvm.html") {
		if strings.Contains(text, "<html") || strings.Contains(text, "<!doctype") || strings.Contains(text, "<script") {
			if strings.Contains(text, "html5shiv") && !strings.Contains(text, "novnc") && !strings.Contains(text, "h5viewer") {
				return false
			}
			return strings.Contains(text, "american megatrends") || strings.Contains(text, "jviewer") ||
				strings.Contains(text, "rfb") || strings.Contains(text, "kvm")
		}
	}
	return false
}

func zteViewerScript(text string) bool {
	return strings.Contains(text, "viewer.min.js") || strings.Contains(text, "/app/main")
}

func zteLoginOK(status int, body []byte) bool {
	if status < 200 || status >= 400 || status == http.StatusNotImplemented {
		return false
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(body, &doc); err != nil {
		return status < 300
	}
	text := strings.ToLower(string(body))
	for _, needle := range []string{
		"invalid username", "invalid password", "login failed",
		"could not login", "unauthorized",
	} {
		if strings.Contains(text, needle) {
			return false
		}
	}
	switch code := doc["code"].(type) {
	case float64:
		if int(code) == 1009 {
			return false
		}
	case string:
		if code == "1009" {
			return false
		}
	}
	if cc, ok := doc["cc"].(float64); ok && int(cc) != 0 {
		if strings.Contains(text, "error") || strings.Contains(text, "fail") {
			return false
		}
	}
	if cc, ok := doc["CC"].(float64); ok && int(cc) != 0 {
		if strings.Contains(text, "error") || strings.Contains(text, "fail") {
			return false
		}
	}
	return true
}
