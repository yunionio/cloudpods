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

package providers

import (
	"testing"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestApplyHTTPRequestHeadersOpencodeGo(t *testing.T) {
	req := &HTTPRequest{Headers: map[string]string{"Authorization": "Bearer secret"}}
	ApplyHTTPRequestHeaders(api.ProviderKeyOpencodeGo, &ChatContext{SessionID: "session-abc"}, req)
	if req.Headers["x-opencode-session"] != "session-abc" {
		t.Fatalf("session header = %#v", req.Headers)
	}
	if req.Headers["User-Agent"] == "" || req.Headers["User-Agent"] == "Go-http-client/1.1" {
		t.Fatalf("user agent = %q", req.Headers["User-Agent"])
	}
	if req.Headers["Authorization"] != "Bearer secret" {
		t.Fatalf("existing headers changed: %#v", req.Headers)
	}

	// Existing headers win over provider defaults.
	req = &HTTPRequest{Headers: map[string]string{"User-Agent": "custom-agent/2.0"}}
	ApplyHTTPRequestHeaders(api.ProviderKeyOpencodeGo, &ChatContext{SessionID: "session-abc"}, req)
	if req.Headers["User-Agent"] != "custom-agent/2.0" {
		t.Fatalf("existing user agent overwritten: %#v", req.Headers)
	}

	req = &HTTPRequest{Headers: map[string]string{}}
	ApplyHTTPRequestHeaders(api.ProviderKeyOpenAI, &ChatContext{SessionID: "session-abc"}, req)
	if len(req.Headers) != 0 {
		t.Fatalf("openai should not receive extra headers: %#v", req.Headers)
	}
}

func TestChatProviderOpencodeGoAddsSessionHeaders(t *testing.T) {
	prov := ChatProviderForUpstream(api.ProviderKeyOpencodeGo, api.ProviderAPIModeOpenAI)
	ctx := ChatContextFromUpstream(api.ProviderKeyOpencodeGo, "https://opencode.ai/inference/go/openai", "secret", "deepseek-v4.1-flash", api.ProviderAPIModeOpenAI)
	ctx.SessionID = "session-chat"
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-v4.1-flash"))
	msg := jsonutils.NewDict()
	msg.Set("role", jsonutils.NewString("user"))
	msg.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(msg))
	req, err := prov.BuildUpstreamRequest(ctx, body, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if req.Headers["x-opencode-session"] != "session-chat" {
		t.Fatalf("headers = %#v", req.Headers)
	}
	if req.Headers["User-Agent"] == "" || req.Headers["User-Agent"] == "Go-http-client/1.1" {
		t.Fatalf("user agent = %q", req.Headers["User-Agent"])
	}
	if req.Headers["Authorization"] != "Bearer secret" {
		t.Fatalf("authorization header = %#v", req.Headers)
	}
}
