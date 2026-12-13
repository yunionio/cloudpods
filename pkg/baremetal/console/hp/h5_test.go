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
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
)

func TestIloHTML5RequiresAccessAddress(t *testing.T) {
	SetHTML5Public("", "", "", 0, 0)
	_, err := (&sDriver{}).GetHTML5Console(context.Background(), &api.ConsoleJNLPInput{
		Host:     "127.0.0.1",
		Username: "root",
		Password: "secret",
	})
	if err == nil || !strings.Contains(err.Error(), "access_address") {
		t.Fatalf("err=%v", err)
	}
}

func TestIloHTML5LoginRejected(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	setHTML5PublicForTest(t)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = startHTML5Proxy(context.Background(), &api.ConsoleJNLPInput{
		Host:     u.Host,
		Username: "root",
		Password: "secret",
	}, currentHTML5Public(), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("err=%v", err)
	}
	if n := proxyCount(); n != 0 {
		t.Fatalf("proxies=%d", n)
	}
}

func TestIloHTML5Proxy(t *testing.T) {
	const sessionKey = "test-session-key"
	var logins, logouts, pageHits int32
	var sawGateOnBMC int32
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), iloGateCookie) {
			atomic.StoreInt32(&sawGateOnBMC, 1)
		}
		switch {
		case r.URL.Path == bmcLoginPath && r.Method == http.MethodPost:
			var body bmcLoginBody
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body.Method == "logout" {
				if body.SessionKey != sessionKey {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				atomic.AddInt32(&logouts, 1)
				w.WriteHeader(http.StatusOK)
				return
			}
			if body.Method != "login" || body.UserLogin != "root" || body.Password != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			atomic.AddInt32(&logins, 1)
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
		case r.URL.Path == bmcLoginPath && r.Method == http.MethodGet:
			if !strings.Contains(r.Header.Get("Cookie"), iloSessionCookie+"="+sessionKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
		case r.URL.Path == "/irc.html":
			atomic.AddInt32(&pageHits, 1)
			if r.URL.Query().Get(iloTicketParam) != "" {
				t.Errorf("ticket forwarded to bmc")
			}
			if !strings.Contains(r.Header.Get("Cookie"), iloSessionCookie+"="+sessionKey) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Write([]byte("IRC-PAGE"))
		case r.URL.Path == "/js/socket.js":
			atomic.AddInt32(&pageHits, 1)
			w.Write([]byte("SOCKET-JS"))
		case r.URL.Path == "/go":
			w.Header().Set("Location", "https://"+r.Host+"/irc.html")
			w.Header().Set("Set-Cookie", "sessionKey="+sessionKey+"; Path=/; Domain="+r.Host)
			w.WriteHeader(http.StatusFound)
		case r.URL.Path == "/wss/ircport":
			if !strings.Contains(r.Header.Get("Cookie"), iloSessionCookie+"="+sessionKey) {
				http.Error(w, "no session", http.StatusUnauthorized)
				return
			}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				mt, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				if err := conn.WriteMessage(mt, msg); err != nil {
					return
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	setHTML5PublicForTest(t)
	bmc, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	input := &api.ConsoleJNLPInput{Host: bmc.Host, Username: "root", Password: "secret"}
	pub := currentHTML5Public()
	entry, err := startHTML5Proxy(context.Background(), input, pub, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()

	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/irc.html" {
		t.Fatalf("path=%s", parsed.Path)
	}
	if parsed.Query().Get(iloTicketParam) == "" {
		t.Fatal("missing ticket")
	}
	if strings.Contains(entry, sessionKey) {
		t.Fatal("session key leaked into the url")
	}

	client := testClient(t)
	resp, err := client.Get("https://" + parsed.Host + "/irc.html")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status=%d", resp.StatusCode)
	}
	if atomic.LoadInt32(&pageHits) != 0 {
		t.Fatalf("forbidden request reached bmc hits=%d", pageHits)
	}

	resp, err = client.Get(entry)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "IRC-PAGE" {
		t.Fatalf("status=%d body=%s", resp.StatusCode, body)
	}
	if !setCookieHas(resp, iloSessionCookie, sessionKey, false) {
		t.Fatalf("session cookie missing: %v", resp.Header.Values("Set-Cookie"))
	}
	if !setCookieHas(resp, iloGateCookie, "", true) {
		t.Fatalf("gate cookie missing: %v", resp.Header.Values("Set-Cookie"))
	}

	resp, err = client.Get("https://" + parsed.Host + "/js/socket.js")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "SOCKET-JS" {
		t.Fatalf("js status=%d body=%s", resp.StatusCode, body)
	}

	noRedirect := testClient(t)
	resp, err = noRedirect.Get("https://" + parsed.Host + "/go?ticket=" + parsed.Query().Get(iloTicketParam))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("redirect status=%d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc != "https://"+parsed.Host+"/irc.html" {
		t.Fatalf("location=%s", loc)
	}

	wsURL := "wss://" + parsed.Host + "/wss/ircport"
	dialer := websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}}}
	conn, _, err := dialer.Dial(wsURL, http.Header{"Cookie": []string{cookieHeader(client.Jar, parsed)}})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte{1, 32, 9}
	if err := conn.WriteMessage(websocket.BinaryMessage, payload); err != nil {
		t.Fatal(err)
	}
	mt, got, err := conn.ReadMessage()
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	if mt != websocket.BinaryMessage || string(got) != string(payload) {
		t.Fatalf("echo type=%d body=%v", mt, got)
	}

	entry2, err := startHTML5Proxy(context.Background(), input, pub, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	parsed2, err := url.Parse(entry2)
	if err != nil {
		t.Fatal(err)
	}
	if parsed2.Host != parsed.Host {
		t.Fatalf("second proxy host=%s first=%s", parsed2.Host, parsed.Host)
	}
	if parsed2.Query().Get(iloTicketParam) == parsed.Query().Get(iloTicketParam) {
		t.Fatal("ticket was not refreshed")
	}
	if atomic.LoadInt32(&logins) != 1 {
		t.Fatalf("logins=%d", logins)
	}
	if atomic.LoadInt32(&sawGateOnBMC) != 0 {
		t.Fatal("gate cookie was forwarded to the bmc")
	}

	CloseHTML5Proxies()
	if atomic.LoadInt32(&logouts) != 1 {
		t.Fatalf("logouts=%d", logouts)
	}
}

