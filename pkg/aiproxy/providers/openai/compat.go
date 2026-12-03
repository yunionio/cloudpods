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

package openai

import (
	"fmt"
	"net/http"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

var (
	defaultEmbeddings    = NewEmbeddingCompat()
	defaultImages        = NewImagesCompat()
	defaultRerank        = NewRerankCompat()
	defaultSpeech        = NewSpeechCompat()
	defaultTranscription = NewTranscriptionCompat()
)

// Compat forwards OpenAI-shaped JSON to OpenAI-compatible upstreams.
type Compat struct {
	ProviderKey string
	Patches     []PatchFunc
}

// NewCompat returns an OpenAI-compatible provider for the given catalog provider_key.
func NewCompat(providerKey string, patches ...PatchFunc) *Compat {
	return &Compat{ProviderKey: providerKey, Patches: patches}
}

func (p *Compat) Key() string {
	return p.ProviderKey
}

func (p *Compat) buildBody(body *jsonutils.JSONDict, upstreamModel string, stream bool) *jsonutils.JSONDict {
	dup := CloneBodyWithModel(body, upstreamModel)
	if len(p.Patches) > 0 {
		dup = PatchBody(dup, stream, p.Patches...)
	}
	EnsureStreamIncludeUsage(dup, stream)
	return dup
}

func (p *Compat) BuildUpstreamRequest(ctx *providerapi.ChatContext, body *jsonutils.JSONDict, stream bool) (*providerapi.HTTPRequest, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil chat context")
	}
	dup := p.buildBody(body, ctx.UpstreamModel, stream)
	return &providerapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     ChatCompletionsURL(ctx.BaseURL),
		Headers: BearerAuthHeaders(ctx.APIKey),
		Body:    []byte(dup.String()),
	}, nil
}

func (p *Compat) NormalizeResponse(body []byte) ([]byte, error) {
	return body, nil
}

func (p *Compat) OpenAIStreamPassthrough() bool {
	return true
}

func (p *Compat) ConvertStreamEvent(eventType string, payload []byte, state *providerapi.StreamState) ([]providerapi.StreamChunk, error) {
	return nil, nil
}

func (p *Compat) BuildEmbeddingsRequest(ctx *providerapi.ChatContext, body *jsonutils.JSONDict) (*providerapi.HTTPRequest, error) {
	return defaultEmbeddings.BuildEmbeddingsRequest(ctx, body)
}

func (p *Compat) NormalizeEmbeddingsResponse(body []byte) ([]byte, error) {
	return defaultEmbeddings.NormalizeEmbeddingsResponse(body)
}

func (p *Compat) BuildImagesGenerationsRequest(ctx *providerapi.ChatContext, body *jsonutils.JSONDict) (*providerapi.HTTPRequest, error) {
	return defaultImages.BuildImagesGenerationsRequest(ctx, body)
}

func (p *Compat) NormalizeImagesGenerationsResponse(body []byte) ([]byte, error) {
	return defaultImages.NormalizeImagesGenerationsResponse(body)
}

func (p *Compat) BuildImagesEditsRequest(ctx *providerapi.ChatContext, multipartBody []byte, contentType string) (*providerapi.HTTPRequest, error) {
	return defaultImages.BuildImagesEditsRequest(ctx, multipartBody, contentType)
}

func (p *Compat) BuildRerankRequest(ctx *providerapi.ChatContext, body *jsonutils.JSONDict) (*providerapi.HTTPRequest, error) {
	return defaultRerank.BuildRerankRequest(ctx, body)
}

func (p *Compat) NormalizeRerankResponse(body []byte) ([]byte, error) {
	return defaultRerank.NormalizeRerankResponse(body)
}

// DefaultEmbeddingCompat returns the shared OpenAI-compatible embeddings adapter.
func DefaultEmbeddingCompat() providerapi.EmbeddingsProvider {
	return defaultEmbeddings
}

// DefaultImagesCompat returns the shared OpenAI-compatible images adapter.
func DefaultImagesCompat() providerapi.ImagesProvider {
	return defaultImages
}

// DefaultRerankCompat returns the shared OpenAI-compatible rerank adapter.
func DefaultRerankCompat() providerapi.RerankProvider {
	return defaultRerank
}

// DefaultSpeechCompat returns the shared OpenAI-compatible speech adapter.
func DefaultSpeechCompat() providerapi.SpeechProvider {
	return defaultSpeech
}

// DefaultTranscriptionCompat returns the shared OpenAI-compatible transcription adapter.
func DefaultTranscriptionCompat() providerapi.TranscriptionProvider {
	return defaultTranscription
}
