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
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
)

type sessionIDContextKey struct{}

// WithSessionID stores the normalized client conversation session id in ctx.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, sessionIDContextKey{}, strings.TrimSpace(sessionID))
}

// SessionIDFromContext returns the client conversation session id stored in ctx.
func SessionIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(sessionIDContextKey{}).(string)
	return strings.TrimSpace(v)
}

// sessionHeaderCandidates lists stable client conversation headers sent by
// OpenCode, Claude Code, Codex, pi and compatible coding agents.
var sessionHeaderCandidates = []string{
	"x-opencode-session",
	"x-opencode-session-id",
	"x-claude-code-session-id",
	"session-id",
	"session_id",
	"x-session-id",
	"x-session-affinity",
	"thread-id",
	"x-client-request-id",
}

// SessionIDFromHeaders extracts a stable client conversation session id.
func SessionIDFromHeaders(header http.Header) string {
	if header == nil {
		return ""
	}
	for _, name := range sessionHeaderCandidates {
		if v := strings.TrimSpace(header.Get(name)); v != "" {
			return v
		}
	}
	return ""
}

// SessionIDFromBody extracts an explicit conversation session id carried in
// request body fields used by common clients and gateways.
func SessionIDFromBody(body *jsonutils.JSONDict) string {
	if body == nil {
		return ""
	}
	for _, key := range []string{"prompt_cache_key", "session_id", "litellm_session_id"} {
		if v, err := body.GetString(key); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if v, err := body.GetString("conversation"); err == nil && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if conv, err := body.Get("conversation"); err == nil && conv != nil {
		if v, err := conv.GetString("id"); err == nil && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	if metadata, err := body.Get("metadata"); err == nil && metadata != nil {
		if uid, err := metadata.GetString("user_id"); err == nil {
			if sid := sessionIDFromUserID(uid); sid != "" {
				return sid
			}
		}
	}
	return ""
}

func sessionIDFromUserID(userID string) string {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return ""
	}
	if strings.HasPrefix(uid, "{") {
		if parsed, err := jsonutils.Parse([]byte(uid)); err == nil {
			if sid, err := parsed.GetString("session_id"); err == nil && strings.TrimSpace(sid) != "" {
				return strings.TrimSpace(sid)
			}
		}
	}
	// Legacy Claude Code metadata.user_id format:
	// user_<hash>_account_<id>_session_<uuid>
	if idx := strings.LastIndex(uid, "_session_"); idx >= 0 && idx+len("_session_") < len(uid) {
		return strings.TrimSpace(uid[idx+len("_session_"):])
	}
	return ""
}

// ResolveSessionID returns a stable conversation session id for request
// metadata/fallback. Prefers an inbound explicit session header/body value,
// then derives a deterministic id from the first user message and scope id.
func ResolveSessionID(ctx context.Context, scopeID string, body *jsonutils.JSONDict) string {
	if sid := SessionIDFromContext(ctx); sid != "" {
		return sid
	}
	if sid := SessionIDFromBody(body); sid != "" {
		return sid
	}
	seed := conversationSeed(body)
	if seed != "" {
		sum := sha256.Sum256([]byte(strings.TrimSpace(scopeID) + "\x00" + seed))
		return "aiproxy-" + hex.EncodeToString(sum[:16])
	}
	return randomSessionID()
}

func conversationSeed(body *jsonutils.JSONDict) string {
	if body == nil {
		return ""
	}
	if arr, err := body.GetArray("messages"); err == nil {
		for _, item := range arr {
			if item == nil {
				continue
			}
			role, _ := item.GetString("role")
			if !strings.EqualFold(strings.TrimSpace(role), "user") {
				continue
			}
			if content := jsonContentString(item, "content"); content != "" {
				return truncateSeed(content)
			}
		}
	}
	if v, err := body.GetString("input"); err == nil && strings.TrimSpace(v) != "" {
		return truncateSeed(strings.TrimSpace(v))
	}
	if arr, err := body.GetArray("input"); err == nil && len(arr) > 0 {
		for _, item := range arr {
			if item == nil {
				continue
			}
			if role, _ := item.GetString("role"); role != "" && !strings.EqualFold(strings.TrimSpace(role), "user") {
				continue
			}
			if content := jsonContentString(item, "content"); content != "" {
				return truncateSeed(content)
			}
		}
	}
	if v, err := body.GetString("prompt"); err == nil && strings.TrimSpace(v) != "" {
		return truncateSeed(strings.TrimSpace(v))
	}
	if contents, err := body.Get("contents"); err == nil && contents != nil {
		if s := strings.TrimSpace(contents.String()); s != "" && s != "null" {
			return truncateSeed(s)
		}
	}
	return ""
}

func jsonContentString(item jsonutils.JSONObject, key string) string {
	if item == nil {
		return ""
	}
	if v, err := item.GetString(key); err == nil && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if v, err := item.Get(key); err == nil && v != nil {
		if parsed, ok := v.(*jsonutils.JSONString); ok {
			return strings.TrimSpace(parsed.String())
		}
		if s := strings.TrimSpace(v.String()); s != "" && s != "null" && s != `""` {
			return s
		}
	}
	return ""
}

func truncateSeed(seed string) string {
	const maxSeedBytes = 4096
	if len(seed) > maxSeedBytes {
		return seed[:maxSeedBytes]
	}
	return seed
}

func randomSessionID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err == nil {
		return "aiproxy-" + hex.EncodeToString(buf[:])
	}
	return fmt.Sprintf("aiproxy-%x", time.Now().UnixNano())
}