func TestIloHTML5ProxyIdleClose(t *testing.T) {
	const sessionKey = "idle-session-key"
	var logouts int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != bmcLoginPath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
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
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
	}))
	defer srv.Close()

	setHTML5PublicForTest(t)
	bmc, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := startHTML5Proxy(context.Background(), &api.ConsoleJNLPInput{
		Host: bmc.Host, Username: "root", Password: "secret",
	}, currentHTML5Public(), 150*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for atomic.LoadInt32(&logouts) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if atomic.LoadInt32(&logouts) != 1 {
		t.Fatalf("logouts=%d", logouts)
	}
	client := testClient(t)
	if _, err := client.Get(entry); err == nil {
		t.Fatal("proxy still accepted after idle close")
	}
	if parsed.Host == "" {
		t.Fatal("empty proxy host")
	}
}

func TestHTML5ProxyPortRange(t *testing.T) {
	const sessionKey = "port-range-session"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != bmcLoginPath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body bmcLoginBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Method == "logout" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
	}))
	defer srv.Close()

	portStart, portEnd := freePortPair(t)
	SetHTML5Public("127.0.0.1", "", "", portStart, portEnd)
	bmc, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := startHTML5Proxy(context.Background(), &api.ConsoleJNLPInput{
		Host: bmc.Host, Username: "root", Password: "secret",
	}, currentHTML5Public(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseHTML5Proxies()

	parsed, err := url.Parse(entry)
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	if port < portStart || port > portEnd {
		t.Fatalf("port=%d, want in [%d,%d]", port, portStart, portEnd)
	}
}

func TestHTML5ProxyPortRangeExhausted(t *testing.T) {
	const sessionKey = "port-exhausted-session"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != bmcLoginPath || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body bmcLoginBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Method == "logout" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"session_key":"` + sessionKey + `","user_name":"root"}`))
	}))
	defer srv.Close()

	port := freePort(t)
	blocker, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()

	SetHTML5Public("127.0.0.1", "", "", port, port)
	bmc, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = startHTML5Proxy(context.Background(), &api.ConsoleJNLPInput{
		Host: bmc.Host, Username: "root", Password: "secret",
	}, currentHTML5Public(), time.Minute)
	if err == nil || !strings.Contains(err.Error(), "exhausted") {
		t.Fatalf("err=%v, want exhausted", err)
	}
	if n := proxyCount(); n != 0 {
		t.Fatalf("proxies=%d", n)
	}
}

func TestHTML5ProxyInvalidPortRange(t *testing.T) {
	pub := html5Public{Host: "127.0.0.1", PortStart: 40000, PortEnd: 39999}
	if _, _, err := pub.PortRange(); err == nil {
		t.Fatal("expected invalid range error")
	}
}

func setHTML5PublicForTest(t *testing.T) {
	t.Helper()
	SetHTML5Public("127.0.0.1", "", "", 21000, 21099)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func freePortPair(t *testing.T) (int, int) {
	t.Helper()
	a := freePort(t)
	b := freePort(t)
	if a > b {
		a, b = b, a
	}
	if a == b {
		return a, a
	}
	// Prefer a contiguous two-port window for the allocation test.
	if b == a+1 {
		return a, b
	}
	return a, a
}

func testClient(t *testing.T) *http.Client {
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

func setCookieHas(resp *http.Response, name, value string, httpOnly bool) bool {
	for _, c := range resp.Header.Values("Set-Cookie") {
		if !strings.HasPrefix(c, name+"=") {
			continue
		}
		if value != "" && !strings.Contains(c, name+"="+value) {
			continue
		}
		if httpOnly != strings.Contains(c, "HttpOnly") {
			continue
		}
		return true
	}
	return false
}

func cookieHeader(jar http.CookieJar, u *url.URL) string {
	parts := make([]string, 0)
	for _, c := range jar.Cookies(u) {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

func proxyCount() int {
	html5ProxyMu.Lock()
	defer html5ProxyMu.Unlock()
	return len(html5Proxies)
}
