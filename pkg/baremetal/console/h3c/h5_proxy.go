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
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	h3cGateCookie    = "h3ch5gate"
	h3cTicketParam   = "ticket"
	h3cHTML5Idle     = 10 * time.Minute
	h3cTicketTTL     = 2 * time.Minute
	h3cViewerPath    = "/viewer.html"
	h3cKvmModeShared = "1"
)

var (
	h3cProxyMu sync.Mutex
	h3cProxies = map[string]*h3cHTML5Proxy{}
)

type h3cFrontHostKey struct{}

type h3cWSPair struct {
	front *websocket.Conn
	back  *websocket.Conn
}

type h3cHTML5Proxy struct {
	bmcHost    string
	bmcBase    string
	publicHost string
	cookies    map[string]string
	csrf       string
	gate       string
	port       int
	idle       time.Duration

	ticket      string
	ticketUntil time.Time
	last        time.Time
	closed      bool
	conns       []*h3cWSPair

	mu        sync.Mutex
	once      sync.Once
	stop      chan struct{}
	ln        net.Listener
	server    *http.Server
	proxy     *httputil.ReverseProxy
	bmcClient *http.Client
	wsDialer  websocket.Dialer
	upgrader  websocket.Upgrader
}

func CloseHTML5Proxies() {
	h3cProxyMu.Lock()
	all := make([]*h3cHTML5Proxy, 0, len(h3cProxies))
	for _, p := range h3cProxies {
		all = append(all, p)
	}
	h3cProxyMu.Unlock()
	for _, p := range all {
		p.shutdown()
	}
}

func openG5HTML5Proxy(ctx context.Context, base string, input *api.ConsoleJNLPInput, js string) (string, error) {
	return startG5HTML5Proxy(ctx, base, input, js, h5proxy.Current(), h3cHTML5Idle)
}

func startG5HTML5Proxy(ctx context.Context, base string, input *api.ConsoleJNLPInput, js string, pub h5proxy.Public, idle time.Duration) (string, error) {
	if input == nil || input.Host == "" {
		return "", httperrors.NewBadRequestError("bmc host is empty")
	}
	if pub.Host == "" {
		return "", httperrors.NewInternalServerError("baremetal access_address is empty")
	}
	if idle <= 0 {
		idle = h3cHTML5Idle
	}
	if existing := lookupH3CProxy(input.Host); existing != nil && existing.sessionAlive(ctx) {
		existing.refreshTicket()
		return existing.entryURL(), nil
	} else if existing != nil {
		existing.shutdown()
	}

	client := bmchttp.NewClient()
	sess, connected, err := h3cG5LoginSession(ctx, client, "console-html5", base, input, js)
	if err != nil {
		if !connected {
			return "", err
		}
		return "", err
	}
	p, err := newH3CHTML5Proxy(input.Host, base, sess, pub, idle)
	if err != nil {
		h3cG5Logout(context.Background(), client, base, sess)
		return "", err
	}
	if old := registerH3CProxy(p); old != nil {
		p.shutdown()
		old.refreshTicket()
		return old.entryURL(), nil
	}
	go p.serve()
	if err := p.waitReady(); err != nil {
		p.shutdown()
		return "", err
	}
	log.Infof("h3c html5 proxy bmc=%s port=%d", p.bmcHost, p.port)
	return p.entryURL(), nil
}

type h3cG5Sess struct {
	Cookies map[string]string
	Extra   http.Header
	CSRF    string
}

