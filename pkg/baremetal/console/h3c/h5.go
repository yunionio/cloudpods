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
	"fmt"
	"net/http"
	"net/url"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
	"yunion.io/x/onecloud/pkg/httperrors"
)

func runHTML5(ctx context.Context, input *api.ConsoleJNLPInput) (string, error) {
	const tag = "console-html5"
	log.Infof("%s start driver=h3c host=%s model=%q sn=%q username=%q", tag, input.Host, input.Model, input.SerialNumber, input.Username)
	var last error
	for _, scheme := range []string{"https", "http"} {
		base := fmt.Sprintf("%s://%s", scheme, input.Host)
		result, connected, err := h3cHTML5At(ctx, base, input)
		if !connected {
			log.Infof("%s driver=h3c host=%s scheme=%s unreachable err=%v", tag, input.Host, scheme, err)
			last = err
			continue
		}
		if err != nil {
			log.Infof("%s done driver=h3c host=%s scheme=%s result=error err=%s", tag, input.Host, scheme, err)
			return "", err
		}
		log.Infof("%s done driver=h3c host=%s scheme=%s result=ok url=%s", tag, input.Host, scheme, redactHTML5URL(result))
		return result, nil
	}
	if last == nil {
		last = errors.Error("bmc web console unreachable")
	}
	return "", errors.Wrap(last, "bmc web console unreachable")
}

func h3cHTML5At(ctx context.Context, base string, input *api.ConsoleJNLPInput) (string, bool, error) {
	const tag = "console-html5"
	client := bmchttp.NewClient()
	status, _, page, err := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, "/", nil, nil)
	if err != nil && status == 0 {
		return "", false, err
	}
	js, err := h3cLoadScript(ctx, client, tag, input.Host, input.Password, base, string(page))
	if err != nil {
		return "", true, err
	}
	if h3cG7Page(js) && !h3cLoginSupported(js) {
		return h3cG7HTML5At(ctx, client, tag, base, input)
	}
	if h3cLoginSupported(js) {
		url, err := openG5HTML5Proxy(ctx, base, input, js)
		return url, true, err
	}
	hdr := h3cG7Header(base)
	secStatus, _, _, _ := bmchttp.Exchange(ctx, client, tag, "h3c", input.Password, base, http.MethodGet, h3cG7SecurityService, hdr, nil)
	if secStatus == http.StatusOK {
		return h3cG7HTML5At(ctx, client, tag, base, input)
	}
	return "", true, httperrors.NewNotImplementedError("H3C HTML5 console is not implemented for this BMC UI")
}

func h3cG7HTML5At(ctx context.Context, client *http.Client, tag, base string, input *api.ConsoleJNLPInput) (string, bool, error) {
	token, _, connected, err := h3cG7Login(ctx, client, tag, base, input)
	if err != nil || token == "" {
		return "", connected, err
	}
	q := url.Values{}
	q.Set("garc", token)
	q.Set("v", "")
	q.Set("lang", "")
	q.Set("newLang", "")
	out := base + "/ikvm?" + q.Encode()
	log.Infof("%s driver=h3c host=%s g7 html5 url=/ikvm?garc=<redacted len=%d>", tag, input.Host, len(token))
	return out, true, nil
}

func redactHTML5URL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<unparseable>"
	}
	q := u.Query()
	if g := q.Get("garc"); g != "" {
		q.Set("garc", fmt.Sprintf("<redacted len=%d>", len(g)))
	}
	if t := q.Get(h3cTicketParam); t != "" {
		q.Set(h3cTicketParam, fmt.Sprintf("<redacted len=%d>", len(t)))
	}
	u.RawQuery = q.Encode()
	return u.String()
}
