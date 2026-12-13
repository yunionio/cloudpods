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
	"net/url"
	"strconv"
	"strings"
	"time"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	ibmcWebLogin  = "/UI/Rest/Login"
	ibmcHTML5Idle = 10 * time.Minute
	ibmcKVMPort   = 2198
)

var ibmcHTML5Paths = []string{
	"/src/virtualControl/kvm_h5.html",
	"/remoteconsole?openway=html5",
	"/kvm_h5.html",
	"/kvm_h5",
	"/bmc/pages/remote/kvm.html",
	"/bmc/pages/kvm.html",
}

type webSession struct {
	Token     string
	CSRF      string
	SessionID string
	Cookies   map[string]string
}

func CloseHTML5Proxies() {
	h5proxy.ClosePrefix("huawei:")
}

func OpenHTML5Console(ctx context.Context, driver string, input *api.ConsoleJNLPInput) (string, error) {
	if input == nil || input.Host == "" {
		return "", httperrors.NewBadRequestError("bmc host is empty")
	}
	pub := h5proxy.Current()
	if pub.Host == "" {
		return "", httperrors.NewInternalServerError("baremetal access_address is empty")
	}
	return h5proxy.Open(ctx, driver+":"+input.Host, pub, ibmcHTML5Idle, func(ctx context.Context) (*h5proxy.Target, error) {
		return startTarget(ctx, driver, input)
	})
}

func startTarget(ctx context.Context, driver string, input *api.ConsoleJNLPInput) (*h5proxy.Target, error) {
	const tag = "console-html5"
	log.Infof("%s start driver=%s host=%s model=%q sn=%q username=%q", tag, driver, input.Host, input.Model, input.SerialNumber, input.Username)
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		target, connected, err := targetAt(ctx, tag, driver, base, input)
		if !connected {
			log.Infof("%s driver=%s host=%s scheme=%s unreachable err=%v", tag, driver, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			log.Infof("%s done driver=%s host=%s scheme=%s result=error err=%s", tag, driver, input.Host, scheme, err)
			return nil, err
		}
		log.Infof("%s done driver=%s host=%s scheme=%s result=ok path=%s", tag, driver, input.Host, scheme, target.EntryPath)
		return target, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return nil, errors.Wrap(last, "bmc web console unreachable")
}

func targetAt(ctx context.Context, tag, driver, base string, input *api.ConsoleJNLPInput) (*h5proxy.Target, bool, error) {
	client := bmchttp.NewClient()
	status, _, _, err := bmchttp.Exchange(ctx, client, tag, driver, input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return nil, false, err
	}
	sess, loginStatus, err := webLogin(ctx, client, tag, driver, base, input.Username, input.Password)
	if err != nil && loginStatus == 0 {
		return nil, true, err
	}
	if err != nil {
		return nil, true, err
	}
	if sess == nil {
		return nil, true, httperrors.NewNotImplementedError("iBMC web login is not available on this BMC")
	}
	path := findHTML5Path(ctx, client, tag, driver, base, input.Password, sess.headers())
	if path == "" {
		sess.logout(context.Background(), client, tag, driver, base, input.Password)
		return nil, true, httperrors.NewNotImplementedError("iBMC HTML5 page was not found")
	}
	sess.activate(ctx, client, tag, driver, base, input.Password)
	scheme := "https"
	if strings.HasPrefix(base, "http://") {
		scheme = "http"
	}
	alive, _, _ := strings.Cut(path, "?")
	boot := ibmcPageBoot(sess)
	return &h5proxy.Target{
		Host:       input.Host,
		Scheme:     scheme,
		EntryPath:  path,
		GateCookie: "ibmch5gate",
		AlivePath:  alive,
		Cookies:    sess.Cookies,
		Headers:    sess.proxyHeaders(),
		PageBoot:   boot,
		Transport:  client.Transport,
		KVMPort:    ibmcKVMPort,
		Logout: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			sess.logout(ctx, client, tag, driver, base, input.Password)
		},
	}, true, nil
}

func webLogin(ctx context.Context, client *http.Client, tag, driver, base, user, password string) (*webSession, int, error) {
	payload, err := json.Marshal(map[string]string{
		"UserName": user,
		"Password": password,
		"Type":     "Local",
		"Domain":   "LocaliBMC",
	})
	if err != nil {
		return nil, 0, err
	}
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/json")
	hdr.Set("Accept", "application/json")
	hdr.Set("From", "WebUI")
	hdr.Set("Referer", base+"/")
	log.Infof("%s driver=%s host=%s login %s", tag, driver, bmchttp.HostOf(base), ibmcWebLogin)
	status, respHdr, body, err := bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodPost, ibmcWebLogin, hdr, payload)
	if err != nil && status == 0 {
		return nil, 0, err
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status == http.StatusNotImplemented {
		log.Infof("%s driver=%s host=%s login %s missing status=%d", tag, driver, bmchttp.HostOf(base), ibmcWebLogin, status)
		return nil, status, nil
	}
	if status < 200 || status >= 300 {
		log.Infof("%s driver=%s host=%s login %s status=%d, stop further web login to avoid account lockout", tag, driver, bmchttp.HostOf(base), ibmcWebLogin, status)
		return nil, status, errors.Errorf("%s login status=%d", driver, status)
	}
	cookies := map[string]string{}
	for _, c := range (&http.Response{Header: respHdr}).Cookies() {
		if c.Name != "" && c.Value != "" {
			cookies[c.Name] = c.Value
		}
	}
	_, extra := bmchttp.SessionFromResponse(respHdr, body)
	token := respHdr.Get("Token")
	if token == "" {
		token = extra.Get("Token")
	}
	if token == "" {
		token = extra.Get("X-Auth-Token")
	}
	if token == "" {
		log.Infof("%s driver=%s host=%s login %s status=%d returned no token, stop further web login", tag, driver, bmchttp.HostOf(base), ibmcWebLogin, status)
		return nil, status, errors.Errorf("%s login returned no token", driver)
	}
	csrf := extra.Get("X-CSRF-Token")
	sessionID := sessionIDFromLogin(body, cookies)
	log.Infof("%s driver=%s host=%s login %s status=%d token_len=%d", tag, driver, bmchttp.HostOf(base), ibmcWebLogin, status, len(token))
	return &webSession{Token: token, CSRF: csrf, SessionID: sessionID, Cookies: cookies}, status, nil
}