func h3cG5LoginSession(ctx context.Context, client *http.Client, tag, base string, input *api.ConsoleJNLPInput, js string) (*h3cG5Sess, bool, error) {
	if h3cHoldLogin {
		return nil, true, errors.Error("h3c login is not submitted again after cc=1")
	}
	h3cPrimeSession(ctx, client, tag, input.Password, base)
	keyStatus, _, keyBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/api/rsapublickey", h3cAjaxHeader(base), nil)
	if err != nil && keyStatus == 0 {
		return nil, true, err
	}
	if keyStatus != http.StatusOK {
		return nil, true, errors.Errorf("h3c public key status=%d", keyStatus)
	}
	var key struct {
		Exponent string          `json:"exponent"`
		Modulus  string          `json:"modulus"`
		RSAValue json.RawMessage `json:"RSA_Value"`
		CC       int             `json:"cc"`
	}
	if err := json.Unmarshal(keyBody, &key); err != nil {
		return nil, true, errors.Wrap(err, "h3c public key")
	}
	if key.CC != 0 || key.Modulus == "" || key.Exponent == "" {
		return nil, true, errors.Error("h3c public key response is incomplete")
	}
	lineWidth := h3cLoginLineWidth(js)
	encUser, err := h3cEncryptField(key.Modulus, key.Exponent, input.Username, lineWidth)
	if err != nil {
		return nil, true, errors.Wrap(err, "h3c encrypt username")
	}
	encPass, err := h3cEncryptField(key.Modulus, key.Exponent, input.Password, lineWidth)
	if err != nil {
		return nil, true, errors.Wrap(err, "h3c encrypt password")
	}
	if err := h3cSetKeyCookies(client, base, key.Modulus, key.Exponent, h3cRSACookie(key.RSAValue)); err != nil {
		return nil, true, err
	}
	body := "username=" + url.QueryEscape(encUser) + "&password=" + url.QueryEscape(encPass) + "&log_type=1"
	log.Infof("%s driver=h3c host=%s g5 html5 login line_width=%d", tag, input.Host, lineWidth)
	hdr := h3cAjaxHeader(base)
	hdr.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	loginStatus, loginHdr, loginBody, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodPost, "/api/session", hdr, []byte(body))
	if err != nil && loginStatus == 0 {
		return nil, true, err
	}
	if loginStatus < 200 || loginStatus >= 300 || h3cRejected(loginBody) {
		log.Infof("%s driver=h3c host=%s g5 html5 login status=%d cc=%d, stop further login", tag, input.Host, loginStatus, h3cCC(loginBody))
		return nil, true, errors.Errorf("h3c login status=%d cc=%d", loginStatus, h3cCC(loginBody))
	}
	cookies, extra := bmchttp.SessionFromResponse(loginHdr, loginBody)
	for _, c := range (&http.Response{Header: loginHdr}).Cookies() {
		cookies[c.Name] = c.Value
	}
	h3cAbsorbG5LoginFields(loginBody, cookies, extra)
	csrf := extra.Get("X-CSRF-Token")
	if csrf == "" {
		csrf = cookies["CSRF"]
	}
	if csrf != "" {
		cookies["CSRF"] = csrf
		extra.Set("X-CSRFTOKEN", csrf)
		extra.Set("X-CSRF-Token", csrf)
	}
	if cookies["kvm_mode"] == "" {
		cookies["kvm_mode"] = h3cKvmModeShared
	}
	if cookies["QSESSIONID"] == "" {
		return nil, true, httperrors.NewBadGatewayError("h3c login did not return QSESSIONID")
	}
	return &h3cG5Sess{Cookies: cookies, Extra: extra, CSRF: csrf}, true, nil
}

func h3cAbsorbG5LoginFields(body []byte, cookies map[string]string, extra http.Header) {
	var doc map[string]interface{}
	if err := json.Unmarshal(body, &doc); err != nil {
		return
	}
	asString := func(v interface{}) string {
		switch t := v.(type) {
		case string:
			return t
		case float64:
			return strconv.FormatInt(int64(t), 10)
		case json.Number:
			return t.String()
		default:
			return fmt.Sprint(v)
		}
	}
	if v, ok := doc["CSRFToken"]; ok {
		if s := asString(v); s != "" {
			extra.Set("X-CSRF-Token", s)
			cookies["CSRF"] = s
		}
	}
	if v, ok := doc["privilege"]; ok {
		if s := asString(v); s != "" {
			cookies["privilege_id"] = s
		}
	}
	if v, ok := doc["extendedpriv"]; ok {
		if s := asString(v); s != "" {
			cookies["extended_privilege"] = s
		}
	}
	if v, ok := doc["user_extendedpriv"]; ok {
		if s := asString(v); s != "" {
			cookies["user_extendedpriv"] = s
		}
	}
}

func h3cG5Logout(ctx context.Context, client *http.Client, base string, sess *h3cG5Sess) {
	if sess == nil {
		return
	}
	hdr := bmchttp.SessionHeader(base, "application/json, text/javascript, */*", sess.Cookies, sess.Extra)
	hdr.Set("X-Requested-With", "XMLHttpRequest")
	bmchttp.Exchange(ctx, client, "console-html5", "h3c", "", base, http.MethodDelete, "/api/session", hdr, nil)
}

func lookupH3CProxy(host string) *h3cHTML5Proxy {
	h3cProxyMu.Lock()
	defer h3cProxyMu.Unlock()
	p := h3cProxies[host]
	if p == nil || p.isClosed() {
		return nil
	}
	return p
}

