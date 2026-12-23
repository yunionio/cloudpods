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

package h3c

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

const (
	h3cG7StartH5Kvm = "/redfish/v1/Managers/1/KvmService/Actions/Oem/Public/KvmService.StartH5Kvm"
	h3cG7KvmService = "/redfish/v1/Managers/1/KvmService"
)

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
			log.Infof("%s driver=h3c host=%s scheme=%s unreachable err=%v", tag, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			return support, err
		}
		log.Infof("%s driver=h3c host=%s scheme=%s jnlp=%v h5=%v", tag, input.Host, scheme, support.Jnlp, support.H5)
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
	status, _, page, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return out, false, err
	}
	js, err := h3cLoadScript(ctx, client, tag, input.Host, input.Password, base, string(page))
	if err != nil {
		return out, true, err
	}
	if h3cG7Page(js) && !h3cLoginSupported(js) {
		return detectG7(ctx, client, tag, base, input, js)
	}
	if h3cLoginSupported(js) || strings.Contains(js, "/api/rsapublickey") {
		return detectG5(ctx, client, tag, base, input, js)
	}
	hdr := h3cG7Header(base)
	secStatus, _, _, _ := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, h3cG7SecurityService, hdr, nil)
	if secStatus == http.StatusOK {
		return detectG7(ctx, client, tag, base, input, js)
	}
	return detectG5(ctx, client, tag, base, input, js)
}

func detectG5(ctx context.Context, client *http.Client, tag, base string, input *api.ConsoleJNLPInput, js string) (api.BMCConsoleSupport, bool, error) {
	out := api.BMCConsoleSupport{}
	h3cPrimeSession(ctx, client, tag, input.Password, base)
	keyStatus, _, keyBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/api/rsapublickey", h3cAjaxHeader(base), nil)
	if err != nil && keyStatus == 0 {
		return out, true, err
	}
	if keyStatus != http.StatusOK {
		return out, true, errors.Errorf("h3c public key status=%d", keyStatus)
	}
	var key struct {
		Exponent string          `json:"exponent"`
		Modulus  string          `json:"modulus"`
		RSAValue json.RawMessage `json:"RSA_Value"`
		CC       int             `json:"cc"`
	}
	if err := json.Unmarshal(keyBody, &key); err != nil {
		return out, true, errors.Wrap(err, "h3c public key")
	}
	if key.CC != 0 || key.Modulus == "" || key.Exponent == "" {
		return out, true, errors.Error("h3c public key response is incomplete")
	}
	lineWidth := h3cLoginLineWidth(js)
	encUser, err := h3cEncryptField(key.Modulus, key.Exponent, input.Username, lineWidth)
	if err != nil {
		return out, true, errors.Wrap(err, "h3c encrypt username")
	}
	encPass, err := h3cEncryptField(key.Modulus, key.Exponent, input.Password, lineWidth)
	if err != nil {
		return out, true, errors.Wrap(err, "h3c encrypt password")
	}
	if err := h3cSetKeyCookies(client, base, key.Modulus, key.Exponent, h3cRSACookie(key.RSAValue)); err != nil {
		return out, true, err
	}
	body := "username=" + url.QueryEscape(encUser) + "&password=" + url.QueryEscape(encPass) + "&log_type=1"
	log.Infof("%s driver=h3c host=%s g5 detect login line_width=%d user_len=%d pass_len=%d", tag, input.Host, lineWidth, len(encUser), len(encPass))
	hdr := h3cAjaxHeader(base)
	hdr.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	loginStatus, loginHdr, loginBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodPost, "/api/session", hdr, []byte(body))
	if err != nil && loginStatus == 0 {
		return out, true, err
	}
	if loginStatus < 200 || loginStatus >= 300 || h3cRejected(loginBody) {
		log.Infof("%s driver=h3c host=%s g5 detect login status=%d cc=%d, stop further login", tag, input.Host, loginStatus, h3cCC(loginBody))
		return out, true, errors.Errorf("h3c login status=%d cc=%d", loginStatus, h3cCC(loginBody))
	}
	cookies, extra := bmchttp.SessionFromResponse(loginHdr, loginBody)
	for _, c := range (&http.Response{Header: loginHdr}).Cookies() {
		cookies[c.Name] = c.Value
	}
	session := bmchttp.SessionHeader(base, "application/json, text/javascript, */*", cookies, extra)
	session.Set("X-Requested-With", "XMLHttpRequest")

	tokenStatus, _, tokenBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/api/kvm/token", session, nil)
	if err != nil {
		log.Infof("%s driver=h3c host=%s g5 kvm token: %v", tag, input.Host, err)
	}
	hasTemplate := strings.Contains(js, "jnlpTemplate:function")
	out.Jnlp = tokenStatus == http.StatusOK && hasTemplate && strings.Contains(strings.ToLower(string(tokenBody)), "token")

	out.H5 = detectG5HTML5(ctx, client, tag, base, input.Password, session, js)

	bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodDelete, "/api/session", session, nil)
	return out, true, nil
}

