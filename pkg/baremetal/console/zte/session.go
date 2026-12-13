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
	"net/http"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

type bmcSession struct {
	Cookies map[string]string
	Extra   http.Header
	CSRF    string
}

func loginSession(ctx context.Context, client *http.Client, tag, base string, input *api.ConsoleJNLPInput) (*bmcSession, error) {
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/x-www-form-urlencoded")
	hdr.Set("Accept", "application/json, text/html, */*")
	hdr.Set("Referer", base+"/")
	log.Infof("%s driver=zte host=%s login %s mode=plaintext", tag, input.Host, zteLoginPath)
	status, respHdr, respBody, err := bmchttp.Exchange(ctx, client, tag, "zte", input.Password, base, http.MethodPost, zteLoginPath, hdr, formLogin(input.Username, input.Password))
	if err != nil && status == 0 {
		return nil, err
	}
	if !zteLoginOK(status, respBody) {
		log.Infof("%s driver=zte host=%s login status=%d, stop further login to avoid account lockout", tag, input.Host, status)
		return nil, errors.Errorf("zte login status=%d", status)
	}
	cookies, extra := bmchttp.SessionFromResponse(respHdr, respBody)
	for _, c := range (&http.Response{Header: respHdr}).Cookies() {
		cookies[c.Name] = c.Value
	}
	csrf := extra.Get("X-CSRF-Token")
	if csrf == "" {
		csrf = cookies["CSRFToken"]
	}
	if csrf != "" {
		extra.Set("X-CSRF-Token", csrf)
		extra.Set("X-CSRFTOKEN", csrf)
		cookies["CSRFToken"] = csrf
	}
	return &bmcSession{Cookies: cookies, Extra: extra, CSRF: csrf}, nil
}

func (s *bmcSession) header(base, accept string) http.Header {
	h := bmchttp.SessionHeader(base, accept, s.Cookies, s.Extra)
	h.Set("X-Requested-With", "XMLHttpRequest")
	if s.CSRF != "" {
		h.Set("X-CSRFTOKEN", s.CSRF)
	}
	return h
}

func (s *bmcSession) jnlpHeader(base string) http.Header {
	cookies := make(map[string]string, len(s.Cookies))
	for name, value := range s.Cookies {
		if name == "CSRFToken" || name == "CSRF" {
			continue
		}
		cookies[name] = value
	}
	extra := http.Header{}
	if s.CSRF != "" {
		extra.Set("X-CSRF-Token", s.CSRF)
	}
	return bmchttp.SessionHeader(base, "application/x-java-jnlp-file, application/json, text/html, */*", cookies, extra)
}

func (s *bmcSession) logout(ctx context.Context, client *http.Client, tag, base, password string) {
	if s == nil {
		return
	}
	status, _, _, err := bmchttp.Exchange(ctx, client, tag, "zte", password, base, http.MethodDelete, zteLoginPath, s.header(base, "application/json, text/html, */*"), nil)
	if err != nil || status < 200 || status >= 300 {
		log.Infof("%s driver=zte host=%s logout %s status=%d err=%v", tag, bmchttp.HostOf(base), zteLoginPath, status, err)
	}
}
