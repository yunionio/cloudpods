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
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestRewriteKVMJNLP(t *testing.T) {
	in := []byte(`<jnlp spec="1.0+" codebase="https://192.168.1.74">` +
		`<param name="verifyValue" value="996000952"/>` +
		`<param name="port" value="2198"/>` +
		`<param name="IPA" value="192.168.1.74"/>` +
		`<param value="10.0.0.2" name="IPB"/>` +
		`</jnlp>`)
	out := string(rewriteKVMJNLP(in, "console.example", 37001))
	for _, want := range []string{
		`codebase="https://console.example:37001"`,
		`name="port" value="37001"`,
		`name="IPA" value="console.example"`,
		`value="console.example" name="IPB"`,
		`value="996000952"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in %s", want, out)
		}
	}
	if strings.Contains(out, "2198") || strings.Contains(out, "192.168.1.74") {
		t.Fatalf("bmc address left in %s", out)
	}
}

func TestKVMWebSocketPort(t *testing.T) {
	p := &proxy{host: "10.1.1.1", scheme: "https", kvmPort: 2198}
	video := p.wsURL(&http.Request{URL: &url.URL{Path: "/websocket"}})
	if video != "wss://10.1.1.1:2198/websocket" {
		t.Fatalf("video=%s", video)
	}
	other := p.wsURL(&http.Request{URL: &url.URL{Path: "/api/ws"}})
	if other != "wss://10.1.1.1/api/ws" {
		t.Fatalf("other=%s", other)
	}
}
