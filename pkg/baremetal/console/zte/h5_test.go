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
	"crypto/tls"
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

func TestHTML5RequiresAccessAddress(t *testing.T) {
	prev := h5proxy.Current()
	h5proxy.SetPublic("", "", "", 0, 0)
	defer h5proxy.SetPublic(prev.Host, prev.CertFile, prev.KeyFile, prev.PortStart, prev.PortEnd)
	_, err := (&sDriver{}).GetHTML5Console(context.Background(), &api.ConsoleJNLPInput{
		Host: "127.0.0.1", Username: "admin", Password: "secret",
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestHTML5Proxy(t *testing.T) {
	prev := h5proxy.Current()
	defer h5proxy.SetPublic(prev.Host, prev.CertFile, prev.KeyFile, prev.PortStart, prev.PortEnd)

	var logins, viewerHits, launch atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			logins.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			if r.Form.Get("username") != "admin" || r.Form.Get("password") != "secret" {
				t.Errorf("form user=%q pass=%q", r.Form.Get("username"), r.Form.Get("password"))
			}
			http.SetCookie(w, &http.Cookie{Name: "QSESSIONID", Value: "zte-session"})
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"cc":0,"CSRFToken":"csrf-zte"}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodGet:
			if !strings.Contains(r.Header.Get("Cookie"), "QSESSIONID=zte-session") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"cc":0}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/viewer.html":
			if !strings.Contains(r.Header.Get("Cookie"), "QSESSIONID=zte-session") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			viewerHits.Add(1)
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><head></head><script src="novnc/rfb.js"></script></html>`)
		case strings.Contains(r.URL.Path, "kvm/launch") || r.URL.Path == "/api/kvm/token":
			launch.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h5proxy.SetPublic("127.0.0.1", "", "", 21400, 21499)

	input := &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "admin", Password: "secret",
	}
	entry, err := (&sDriver{}).GetHTML5Console(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()
	if logins.Load() != 1 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if launch.Load() != 0 {
		t.Fatalf("kvm launch/token called: %d", launch.Load())
	}
	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/viewer.html" || parsed.Query().Get("ticket") == "" {
		t.Fatalf("entry=%s", entry)
	}
	if strings.Contains(entry, "zte-session") || strings.Contains(entry, "secret") {
		t.Fatalf("secret leaked into %s", entry)
	}

	client := html5Client(t)
	resp, err := client.Get("https://" + parsed.Host + "/viewer.html")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	hitsAfterForbidden := viewerHits.Load()

	resp, err = client.Get(entry)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "rfb.js") {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if viewerHits.Load() != hitsAfterForbidden+1 {
		t.Fatalf("viewer hits=%d after=%d", viewerHits.Load(), hitsAfterForbidden)
	}

	again, err := (&sDriver{}).GetHTML5Console(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 1 {
		t.Fatalf("reused proxy logged in again: %d", logins.Load())
	}
	if again == "" {
		t.Fatal("empty reuse url")
	}
}

func html5Client(t *testing.T) *http.Client {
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
