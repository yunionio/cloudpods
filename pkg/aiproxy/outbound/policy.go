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

package outbound

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
)

// ValidateURL enforces scheme, userinfo and address policy for an outbound URL.
func ValidateURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("invalid URL: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("must use http or https scheme")
	}
	if u.User != nil {
		return fmt.Errorf("must not include userinfo")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return fmt.Errorf("must include a host")
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return fmt.Errorf("must not target loopback host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if err := ValidateIP(ip); err != nil {
			return err
		}
	}
	return nil
}

// ValidateIP rejects loopback, link-local, metadata, unspecified and multicast IPs.
func ValidateIP(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("empty IP")
	}
	if ip.IsLoopback() {
		return fmt.Errorf("must not target loopback address")
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return fmt.Errorf("must not target link-local/metadata address")
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return fmt.Errorf("must not target unspecified/multicast address")
	}
	if s := ip.String(); s == "169.254.169.254" || s == "fd00:ec2::254" {
		return fmt.Errorf("must not target cloud metadata address")
	}
	return nil
}

// ControlConn validates the resolved peer IP right before connect.
func ControlConn(network, address string, c syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid dial address: %v", err)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("invalid resolved IP %q", host)
	}
	return ValidateIP(ip)
}

// CheckRedirect disables automatic redirect following for outbound provider calls.
func CheckRedirect(req *http.Request, via []*http.Request) error {
	return http.ErrUseLastResponse
}