func registerH3CProxy(p *h3cHTML5Proxy) *h3cHTML5Proxy {
	h3cProxyMu.Lock()
	defer h3cProxyMu.Unlock()
	if old := h3cProxies[p.bmcHost]; old != nil && !old.isClosed() {
		return old
	}
	h3cProxies[p.bmcHost] = p
	return nil
}

func unregisterH3CProxy(p *h3cHTML5Proxy) {
	h3cProxyMu.Lock()
	defer h3cProxyMu.Unlock()
	if h3cProxies[p.bmcHost] == p {
		delete(h3cProxies, p.bmcHost)
	}
}

func newH3CHTML5Proxy(bmcHost, bmcBase string, sess *h3cG5Sess, pub h5proxy.Public, idle time.Duration) (*h3cHTML5Proxy, error) {
	gate, err := h5proxy.RandomToken()
	if err != nil {
		return nil, errors.Wrap(err, "h3c html5 gate")
	}
	ticket, err := h5proxy.RandomToken()
	if err != nil {
		return nil, errors.Wrap(err, "h3c html5 ticket")
	}
	tlsConfig, err := h5proxy.ServerTLS(pub, pub.Host)
	if err != nil {
		return nil, err
	}
	ln, port, err := h5proxy.ListenTLS(pub, tlsConfig)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	cookies := make(map[string]string, len(sess.Cookies))
	for k, v := range sess.Cookies {
		cookies[k] = v
	}
	p := &h3cHTML5Proxy{
		bmcHost:     bmcHost,
		bmcBase:     bmcBase,
		publicHost:  pub.Host,
		cookies:     cookies,
		csrf:        sess.CSRF,
		gate:        gate,
		port:        port,
		idle:        idle,
		ticket:      ticket,
		ticketUntil: time.Now().Add(h3cTicketTTL),
		last:        time.Now(),
		stop:        make(chan struct{}),
		ln:          ln,
		bmcClient: &http.Client{
			Timeout:   20 * time.Second,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		wsDialer: websocket.Dialer{
			Proxy:             nil,
			HandshakeTimeout:  15 * time.Second,
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}},
			ReadBufferSize:    64 * 1024,
			WriteBufferSize:   64 * 1024,
			EnableCompression: false,
		},
		upgrader: websocket.Upgrader{
			ReadBufferSize:  64 * 1024,
			WriteBufferSize: 64 * 1024,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
	}
	p.proxy = &httputil.ReverseProxy{
		Rewrite:        p.rewrite,
		Transport:      transport,
		FlushInterval:  -1,
		ModifyResponse: p.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Errorf("h3c html5 proxy bmc=%s path=%s: %v", p.bmcHost, r.URL.Path, err)
			http.Error(w, "bmc proxy failed", http.StatusBadGateway)
		},
	}
	p.server = &http.Server{
		Handler:           p,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ReadHeaderTimeout: 15 * time.Second,
	}
	if pub.CertFile == "" {
		log.Warningf("h3c html5 proxy bmc=%s uses a generated certificate", bmcHost)
	}
	return p, nil
}

func (p *h3cHTML5Proxy) serve() {
	go p.idleLoop()
	err := p.server.Serve(p.ln)
	if err != nil && err != http.ErrServerClosed {
		log.Errorf("h3c html5 proxy bmc=%s: %v", p.bmcHost, err)
	}
	p.shutdown()
}

func (p *h3cHTML5Proxy) idleLoop() {
	ticker := time.NewTicker(p.sweepEvery())
	defer ticker.Stop()
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			if p.isClosed() {
				return
			}
			if p.idleExpired() {
				log.Infof("h3c html5 proxy idle bmc=%s", p.bmcHost)
				p.shutdown()
				return
			}
		}
	}
}

func (p *h3cHTML5Proxy) sweepEvery() time.Duration {
	d := p.idle / 3
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	if d < 20*time.Millisecond {
		d = 20 * time.Millisecond
	}
	return d
}

func (p *h3cHTML5Proxy) waitReady() error {
	deadline := time.Now().Add(2 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", p.ln.Addr().String(), 200*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}
		last = err
		time.Sleep(15 * time.Millisecond)
	}
	return errors.Wrap(last, "h3c html5 proxy did not accept")
}