func (s *webSession) headers() http.Header {
	h := s.proxyHeaders()
	if cookie := h5proxy.FormatCookieHeader(s.Cookies); cookie != "" {
		h.Set("Cookie", cookie)
	}
	return h
}

func (s *webSession) proxyHeaders() http.Header {
	h := http.Header{}
	h.Set("From", "WebUI")
	h.Set("Token", s.Token)
	h.Set("X-Auth-Token", s.Token)
	if s.CSRF != "" {
		h.Set("X-CSRF-Token", s.CSRF)
	}
	return h
}

func (s *webSession) activate(ctx context.Context, client *http.Client, tag, driver, base, password string) {
	if s == nil || s.SessionID == "" {
		return
	}
	body := []byte(`{"Mode":"Activate"}`)
	for _, oem := range []string{"Huawei", "xFusion"} {
		path := "/redfish/v1/SessionService/Sessions/" + url.PathEscape(s.SessionID) + "/Oem/" + oem + "/Actions/Session.RefreshActivationState"
		status, _, _, err := bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodPost, path, s.headers(), body)
		if err == nil && status >= 200 && status < 300 {
			log.Infof("%s driver=%s host=%s session activate oem=%s status=%d", tag, driver, bmchttp.HostOf(base), oem, status)
			return
		}
	}
}

func ibmcPageBoot(s *webSession) string {
	info, _ := json.Marshal(map[string]string{"token": s.Token, "Token": s.Token})
	boot := fmt.Sprintf(`try{localStorage.setItem("H5ClientModel","Shared");localStorage.removeItem("localH5KVMInfo");localStorage.setItem("loginUerInfo",%s);sessionStorage.setItem("token",%s);sessionStorage.setItem("Token",%s);`,
		strconv.Quote(string(info)), strconv.Quote(s.Token), strconv.Quote(s.Token))
	if s.CSRF != "" {
		boot += fmt.Sprintf(`sessionStorage.setItem("csrftoken",%s);sessionStorage.setItem("XCSRFToken",%s);`, strconv.Quote(s.CSRF), strconv.Quote(s.CSRF))
	}
	boot += `}catch(e){}`
	return boot
}

func (s *webSession) logout(ctx context.Context, client *http.Client, tag, driver, base, password string) {
	if s == nil || s.Token == "" {
		return
	}
	path := "/UI/Rest/Logout"
	if s.SessionID != "" {
		path = "/UI/Rest/Sessions/" + url.PathEscape(s.SessionID)
	}
	bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodDelete, path, s.headers(), nil)
}

func findHTML5Path(ctx context.Context, client *http.Client, tag, driver, base, password string, hdr http.Header) string {
	for _, path := range ibmcHTML5Paths {
		h := http.Header{}
		for key, vals := range hdr {
			for _, val := range vals {
				h.Add(key, val)
			}
		}
		h.Set("Accept", "text/html,application/xhtml+xml,*/*")
		status, _, body, err := bmchttp.Exchange(ctx, client, tag, driver, password, base, http.MethodGet, path, h, nil)
		if err != nil || status < 200 || status >= 400 {
			continue
		}
		if ibmcHTML5Page(body, path) {
			log.Infof("%s driver=%s host=%s html5 %s status=%d", tag, driver, bmchttp.HostOf(base), path, status)
			return path
		}
	}
	return ""
}

func ibmcHTML5Page(body []byte, path string) bool {
	text := strings.ToLower(string(body))
	if strings.Contains(text, "the page required does not exist") {
		return false
	}
	for _, marker := range []string{"kvm_h5", "kvmhtml5", "openway", "novnc", "rfb.js", "jviewer", "h5clientmodel", "virtualcontrol"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	if strings.Contains(text, "html5") && !strings.Contains(text, "html5shiv") {
		return true
	}
	html := strings.Contains(text, "<html") || strings.Contains(text, "<!doctype") || strings.Contains(text, "<script")
	if !html {
		return false
	}
	lowPath := strings.ToLower(path)
	return strings.Contains(lowPath, "kvm_h5") || strings.Contains(lowPath, "virtualcontrol") || strings.Contains(lowPath, "remoteconsole")
}

func sessionIDFromLogin(body []byte, cookies map[string]string) string {
	var doc map[string]interface{}
	if json.Unmarshal(body, &doc) == nil {
		if sess, ok := doc["Session"].(map[string]interface{}); ok {
			for _, key := range []string{"SessionID", "SessionId"} {
				if s, _ := sess[key].(string); s != "" {
					return s
				}
			}
		}
		for _, key := range []string{"SessionID", "SessionId"} {
			if s, _ := doc[key].(string); s != "" {
				return s
			}
		}
	}
	if cookies != nil && cookies["SessionID"] != "" {
		return cookies["SessionID"]
	}
	if cookies != nil {
		return cookies["SessionId"]
	}
	return ""
}
