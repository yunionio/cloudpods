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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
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
	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	iloSessionCookie = "sessionKey"
	iloLangCookie    = "sessionLang"
	iloGateCookie    = "h5gate"
	iloTicketParam   = "ticket"

	html5Idle    = 10 * time.Minute
	iloTicketTTL = 2 * time.Minute
	bmcLoginPath = "/json/login_session"

	DefaultHTML5ProxyPortStart = 37000
	DefaultHTML5ProxyPortEnd   = 37999
)

// html5Public is the address and certificate the browser uses to open the proxy.
type html5Public struct {
	Host      string
	CertFile  string
	KeyFile   string
	PortStart int
	PortEnd   int
}

var (
	html5PublicCfg atomicPublic

	html5ProxyMu sync.Mutex
	html5Proxies = map[string]*html5Proxy{}
)

type atomicPublic struct {
	mu sync.Mutex
	v  html5Public
}

func init() {
	html5PublicCfg.v = html5Public{}
}

// SetHTML5Public records the address advertised to browsers, the TLS
// certificate used by iLO HTML5 console proxies, and the inclusive local
// HTTPS port range for those proxies. An empty certificate pair makes each
// proxy generate a short-lived certificate. A zero port range uses
// DefaultHTML5ProxyPortStart/End.
func SetHTML5Public(host, certFile, keyFile string, portStart, portEnd int) {
	html5PublicCfg.mu.Lock()
	html5PublicCfg.v = html5Public{
		Host:      host,
		CertFile:  certFile,
		KeyFile:   keyFile,
		PortStart: portStart,
		PortEnd:   portEnd,
	}
	html5PublicCfg.mu.Unlock()
}

func currentHTML5Public() html5Public {
	html5PublicCfg.mu.Lock()
	defer html5PublicCfg.mu.Unlock()
	return html5PublicCfg.v
}

// CloseHTML5Proxies stops every running iLO HTML5 proxy and logs out of the BMC.
func CloseHTML5Proxies() {
	html5ProxyMu.Lock()
	all := make([]*html5Proxy, 0, len(html5Proxies))
	for _, p := range html5Proxies {
		all = append(all, p)
	}
	html5ProxyMu.Unlock()
	for _, p := range all {
		p.shutdown()
	}
}

type iloFrontHostKey struct{}

type iloWSPair struct {
	front *websocket.Conn
	back  *websocket.Conn
}