func (p *h3cHTML5Proxy) shutdown() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		conns := p.conns
		p.conns = nil
		cookies := p.cookies
		csrf := p.csrf
		base := p.bmcBase
		p.mu.Unlock()
		close(p.stop)
		for _, c := range conns {
			c.front.Close()
			c.back.Close()
		}
		if p.server != nil {
			p.server.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		extra := http.Header{}
		if csrf != "" {
			extra.Set("X-CSRFTOKEN", csrf)
			extra.Set("X-CSRF-Token", csrf)
		}
		h3cG5Logout(ctx, p.bmcClient, base, &h3cG5Sess{Cookies: cookies, Extra: extra, CSRF: csrf})
		cancel()
		unregisterH3CProxy(p)
	})
}

func (p *h3cHTML5Proxy) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *h3cHTML5Proxy) refreshTicket() {
	ticket, err := h5proxy.RandomToken()
	if err != nil {
		return
	}
	p.mu.Lock()
	p.ticket = ticket
	p.ticketUntil = time.Now().Add(h3cTicketTTL)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *h3cHTML5Proxy) entryURL() string {
	p.mu.Lock()
	ticket := p.ticket
	version := p.cookies["version"]
	p.mu.Unlock()
	u := url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(p.publicHost, strconv.Itoa(p.port)),
		Path:   h3cViewerPath,
	}
	q := url.Values{}
	q.Set(h3cTicketParam, ticket)
	q.Set("v", version)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *h3cHTML5Proxy) touch() {
	p.mu.Lock()
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *h3cHTML5Proxy) idleExpired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.conns) > 0 {
		return false
	}
	return time.Since(p.last) > p.idle
}

