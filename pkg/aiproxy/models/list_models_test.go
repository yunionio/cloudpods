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

package models

import (
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestUniqueNonEmptyStrings(t *testing.T) {
	out := uniqueNonEmptyStrings([]string{"a", "a", "", "b", "b"})
	if len(out) != 2 || out[0] != "a" || out[1] != "b" {
		t.Fatalf("unexpected dedupe result: %#v", out)
	}
}

func TestClientFacingModelIDsForRoutingUsesRouteModelKey(t *testing.T) {
	routing := &SAiRouting{ModelKey: "claude"}
	mdl := &SAiModel{ModelKey: "claude-sonnet-4-6"}
	prov := &SAiProvider{ProviderKey: "anthropic"}
	bindings := []SAiRoutingModel{{AiModelId: "m1"}}
	modelsById := map[string]*SAiModel{"m1": mdl}
	providers := map[string]*SAiProvider{"p1": prov}

	ids := ClientFacingModelIDsForRouting(routing, bindings, modelsById, providers)
	if len(ids) != 1 || ids[0] != "claude" {
		t.Fatalf("route model_key should be the only client-facing id: %#v", ids)
	}
	if got := ClientFacingModelIDsForRouting(&SAiRouting{}, bindings, modelsById, providers); len(got) != 0 {
		t.Fatalf("empty route model_key should yield no ids: %#v", got)
	}
	if got := ClientFacingModelIDsForRouting(nil, bindings, modelsById, providers); len(got) != 0 {
		t.Fatalf("nil routing should yield no ids: %#v", got)
	}
}

func TestModelsListEntryFromModelContextWindow(t *testing.T) {
	entry := modelsListEntryFromModel("Qwen3.8-Flash-Next", "custom", 1, &SAiModel{
		ModelKey:      "Qwen3.8-Flash-Next",
		ContextWindow: 262144,
	})
	if entry.ContextWindow != 262144 {
		t.Fatalf("context_window = %d", entry.ContextWindow)
	}
}

func TestModelsListEntryFromModelCategory(t *testing.T) {
	entry := modelsListEntryFromModel("alias", "vllm", 0, &SAiModel{
		ModelKey: "Qwen3-Embedding-0.6B",
		Config:   &api.SAiModelConfig{Category: api.ModelCategoryEmbedding},
	})
	if entry.Category != api.ModelCategoryEmbedding {
		t.Fatalf("category = %q, want %q", entry.Category, api.ModelCategoryEmbedding)
	}
	if len(entry.InputModalities) != 1 || entry.InputModalities[0] != "text" {
		t.Fatalf("input_modalities = %v, want [text]", entry.InputModalities)
	}

	legacy := modelsListEntryFromModel("alias", "openai", 0, &SAiModel{ModelKey: "gpt-4o-mini"})
	if legacy.Category != "" || legacy.InputModalities != nil {
		t.Fatalf("legacy row gained capability metadata: %+v", legacy)
	}
}

func TestModelKeyMatches(t *testing.T) {
	if !modelKeyMatches("Foo", "foo") {
		t.Fatal("expected case-insensitive match")
	}
	if modelKeyMatches("", "foo") {
		t.Fatal("empty key should not match")
	}
	if modelKeyMatches("foo*", "foobar") {
		t.Fatal("model_key matching must be exact, not glob")
	}
}

func TestProviderModelsListBaseURLAndFilterForOpencodeGo(t *testing.T) {
	if got := spec.Get(api.ProviderKeyOpencodeGo).ModelsListBaseURL(&api.SAiProviderConfig{BaseURL: "https://opencode.ai/inference/go/openai"}); got != "https://opencode.ai/inference/go" {
		t.Fatalf("models base = %q", got)
	}
	entries := []upstream.ModelListEntry{
		{ID: "glm-5.3", Type: "chat"},
		{ID: "iceman-contributor-free", Type: "chat"},
		{ID: "jev-1.14", Type: "decision"},
	}
	filtered := filterProviderModelEntries(api.ProviderKeyOpencodeGo, entries)
	if len(filtered) != 1 || filtered[0].ID != "glm-5.3" {
		t.Fatalf("filtered = %#v", filtered)
	}
	if got := providerModelCategoryFromType("embedding"); got != api.ModelCategoryEmbedding {
		t.Fatalf("embedding category = %q", got)
	}
	if got := providerModelCategoryFromType("chat"); got != api.ModelCategoryLLM {
		t.Fatalf("chat category = %q", got)
	}
}

func TestChatUpstreamAllowsKind(t *testing.T) {
	embedding := &ChatUpstream{
		UpstreamModel: "Qwen3-Embedding-0.6B",
		ModelConfig:   &api.SAiModelConfig{Category: api.ModelCategoryEmbedding},
	}
	if err := embedding.AllowsKind(UpstreamKindEmbeddings); err != nil {
		t.Fatalf("embedding model rejected on embeddings: %v", err)
	}
	if err := embedding.AllowsKind(UpstreamKindChat); err == nil {
		t.Fatal("embedding model accepted on chat completions")
	}

	reranker := &ChatUpstream{
		UpstreamModel: "bge-reranker-v2-m3",
		ModelConfig:   &api.SAiModelConfig{Category: api.ModelCategoryReranker},
	}
	if err := reranker.AllowsKind(UpstreamKindRerank); err != nil {
		t.Fatalf("reranker rejected on rerank: %v", err)
	}
	if err := reranker.AllowsKind(UpstreamKindEmbeddings); err == nil {
		t.Fatal("reranker accepted on embeddings")
	}

	legacy := &ChatUpstream{UpstreamModel: "gpt-4o-mini"}
	if err := legacy.AllowsKind(UpstreamKindChat); err != nil {
		t.Fatalf("legacy model rejected on chat: %v", err)
	}

	chat := &ChatUpstream{UpstreamModel: "qwen3-8b", ModelConfig: &api.SAiModelConfig{Category: api.ModelCategoryLLM}}
	for _, kind := range []string{UpstreamKindChat, UpstreamKindCompletions, UpstreamKindResponses, UpstreamKindMessages, UpstreamKindEmbeddings, UpstreamKindSpeech} {
		if err := chat.AllowsKind(kind); err != nil {
			t.Fatalf("llm model rejected on %s: %v", kind, err)
		}
	}

	tts := &ChatUpstream{
		UpstreamModel: "qwen3-tts",
		ModelConfig:   &api.SAiModelConfig{Category: api.ModelCategoryTextToSpeech},
	}
	if err := tts.AllowsKind(UpstreamKindSpeech); err != nil {
		t.Fatalf("tts model rejected on speech: %v", err)
	}
	if err := tts.AllowsKind(UpstreamKindChat); err == nil {
		t.Fatal("tts model accepted on chat completions")
	}
	if err := tts.AllowsKind(UpstreamKindEmbeddings); err == nil {
		t.Fatal("tts model accepted on embeddings")
	}
	if err := tts.AllowsKind(UpstreamKindTranscription); err == nil {
		t.Fatal("tts model accepted on transcriptions")
	}

	stt := &ChatUpstream{
		UpstreamModel: "whisper-large",
		ModelConfig:   &api.SAiModelConfig{Category: api.ModelCategorySpeechToText},
	}
	if err := stt.AllowsKind(UpstreamKindTranscription); err != nil {
		t.Fatalf("stt model rejected on transcription: %v", err)
	}
	if err := stt.AllowsKind(UpstreamKindSpeech); err == nil {
		t.Fatal("stt model accepted on speech")
	}
	if err := stt.AllowsKind(UpstreamKindChat); err == nil {
		t.Fatal("stt model accepted on chat completions")
	}
	if err := chat.AllowsKind(UpstreamKindTranscription); err == nil {
		t.Fatal("llm model accepted on transcriptions")
	}
}
