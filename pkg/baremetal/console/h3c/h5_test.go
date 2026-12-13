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
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"encoding/hex"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
)

func TestG7HTML5ReturnsIkvmGarcURL(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	var startH5 atomic.Int32
	const sessionToken = "tok-abcdefghijklmnopqrstuvwxyz12"
	appJS := `
RSAEncryptionEnabled:true,setPublic(e){},
path:"/ikvm",StartH5Kvm:function(){}
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html><script src="/js/app.deadbeef.js"></script></html>`)
		case strings.HasPrefix(r.URL.Path, "/js/app."):
			w.Header().Set("Content-Type", "application/javascript")
			io.WriteString(w, appJS)
		case r.URL.Path == h3cG7SecurityService:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Oem":{"Public":{"PublicKeyModulus":"`+key.N.Text(16)+`","PublicKeyExponent":`+big.NewInt(int64(key.E)).String()+`,"RSAIndex":3}},"CompletionCode":0}`)
		case r.URL.Path == h3cG7CreateSession && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Auth-Token", sessionToken)
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"CompletionCode":0,"Oem":{"Public":{"X-Auth-Token":"`+sessionToken+`"}}}`)
		case r.URL.Path == h3cG7StartH5Kvm && r.Method == http.MethodPost:
			startH5.Add(1)
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, `{"H5KVMInformation":{"KvmToken":"should-not-be-called"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	got, err := runHTML5(context.Background(), &api.ConsoleJNLPInput{
		Host: u.Host, Username: "admin", Password: "s3cret-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if startH5.Load() != 0 {
		t.Fatalf("StartH5Kvm should not be called from GetHTML5Console, got %d", startH5.Load())
	}
	parsed, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/ikvm" {
		t.Fatalf("path=%s", parsed.Path)
	}
	if parsed.Query().Get("garc") != sessionToken {
		t.Fatalf("garc=%q", parsed.Query().Get("garc"))
	}
	for _, key := range []string{"v", "lang", "newLang"} {
		if _, ok := parsed.Query()[key]; !ok {
			t.Fatalf("missing query %s in %s", key, got)
		}
	}
}

func TestG5HTML5Proxy(t *testing.T) {
	prevHold := h3cHoldLogin
	h3cHoldLogin = false
	defer func() { h3cHoldLogin = prevHold }()

	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	const qsession = "abc123456789xyz"
	const csrf = "csrf-token-value"
	var logins, logouts, viewerHits, tokenHits atomic.Int32
	var sawSessionOnViewer atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html><script src="/index.min.js?v=3.48"></script></html>`)
		case strings.HasPrefix(r.URL.Path, "/index.min.js"):
			w.Header().Set("Content-Type", "application/javascript")
			io.WriteString(w, h3cFixtureJS+`\nopenh5kvm:function(){},h5Kvm:function(){},H5Viewer:1`)
		case r.URL.Path == "/api/rsapublickey":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"RSA_Value":1,"exponent":"`+hex.EncodeToString(big.NewInt(int64(key.E)).Bytes())+`","modulus":"`+key.N.Text(16)+`","cc":0}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			logins.Add(1)
			w.Header().Set("Content-Type", "application/json")
			http.SetCookie(w, &http.Cookie{Name: "QSESSIONID", Value: qsession})
			http.SetCookie(w, &http.Cookie{Name: "version", Value: "3.48"})
			io.WriteString(w, `{"CSRFToken":"`+csrf+`","privilege":"4","extendedpriv":"259","cc":0}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete:
			logouts.Add(1)
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, `{"cc":0}`)
		case r.URL.Path == "/api/session/info":
			if !strings.Contains(r.Header.Get("Cookie"), "QSESSIONID="+qsession) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"privilege":4,"cc":0}`)
		case r.URL.Path == "/api/kvm/token":
			tokenHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"token":"should-not-be-called","cc":0}`)
		case r.URL.Path == "/viewer.html":
			viewerHits.Add(1)
			if r.URL.Query().Get(h3cTicketParam) != "" {
				t.Errorf("ticket forwarded to bmc")
			}
			cookie := r.Header.Get("Cookie")
			if strings.Contains(cookie, "QSESSIONID="+qsession) && strings.Contains(cookie, "kvm_mode=") {
				sawSessionOnViewer.Store(true)
			}
			if csrfHdr := r.Header.Get("X-CSRFTOKEN"); csrfHdr != csrf && r.Header.Get("X-CSRF-Token") != csrf {
				t.Errorf("csrf header missing: %q / %q", csrfHdr, r.Header.Get("X-CSRF-Token"))
			}
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!-- AMI viewer -->H5-VIEWER")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	h5proxy.SetPublic("127.0.0.1", "", "", 21100, 21199)
	u, _ := url.Parse(srv.URL)
	input := &api.ConsoleJNLPInput{Host: u.Host, Username: "admin", Password: "s3cret-pass"}
	entry, err := startG5HTML5Proxy(context.Background(), srv.URL, input, h3cFixtureJS, h5proxy.Current(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()

	if logins.Load() != 1 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if tokenHits.Load() != 0 {
		t.Fatalf("kvm/token should not be called for HTML5, got %d", tokenHits.Load())
	}

	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != h3cViewerPath {
		t.Fatalf("path=%s", parsed.Path)
	}
	if parsed.Query().Get(h3cTicketParam) == "" {
		t.Fatalf("missing ticket in %s", entry)
	}
	if parsed.Query().Get("v") != "3.48" {
		t.Fatalf("v=%q", parsed.Query().Get("v"))
	}

	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(entry)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "H5-VIEWER") {
		t.Fatalf("body=%s", body)
	}
	if viewerHits.Load() != 1 {
		t.Fatalf("viewerHits=%d", viewerHits.Load())
	}
	if !sawSessionOnViewer.Load() {
		t.Fatal("proxy did not inject QSESSIONID/kvm_mode to BMC")
	}
	gateSet := false
	for _, c := range resp.Cookies() {
		if c.Name == h3cGateCookie && c.Value != "" {
			gateSet = true
		}
	}
	if !gateSet {
		t.Fatal("gate cookie not set on viewer response")
	}

	CloseHTML5Proxies()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && logouts.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if logouts.Load() == 0 {
		t.Fatal("expected logout on proxy close")
	}
}

func TestG5HTML5RequiresAccessAddress(t *testing.T) {
	prevHold := h3cHoldLogin
	h3cHoldLogin = false
	defer func() { h3cHoldLogin = prevHold }()
	h5proxy.SetPublic("", "", "", 0, 0)
	_, err := startG5HTML5Proxy(context.Background(), "http://127.0.0.1", &api.ConsoleJNLPInput{
		Host: "127.0.0.1", Username: "admin", Password: "x",
	}, h3cFixtureJS, h5proxy.Current(), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "access_address") {
		t.Fatalf("err=%v", err)
	}
}
