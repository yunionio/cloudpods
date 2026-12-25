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
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestGetAdapterMatrix(t *testing.T) {
	cases := []struct {
		key         string
		apiMode     string
		passthru    bool
		subResource bool
	}{
		{api.ProviderKeyOpenAI, api.ProviderAPIModeOpenAI, true, true},
		{api.ProviderKeyAzure, api.ProviderAPIModeOpenAI, true, true},
		{api.ProviderKeyVLLM, api.ProviderAPIModeOpenAI, false, false},
		{api.ProviderKeyAnthropic, api.ProviderAPIModeOpenAI, false, false},
		{api.ProviderKeyGemini, api.ProviderAPIModeOpenAI, false, false},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeOpenAI, true, false},
		{api.ProviderKeyDeepseek, "", true, false},
		{api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic, true, false},
		{api.ProviderKeyMoonshot, api.ProviderAPIModeOpenAI, true, false},
		{api.ProviderKeyMoonshot, api.ProviderAPIModeAnthropic, true, false},
		{api.ProviderKeyZhipu, api.ProviderAPIModeOpenAI, true, true},
		{api.ProviderKeyZhipu, api.ProviderAPIModeAnthropic, true, true},
	}
	for _, c := range cases {
		ad, err := GetAdapter(c.key, c.apiMode)
		if err != nil {
			t.Fatalf("%s/%s: %v", c.key, c.apiMode, err)
		}
		if ad.ResponsesStreamPassthrough() != c.passthru {
			t.Fatalf("%s/%s passthrough = %v want %v", c.key, c.apiMode, ad.ResponsesStreamPassthrough(), c.passthru)
		}
		_, err = ad.BuildSubResourceRequest(&providerapi.ChatContext{
			BaseURL: "https://api.openai.com/v1",
			APIKey:  "k",
		}, "GET", "resp_1", "", nil)
		if c.subResource && err != nil {
			t.Fatalf("%s subresource: %v", c.key, err)
		}
		if !c.subResource {
			if !errors.Is(err, providerapi.ErrResponsesSubResourceNotSupported) {
				t.Fatalf("%s subresource err = %v", c.key, err)
			}
		}
	}
}

func TestDeepseekOpenAIModeUsesNativeResponsesEndpoint(t *testing.T) {
	ad, err := GetAdapter(api.ProviderKeyDeepseek, api.ProviderAPIModeOpenAI)
	if err != nil {
		t.Fatalf("GetAdapter() error = %v", err)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-chat"))
	body.Set("safety_check", jsonutils.Marshal(map[string]interface{}{"level": "high"}))
	body.Set("title", jsonutils.Marshal(map[string]interface{}{"enabled": true}))
	body.Set("input", jsonutils.NewArray(
		jsonutils.Marshal(map[string]interface{}{
			"role": "user",
			"content": []map[string]interface{}{
				{"type": "input_text", "text": "describe"},
				{"type": "input_image", "image_url": "https://example.com/a.png"},
				{"type": "input_image", "image_url": "data:image/png;base64,abc"},
				{"type": "input_image", "file_id": "file-api-123"},
			},
		}),
	))
	req, err := ad.BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   api.ProviderKeyDeepseek,
		BaseURL:       "https://api.deepseek.com",
		APIKey:        "ds-key",
		UpstreamModel: "deepseek-flash",
		APIMode:       api.ProviderAPIModeOpenAI,
	}, body, true)
	if err != nil {
		t.Fatalf("BuildUpstreamRequest() error = %v", err)
	}
	if req.URL != "https://api.deepseek.com/responses" {
		t.Fatalf("URL = %q", req.URL)
	}
	if req.Headers["Authorization"] != "Bearer ds-key" {
		t.Fatalf("Authorization = %q", req.Headers["Authorization"])
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatalf("invalid body: %v", err)
	}
	if wire["model"] != "deepseek-flash" {
		t.Fatalf("model = %#v", wire["model"])
	}
	if _, ok := wire["stream_options"]; ok {
		t.Fatalf("unexpected stream_options injection: %s", req.Body)
	}
	if _, ok := wire["safety_check"]; !ok {
		t.Fatalf("missing safety_check: %s", req.Body)
	}
	if _, ok := wire["title"]; !ok {
		t.Fatalf("missing title: %s", req.Body)
	}
	if !json.Valid(req.Body) || string(req.Body) == "" {
		t.Fatalf("invalid request body: %s", req.Body)
	}
	got := string(req.Body)
	for _, want := range []string{`"input_image"`, `"https://example.com/a.png"`, `"data:image/png;base64,abc"`, `"file-api-123"`} {
		if !strings.Contains(got, want) {
			t.Fatalf("image input %q not preserved: %s", want, got)
		}
	}
}

