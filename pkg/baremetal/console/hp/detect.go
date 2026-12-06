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
	"io"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
)

const (
	jnlpTemplatePath = "/html/jnlp_template.html"
	ircPath          = "/irc.html"
)

func detectBMCConsoles(ctx context.Context, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, error) {
	out := api.BMCConsoleSupport{}
	if input == nil || input.Host == "" {
		return out, errors.Errorf("bmc host is empty")
	}
	sessionKey, err := bmcLogin(ctx, input.Host, input.Username, input.Password)
	if err != nil {
		return out, err
	}
	defer bmcLogout(context.Background(), input.Host, sessionKey, bmcTransport())

	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: bmcTransport(),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	jnlpBody, jnlpStatus, err := sessionGet(ctx, client, input.Host, sessionKey, jnlpTemplatePath)
	if err != nil {
		log.Infof("detect-bmc-consoles ilo jnlp host=%s: %v", input.Host, err)
	} else {
		out.Jnlp = jnlpStatus >= 200 && jnlpStatus < 400 && (api.LooksLikeJNLP(jnlpBody) || strings.Contains(strings.ToLower(string(jnlpBody)), "jnlp"))
	}

	ircBody, ircStatus, err := sessionGet(ctx, client, input.Host, sessionKey, ircPath)
	if err != nil {
		log.Infof("detect-bmc-consoles ilo h5 host=%s: %v", input.Host, err)
	} else {
		out.H5 = ircStatus >= 200 && ircStatus < 400 && looksLikeHTML5Page(ircBody)
	}
	log.Infof("detect-bmc-consoles ilo host=%s jnlp=%v h5=%v", input.Host, out.Jnlp, out.H5)
	return out, nil
}

func sessionGet(ctx context.Context, client *http.Client, host, sessionKey, path string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, bmcOrigin(host)+path, nil)
	if err != nil {
		return nil, 0, errors.Wrap(err, path)
	}
	req.Header.Set("Cookie", iloSessionCookie+"="+sessionKey)
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, errors.Wrap(err, path)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, errors.Wrap(err, path+" body")
	}
	return body, resp.StatusCode, nil
}

func looksLikeHTML5Page(body []byte) bool {
	text := strings.ToLower(string(body))
	if !strings.Contains(text, "<html") && !strings.Contains(text, "<!doctype html") && !strings.Contains(text, "<script") {
		return false
	}
	for _, marker := range []string{
		"starthtml5irc",
		"js/socket.js",
		"/wss/ircport",
		"irc-canvas",
		"html5 irc",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
