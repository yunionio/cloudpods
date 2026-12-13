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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"math/big"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	DefaultPortStart = 37000
	DefaultPortEnd   = 37999
)

type Public struct {
	Host      string
	CertFile  string
	KeyFile   string
	PortStart int
	PortEnd   int
}

var (
	publicMu  sync.Mutex
	publicCfg Public
)

func SetPublic(host, certFile, keyFile string, portStart, portEnd int) {
	publicMu.Lock()
	publicCfg = Public{
		Host:      host,
		CertFile:  certFile,
		KeyFile:   keyFile,
		PortStart: portStart,
		PortEnd:   portEnd,
	}
	publicMu.Unlock()
}

func Current() Public {
	publicMu.Lock()
	defer publicMu.Unlock()
	return publicCfg
}

func (pub Public) PortRange() (int, int, error) {
	start, end := pub.PortStart, pub.PortEnd
	if start == 0 && end == 0 {
		start, end = DefaultPortStart, DefaultPortEnd
	}
	if start <= 0 || end <= 0 || start > end || end > 65535 {
		return 0, 0, httperrors.NewInputParameterError("invalid html5 proxy port range %d-%d", start, end)
	}
	return start, end, nil
}

func ListenHost(publicHost string) string {
	if net.ParseIP(publicHost) == nil {
		return "0.0.0.0"
	}
	return publicHost
}

func ListenTLS(pub Public, tlsConfig *tls.Config) (net.Listener, int, error) {
	start, end, err := pub.PortRange()
	if err != nil {
		return nil, 0, err
	}
	host := ListenHost(pub.Host)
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

func ServerTLS(pub Public, host string) (*tls.Config, error) {
	var cert tls.Certificate
	var err error
	if pub.CertFile != "" || pub.KeyFile != "" {
		if pub.CertFile == "" || pub.KeyFile == "" {
			return nil, httperrors.NewInternalServerError("html5 certificate and key must both be set")
		}
		cert, err = tls.LoadX509KeyPair(pub.CertFile, pub.KeyFile)
		if err != nil {
			return nil, errors.Wrap(err, "load html5 certificate")
		}
	} else {
		cert, err = SelfSignedCert(host)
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

func SelfSignedCert(host string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, errors.Wrap(err, "html5 key")
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, errors.Wrap(err, "html5 serial")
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
		return tls.Certificate{}, errors.Wrap(err, "html5 certificate")
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func RandomToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func BMCURLHost(host string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return "[" + ip.String() + "]"
	}
	return host
}

func StripCookieDomain(cookie string) string {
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

func RewriteSetCookies(h http.Header) {
	vals := h.Values("Set-Cookie")
	if len(vals) == 0 {
		return
	}
	h.Del("Set-Cookie")
	for _, v := range vals {
		h.Add("Set-Cookie", StripCookieDomain(v))
	}
}

func FormatCookieHeader(cookies map[string]string) string {
	if len(cookies) == 0 {
		return ""
	}
	names := make([]string, 0, len(cookies))
	for name, val := range cookies {
		if name == "" || val == "" {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+cookies[name])
	}
	return strings.Join(parts, "; ")
}
