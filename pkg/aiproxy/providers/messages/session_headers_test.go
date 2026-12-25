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

package messages

import (
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestOpencodeGoMessagesPassthroughSessionHeaders(t *testing.T) {
	adapter, err := GetAdapter(api.ProviderKeyOpencodeGo, api.ProviderAPIModeAnthropic)
	if err != nil {
		t.Fatalf("GetAdapter: %v", err)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("claude-haiku-5-5"))
	body.Set("messages", jsonutils.NewArray(jsonutils.NewDict()))
	req, err := adapter.BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   api.ProviderKeyOpencodeGo,
		BaseURL:       "https://opencode.ai/inference/go/anthropic",
		APIKey:        "secret",
		UpstreamModel: "claude-haiku-5-5",
		APIMode:       api.ProviderAPIModeAnthropic,
		SessionID:     "session-messages",
	}, body, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if req.Headers["x-opencode-session"] != "session-messages" {
		t.Fatalf("session header = %#v", req.Headers)
	}
	if req.Headers["User-Agent"] == "" || req.Headers["User-Agent"] == "Go-http-client/1.1" {
		t.Fatalf("user agent = %q", req.Headers["User-Agent"])
	}
	if req.Headers["Authorization"] != "Bearer secret" {
		t.Fatalf("authorization header = %#v", req.Headers)
	}
	if req.Headers["anthropic-version"] == "" {
		t.Fatalf("anthropic version header missing: %#v", req.Headers)
	}
}
