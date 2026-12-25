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
	"strings"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

// ApplyHTTPRequestHeaders merges provider-specific upstream request headers
// derived from request metadata (such as the conversation session id) into req.
// Headers already set by the provider adapter take precedence.
func ApplyHTTPRequestHeaders(providerKey string, ctx *ChatContext, req *HTTPRequest) {
	if req == nil {
		return
	}
	sessionID := ""
	if ctx != nil {
		sessionID = ctx.SessionID
	}
	extra := spec.Get(providerKey).UpstreamHeaders(sessionID)
	if len(extra) == 0 {
		return
	}
	if req.Headers == nil {
		req.Headers = map[string]string{}
	}
	for key, value := range extra {
		value = strings.TrimSpace(value)
		if value == "" || hasHeaderKey(req.Headers, key) {
			continue
		}
		req.Headers[key] = value
	}
}

func hasHeaderKey(headers map[string]string, key string) bool {
	for k := range headers {
		if strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}
