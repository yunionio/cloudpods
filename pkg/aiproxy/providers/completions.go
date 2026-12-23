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
	"fmt"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

type sessionHeaderCompletionsProvider struct {
	CompletionsProvider
	providerKey string
}

func (p sessionHeaderCompletionsProvider) BuildCompletionsRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error) {
	req, err := p.CompletionsProvider.BuildCompletionsRequest(ctx, body, stream)
	if err == nil {
		ApplyHTTPRequestHeaders(p.providerKey, ctx, req)
	}
	return req, err
}

// GetCompletions returns the legacy completions adapter for providerKey.
func GetCompletions(providerKey string) (CompletionsProvider, error) {
	p := Get(providerKey)
	if cp, ok := p.(CompletionsProvider); ok {
		if spec.Get(providerKey).NeedsSessionID() {
			return sessionHeaderCompletionsProvider{CompletionsProvider: cp, providerKey: providerKey}, nil
		}
		return cp, nil
	}
	return nil, fmt.Errorf("provider %q does not support /v1/completions", providerKey)
}
