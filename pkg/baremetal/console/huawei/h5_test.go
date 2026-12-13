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
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
)

func TestSessionIDFromLogin(t *testing.T) {
	body := []byte(`{"Session":{"SessionID":"short-session"},"XCSRFToken":"csrf-0123456789"}`)
	cookies := map[string]string{
		"SessionID": "short-session",
		"SessionId": "cookie-session-id-0123456789abcdef",
	}
	if got := sessionIDFromLogin(body, cookies); got != "short-session" {
		t.Fatalf("nested=%s", got)
	}
	if got := sessionIDFromLogin([]byte(`{"SessionId":"top-session"}`), cookies); got != "top-session" {
		t.Fatalf("top=%s", got)
	}
	if got := sessionIDFromLogin([]byte(`{}`), cookies); got != "short-session" {
		t.Fatalf("cookie=%s", got)
	}
}

func TestHTML5Proxy(t *testing.T) {
	prev := h5proxy.Current()
	defer h5proxy.SetPublic(prev.Host, prev.CertFile, prev.KeyFile, prev.PortStart, prev.PortEnd)

	var logins, exports atomic.Int32
	var sawToken atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == ibmcWebLogin && r.Method == http.MethodPost:
			logins.Add(1)
			if r.Header.Get("From") != "WebUI" {
				t.Errorf("login From=%q", r.Header.Get("From"))
			}
			var body struct {
				UserName string
				Password string
				Type     string
				Domain   string
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("login json: %v", err)
			}
			if body.UserName != "Administrator" || body.Password != "secret" || body.Type != "Local" || body.Domain != "LocaliBMC" {
				t.Errorf("login=%+v", body)
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Token":"web-token-0123456789abcdef","SessionId":"sess-0123456789","XCSRFToken":"csrf-0123456789"}`)
		case r.URL.Path == "/kvm_h5":
			if tok := r.Header.Get("Token"); tok != "" {
				sawToken.Store(tok)
			}
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head></head><body>kvm_h5 console</body></html>`)
		case r.URL.Path == ibmcKvmExport && r.Method == http.MethodPost:
			exports.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h5proxy.SetPublic("127.0.0.1", "", "", 21200, 21299)

	input := &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "Administrator", Password: "secret",
	}
	entry, err := (&sDriver{}).GetHTML5Console(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()
	if logins.Load() != 1 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if exports.Load() != 0 {
		t.Fatalf("export called: %d", exports.Load())
	}
	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/kvm_h5" || parsed.Query().Get("ticket") == "" {
		t.Fatalf("entry=%s", entry)
	}
	if strings.Contains(entry, "web-token") || strings.Contains(entry, "secret") {
		t.Fatalf("secret leaked into %s", entry)
	}

	client := ibmcClient(t)
	resp, err := client.Get("https://" + parsed.Host + "/kvm_h5")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d", resp.StatusCode)
	}

	resp, err = client.Get(entry)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "kvm_h5 console") || !strings.Contains(string(body), "H5ClientModel") {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if sawToken.Load() != "web-token-0123456789abcdef" {
		t.Fatalf("token=%v", sawToken.Load())
	}
}

func TestRemoteConsoleEntry(t *testing.T) {
	prev := h5proxy.Current()
	defer h5proxy.SetPublic(prev.Host, prev.CertFile, prev.KeyFile, prev.PortStart, prev.PortEnd)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == ibmcWebLogin && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Token":"web-token-0123456789abcdef","Session":{"SessionID":"sess-0123456789"}}`)
		case r.URL.Path == "/src/virtualControl/kvm_h5.html":
			http.NotFound(w, r)
		case r.URL.Path == "/remoteconsole" && r.URL.Query().Get("openway") == "html5":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head></head><body>remote console</body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h5proxy.SetPublic("127.0.0.1", "", "", 21200, 21299)

	entry, err := OpenHTML5Console(context.Background(), "huawei", &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "Administrator", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()
	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/remoteconsole" || parsed.Query().Get("openway") != "html5" || parsed.Query().Get("ticket") == "" {
		t.Fatalf("entry=%s", entry)
	}
}

func TestDetectBMCConsoles(t *testing.T) {
	var logins, exports atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == ibmcWebLogin && r.Method == http.MethodPost:
			logins.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Token":"web-token-0123456789abcdef","SessionId":"sess-0123456789"}`)
		case r.URL.Path == "/kvm_h5":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><body>kvm_h5</body></html>`)
		case r.Method == http.MethodPost && r.URL.Path == "/redfish/v1/SessionService/Sessions":
			logins.Add(1)
			w.Header().Set("X-Auth-Token", "redfish-token-0123456789")
			w.Header().Set("Location", "/redfish/v1/SessionService/Sessions/1")
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"@odata.id":"/redfish/v1/SessionService/Sessions/1"}`)
		case r.URL.Path == ibmcKvmService:
			io.WriteString(w, `{"Actions":{"#KvmService.ExportKvmStartupFile":{}}}`)
		case r.URL.Path == ibmcKvmExportInfo:
			io.WriteString(w, `{"Parameters":[{"Name":"Mode","AllowableValues":["Shared"]}]}`)
		case r.URL.Path == ibmcKvmExport && r.Method == http.MethodPost:
			exports.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	support, err := (&sDriver{}).DetectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "Administrator", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !support.Jnlp || !support.H5 {
		t.Fatalf("support=%+v", support)
	}
	if logins.Load() != 2 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if exports.Load() != 0 {
		t.Fatalf("export called during detect: %d", exports.Load())
	}
}

func TestDetectBMCConsolesAuthRejected(t *testing.T) {
	var redfish atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == ibmcWebLogin && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusUnauthorized)
		case strings.Contains(r.URL.Path, "/redfish/"):
			redfish.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err := (&sDriver{}).DetectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "Administrator", Password: "bad",
	})
	if err == nil {
		t.Fatal("expected login error")
	}
	if redfish.Load() != 0 {
		t.Fatalf("redfish calls after rejected web login: %d", redfish.Load())
	}
}

func ibmcClient(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Jar: jar,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			NextProtos:         []string{"http/1.1"},
		}},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
