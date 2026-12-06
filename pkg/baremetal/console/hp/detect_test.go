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

package hp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
)

func TestDetectBMCConsoles(t *testing.T) {
	const sessionKey = "detect-session-key"
	var logins, logouts int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == bmcLoginPath && r.Method == http.MethodPost:
			var body bmcLoginBody
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Method == "logout" {
				atomic.AddInt32(&logouts, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
			atomic.AddInt32(&logins, 1)
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
		case r.URL.Path == jnlpTemplatePath:
			if !cookieHas(r, iloSessionCookie, sessionKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`<html><![CDATA[
<?xml version="1.0"?><jnlp><application-desc/></jnlp>
]]></html>`))
		case r.URL.Path == ircPath:
			if !cookieHas(r, iloSessionCookie, sessionKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`<!doctype html><html><script>startHtml5Irc({host:location.host})</script><script src=js/socket.js></script><canvas class="irc-canvas"></canvas></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	hostURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	support, err := (&sDriver{}).DetectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host:     hostURL.Host,
		Username: "root",
		Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !support.Jnlp || !support.H5 {
		t.Fatalf("support=%+v", support)
	}
	if atomic.LoadInt32(&logins) != 1 {
		t.Fatalf("logins=%d", logins)
	}
	if atomic.LoadInt32(&logouts) != 1 {
		t.Fatalf("logouts=%d", logouts)
	}
}

func cookieHas(r *http.Request, name, value string) bool {
	c, err := r.Cookie(name)
	return err == nil && c.Value == value
}