type html5Proxy struct {
	bmcHost    string
	publicHost string
	sessionKey string
	gate       string
	port       int
	idle       time.Duration

	ticket      string
	ticketUntil time.Time
	last        time.Time
	closed      bool
	conns       []*iloWSPair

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

type bmcLoginBody struct {
	Method     string `json:"method"`
	UserLogin  string `json:"user_login,omitempty"`
	Password   string `json:"password,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
}

func openHTML5Proxy(ctx context.Context, input *api.ConsoleJNLPInput, pub html5Public) (string, error) {
	return startHTML5Proxy(ctx, input, pub, html5Idle)
}

func startHTML5Proxy(ctx context.Context, input *api.ConsoleJNLPInput, pub html5Public, idle time.Duration) (string, error) {
	if input == nil || input.Host == "" {
		return "", httperrors.NewBadRequestError("bmc host is empty")
	}
	if pub.Host == "" {
		return "", httperrors.NewInternalServerError("baremetal access_address is empty")
	}
	if idle <= 0 {
		idle = html5Idle
	}
	if existing := lookupProxy(input.Host); existing != nil && existing.sessionAlive(ctx) {
		existing.refreshTicket()
		return existing.entryURL(), nil
	} else if existing != nil {
		existing.shutdown()
	}

	sessionKey, err := bmcLogin(ctx, input.Host, input.Username, input.Password)
	if err != nil {
		return "", err
	}
	p, err := newHTML5Proxy(input.Host, sessionKey, pub, idle)
	if err != nil {
		bmcLogout(context.Background(), input.Host, sessionKey, bmcTransport())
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
	log.Infof("ilo html5 proxy bmc=%s port=%d", p.bmcHost, p.port)
	return p.entryURL(), nil
}

func lookupProxy(host string) *html5Proxy {
	html5ProxyMu.Lock()
	defer html5ProxyMu.Unlock()
	p := html5Proxies[host]
	if p == nil || p.isClosed() {
		return nil
	}
	return p
}

func registerProxy(p *html5Proxy) *html5Proxy {
	html5ProxyMu.Lock()
	defer html5ProxyMu.Unlock()
	if old := html5Proxies[p.bmcHost]; old != nil && !old.isClosed() {
		return old
	}
	html5Proxies[p.bmcHost] = p
	return nil
}

func unregisterProxy(p *html5Proxy) {
	html5ProxyMu.Lock()
	defer html5ProxyMu.Unlock()
	if html5Proxies[p.bmcHost] == p {
		delete(html5Proxies, p.bmcHost)
	}
}

func newHTML5Proxy(bmcHost, sessionKey string, pub html5Public, idle time.Duration) (*html5Proxy, error) {
	gate, err := randomToken()
	if err != nil {
		return nil, errors.Wrap(err, "ilo html5 gate")
	}
	ticket, err := randomToken()
	if err != nil {
		return nil, errors.Wrap(err, "ilo html5 ticket")
	}
	tlsConfig, err := serverTLS(pub, pub.Host)
	if err != nil {
		return nil, err
	}
	ln, port, err := listenHTML5(pub, tlsConfig)
	if err != nil {
		return nil, err
	}
	transport := bmcTransport()
	p := &html5Proxy{
		bmcHost:     bmcHost,
		publicHost:  pub.Host,
		sessionKey:  sessionKey,
		gate:        gate,
		port:        port,
		idle:        idle,
		ticket:      ticket,
		ticketUntil: time.Now().Add(iloTicketTTL),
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
			log.Errorf("ilo html5 proxy bmc=%s path=%s: %v", p.bmcHost, r.URL.Path, err)
			http.Error(w, "bmc proxy failed", http.StatusBadGateway)
		},
	}
	p.server = &http.Server{
		Handler:           p,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		ReadHeaderTimeout: 15 * time.Second,
	}
	if pub.CertFile == "" {
		log.Warningf("ilo html5 proxy bmc=%s uses a generated certificate", bmcHost)
	}
	return p, nil
}

func (p *html5Proxy) serve() {
	go p.idleLoop()
	err := p.server.Serve(p.ln)
	if err != nil && err != http.ErrServerClosed {
		log.Errorf("ilo html5 proxy bmc=%s: %v", p.bmcHost, err)
	}
	p.shutdown()
}

func (p *html5Proxy) idleLoop() {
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
				log.Infof("ilo html5 proxy idle bmc=%s", p.bmcHost)
				p.shutdown()
				return
			}
		}
	}
}

func (p *html5Proxy) sweepEvery() time.Duration {
	d := p.idle / 3
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	if d < 20*time.Millisecond {
		d = 20 * time.Millisecond
	}
	return d
}

func (p *html5Proxy) waitReady() error {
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
	return errors.Wrap(last, "ilo html5 proxy did not accept")
}

func (p *html5Proxy) shutdown() {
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
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		bmcLogout(ctx, p.bmcHost, p.sessionKey, p.bmcClient.Transport)
		cancel()
		unregisterProxy(p)
	})
}

func (p *html5Proxy) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}

func (p *html5Proxy) refreshTicket() {
	ticket, err := randomToken()
	if err != nil {
		return
	}
	p.mu.Lock()
	p.ticket = ticket
	p.ticketUntil = time.Now().Add(iloTicketTTL)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *html5Proxy) entryURL() string {
	p.mu.Lock()
	ticket := p.ticket
	p.mu.Unlock()
	u := url.URL{
		Scheme: "https",
		Host:   net.JoinHostPort(p.publicHost, strconv.Itoa(p.port)),
		Path:   "/irc.html",
	}
	q := url.Values{}
	q.Set(iloTicketParam, ticket)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *html5Proxy) touch() {
	p.mu.Lock()
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *html5Proxy) idleExpired() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.conns) > 0 {
		return false
	}
	return time.Since(p.last) > p.idle
}

func (p *html5Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
		dest := "/irc.html"
		if ticket := r.URL.Query().Get(iloTicketParam); ticket != "" {
			dest = "/irc.html?" + iloTicketParam + "=" + url.QueryEscape(ticket)
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}
	p.proxy.ServeHTTP(w, r)
}

func (p *html5Proxy) allow(r *http.Request) bool {
	if c, err := r.Cookie(iloGateCookie); err == nil && c.Value == p.gate {
		return true
	}
	ticket := r.URL.Query().Get(iloTicketParam)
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

func (p *html5Proxy) rewrite(pr *httputil.ProxyRequest) {
	frontHost := pr.In.Host
	pr.Out.URL.Scheme = "https"
	pr.Out.URL.Host = bmcURLHost(p.bmcHost)
	q := pr.Out.URL.Query()
	q.Del(iloTicketParam)
	pr.Out.URL.RawQuery = q.Encode()
	pr.Out.Host = bmcURLHost(p.bmcHost)
	pr.Out.Header.Del("Cookie")
	pr.Out.Header.Set("Cookie", iloSessionCookie+"="+p.sessionKey)
	pr.Out.Header.Set("Origin", "https://"+bmcURLHost(p.bmcHost))
	pr.Out = pr.Out.WithContext(context.WithValue(pr.Out.Context(), iloFrontHostKey{}, frontHost))
}

func (p *html5Proxy) modifyResponse(resp *http.Response) error {
	rewriteSetCookies(resp.Header)
	resp.Header.Add("Set-Cookie", p.sessionCookie().String())
	resp.Header.Add("Set-Cookie", p.langCookie().String())
	resp.Header.Add("Set-Cookie", p.gateCookie().String())
	resp.Header.Set("Cache-Control", "no-store")
	resp.Header.Del("Content-Security-Policy")
	resp.Header.Del("X-Frame-Options")
	frontHost, _ := resp.Request.Context().Value(iloFrontHostKey{}).(string)
	rewriteLocation(resp, bmcURLHost(p.bmcHost), frontHost)
	return nil
}

func (p *html5Proxy) serveWS(w http.ResponseWriter, r *http.Request) {
	header := http.Header{}
	header.Set("Cookie", iloSessionCookie+"="+p.sessionKey)
	header.Set("Origin", "https://"+bmcURLHost(p.bmcHost))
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
		log.Errorf("ilo html5 websocket bmc=%s: %v", p.bmcHost, err)
		http.Error(w, "bmc websocket failed", status)
		return
	}
	front, err := p.upgrader.Upgrade(w, r, p.cookieHeader())
	if err != nil {
		back.Close()
		log.Errorf("ilo html5 websocket upgrade bmc=%s: %v", p.bmcHost, err)
		return
	}
	pair := &iloWSPair{front: front, back: back}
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

func (p *html5Proxy) wsURL(r *http.Request) string {
	u := url.URL{
		Scheme:   "wss",
		Host:     bmcURLHost(p.bmcHost),
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}
	q := u.Query()
	q.Del(iloTicketParam)
	u.RawQuery = q.Encode()
	return u.String()
}

func (p *html5Proxy) track(pair *iloWSPair) {
	p.mu.Lock()
	p.conns = append(p.conns, pair)
	p.last = time.Now()
	p.mu.Unlock()
}

func (p *html5Proxy) untrack(pair *iloWSPair) {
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

func (p *html5Proxy) writeCookies(w http.ResponseWriter) {
	http.SetCookie(w, p.sessionCookie())
	http.SetCookie(w, p.langCookie())
	http.SetCookie(w, p.gateCookie())
}

func (p *html5Proxy) cookieHeader() http.Header {
	h := http.Header{}
	h.Add("Set-Cookie", p.sessionCookie().String())
	h.Add("Set-Cookie", p.langCookie().String())
	h.Add("Set-Cookie", p.gateCookie().String())
	return h
}

func (p *html5Proxy) sessionCookie() *http.Cookie {
	return &http.Cookie{Name: iloSessionCookie, Value: p.sessionKey, Path: "/", Secure: true}
}

func (p *html5Proxy) langCookie() *http.Cookie {
	return &http.Cookie{Name: iloLangCookie, Value: "en", Path: "/", Secure: true}
}

func (p *html5Proxy) gateCookie() *http.Cookie {
	return &http.Cookie{Name: iloGateCookie, Value: p.gate, Path: "/", Secure: true, HttpOnly: true}
}

func (p *html5Proxy) sessionAlive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bmcOrigin(p.bmcHost)+bmcLoginPath, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Cookie", iloSessionCookie+"="+p.sessionKey)
	req.Header.Set("Accept", "application/json")
	resp, err := p.bmcClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return strings.Contains(string(body), "session_key") || strings.Contains(string(body), "user_name")
}

func bmcLogin(ctx context.Context, host, username, password string) (string, error) {
	payload, err := json.Marshal(bmcLoginBody{Method: "login", UserLogin: username, Password: password})
	if err != nil {
		return "", errors.Wrap(err, "ilo login body")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, bmcOrigin(host)+bmcLoginPath, strings.NewReader(string(payload)))
	if err != nil {
		return "", errors.Wrap(err, "ilo login request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: bmcTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.Wrap(err, "ilo login")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", errors.Wrap(err, "ilo login body")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return "", httperrors.NewBadGatewayError("iLO login rejected")
		}
		return "", httperrors.NewBadGatewayError("iLO login status %d", resp.StatusCode)
	}
	return sessionFromLogin(resp, body)
}

func sessionFromLogin(resp *http.Response, body []byte) (string, error) {
	var parsed struct {
		SessionKey string `json:"session_key"`
	}
	if err := json.Unmarshal(body, &parsed); err == nil && parsed.SessionKey != "" {
		return parsed.SessionKey, nil
	}
	for _, c := range resp.Cookies() {
		if c.Name == iloSessionCookie && c.Value != "" {
			return c.Value, nil
		}
	}
	return "", httperrors.NewBadGatewayError("iLO login did not return a session")
}

func bmcLogout(ctx context.Context, host, sessionKey string, transport http.RoundTripper) {
	if sessionKey == "" {
		return
	}
	payload, err := json.Marshal(bmcLoginBody{Method: "logout", SessionKey: sessionKey})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, bmcOrigin(host)+bmcLoginPath, strings.NewReader(string(payload)))
	if err != nil {
		log.Warningf("ilo html5 logout bmc=%s: %v", host, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", iloSessionCookie+"="+sessionKey)
	client := &http.Client{Timeout: 5 * time.Second, Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		log.Warningf("ilo html5 logout bmc=%s: %v", host, err)
		return
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	log.Infof("ilo html5 logout bmc=%s status=%d", host, resp.StatusCode)
}

func bmcTransport() *http.Transport {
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

func bmcOrigin(host string) string {
	return "https://" + bmcURLHost(host)
}

func bmcURLHost(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return "[" + ip.String() + "]"
	}
	return host
}

func (pub html5Public) portRange() (int, int, error) {
	start, end := pub.PortStart, pub.PortEnd
	if start == 0 && end == 0 {
		start, end = DefaultHTML5ProxyPortStart, DefaultHTML5ProxyPortEnd
	}
	if start <= 0 || end <= 0 || start > end || end > 65535 {
		return 0, 0, httperrors.NewInputParameterError("invalid html5 proxy port range %d-%d", start, end)
	}
	return start, end, nil
}

func listenHost(publicHost string) string {
	if net.ParseIP(publicHost) == nil {
		return "0.0.0.0"
	}
	return publicHost
}

func listenHTML5(pub html5Public, tlsConfig *tls.Config) (net.Listener, int, error) {
	start, end, err := pub.portRange()
	if err != nil {
		return nil, 0, err
	}
	host := listenHost(pub.Host)
	var last error
	for port := start; port <= end; port++ {
		ln, err := tls.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)), tlsConfig)
		if err == nil {
			return ln, port, nil
		}
		last = err
	}
	if last == nil {
		last = errors.Error("no ports available")
	}
	return nil, 0, errors.Wrapf(last, "html5 proxy ports %d-%d exhausted", start, end)
}

func serverTLS(pub html5Public, host string) (*tls.Config, error) {
	var cert tls.Certificate
	var err error
	if pub.CertFile != "" || pub.KeyFile != "" {
		if pub.CertFile == "" || pub.KeyFile == "" {
			return nil, httperrors.NewInternalServerError("ilo html5 certificate and key must both be set")
		}
		cert, err = tls.LoadX509KeyPair(pub.CertFile, pub.KeyFile)
		if err != nil {
			return nil, errors.Wrap(err, "load ilo html5 certificate")
		}
	} else {
		cert, err = selfSignedCert(host)
		if err != nil {
			return nil, err
		}
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"http/1.1"},
	}, nil
}

func selfSignedCert(host string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, errors.Wrap(err, "ilo html5 key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, errors.Wrap(err, "ilo html5 serial")
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(7 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
	} else if host != "" {
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, errors.Wrap(err, "ilo html5 certificate")
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func randomToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func isWebsocket(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") &&
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

func rewriteSetCookies(h http.Header) {
	vals := h.Values("Set-Cookie")
	if len(vals) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, v := range vals {
		h.Add("Set-Cookie", stripCookieDomain(v))
	}
}

func stripCookieDomain(cookie string) string {
	parts := strings.Split(cookie, ";")
	kept := make([]string, 0, len(parts))
	for i, part := range parts {
		p := strings.TrimSpace(part)
		if i > 0 && strings.HasPrefix(strings.ToLower(p), "domain=") {
			continue
		}
		kept = append(kept, strings.TrimSpace(part))
	}
	return strings.Join(kept, "; ")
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
