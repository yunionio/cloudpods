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

	"yunion.io/x/onecloud/pkg/aiproxy/requestmeta"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

type aiRequestIDContextKey struct{}

func aiRequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(aiRequestIDContextKey{}).(string); ok {
		return v
	}
	return ""
}

// wrapAIHandler assigns a server-generated request id, exposes it as
// X-Ai-Request-Id and stores it in the request context for logging/ledger
// without discarding cancellation/deadline values from the original context.
func wrapAIHandler(h func(context.Context, http.ResponseWriter, *http.Request)) func(context.Context, http.ResponseWriter, *http.Request) {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request) {
		rid := db.DefaultUUIDGenerator()
		ctx = context.WithValue(ctx, aiRequestIDContextKey{}, rid)
		ctx = requestmeta.WithSessionID(ctx, requestmeta.SessionIDFromHeaders(r.Header))
		w.Header().Set("X-Ai-Request-Id", rid)
		h(ctx, w, r)
	}
}
