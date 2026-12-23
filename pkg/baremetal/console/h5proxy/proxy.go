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

package h5proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	ticketParam = "ticket"
	ticketTTL   = 2 * time.Minute
	defaultIdle = 10 * time.Minute
)

type Target struct {
	Host       string
	Scheme     string
	EntryPath  string
	GateCookie string
	AlivePath  string
	Cookies    map[string]string
	Headers    http.Header
	PageBoot   string
	Transport  http.RoundTripper
	Logout     func()
	KVMPort    int
}

type wsPair struct {
	front *websocket.Conn
	back  *websocket.Conn
}

type proxy struct {
	key        string
	host       string
	scheme     string
	publicHost string
	entryPath  string
	entryQuery string
	kvmPort    int
	gateCookie string
	gate       string
	alivePath  string
	pageBoot   string
	cookies    map[string]string
	extra      http.Header
	port       int
	idle       time.Duration
	logout     func()

	ticket      string
	ticketUntil time.Time
	last        time.Time
	closed      bool
	conns       []*wsPair

	mu        sync.Mutex
	once      sync.Once
	stop      chan struct{}
	ln        net.Listener
	server    *http.Server
	reverse   *httputil.ReverseProxy
	bmcClient *http.Client
	wsDialer  websocket.Dialer
	upgrader  websocket.Upgrader
}

type frontHostKey struct{}

var (
	proxyMu sync.Mutex
	proxies = map[string]*proxy{}
)

func Open(ctx context.Context, key string, pub Public, idle time.Duration, start func(context.Context) (*Target, error)) (string, error) {
	if key == "" {
		return "", httperrors.NewInternalServerError("html5 proxy key is empty")
	}
	if pub.Host == "" {
		return "", httperrors.NewInternalServerError("baremetal access_address is empty")
	}
	if idle <= 0 {
		idle = defaultIdle
	}
	if existing := lookupProxy(key); existing != nil && existing.alive(ctx) {
		existing.refreshTicket()
		return existing.entryURL(), nil
	} else if existing != nil {
		existing.shutdown()
	}
	target, err := start(ctx)
	if err != nil {
		return "", err
	}
	if target == nil {
		return "", errors.Error("html5 proxy target is empty")
	}
	p, err := newProxy(key, target, pub, idle)
	if err != nil {
		if target.Logout != nil {
			target.Logout()
		}
		return "", err
	}
	if old := registerProxy(p); old != nil {
		p.shutdown()
		old.refreshTicket()
		return old.entryURL(), nil
	}
	go p.serve()
	if err := p.waitReady(); err != nil {
		p.shutdown()
		return "", err
	}
	log.Infof("html5 proxy key=%s port=%d path=%s", p.key, p.port, p.entryPath)
	return p.entryURL(), nil
}

func ClosePrefix(prefix string) {
	proxyMu.Lock()
	all := make([]*proxy, 0)
	for key, p := range proxies {
		if strings.HasPrefix(key, prefix) {
			all = append(all, p)
		}
	}
	proxyMu.Unlock()
	for _, p := range all {
		p.shutdown()
	}
}

func lookupProxy(key string) *proxy {
	proxyMu.Lock()
	defer proxyMu.Unlock()
	p := proxies[key]
	if p == nil || p.isClosed() {
		return nil
	}
	return p
}

func registerProxy(p *proxy) *proxy {
	proxyMu.Lock()
	defer proxyMu.Unlock()
	if old := proxies[p.key]; old != nil && !old.isClosed() {
		return old
	}
	proxies[p.key] = p
	return nil
}

func unregisterProxy(p *proxy) {
	proxyMu.Lock()
	defer proxyMu.Unlock()
	if proxies[p.key] == p {
		delete(proxies, p.key)
	}
}

