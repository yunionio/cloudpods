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
	"encoding/hex"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
)

func TestDetectG5BMCConsoles(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	var logins, startKvm atomic.Int32
	js := h3cFixtureJS + `
html5Kvm:function(){return true}
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><script src="/index.min.js?v=3.48"></script></html>`)
		case strings.HasPrefix(r.URL.Path, "/index.min.js"):
			w.Header().Set("Content-Type", "application/javascript")
			io.WriteString(w, js)
		case r.URL.Path == "/api/rsapublickey":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"RSA_Value":1,"exponent":"`+hex.EncodeToString(big.NewInt(int64(key.E)).Bytes())+`","modulus":"`+key.N.Text(16)+`","cc":0}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			logins.Add(1)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad", 400)
				return
			}
			if _, err := h3cTestDecrypt(key, r.Form.Get("username")); err != nil {
				t.Errorf("username: %v", err)
			}
			if _, err := h3cTestDecrypt(key, r.Form.Get("password")); err != nil {
				t.Errorf("password: %v", err)
			}
			http.SetCookie(w, &http.Cookie{Name: "QSESSIONID", Value: "session-abcdef"})
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"CSRFToken":"csrf-token-value","ok":0,"cc":0}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/kvm/token":
			if !strings.Contains(r.Header.Get("Cookie"), "QSESSIONID=") {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":"no session"}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"token":"tokvalue1"}`)
		case r.URL.Path == "/api/settings/media/h5viewercfg":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/viewer.html" || r.URL.Path == "/page/kvm.html":
			w.WriteHeader(http.StatusNotFound)
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{}`)
		case strings.Contains(r.URL.Path, "StartKvm"):
			startKvm.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	support, err := detectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: u.Host, Username: "admin", Password: "s3cret-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if startKvm.Load() != 0 {
		t.Fatalf("StartKvm called during detect: %d", startKvm.Load())
	}
	if !support.Jnlp {
		t.Fatalf("jnlp=%v", support.Jnlp)
	}
	if !support.H5 {
		t.Fatalf("h5=%v want true from html5Kvm marker", support.H5)
	}
}

func TestDetectG7BMCConsoles(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	var createSession, startKvmPost atomic.Int32
	appJS := `
RSAEncryptionEnabled:true,setPublic(e){},
path:"/ikvm",StartH5Kvm:function(){},KvmService.StartKvm:1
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
			createSession.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Auth-Token", "tok-abcdefghijklmnopqrstuvwxyz")
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"CompletionCode":0,"Oem":{"Public":{"X-Auth-Token":"tok-abcdefghijklmnopqrstuvwxyz"}},"@odata.id":"/redfish/v1/SessionService/Sessions/1"}`)
		case r.URL.Path == h3cG7KvmService:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Id":"KvmService","Actions":{}}`)
		case r.URL.Path == h3cG7StartKvm && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.URL.Path == h3cG7StartH5Kvm && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.URL.Path == h3cG7Download && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusMethodNotAllowed)
		case r.URL.Path == h3cG7StartKvm && r.Method == http.MethodPost:
			startKvmPost.Add(1)
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/ikvm":
			io.WriteString(w, `<html><script>startH5Kvm()</script></html>`)
		case strings.HasPrefix(r.URL.Path, "/redfish/v1/SessionService/Sessions/"):
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	support, err := detectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: u.Host, Username: "admin", Password: "s3cret-pass",
	})
	if err != nil {
		t.Fatal(err)
	}
	if createSession.Load() != 1 {
		t.Fatalf("createSession=%d", createSession.Load())
	}
	if startKvmPost.Load() != 0 {
		t.Fatalf("StartKvm POST during detect: %d", startKvmPost.Load())
	}
	if !support.Jnlp || !support.H5 {
		t.Fatalf("support=%+v", support)
	}
}

func TestLooksLikeH3CHTML5RejectsHtml5Shiv(t *testing.T) {
	body := []byte(`<!doctype html><script src="/libs/js/html5shiv.js"></script>`)
	if looksLikeH3CHTML5(body, "/viewer.html") {
		t.Fatal("html5shiv matched")
	}
}
