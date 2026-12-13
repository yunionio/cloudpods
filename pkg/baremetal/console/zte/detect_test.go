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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
)

func TestDetectBMCConsoles(t *testing.T) {
	const jnlp = `<?xml version="1.0"?><jnlp><application-desc/></jnlp>`
	var logins, jnlpGets, startH5 atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" || r.URL.Path == "/index.html":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			logins.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			if got := r.Form.Get("username"); got != "admin" {
				t.Errorf("username=%q", got)
			}
			if got := r.Form.Get("password"); got != "secret" {
				t.Errorf("password=%q want plaintext secret", got)
			}
			http.SetCookie(w, &http.Cookie{Name: "QSESSIONID", Value: "zte-session"})
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"cc":0,"CSRFToken":"csrf-zte"}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/remote_control/get/kvm/launch":
			jnlpGets.Add(1)
			if r.Header.Get("X-Requested-With") != "" {
				t.Errorf("jnlp request sent X-Requested-With")
			}
			if strings.Contains(r.Header.Get("Cookie"), "CSRFToken=") {
				t.Errorf("jnlp cookie contained CSRFToken")
			}
			if !strings.Contains(r.Header.Get("Cookie"), "QSESSIONID=") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/x-java-jnlp-file")
			io.WriteString(w, jnlp)
		case r.URL.Path == "/api/settings/media/h5viewercfg":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"h5viewer":true,"websocket":"wss://bmc/kvm"}`)
		case r.URL.Path == "/viewer.html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><script src="novnc/rfb.js"></script></html>`)
		case r.URL.Path == "/page/kvm.html" || r.URL.Path == "/api/kvm/token":
			w.WriteHeader(http.StatusNotFound)
		case strings.Contains(strings.ToLower(r.URL.Path), "starth5"):
			startH5.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "https://")
	support, err := (&sDriver{}).DetectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 1 {
		t.Fatalf("logins=%d", logins.Load())
	}
	if jnlpGets.Load() != 1 {
		t.Fatalf("jnlp gets=%d", jnlpGets.Load())
	}
	got, err := (&sDriver{}).GetConsoleJNLP(context.Background(), &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != jnlp {
		t.Fatalf("jnlp document %q", got)
	}
	if jnlpGets.Load() != 2 {
		t.Fatalf("jnlp gets after open=%d", jnlpGets.Load())
	}
	if startH5.Load() != 0 {
		t.Fatalf("StartH5 called during detect: %d", startH5.Load())
	}
	if !support.Jnlp {
		t.Fatalf("jnlp=%v", support.Jnlp)
	}
	if !support.H5 {
		t.Fatalf("h5=%v", support.H5)
	}
}

func TestDetectJNLPRetriesAjaxHeader(t *testing.T) {
	const jnlp = `<?xml version="1.0"?><jnlp><application-desc/></jnlp>`
	var gets atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			http.SetCookie(w, &http.Cookie{Name: "QSESSIONID", Value: "zte-session"})
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"cc":0,"CSRFToken":"csrf-zte"}`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/api/remote_control/get/kvm/launch":
			gets.Add(1)
			if r.Header.Get("X-Requested-With") == "" {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"error":"Invalid API Call","code":1010}`)
				return
			}
			w.Header().Set("Content-Type", "application/x-java-jnlp-file")
			io.WriteString(w, jnlp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "https://")
	support, err := (&sDriver{}).DetectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !support.Jnlp {
		t.Fatal("ajax retry did not count as jnlp")
	}
	if gets.Load() != 2 {
		t.Fatalf("jnlp gets=%d", gets.Load())
	}
}

func TestLabViewerPageIsHTML5(t *testing.T) {
	page := []byte(`<html><body>
<script data-main="/app/main" src="/viewer.min.js"></script>
<!--[if lt IE 9]> <script src="/libs/js/html5shiv.js"></script> <![endif]-->
</body></html>`)
	if !looksLikeZTEHTML5(page, "/viewer.html") {
		t.Fatal("viewer.min.js page was rejected because of the IE html5shiv comment")
	}
	if !zteViewerShell(page) {
		t.Fatal("viewer shell was rejected")
	}
	shivOnly := []byte(`<html><script src="/libs/js/html5shiv.js"></script></html>`)
	if looksLikeZTEHTML5(shivOnly, "/viewer.html") || zteViewerShell(shivOnly) {
		t.Fatal("html5shiv-only page counted as HTML5")
	}
}

func TestDetectBMCConsolesAuthRejected(t *testing.T) {
	var logins atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == "/api/session" && r.Method == http.MethodPost:
			logins.Add(1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"code":1009,"error":"Invalid username or password"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "https://")
	_, err := detectBMCConsoles(context.Background(), &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "bad",
	})
	if err == nil {
		t.Fatal("expected login error")
	}
	if logins.Load() != 1 {
		t.Fatalf("logins=%d want 1 (no scheme fallback after password post)", logins.Load())
	}
}

func TestZteLoginOK(t *testing.T) {
	if !zteLoginOK(200, []byte(`{"cc":0}`)) {
		t.Fatal("cc0")
	}
	if zteLoginOK(200, []byte(`{"code":1009}`)) {
		t.Fatal("code 1009")
	}
	if zteLoginOK(501, []byte(`{}`)) {
		t.Fatal("501")
	}
}