func TestDeepseekOpenAIModeResponsesBaseURLVariants(t *testing.T) {
	ad, err := GetAdapter(api.ProviderKeyDeepseek, api.ProviderAPIModeOpenAI)
	if err != nil {
		t.Fatalf("GetAdapter() error = %v", err)
	}
	cases := []struct {
		base string
		want string
	}{
		{"https://api.deepseek.com", "https://api.deepseek.com/responses"},
		{"https://api.deepseek.com/", "https://api.deepseek.com/responses"},
		{"https://api.deepseek.com/v1", "https://api.deepseek.com/v1/responses"},
		{"https://api.deepseek.com/responses", "https://api.deepseek.com/responses"},
		{"https://api.deepseek.com/v1/responses", "https://api.deepseek.com/v1/responses"},
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("m"))
	body.Set("input", jsonutils.NewString("hi"))
	for _, tc := range cases {
		req, err := ad.BuildUpstreamRequest(&providerapi.ChatContext{
			ProviderKey:   api.ProviderKeyDeepseek,
			BaseURL:       tc.base,
			APIKey:        "k",
			UpstreamModel: "deepseek-flash",
			APIMode:       api.ProviderAPIModeOpenAI,
		}, body, false)
		if err != nil {
			t.Fatalf("%s: %v", tc.base, err)
		}
		if req.URL != tc.want {
			t.Fatalf("base %q URL = %q, want %q", tc.base, req.URL, tc.want)
		}
	}
}

func TestDeepseekOpenAIModeSubResourceUnsupported(t *testing.T) {
	ad, err := GetAdapter(api.ProviderKeyDeepseek, api.ProviderAPIModeOpenAI)
	if err != nil {
		t.Fatalf("GetAdapter() error = %v", err)
	}
	_, err = ad.BuildSubResourceRequest(&providerapi.ChatContext{
		ProviderKey: api.ProviderKeyDeepseek,
		BaseURL:     "https://api.deepseek.com",
		APIKey:      "ds-key",
	}, "GET", "resp_1", "", nil)
	if !errors.Is(err, providerapi.ErrResponsesSubResourceNotSupported) {
		t.Fatalf("subresource err = %v", err)
	}
}

func TestDeepseekLegacyAnthropicModeUsesNativeResponsesEndpoint(t *testing.T) {
	ad, err := GetAdapter(api.ProviderKeyDeepseek, api.ProviderAPIModeAnthropic)
	if err != nil {
		t.Fatalf("GetAdapter() error = %v", err)
	}
	if !ad.ResponsesStreamPassthrough() {
		t.Fatal("deepseek responses should passthrough regardless of legacy api_mode")
	}
	if got := ForwardAdapterName(ad); got != "" {
		t.Fatalf("deepseek forward adapter = %q, want empty", got)
	}
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-v4-flash"))
	body.Set("input", jsonutils.NewString("hi"))
	req, err := ad.BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   api.ProviderKeyDeepseek,
		BaseURL:       "https://api.deepseek.com",
		APIKey:        "ds-key",
		UpstreamModel: "deepseek-v4-flash",
		APIMode:       api.ProviderAPIModeAnthropic,
	}, body, true)
	if err != nil {
		t.Fatalf("BuildUpstreamRequest() error = %v", err)
	}
	if req.URL != "https://api.deepseek.com/responses" {
		t.Fatalf("URL = %q", req.URL)
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatalf("invalid body: %v", err)
	}
	if wire["input"] != "hi" || wire["model"] != "deepseek-v4-flash" {
		t.Fatalf("unexpected wire body: %s", req.Body)
	}
}

func TestMoonshotNativeResponsesPassthrough(t *testing.T) {
	for _, mode := range []string{api.ProviderAPIModeOpenAI, api.ProviderAPIModeAnthropic} {
		ad, err := GetAdapter(api.ProviderKeyMoonshot, mode)
		if err != nil {
			t.Fatalf("GetAdapter(%s): %v", mode, err)
		}
		if !ad.ResponsesStreamPassthrough() {
			t.Fatalf("moonshot responses should passthrough for mode %s", mode)
		}
		if got := ForwardAdapterName(ad); got != "" {
			t.Fatalf("moonshot forward adapter = %q, want empty", got)
		}
		body := jsonutils.NewDict()
		body.Set("model", jsonutils.NewString("kimi-k2.5"))
		body.Set("input", jsonutils.NewString("hi"))
		req, err := ad.BuildUpstreamRequest(&providerapi.ChatContext{
			ProviderKey:   api.ProviderKeyMoonshot,
			BaseURL:       "https://api.moonshot.cn",
			APIKey:        "ms-key",
			UpstreamModel: "kimi-k2.5",
			APIMode:       mode,
		}, body, true)
		if err != nil {
			t.Fatalf("BuildUpstreamRequest: %v", err)
		}
		if req.URL != "https://api.moonshot.cn/v1/responses" {
			t.Fatalf("URL = %q", req.URL)
		}
		if req.Headers["Authorization"] != "Bearer ms-key" {
			t.Fatalf("Authorization = %q", req.Headers["Authorization"])
		}
		_, err = ad.BuildSubResourceRequest(&providerapi.ChatContext{
			ProviderKey: api.ProviderKeyMoonshot,
			BaseURL:     "https://api.moonshot.cn",
			APIKey:      "ms-key",
		}, "GET", "resp_1", "", nil)
		if !errors.Is(err, providerapi.ErrResponsesSubResourceNotSupported) {
			t.Fatalf("moonshot subresource err = %v", err)
		}
	}
}

