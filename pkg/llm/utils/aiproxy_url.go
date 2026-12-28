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

package utils

import (
	"net/url"
	"strings"

	"yunion.io/x/pkg/errors"
)

// ParseLLMURL parses an OpenAI-compatible llm_url and rejects unsafe forms.
func ParseLLMURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.Errorf("invalid llm_url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.Wrap(err, "invalid llm_url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.Errorf("invalid llm_url")
	}
	if u.Host == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, errors.Errorf("invalid llm_url")
	}
	if u.Hostname() == "" {
		return nil, errors.Errorf("invalid llm_url")
	}
	return u, nil
}

// LLMURLOrigin returns scheme://host:port for origin comparison.
func LLMURLOrigin(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme + "://" + host + ":" + port
}

func llmURLOriginOf(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.Errorf("invalid llm_url")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := ParseLLMURL(raw)
	if err != nil {
		return "", err
	}
	return LLMURLOrigin(u), nil
}

// LLMURLMatchesAllowedOrigins reports whether raw has the same origin as one of allowed.
func LLMURLMatchesAllowedOrigins(raw string, allowed []string) bool {
	got, err := llmURLOriginOf(raw)
	if err != nil || got == "" {
		return false
	}
	for _, candidate := range allowed {
		want, err := llmURLOriginOf(candidate)
		if err != nil || want == "" {
			continue
		}
		if got == want {
			return true
		}
	}
	return false
}

// ValidateLLMURLAgainstGateway requires llm_url to target the platform AI gateway.
func ValidateLLMURLAgainstGateway(raw string, allowed []string) error {
	if _, err := ParseLLMURL(raw); err != nil {
		return err
	}
	if len(allowed) == 0 {
		return errors.Errorf("cannot resolve AI gateway address")
	}
	if !LLMURLMatchesAllowedOrigins(raw, allowed) {
		return errors.Errorf("llm_url must be the platform AI gateway address")
	}
	return nil
}
