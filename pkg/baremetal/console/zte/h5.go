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
	"fmt"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const zteHTML5Idle = 10 * time.Minute

var viewerPaths = []string{"/viewer.html", "/page/kvm.html"}

func CloseHTML5Proxies() {
	h5proxy.ClosePrefix("zte:")
}

func openHTML5(ctx context.Context, input *api.ConsoleJNLPInput) (string, error) {
	if input == nil || input.Host == "" {
		return "", httperrors.NewBadRequestError("bmc host is empty")
	}
	pub := h5proxy.Current()
	if pub.Host == "" {
		return "", httperrors.NewInternalServerError("baremetal access_address is empty")
	}
	return h5proxy.Open(ctx, "zte:"+input.Host, pub, zteHTML5Idle, func(ctx context.Context) (*h5proxy.Target, error) {
		return startTarget(ctx, input)
	})
}

func startTarget(ctx context.Context, input *api.ConsoleJNLPInput) (*h5proxy.Target, error) {
	const tag = "console-html5"
	log.Infof("%s start driver=zte host=%s model=%q sn=%q username=%q", tag, input.Host, input.Model, input.SerialNumber, input.Username)
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		target, connected, err := targetAt(ctx, tag, base, input)
		if !connected {
			log.Infof("%s driver=zte host=%s scheme=%s unreachable err=%v", tag, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			log.Infof("%s done driver=zte host=%s scheme=%s result=error err=%s", tag, input.Host, scheme, err)
			return nil, err
		}
		log.Infof("%s done driver=zte host=%s scheme=%s result=ok path=%s", tag, input.Host, scheme, target.EntryPath)
		return target, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return nil, errors.Wrap(last, "bmc web console unreachable")
}

func targetAt(ctx context.Context, tag, base string, input *api.ConsoleJNLPInput) (*h5proxy.Target, bool, error) {
	client := bmchttp.NewClient()
	status, _, _, err := bmchttp.Exchange(ctx, client, tag, "zte", input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return nil, false, err
	}
	sess, err := loginSession(ctx, client, tag, base, input)
	if err != nil {
		return nil, true, err
	}
	path, err := viewerPath(ctx, client, tag, base, input.Password, sess)
	if err != nil {
		sess.logout(context.Background(), client, tag, base, input.Password)
		return nil, true, err
	}
	headers := http.Header{}
	headers.Set("X-Requested-With", "XMLHttpRequest")
	if sess.CSRF != "" {
		headers.Set("X-CSRFTOKEN", sess.CSRF)
		headers.Set("X-CSRF-Token", sess.CSRF)
	}
	scheme := "https"
	if strings.HasPrefix(base, "http://") {
		scheme = "http"
	}
	return &h5proxy.Target{
		Host:       input.Host,
		Scheme:     scheme,
		EntryPath:  path,
		GateCookie: "zteh5gate",
		AlivePath:  "/api/session",
		Cookies:    sess.Cookies,
		Headers:    headers,
		Transport:  client.Transport,
		Logout: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			sess.logout(ctx, client, tag, base, input.Password)
		},
	}, true, nil
}

func viewerPath(ctx context.Context, client *http.Client, tag, base, password string, sess *bmcSession) (string, error) {
	hdr := sess.header(base, "text/html,application/xhtml+xml,application/json,*/*")
	var fallback string
	for _, path := range viewerPaths {
		status, _, body, err := bmchttp.Exchange(ctx, client, tag, "zte", password, base, http.MethodGet, path, hdr, nil)
		if err != nil || status < 200 || status >= 400 {
			continue
		}
		if looksLikeZTEHTML5(body, path) || zteViewerShell(body) {
			return path, nil
		}
		if fallback == "" && zteHTMLShell(body) {
			fallback = path
		}
	}
	cfg := sess.header(base, "application/json, text/html, */*")
	status, _, body, err := bmchttp.Exchange(ctx, client, tag, "zte", password, base, http.MethodGet, "/api/settings/media/h5viewercfg", cfg, nil)
	cfgOK := err == nil && status >= 200 && status < 400 && looksLikeZTEHTML5(body, "/api/settings/media/h5viewercfg")
	if cfgOK && fallback != "" {
		return fallback, nil
	}
	if cfgOK {
		return "", httperrors.NewBadGatewayError("zte HTML5 viewer page was not found")
	}
	return "", httperrors.NewNotImplementedError("ZTE HTML5 viewer was not found")
}

func zteViewerShell(body []byte) bool {
	text := strings.ToLower(string(body))
	if zteViewerScript(text) {
		return true
	}
	if !zteHTMLShell(body) {
		return false
	}
	if strings.Contains(text, "html5shiv") && !strings.Contains(text, "viewer") && !strings.Contains(text, "kvm") && !strings.Contains(text, "novnc") {
		return false
	}
	return strings.Contains(text, "viewer") || strings.Contains(text, "jviewer") || strings.Contains(text, "kvm")
}

func zteHTMLShell(body []byte) bool {
	text := strings.ToLower(string(body))
	return strings.Contains(text, "<html") || strings.Contains(text, "<!doctype") || strings.Contains(text, "<script")
}
