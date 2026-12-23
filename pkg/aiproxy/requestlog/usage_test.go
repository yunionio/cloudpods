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

package requestlog

import "testing"

func TestFillUsageFromJSONGeminiUsageMetadata(t *testing.T) {
	rec := &Record{}
	ok := FillUsageFromJSON(rec, []byte(`{"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"totalTokenCount":120,"cachedContentTokenCount":60,"thoughtsTokenCount":5}}`))
	if !ok || rec.UsageMissing {
		t.Fatalf("expected gemini usage ok, got ok=%v missing=%v", ok, rec.UsageMissing)
	}
	if rec.PromptTokens != 100 || rec.CompletionTokens != 20 || rec.TotalTokens != 120 ||
		rec.CacheReadTokens != 60 || rec.CachedTokens != 60 || rec.ReasoningTokens != 5 {
		t.Fatalf("unexpected gemini usage: %+v", rec)
	}
}

func TestFillUsageFromJSONMergesStreamingUsage(t *testing.T) {
	rec := &Record{}
	start := []byte(`{"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":80,"cache_creation_input_tokens":20}}}`)
	if !FillUsageFromJSON(rec, start) {
		t.Fatal("expected message_start usage to be parsed")
	}
	if rec.PromptTokens != 10 || rec.CompletionTokens != 1 || rec.TotalTokens != 11 {
		t.Fatalf("unexpected start tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 80 || rec.CacheCreationTokens != 20 || rec.CachedTokens != 80 {
		t.Fatalf("unexpected start cache tokens: %+v", rec)
	}
	if rec.UsageMissing || rec.UsageSource != "upstream" {
		t.Fatalf("unexpected usage source: missing=%v source=%q", rec.UsageMissing, rec.UsageSource)
	}

	delta := []byte(`{"type":"message_delta","usage":{"output_tokens":50}}`)
	if !FillUsageFromJSON(rec, delta) {
		t.Fatal("expected message_delta usage to be parsed")
	}
	if rec.PromptTokens != 10 || rec.CompletionTokens != 50 || rec.TotalTokens != 60 {
		t.Fatalf("partial delta wiped tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 80 || rec.CacheCreationTokens != 20 || rec.CachedTokens != 80 {
		t.Fatalf("partial delta wiped cache tokens: %+v", rec)
	}
}

func TestFillUsageFromJSONReadsCacheDetails(t *testing.T) {
	rec := &Record{}
	raw := []byte(`{"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":60,"cache_creation_tokens":10}}}`)
	if !FillUsageFromJSON(rec, raw) {
		t.Fatal("expected usage to be parsed")
	}
	if rec.PromptTokens != 100 || rec.CompletionTokens != 20 || rec.TotalTokens != 120 {
		t.Fatalf("unexpected tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 60 || rec.CacheCreationTokens != 10 || rec.CachedTokens != 60 {
		t.Fatalf("unexpected cache tokens: %+v", rec)
	}
}

func TestFillUsageFromJSONReadsResponsesCacheDetails(t *testing.T) {
	rec := &Record{}
	raw := []byte(`{"response":{"usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120,"input_tokens_details":{"cached_tokens":70,"cache_creation_tokens":5}}}}`)
	if !FillUsageFromJSON(rec, raw) {
		t.Fatal("expected responses usage to be parsed")
	}
	if rec.PromptTokens != 100 || rec.CompletionTokens != 20 || rec.TotalTokens != 120 {
		t.Fatalf("unexpected tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 70 || rec.CacheCreationTokens != 5 || rec.CachedTokens != 70 {
		t.Fatalf("unexpected cache tokens: %+v", rec)
	}
}

func TestFillUsageFromJSONReadsDeepseekResponsesStreamingUsage(t *testing.T) {
	rec := &Record{}
	created := []byte(`{"type":"response.created","response":{"id":"resp_1","usage":null}}`)
	if FillUsageFromJSON(rec, created) {
		t.Fatal("response.created usage should not be parsed")
	}
	completed := []byte(`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":80},"output_tokens":30,"output_tokens_details":{"reasoning_tokens":12},"total_tokens":150}}}`)
	if !FillUsageFromJSON(rec, completed) {
		t.Fatal("expected response.completed usage to be parsed")
	}
	if rec.PromptTokens != 120 || rec.CompletionTokens != 30 || rec.TotalTokens != 150 {
		t.Fatalf("unexpected tokens: %+v", rec)
	}
	if rec.CacheReadTokens != 80 || rec.CachedTokens != 80 {
		t.Fatalf("unexpected cache tokens: %+v", rec)
	}
	if rec.ReasoningTokens != 12 {
		t.Fatalf("reasoning tokens = %d", rec.ReasoningTokens)
	}
	if rec.UsageMissing || rec.UsageSource != "upstream" {
		t.Fatalf("unexpected usage source: missing=%v source=%q", rec.UsageMissing, rec.UsageSource)
	}
}