func newProxy(key string, target *Target, pub Public, idle time.Duration) (*proxy, error) {
	if target.Host == "" || target.EntryPath == "" {
		return nil, httperrors.NewInternalServerError("html5 proxy target is incomplete")
	}
	gateName := target.GateCookie
	if gateName == "" {
		gateName = "h5gate"
	}
	scheme := target.Scheme
	if scheme == "" {
		scheme = "https"
	}
	gate, err := RandomToken()
	if err != nil {
		return nil, errors.Wrap(err, "html5 gate")
	}
	ticket, err := RandomToken()
	if err != nil {
		return nil, errors.Wrap(err, "html5 ticket")
	}
	tlsConfig, err := ServerTLS(pub, pub.Host)
	if err != nil {
		return nil, err
	}
	ln, port, err := ListenTLS(pub, tlsConfig)
	if err != nil {
		return nil, err
	}
	transport := target.Transport
	if transport == nil {
		transport = defaultTransport()
	}
	cookies := make(map[string]string, len(target.Cookies))
	for name, val := range target.Cookies {
		if name != "" && val != "" {
			cookies[name] = val
		}
	}
	extra := http.Header{}
	for name, vals := range target.Headers {
		if strings.EqualFold(name, "Cookie") {
			continue
		}
		for _, val := range vals {
			if val != "" {
				extra.Add(name, val)
			}
		}
	}
	entryPath, entryQuery := splitEntry(target.EntryPath)
	p := &proxy{
		key:         key,
		host:        target.Host,
		scheme:      scheme,
		publicHost:  pub.Host,
		entryPath:   entryPath,
		entryQuery:  entryQuery,
		kvmPort:     target.KVMPort,
		gateCookie:  gateName,
		gate:        gate,
		alivePath:   target.AlivePath,
		pageBoot:    target.PageBoot,
		cookies:     cookies,
		extra:       extra,
		port:        port,
		idle:        idle,
		logout:      target.Logout,
		ticket:      ticket,
		ticketUntil: time.Now().Add(ticketTTL),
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
			Proxy:            nil,
			HandshakeTimeout: 15 * time.Second,
			TLSClientConfig:  &tls.Config{InsecureSkipVerify: true, NextProtos: []string{"http/1.1"}},
			ReadBufferSize:   64 * 1024,
			WriteBufferSize:  64 * 1024,
		},
		upgrader: websocket.Upgrader{
			ReadBufferSize:  64 * 1024,
			WriteBufferSize: 64 * 1024,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
	}
	p.reverse = &httputil.ReverseProxy{
		Rewrite:        p.rewrite,
		Transport:      transport,
		FlushInterval:  -1,
		ModifyResponse: p.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Errorf("html5 proxy key=%s path=%s: %v", p.key, r.URL.Path, err)
			http.Error(w, "bmc proxy failed", http.StatusBadGateway)
		},
	}
	p.server = &http.Server{
		Handler:           p,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ReadHeaderTimeout: 15 * time.Second,
	}
	if pub.CertFile == "" {
		log.Warningf("html5 proxy key=%s uses a generated certificate", key)
	}
	return p, nil
}

func defaultTransport() *http.Transport {
	return &http.Transport{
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
}

func (p *proxy) serve() {
	go p.idleLoop()
	err := p.server.Serve(p.ln)
	if err != nil && err != http.ErrServerClosed {
		log.Errorf("html5 proxy key=%s: %v", p.key, err)
	}
	p.shutdown()
}

func (p *proxy) idleLoop() {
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
				log.Infof("html5 proxy idle key=%s", p.key)
				p.shutdown()
				return
			}
		}
	}
}

func (p *proxy) sweepEvery() time.Duration {
	d := p.idle / 3
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	if d < 20*time.Millisecond {
		d = 20 * time.Millisecond
	}
	return d
}

func (p *proxy) waitReady() error {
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
	return errors.Wrap(last, "html5 proxy did not accept")
}

func (p *proxy) shutdown() {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		conns := p.conns
		p.conns = nil
		p.mu.Unlock()
		close(p.stop)
		for _, c := range conns {
			c.front.Close()
			c.back.Close()
		}
		if p.server != nil {
			p.server.Close()
		}
		if p.logout != nil {
			p.logout()
		}
		unregisterProxy(p)
	})
}

func (p *proxy) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *proxy) refreshTicket() {
	ticket, err := RandomToken()
	if err != nil {
		return
	}
	p.mu.Lock()
	p.ticket = ticket
	p.ticketUntil = time.Now().Add(ticketTTL)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *proxy) entryURL() string {
	p.mu.Lock()
	ticket := p.ticket
	p.mu.Unlock()
	u := url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(p.publicHost, strconv.Itoa(p.port)),
		Path:   p.entryPath,
	}
	q, _ := url.ParseQuery(p.entryQuery)
	q.Set(ticketParam, ticket)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *proxy) touch() {
	p.mu.Lock()
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *proxy) idleExpired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.conns) > 0 {
		return false
	}
	return time.Since(p.last) > p.idle
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.isClosed() {
		http.Error(w, "console closed", http.StatusServiceUnavailable)
		return
	}
	if !p.allow(r) {
		http.Error(w, "console ticket required", http.StatusForbidden)
		return
	}
	p.touch()
	if isWebsocket(r) {
		p.serveWS(w, r)
		return
	}
	if r.URL.Path == "/" {
		p.writeCookies(w)
		w.Header().Set("Cache-Control", "no-store")
		q, _ := url.ParseQuery(p.entryQuery)
		if ticket := r.URL.Query().Get(ticketParam); ticket != "" {
			q.Set(ticketParam, ticket)
		}
		dest := p.entryPath
		if enc := q.Encode(); enc != "" {
			dest += "?" + enc
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}
	if r.URL.Path == p.entryPath {
		p.writeCookies(w)
	}
	p.reverse.ServeHTTP(w, r)
}

