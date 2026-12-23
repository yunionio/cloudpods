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
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/requestmeta"
)

func TestWrapAIHandlerStoresSessionIDFromHeaders(t *testing.T) {
	gotSession := ""
	gotRequestID := ""
	h := wrapAIHandler(func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		gotSession = requestmeta.SessionIDFromContext(ctx)
		gotRequestID = aiRequestIDFromContext(ctx)
	})
	req := httptest.NewRequest(http.MethodPost, "/ai/openai/v1/chat/completions", nil)
	req.Header.Set("x-claude-code-session-id", "claude-session-1")
	rr := httptest.NewRecorder()
	h(context.Background(), rr, req)
	if gotSession != "claude-session-1" {
		t.Fatalf("context session id = %q", gotSession)
	}
	if gotRequestID == "" {
		t.Fatal("request id should be set in context")
	}
	if rr.Header().Get("X-Ai-Request-Id") == "" {
		t.Fatal("X-Ai-Request-Id response header should be set")
	}
}