func (p *h3cHTML5Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.isClosed() {
		http.Error(w, "console closed", http.StatusServiceUnavailable)
		return
	}
	if !p.allow(r) {
		http.Error(w, "console ticket required", http.StatusForbidden)
		return
	}
	p.touch()
	if isH3CWebsocket(r) {
		p.serveWS(w, r)
		return
	}
	if r.URL.Path == "/" {
		p.writeCookies(w)
		w.Header().Set("Cache-Control", "no-store")
		dest := h3cViewerPath
		if ticket := r.URL.Query().Get(h3cTicketParam); ticket != "" {
			dest = h3cViewerPath + "?" + h3cTicketParam + "=" + url.QueryEscape(ticket)
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}
	if r.URL.Path == h3cViewerPath {
		p.writeCookies(w)
	}
	p.proxy.ServeHTTP(w, r)
}

func (p *h3cHTML5Proxy) allow(r *http.Request) bool {
	if c, err := r.Cookie(h3cGateCookie); err == nil && c.Value == p.gate {
		return true
	}
	ticket := r.URL.Query().Get(h3cTicketParam)
	if ticket == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ticket == "" || time.Now().After(p.ticketUntil) {
		return false
	}
	return ticket == p.ticket
}

func (p *h3cHTML5Proxy) rewrite(pr *httputil.ProxyRequest) {
	frontHost := pr.In.Host
	bmcHost := h5proxy.BMCURLHost(p.bmcHost)
	scheme := "https"
	if strings.HasPrefix(p.bmcBase, "http://") {
		scheme = "http"
	}
	pr.Out.URL.Scheme = scheme
	pr.Out.URL.Host = bmcHost
	q := pr.Out.URL.Query()
	q.Del(h3cTicketParam)
	pr.Out.URL.RawQuery = q.Encode()
	pr.Out.Host = bmcHost
	pr.Out.Header.Del("Cookie")
	pr.Out.Header.Set("Cookie", h5proxy.FormatCookieHeader(p.cookies))
	if p.csrf != "" {
		pr.Out.Header.Set("X-CSRFTOKEN", p.csrf)
		pr.Out.Header.Set("X-CSRF-Token", p.csrf)
	}
	pr.Out.Header.Set("Origin", p.bmcBase)
	pr.Out.Header.Set("Referer", p.bmcBase+"/")
	pr.Out = pr.Out.WithContext(context.WithValue(pr.Out.Context(), h3cFrontHostKey{}, frontHost))
}

func (p *h3cHTML5Proxy) modifyResponse(resp *http.Response) error {
	h5proxy.RewriteSetCookies(resp.Header)
	for _, c := range p.frontCookies() {
		resp.Header.Add("Set-Cookie", c.String())
	}
	resp.Header.Set("Cache-Control", "no-store")
	resp.Header.Del("Content-Security-Policy")
	resp.Header.Del("X-Frame-Options")
	frontHost, _ := resp.Request.Context().Value(h3cFrontHostKey{}).(string)
	rewriteH3CLocation(resp, h5proxy.BMCURLHost(p.bmcHost), frontHost)
	return nil
}

func (p *h3cHTML5Proxy) serveWS(w http.ResponseWriter, r *http.Request) {
	header := http.Header{}
	header.Set("Cookie", h5proxy.FormatCookieHeader(p.cookies))
	if p.csrf != "" {
		header.Set("X-CSRFTOKEN", p.csrf)
	}
	header.Set("Origin", p.bmcBase)
	back, resp, err := p.wsDialer.Dial(p.wsURL(r), header)
	if err != nil {
		status := http.StatusBadGateway
		if resp != nil {
			if resp.StatusCode >= 400 {
				status = resp.StatusCode
			}
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
		}
		log.Errorf("h3c html5 websocket bmc=%s: %v", p.bmcHost, err)
		http.Error(w, "bmc websocket failed", status)
		return
	}
	front, err := p.upgrader.Upgrade(w, r, p.cookieHeader())
	if err != nil {
		back.Close()
		log.Errorf("h3c html5 websocket upgrade bmc=%s: %v", p.bmcHost, err)
		return
	}
	pair := &h3cWSPair{front: front, back: back}
	p.track(pair)
	defer p.untrack(pair)
	errc := make(chan struct{}, 2)
	go func() {
		copyH3CWS(back, front, p.touch)
		errc <- struct{}{}
	}()
	go func() {
		copyH3CWS(front, back, p.touch)
		errc <- struct{}{}
	}()
	<-errc
	front.Close()
	back.Close()
	<-errc
}

func (p *h3cHTML5Proxy) wsURL(r *http.Request) string {
	scheme := "wss"
	if strings.HasPrefix(p.bmcBase, "http://") {
		scheme = "ws"
	}
	u := url.URL{
		Scheme:   scheme,
		Host:     h5proxy.BMCURLHost(p.bmcHost),
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}
	q := u.Query()
	q.Del(h3cTicketParam)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *h3cHTML5Proxy) track(pair *h3cWSPair) {
	p.mu.Lock()
	p.conns = append(p.conns, pair)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *h3cHTML5Proxy) untrack(pair *h3cWSPair) {
	p.mu.Lock()
	kept := p.conns[:0]
	for _, c := range p.conns {
		if c != pair {
			kept = append(kept, c)
		}
	}
	p.conns = kept
	p.last = time.Now()
	p.mu.Unlock()
}

func copyH3CWS(dst, src *websocket.Conn, touch func()) {
	for {
		mt, msg, err := src.ReadMessage()
		if err != nil {
			return
		}
		touch()
		if err := dst.WriteMessage(mt, msg); err != nil {
			return
		}
	}
}

func (p *h3cHTML5Proxy) writeCookies(w http.ResponseWriter) {
	for _, c := range p.frontCookies() {
		http.SetCookie(w, c)
	}
}

func (p *h3cHTML5Proxy) cookieHeader() http.Header {
	h := http.Header{}
	for _, c := range p.frontCookies() {
		h.Add("Set-Cookie", c.String())
	}
	return h
}

func (p *h3cHTML5Proxy) frontCookies() []*http.Cookie {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]*http.Cookie, 0, len(p.cookies)+1)
	for name, val := range p.cookies {
		out = append(out, &http.Cookie{Name: name, Value: val, Path: "/", Secure: true})
	}
	out = append(out, &http.Cookie{Name: h3cGateCookie, Value: p.gate, Path: "/", Secure: true, HttpOnly: true})
	return out
}

func (p *h3cHTML5Proxy) sessionAlive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	hdr := bmchttp.SessionHeader(p.bmcBase, "application/json, text/javascript, */*", p.cookies, nil)
	if p.csrf != "" {
		hdr.Set("X-CSRFTOKEN", p.csrf)
	}
	hdr.Set("X-Requested-With", "XMLHttpRequest")
	status, _, body, err := bmchttp.Exchange(ctx, p.bmcClient, "console-html5", "h3c", "", p.bmcBase, http.MethodGet, "/api/session/info", hdr, nil)
	if err != nil || status != http.StatusOK {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, "privilege") || strings.Contains(low, "qsession") || strings.Contains(low, "\"cc\":0") || status == http.StatusOK && len(body) > 0 && !strings.Contains(low, "invalid")
}

func isH3CWebsocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func rewriteH3CLocation(resp *http.Response, bmcHost, frontHost string) {
	loc := resp.Header.Get("Location")
	if loc == "" || frontHost == "" {
		return
	}
	u, err := url.Parse(loc)
	if err != nil || u.Host != bmcHost {
		return
	}
	u.Scheme = "https"
	u.Host = frontHost
	resp.Header.Set("Location", u.String())
}