func detectG5HTML5(ctx context.Context, client *http.Client, tag, base, password string, session http.Header, js string) bool {
	for _, marker := range []string{"html5Kvm", "html5kvm", "h5Kvm", "startHtml5", "H5Viewer", "h5viewer", "novnc", "h5viewer"} {
		if strings.Contains(strings.ToLower(js), strings.ToLower(marker)) {
			return true
		}
	}
	for _, path := range []string{"/api/settings/media/h5viewercfg", "/viewer.html", "/page/kvm.html"} {
		status, _, body, err := bmchttp.Exchange(ctx, client, tag, "h3c", password, base, http.MethodGet, path, session, nil)
		if err != nil || status < 200 || status >= 400 {
			continue
		}
		if looksLikeH3CHTML5(body, path) {
			return true
		}
		if strings.HasSuffix(path, "h5viewercfg") {
			low := strings.ToLower(string(body))
			if strings.Contains(low, "h5") || strings.Contains(low, "novnc") || strings.Contains(low, "websocket") || strings.Contains(low, "kvm") {
				return true
			}
		}
	}
	return false
}

func detectG7(ctx context.Context, client *http.Client, tag, base string, input *api.ConsoleJNLPInput, js string) (api.BMCConsoleSupport, bool, error) {
	out := api.BMCConsoleSupport{}
	hdr := h3cG7Header(base)
	keyStatus, _, keyBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, h3cG7SecurityService, hdr, nil)
	if err != nil && keyStatus == 0 {
		return out, true, err
	}
	var keyParsed interface{}
	if keyStatus != http.StatusOK || json.Unmarshal(keyBody, &keyParsed) != nil {
		return out, true, errors.Errorf("h3c g7 security service status=%d", keyStatus)
	}
	if code, ok := h3cFindNumber(keyParsed, "CompletionCode"); ok && code != 0 {
		return out, true, errors.Errorf("h3c g7 security service completion=%d", code)
	}
	pub := h3cG7OemPublic(keyParsed)
	modulus, _ := pub["PublicKeyModulus"].(string)
	exponent := h3cG7Exponent(pub["PublicKeyExponent"])
	index := h3cG7Index(pub["RSAIndex"])
	if modulus == "" || exponent == "" || index == "" {
		return out, true, errors.Error("h3c g7 security service has no rsa key")
	}
	if err := h3cSetCookie(client, base, "RSAIndex", index); err != nil {
		return out, true, err
	}
	encUser, err := h3cG7EncryptField(modulus, exponent, input.Username)
	if err != nil {
		return out, true, errors.Wrap(err, "h3c g7 encrypt username")
	}
	encPass, err := h3cG7EncryptField(modulus, exponent, input.Password)
	if err != nil {
		return out, true, errors.Wrap(err, "h3c g7 encrypt password")
	}
	payload, err := json.Marshal(map[string]interface{}{
		"RSAEncryptionEnabled": true,
		"UserName":             encUser,
		"Password":             encPass,
	})
	if err != nil {
		return out, true, err
	}
	log.Infof("%s driver=h3c host=%s g7 detect login rsa_index=%s", tag, input.Host, index)
	loginStatus, loginHdr, loginBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodPost, h3cG7CreateSession, hdr, payload)
	if err != nil && loginStatus == 0 {
		return out, true, err
	}
	var loginParsed interface{}
	_ = json.Unmarshal(loginBody, &loginParsed)
	code, hasCode := h3cFindNumber(loginParsed, "CompletionCode")
	if loginStatus < 200 || loginStatus >= 300 || (hasCode && code != 0) {
		log.Infof("%s driver=h3c host=%s g7 detect login status=%d completion=%d, stop further login", tag, input.Host, loginStatus, code)
		return out, true, errors.Errorf("h3c g7 login status=%d completion=%d", loginStatus, code)
	}
	token := h3cFindString(loginParsed, "X-Auth-Token")
	if token == "" && loginHdr != nil {
		token = loginHdr.Get("X-Auth-Token")
	}
	if token == "" {
		return out, true, errors.Error("h3c g7 login returned no token")
	}
	auth := h3cG7Header(base)
	auth.Set("X-Auth-Token", token)

	kvmStatus, _, kvmBody, _ := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, h3cG7KvmService, auth, nil)
	kvmCompact := strings.ReplaceAll(strings.ToLower(string(kvmBody)), " ", "")
	if kvmStatus == http.StatusOK {
		out.Jnlp = strings.Contains(kvmCompact, "startkvm") || strings.Contains(kvmCompact, "generaldownload") || strings.Contains(kvmCompact, "kvm.jnlp")
		out.H5 = strings.Contains(kvmCompact, "starth5kvm")
	}
	out = probeG7Actions(ctx, client, tag, base, input.Password, auth, out)

	if strings.Contains(js, `path:"/ikvm"`) || strings.Contains(js, `path:'/ikvm'`) || strings.Contains(js, "/ikvm") {
		out.H5 = out.H5 || strings.Contains(js, "StartH5Kvm") || strings.Contains(js, "startH5KVM")
	}
	if strings.Contains(js, "StartKvm") || strings.Contains(js, "KvmService.StartKvm") {
		out.Jnlp = true
	}
	if strings.Contains(js, "StartH5Kvm") || strings.Contains(js, "startH5KVM") || strings.Contains(js, "KvmService.StartH5Kvm") {
		out.H5 = true
	}
	ikvmHdr := h3cG7Header(base)
	ikvmHdr.Set("X-Auth-Token", token)
	ikvmHdr.Set("Accept", "text/html,application/xhtml+xml,*/*")
	ikvmStatus, _, ikvmBody, _ := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/ikvm", ikvmHdr, nil)
	if ikvmStatus >= 200 && ikvmStatus < 400 && looksLikeH3CHTML5(ikvmBody, "/ikvm") {
		out.H5 = true
	}

	if sid := h3cFindString(loginParsed, "@odata.id"); sid != "" {
		path := sid
		if !strings.HasPrefix(path, "/") {
			path = "/redfish/v1/SessionService/Sessions/" + path
		}
		bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodDelete, path, auth, nil)
	}
	return out, true, nil
}

