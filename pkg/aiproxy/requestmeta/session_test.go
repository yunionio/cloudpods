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

package requestmeta

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"
)

func TestSessionIDFromHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("X-OpenCode-Session", "oc-session")
	h.Set("X-Claude-Code-Session-Id", "cc-session")
	if got := SessionIDFromHeaders(h); got != "oc-session" {
		t.Fatalf("SessionIDFromHeaders() = %q", got)
	}
	h.Del("X-OpenCode-Session")
	if got := SessionIDFromHeaders(h); got != "cc-session" {
		t.Fatalf("SessionIDFromHeaders() fallback = %q", got)
	}
	h = http.Header{}
	h.Set("Session-Id", "codex-session")
	if got := SessionIDFromHeaders(h); got != "codex-session" {
		t.Fatalf("SessionIDFromHeaders(session-id) = %q", got)
	}
}

func TestResolveSessionIDPrefersExplicitValues(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("prompt_cache_key", jsonutils.NewString("body-session"))
	ctx := WithSessionID(context.Background(), "header-session")
	if got := ResolveSessionID(ctx, "vk-1", body); got != "header-session" {
		t.Fatalf("ResolveSessionID(header) = %q", got)
	}
	if got := ResolveSessionID(context.Background(), "vk-1", body); got != "body-session" {
		t.Fatalf("ResolveSessionID(body) = %q", got)
	}
}

func TestSessionIDFromBodyMetadataUserID(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("metadata", jsonutils.NewDict())
	meta := jsonutils.NewDict()
	meta.Set("user_id", jsonutils.NewString(`{"device_id":"d","session_id":"user-session"}`))
	body.Set("metadata", meta)
	if got := SessionIDFromBody(body); got != "user-session" {
		t.Fatalf("SessionIDFromBody(metadata) = %q", got)
	}
	meta.Set("user_id", jsonutils.NewString("user_abc_account_1_session_legacy-session"))
	if got := SessionIDFromBody(body); got != "legacy-session" {
		t.Fatalf("SessionIDFromBody(legacy) = %q", got)
	}
}

func TestResolveSessionIDStableFromFirstUserMessage(t *testing.T) {
	body1 := jsonutils.NewDict()
	body1.Set("messages", jsonutils.NewArray(
		message("system", "You are a coding agent."),
		message("user", "fix the build"),
	))
	body2 := jsonutils.NewDict()
	body2.Set("messages", jsonutils.NewArray(
		message("system", "You are a coding agent."),
		message("user", "fix the build"),
		message("assistant", "working on it"),
		message("user", "also update tests"),
	))
	id1 := ResolveSessionID(context.Background(), "vk-1", body1)
	id2 := ResolveSessionID(context.Background(), "vk-1", body2)
	if id1 == "" || !strings.HasPrefix(id1, "aiproxy-") {
		t.Fatalf("unexpected session id %q", id1)
	}
	if id1 != id2 {
		t.Fatalf("expected stable session id, got %q and %q", id1, id2)
	}
	idOtherScope := ResolveSessionID(context.Background(), "vk-2", body1)
	if idOtherScope == id1 {
		t.Fatalf("different scope should produce different session id: %q", id1)
	}
	body3 := jsonutils.NewDict()
	body3.Set("messages", jsonutils.NewArray(message("user", "different task")))
	if id3 := ResolveSessionID(context.Background(), "vk-1", body3); id3 == id1 {
		t.Fatalf("different conversation should produce different session id: %q", id1)
	}
}

func TestResolveSessionIDResponsesInputAndFallback(t *testing.T) {
	body := jsonutils.NewDict()
	body.Set("input", jsonutils.NewString("fix the bug"))
	if id := ResolveSessionID(context.Background(), "vk-1", body); !strings.HasPrefix(id, "aiproxy-") {
		t.Fatalf("unexpected responses session id %q", id)
	}
	empty := jsonutils.NewDict()
	empty.Set("model", jsonutils.NewString("m"))
	id1 := ResolveSessionID(context.Background(), "vk-1", empty)
	id2 := ResolveSessionID(context.Background(), "vk-1", empty)
	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("expected random non-empty fallback ids, got %q and %q", id1, id2)
	}
}

func message(role, content string) *jsonutils.JSONDict {
	m := jsonutils.NewDict()
	m.Set("role", jsonutils.NewString(role))
	m.Set("content", jsonutils.NewString(content))
	return m
}
