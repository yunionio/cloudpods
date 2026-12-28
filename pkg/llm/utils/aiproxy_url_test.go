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

package utils

import "testing"

func TestValidateLLMURLAgainstGateway(t *testing.T) {
	allowed := []string{
		"https://gateway.example.com:30888",
		"http://aiproxy:30800/v1",
		"aiproxy.internal:30800",
	}

	for _, raw := range []string{
		"https://gateway.example.com:30888",
		"https://gateway.example.com:30888/v1",
		"https://GATEWAY.example.com:30888/",
		"http://aiproxy:30800",
		"http://aiproxy.internal:30800/openai",
	} {
		if err := ValidateLLMURLAgainstGateway(raw, allowed); err != nil {
			t.Fatalf("expected %q to match gateway: %v", raw, err)
		}
	}

	for _, raw := range []string{
		"",
		"ftp://gateway.example.com:30888",
		"https://attacker.example.com",
		"https://gateway.example.com:30888.attacker.com",
		"https://user:pass@gateway.example.com:30888",
		"https://gateway.example.com:30888/#/steal",
		"http://127.0.0.1:9",
	} {
		if err := ValidateLLMURLAgainstGateway(raw, allowed); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}

	if err := ValidateLLMURLAgainstGateway("https://gateway.example.com:30888", nil); err == nil {
		t.Fatal("empty allow list must fail closed")
	}
}

func TestLLMURLMatchesAllowedOrigins(t *testing.T) {
	if !LLMURLMatchesAllowedOrigins("https://gateway.example.com/v1", []string{"https://gateway.example.com"}) {
		t.Fatal("default https port should match")
	}
	if LLMURLMatchesAllowedOrigins("https://gateway.example.com", []string{"http://gateway.example.com"}) {
		t.Fatal("scheme mismatch should not match")
	}
}