func TestZhipuNativeResponsesPassthrough(t *testing.T) {
	for _, mode := range []string{api.ProviderAPIModeOpenAI, api.ProviderAPIModeAnthropic} {
		ad, err := GetAdapter(api.ProviderKeyZhipu, mode)
		if err != nil {
			t.Fatalf("GetAdapter(%s): %v", mode, err)
		}
		if !ad.ResponsesStreamPassthrough() {
			t.Fatalf("zhipu responses should passthrough for mode %s", mode)
		}
		if got := ForwardAdapterName(ad); got != "" {
			t.Fatalf("zhipu forward adapter = %q, want empty", got)
		}
		body := jsonutils.NewDict()
		body.Set("model", jsonutils.NewString("glm-5.2"))
		body.Set("input", jsonutils.NewString("hi"))
		req, err := ad.BuildUpstreamRequest(&providerapi.ChatContext{
			ProviderKey:   api.ProviderKeyZhipu,
			BaseURL:       "https://open.bigmodel.cn/api/paas/v4",
			APIKey:        "zp-key",
			UpstreamModel: "glm-5.2",
			APIMode:       mode,
		}, body, true)
		if err != nil {
			t.Fatalf("BuildUpstreamRequest: %v", err)
		}
		if req.URL != "https://open.bigmodel.cn/api/v1/responses" {
			t.Fatalf("URL = %q", req.URL)
		}
		subReq, err := ad.BuildSubResourceRequest(&providerapi.ChatContext{
			ProviderKey: api.ProviderKeyZhipu,
			BaseURL:     "https://open.bigmodel.cn/api/paas/v4",
			APIKey:      "zp-key",
		}, "GET", "resp_1", "", nil)
		if err != nil {
			t.Fatalf("zhipu subresource: %v", err)
		}
		if subReq.URL != "https://open.bigmodel.cn/api/v1/responses/resp_1" {
			t.Fatalf("subresource URL = %q", subReq.URL)
		}
	}
}

func TestCustomProtocolResponsesAdapters(t *testing.T) {
	geminiAdapter, err := GetAdapter(api.ProviderKeyCustom, api.ProviderAPIModeGemini)
	if err != nil {
		t.Fatalf("custom gemini adapter: %v", err)
	}
	if got := ForwardAdapterName(geminiAdapter); got != "responses_to_gemini" {
		t.Fatalf("custom gemini forward adapter = %q", got)
	}
	anthropicAdapter, err := GetAdapter(api.ProviderKeyCustom, api.ProviderAPIModeAnthropic)
	if err != nil {
		t.Fatalf("custom anthropic adapter: %v", err)
	}
	if got := ForwardAdapterName(anthropicAdapter); got != "responses_to_anthropic" {
		t.Fatalf("custom anthropic forward adapter = %q", got)
	}
	openaiAdapter, err := GetAdapter(api.ProviderKeyCustom, api.ProviderAPIModeOpenAI)
	if err != nil {
		t.Fatalf("custom openai adapter: %v", err)
	}
	if got := ForwardAdapterName(openaiAdapter); got != "responses_to_chat" {
		t.Fatalf("custom openai forward adapter = %q", got)
	}
}

func TestForwardAdapterName(t *testing.T) {
	cases := []struct {
		key  string
		mode string
		want string
	}{
		{api.ProviderKeyAnthropic, "", "responses_to_anthropic"},
		{api.ProviderKeyCustom, api.ProviderAPIModeAnthropic, "responses_to_anthropic"},
		{api.ProviderKeyVLLM, "", "responses_to_chat"},
		{api.ProviderKeyGemini, "", "responses_to_gemini"},
		{api.ProviderKeyOpenAI, "", ""},
	}
	for _, tc := range cases {
		ad, err := GetAdapter(tc.key, tc.mode)
		if err != nil {
			t.Fatalf("%s/%s: %v", tc.key, tc.mode, err)
		}
		if got := ForwardAdapterName(ad); got != tc.want {
			t.Fatalf("%s/%s forward adapter = %q, want %q", tc.key, tc.mode, got, tc.want)
		}
	}
}

func TestIsNativeResponsesProvider(t *testing.T) {
	isNative := func(providerKey string) bool {
		return spec.Get(providerKey).ResponsesAdapterMode(api.ProviderAPIModeOpenAI) == spec.ResponsesAdapterPassthrough
	}
	if !isNative(api.ProviderKeyOpenAI) {
		t.Fatal("openai should be native")
	}
	if !isNative(api.ProviderKeyDeepseek) {
		t.Fatal("deepseek should be native")
	}
	if !isNative(api.ProviderKeyMoonshot) {
		t.Fatal("moonshot should be native")
	}
	if !isNative(api.ProviderKeyZhipu) {
		t.Fatal("zhipu should be native")
	}
	if isNative(api.ProviderKeyVLLM) {
		t.Fatal("vllm should not be native")
	}
}
