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

package deepseek

import (
	"encoding/json"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

func TestPatchBackfillReasoningContent(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-chat"))

	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", jsonutils.NewString("hi"))

	asstOK := jsonutils.NewDict()
	asstOK.Set("role", jsonutils.NewString("assistant"))
	asstOK.Set("content", jsonutils.JSONNull)
	asstOK.Set("reasoning_content", jsonutils.NewString("think"))
	toolCall := jsonutils.NewDict()
	toolCall.Set("id", jsonutils.NewString("call_1"))
	toolCall.Set("type", jsonutils.NewString("function"))
	fn := jsonutils.NewDict()
	fn.Set("name", jsonutils.NewString("bash"))
	fn.Set("arguments", jsonutils.NewString(`{"command":"ls"}`))
	toolCall.Set("function", fn)
	asstOK.Set("tool_calls", jsonutils.NewArray(toolCall))

	tool := jsonutils.NewDict()
	tool.Set("role", jsonutils.NewString("tool"))
	tool.Set("tool_call_id", jsonutils.NewString("call_1"))
	tool.Set("content", jsonutils.NewString("ok"))

	asstMissing := jsonutils.NewDict()
	asstMissing.Set("role", jsonutils.NewString("assistant"))
	asstMissing.Set("content", jsonutils.JSONNull)
	toolCall2 := jsonutils.NewDict()
	toolCall2.Set("id", jsonutils.NewString("call_2"))
	toolCall2.Set("type", jsonutils.NewString("function"))
	fn2 := jsonutils.NewDict()
	fn2.Set("name", jsonutils.NewString("bash"))
	fn2.Set("arguments", jsonutils.NewString(`{"command":"pwd"}`))
	toolCall2.Set("function", fn2)
	asstMissing.Set("tool_calls", jsonutils.NewArray(toolCall2))

	body.Set("messages", jsonutils.NewArray(user, asstOK, tool, asstMissing))

	p := New()
	req, err := p.BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   "deepseek",
		BaseURL:       "https://api.deepseek.com",
		APIKey:        "sk-test",
		UpstreamModel: "deepseek-chat",
	}, body, true)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []map[string]interface{} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire.Messages) != 4 {
		t.Fatalf("messages=%d", len(wire.Messages))
	}
	last := wire.Messages[3]
	rc, ok := last["reasoning_content"].(string)
	if !ok {
		t.Fatalf("expected reasoning_content on last assistant, got %#v", last)
	}
	if rc != "" {
		t.Fatalf("expected empty backfill, got %q", rc)
	}
	if wire.Messages[1]["reasoning_content"] != "think" {
		t.Fatalf("existing reasoning_content mutated: %#v", wire.Messages[1])
	}
}

func TestChatVisionContentPreserved(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("model", jsonutils.NewString("deepseek-flash"))
	content := jsonutils.NewArray(
		jsonutils.Marshal(map[string]interface{}{
			"type": "text",
			"text": "describe this image",
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url":    "https://example.com/a.png",
				"detail": "low",
			},
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type": "image_url",
			"image_url": map[string]interface{}{
				"url": "data:image/png;base64,abc123",
			},
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type":    "file",
			"file_id": "file-api-123",
		}),
		jsonutils.Marshal(map[string]interface{}{
			"type":      "file",
			"file_data": "data:image/jpeg;base64,xyz",
			"filename":  "x.jpg",
		}),
	)
	user := jsonutils.NewDict()
	user.Set("role", jsonutils.NewString("user"))
	user.Set("content", content)
	body.Set("messages", jsonutils.NewArray(user))

	req, err := New().BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   "deepseek",
		BaseURL:       "https://api.deepseek.com",
		APIKey:        "sk-test",
		UpstreamModel: "deepseek-flash",
	}, body, false)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://api.deepseek.com/v1/chat/completions" {
		t.Fatalf("url = %q", req.URL)
	}
	got := string(req.Body)
	for _, want := range []string{
		`"image_url"`,
		`"https://example.com/a.png"`,
		`"data:image/png;base64,abc123"`,
		`"file_id":"file-api-123"`,
		`"file_data":"data:image/jpeg;base64,xyz"`,
		`"filename":"x.jpg"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("vision content %s not preserved: %s", want, got)
		}
	}
}

func TestPatchBackfillReasoningContentNoOpWithoutThinkingHistory(t *testing.T) {
	body := jsonutils.NewDict()
	asst := jsonutils.NewDict()
	asst.Set("role", jsonutils.NewString("assistant"))
	asst.Set("content", jsonutils.NewString("hi"))
	body.Set("messages", jsonutils.NewArray(asst))

	p := New()
	req, err := p.BuildUpstreamRequest(&providerapi.ChatContext{
		ProviderKey:   "deepseek",
		BaseURL:       "https://api.deepseek.com",
		APIKey:        "sk-test",
		UpstreamModel: "deepseek-chat",
	}, body, false)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []map[string]interface{} `json:"messages"`
	}
	if err := json.Unmarshal(req.Body, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire.Messages[0]["reasoning_content"]; ok {
		t.Fatalf("should not inject reasoning_content without thinking history: %#v", wire.Messages[0])
	}
}
