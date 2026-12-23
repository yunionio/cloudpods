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

package handlers

import (
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/models"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestBuildProviderUpstreamOpencodeGoSessionHeaders(t *testing.T) {
	up := &models.ChatUpstream{
		ProviderKey:   api.ProviderKeyOpencodeGo,
		BaseURL:       "https://opencode.ai/inference/go/openai",
		APIKey:        "secret",
		UpstreamModel: "glm-5.3",
		APIMode:       api.ProviderAPIModeOpenAI,
		SessionID:     "session-handler",
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("glm-5.3"))
	body.Set("messages", jsonutils.NewArray(jsonutils.NewDict()))
	req, err := buildProviderUpstream(up, body, false)
	if err != nil {
		t.Fatalf("buildProviderUpstream: %v", err)
	}
	if req.Headers["x-opencode-session"] != "session-handler" {
		t.Fatalf("upstream headers = %#v", req.Headers)
	}
	if req.Headers["User-Agent"] == "" || req.Headers["User-Agent"] == "Go-http-client/1.1" {
		t.Fatalf("upstream user agent = %q", req.Headers["User-Agent"])
	}
}