func (p *proxy) allow(r *http.Request) bool {
	if c, err := r.Cookie(p.gateCookie); err == nil && c.Value == p.gate {
		return true
	}
	ticket := r.URL.Query().Get(ticketParam)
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

func (p *proxy) rewrite(pr *httputil.ProxyRequest) {
	frontHost := pr.In.Host
	bmcHost := BMCURLHost(p.host)
	pr.Out.URL.Scheme = p.scheme
	pr.Out.URL.Host = bmcHost
	q := pr.Out.URL.Query()
	q.Del(ticketParam)
	pr.Out.URL.RawQuery = q.Encode()
	pr.Out.Host = bmcHost
	pr.Out.Header.Del("Cookie")
	if cookie := FormatCookieHeader(p.cookies); cookie != "" {
		pr.Out.Header.Set("Cookie", cookie)
	}
	for name, vals := range p.extra {
		pr.Out.Header.Del(name)
		for _, val := range vals {
			pr.Out.Header.Add(name, val)
		}
	}
	origin := p.scheme + "://" + bmcHost
	pr.Out.Header.Set("Origin", origin)
	pr.Out.Header.Set("Referer", origin+"/")
	if p.kvmPort > 0 || p.pageBoot != "" {
		pr.Out.Header.Set("Accept-Encoding", "identity")
	}
	pr.Out = pr.Out.WithContext(context.WithValue(pr.Out.Context(), frontHostKey{}, frontHost))
}

func (p *proxy) modifyResponse(resp *http.Response) error {
	RewriteSetCookies(resp.Header)
	for _, c := range p.frontCookies() {
		resp.Header.Add("Set-Cookie", c.String())
	}
	resp.Header.Set("Cache-Control", "no-store")
	resp.Header.Del("Content-Security-Policy")
	resp.Header.Del("X-Frame-Options")
	frontHost, _ := resp.Request.Context().Value(frontHostKey{}).(string)
	rewriteLocation(resp, BMCURLHost(p.host), frontHost)
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	wantBoot := p.pageBoot != "" && strings.Contains(ctype, "html")
	wantJNLP := p.kvmPort > 0 && jnlpContentType(ctype)
	if !wantBoot && !wantJNLP {
		return nil
	}
	if resp.ContentLength > 2<<20 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	resp.Body.Close()
	if err != nil {
		return err
	}
	if len(body) > 2<<20 {
		return errors.Error("html5 response too large to rewrite")
	}
	if wantJNLP && bytes.Contains(bytes.ToLower(body), []byte("<jnlp")) {
		body = rewriteKVMJNLP(body, p.publicHost, p.port)
	}
	if wantBoot {
		body = insertBoot(body, p.pageBoot)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.Header.Del("Content-Encoding")
	return nil
}

func insertBoot(body []byte, js string) []byte {
	tag := []byte("<script>" + js + "</script>")
	lower := bytes.ToLower(body)
	if i := bytes.Index(lower, []byte("<head>")); i >= 0 {
		i += len("<head>")
		out := make([]byte, 0, len(body)+len(tag))
		out = append(out, body[:i]...)
		out = append(out, tag...)
		out = append(out, body[i:]...)
		return out
	}
	return append(tag, body...)
}

func jnlpContentType(ctype string) bool {
	if ctype == "" {
		return true
	}
	for _, skip := range []string{"javascript", "css", "image/", "font", "audio", "video"} {
		if strings.Contains(ctype, skip) {
			return false
		}
	}
	return strings.Contains(ctype, "xml") || strings.Contains(ctype, "jnlp") ||
		strings.Contains(ctype, "text/plain") || strings.Contains(ctype, "octet-stream") ||
		strings.Contains(ctype, "json") || strings.Contains(ctype, "text/html")
}

func (p *proxy) serveWS(w http.ResponseWriter, r *http.Request) {
	header := http.Header{}
	if cookie := FormatCookieHeader(p.cookies); cookie != "" {
		header.Set("Cookie", cookie)
	}
	for name, vals := range p.extra {
		for _, val := range vals {
			header.Add(name, val)
		}
	}
	header.Set("Origin", p.scheme+"://"+BMCURLHost(p.host))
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
		log.Errorf("html5 websocket key=%s: %v", p.key, err)
		http.Error(w, "bmc websocket failed", status)
		return
	}
	front, err := p.upgrader.Upgrade(w, r, p.cookieHeader())
	if err != nil {
		back.Close()
		log.Errorf("html5 websocket upgrade key=%s: %v", p.key, err)
		return
	}
	pair := &wsPair{front: front, back: back}
	p.track(pair)
	defer p.untrack(pair)
	errc := make(chan struct{}, 2)
	go func() {
		copyWS(back, front, p.touch)
		errc <- struct{}{}
	}()
	go func() {
		copyWS(front, back, p.touch)
		errc <- struct{}{}
	}()
	<-errc
	front.Close()
	back.Close()
	<-errc
}

func (p *proxy) wsURL(r *http.Request) string {
	scheme := "wss"
	if p.scheme == "http" {
		scheme = "ws"
	}
	host := BMCURLHost(p.host)
	if p.kvmPort > 0 && isKVMWebSocket(r.URL.Path) {
		host = net.JoinHostPort(bmcHostname(p.host), strconv.Itoa(p.kvmPort))
	}
	u := url.URL{
		Scheme:   scheme,
		Host:     host,
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}
	q := u.Query()
	q.Del(ticketParam)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *proxy) track(pair *wsPair) {
	p.mu.Lock()
	p.conns = append(p.conns, pair)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *proxy) untrack(pair *wsPair) {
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

func copyWS(dst, src *websocket.Conn, touch func()) {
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

func (p *proxy) alive(ctx context.Context) bool {
	if p.alivePath == "" {
		return !p.isClosed()
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.scheme+"://"+BMCURLHost(p.host)+p.alivePath, nil)
	if err != nil {
		return false
	}
	if cookie := FormatCookieHeader(p.cookies); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for name, vals := range p.extra {
		for _, val := range vals {
			req.Header.Add(name, val)
		}
	}
	resp, err := p.bmcClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (p *proxy) writeCookies(w http.ResponseWriter) {
	for _, c := range p.frontCookies() {
		http.SetCookie(w, c)
	}
}

func (p *proxy) cookieHeader() http.Header {
	h := http.Header{}
	for _, c := range p.frontCookies() {
		h.Add("Set-Cookie", c.String())
	}
	return h
}

func (p *proxy) frontCookies() []*http.Cookie {
	out := make([]*http.Cookie, 0, len(p.cookies)+1)
	for name, val := range p.cookies {
		out = append(out, &http.Cookie{Name: name, Value: val, Path: "/", Secure: true})
	}
	out = append(out, &http.Cookie{Name: p.gateCookie, Value: p.gate, Path: "/", Secure: true, HttpOnly: true})
	return out
}

func isWebsocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func splitEntry(entry string) (path, rawQuery string) {
	path, rawQuery, _ = strings.Cut(entry, "?")
	if path == "" {
		path = "/"
	}
	return path, rawQuery
}

func isKVMWebSocket(path string) bool {
	return path == "/websocket" || strings.HasSuffix(path, "/websocket")
}

func bmcHostname(host string) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}
	return host
}

func rewriteKVMJNLP(body []byte, host string, port int) []byte {
	portText := strconv.Itoa(port)
	body = replaceJNLPParam(body, "port", portText)
	body = replaceJNLPParam(body, "IPA", host)
	body = replaceJNLPParam(body, "IPB", host)
	codebase := regexp.MustCompile(`(?i)(codebase\s*=\s*")https?://[^"]*(")`)
	repl := "${1}https://" + host + ":" + portText + "${2}"
	return codebase.ReplaceAll(body, []byte(repl))
}

func replaceJNLPParam(body []byte, name, value string) []byte {
	quoted := regexp.QuoteMeta(name)
	byName := regexp.MustCompile(`(?i)(name\s*=\s*"` + quoted + `"\s+value\s*=\s*")[^"]*(")`)
	body = byName.ReplaceAll(body, []byte("${1}"+value+"${2}"))
	byValue := regexp.MustCompile(`(?i)(value\s*=\s*")[^"]*("\s+name\s*=\s*"` + quoted + `")`)
	return byValue.ReplaceAll(body, []byte("${1}"+value+"${2}"))
}

func rewriteLocation(resp *http.Response, bmcHost, frontHost string) {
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
