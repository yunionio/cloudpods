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

import "strings"

const defaultResponsesBaseURL = "https://api.deepseek.com"

// ResponsesURL builds the DeepSeek OpenAI Responses create endpoint from a base URL.
// DeepSeek's OpenAI-compatible base URL is https://api.deepseek.com (without /v1),
// so the endpoint is appended directly, matching the official OpenAI SDK base_url + /responses.
func ResponsesURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultResponsesBaseURL
	}
	if strings.HasSuffix(strings.ToLower(base), "/responses") {
		return base
	}
	return base + "/responses"
}