func probeG7Actions(ctx context.Context, client *http.Client, tag, base, password string, auth http.Header, out api.BMCConsoleSupport) api.BMCConsoleSupport {
	type probe struct {
		path string
		jnlp bool
		h5   bool
	}
	for _, p := range []probe{
		{h3cG7StartKvm, true, false},
		{h3cG7StartH5Kvm, false, true},
		{h3cG7Download, true, false},
	} {
		status, _, _, _ := bmchttp.Exchange(ctx, client, tag, "h3c", password, base, http.MethodGet, p.path, auth, nil)
		if status == http.StatusNotFound {
			continue
		}
		if p.jnlp {
			out.Jnlp = true
		}
		if p.h5 {
			out.H5 = true
		}
	}
	return out
}

func looksLikeH3CHTML5(body []byte, path string) bool {
	text := strings.ToLower(string(body))
	for _, marker := range []string{
		"novnc", "h5viewer", "h5_kvm", "h5kvm", "html5viewer", "rfb.js",
		"websockify", "kvm_h5", "starth5kvm", "/ikvm", "sendauthtokenbysendmsg",
		"html5kvm", "starthtml5",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	if strings.Contains(strings.ToLower(path), "/ikvm") {
		return strings.Contains(text, "<html") || strings.Contains(text, "<!doctype") || strings.Contains(text, "<script")
	}
	return false
}
