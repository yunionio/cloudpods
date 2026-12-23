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

package responses

import (
	"net/url"
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestOpencodeGoResponsesPassthroughSessionHeaders(t *testing.T) {
	adapter, err := GetAdapter(api.ProviderKeyOpencodeGo, api.ProviderAPIModeOpenAI)
	if err != nil {
		t.Fatalf("GetAdapter: %v", err)
	}
	ctx := &providerapi.ChatContext{
		ProviderKey:   api.ProviderKeyOpencodeGo,
		BaseURL:       "https://opencode.ai/inference/go/openai",
		APIKey:        "secret",
		UpstreamModel: "deepseek-v4.1-flash",
		APIMode:       api.ProviderAPIModeOpenAI,
		SessionID:     "session-responses",
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-v4.1-flash"))
	body.Set("input", jsonutils.NewString("hi"))
	req, err := adapter.BuildUpstreamRequest(ctx, body, false)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if req.Headers["x-opencode-session"] != "session-responses" {
		t.Fatalf("session header = %#v", req.Headers)
	}
	if req.Headers["User-Agent"] == "" || req.Headers["User-Agent"] == "Go-http-client/1.1" {
		t.Fatalf("user agent = %q", req.Headers["User-Agent"])
	}
	subReq, err := adapter.BuildSubResourceRequest(ctx, "GET", "resp_1", "", url.Values{})
	if err != nil {
		t.Fatalf("build sub resource: %v", err)
	}
	if subReq.Headers["x-opencode-session"] != "session-responses" {
		t.Fatalf("subresource session header = %#v", subReq.Headers)
	}
}
