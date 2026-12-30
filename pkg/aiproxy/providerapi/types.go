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

// Package providerapi defines shared types and interfaces for aiproxy provider adapters.
package providerapi // import "yunion.io/x/onecloud/pkg/aiproxy/providerapi"

import (
	"errors"
	"net/url"

	"yunion.io/x/jsonutils"
)

// ErrResponsesSubResourceNotSupported is returned when a translated provider cannot proxy GET/cancel/delete.
var ErrResponsesSubResourceNotSupported = errors.New("stored responses not supported for translated providers")

// ChatContext holds resolved upstream connectivity for one proxied request.
type ChatContext struct {
	ProviderKey   string
	BaseURL       string
	APIKey        string
	UpstreamModel string
	APIMode       string
	// SessionID is a stable conversation session id forwarded to providers
	// that require session-aware routing (e.g. OpenCode Go).
	SessionID string
}

// HTTPRequest is the wire-format call sent to an upstream provider.
type HTTPRequest struct {
	Method  string
	URL     string
	Headers map[string]string
	Body    []byte
}

// StreamChunk is one normalized OpenAI chat.completion.chunk SSE payload (JSON only, no "data:" prefix).
type StreamChunk struct {
	Data []byte
	Done bool
}

// StreamUsage accumulates token usage reported by provider-native streams.
type StreamUsage struct {
	PromptTokens        int
	CompletionTokens    int
	TotalTokens         int
	CachedReadTokens    int
	CacheCreationTokens int
}

// StreamState carries per-stream conversion state for providers that emit non-OpenAI SSE.
type StreamState struct {
	Model           string
	ResponseID      string
	ChunkIndex      int
	TextStarted     bool
	ToolIndex       int
	ToolID          string
	ToolName        string
	ToolArgsPending string
	InToolBlock     bool
	Usage           StreamUsage
	UsageSeen       bool
	UsageEmitted    bool
}

// Provider converts OpenAI chat/completions to a provider-native HTTP call and
// normalizes responses back to OpenAI format.
type Provider interface {
	Key() string
	BuildUpstreamRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error)
	NormalizeResponse(body []byte) ([]byte, error)
	OpenAIStreamPassthrough() bool
	ConvertStreamEvent(eventType string, payload []byte, state *StreamState) ([]StreamChunk, error)
}

// EmbeddingsProvider converts OpenAI /v1/embeddings requests to provider-native APIs.
type EmbeddingsProvider interface {
	BuildEmbeddingsRequest(ctx *ChatContext, body *jsonutils.JSONDict) (*HTTPRequest, error)
	NormalizeEmbeddingsResponse(body []byte) ([]byte, error)
}

// RerankProvider converts OpenAI/Cohere /v1/rerank requests to provider-native APIs.
type RerankProvider interface {
	BuildRerankRequest(ctx *ChatContext, body *jsonutils.JSONDict) (*HTTPRequest, error)
	NormalizeRerankResponse(body []byte) ([]byte, error)
}

// ImagesProvider converts OpenAI /v1/images/generations and /v1/images/edits
// requests to provider-native APIs.
type ImagesProvider interface {
	BuildImagesGenerationsRequest(ctx *ChatContext, body *jsonutils.JSONDict) (*HTTPRequest, error)
	NormalizeImagesGenerationsResponse(body []byte) ([]byte, error)
	// BuildImagesEditsRequest forwards multipart/form-data image edits.
	BuildImagesEditsRequest(ctx *ChatContext, multipartBody []byte, contentType string) (*HTTPRequest, error)
}

// SpeechProvider converts OpenAI /v1/audio/speech requests to provider-native APIs.
// Successful responses are raw audio bytes (not JSON).
type SpeechProvider interface {
	BuildSpeechRequest(ctx *ChatContext, body *jsonutils.JSONDict) (*HTTPRequest, error)
}

// TranscriptionProvider converts OpenAI /v1/audio/transcriptions requests
// (multipart/form-data) to provider-native APIs.
type TranscriptionProvider interface {
	BuildTranscriptionRequest(ctx *ChatContext, multipartBody []byte, contentType string) (*HTTPRequest, error)
}

// CompletionsProvider converts OpenAI /v1/completions requests to provider-native APIs.
type CompletionsProvider interface {
	BuildCompletionsRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error)
	NormalizeCompletionsResponse(body []byte) ([]byte, error)
	OpenAICompletionsStreamPassthrough() bool
}

// AnthropicStreamChunk is one Anthropic Messages API SSE event.
type AnthropicStreamChunk struct {
	Event string
	Data  []byte
}

// AnthropicStreamState carries per-stream metadata for Anthropic Messages streaming.
type AnthropicStreamState struct {
	RequestModel string
}

// MessagesAdapter converts Anthropic Messages API requests to upstream HTTP calls and
// normalizes responses back to Anthropic format.
type MessagesAdapter interface {
	BuildUpstreamRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error)
	NormalizeResponse(prov Provider, body []byte) ([]byte, error)
	AnthropicStreamPassthrough() bool
	NewStreamState(requestModel string) interface{}
	ConvertStreamPayload(state interface{}, payload []byte, endOfStream bool) ([]AnthropicStreamChunk, error)
}

// AnthropicMessagesPatcher optionally rewrites an Anthropic Messages request body
// before passthrough forwarding. Implementations must return a body that does not
// share mutable state with the input.
type AnthropicMessagesPatcher interface {
	PatchAnthropicMessagesRequest(ctx *ChatContext, body *jsonutils.JSONDict) *jsonutils.JSONDict
}

// ResponsesStreamChunk is one OpenAI Responses API SSE event.
type ResponsesStreamChunk struct {
	Event string
	Data  []byte
}

// ResponsesAdapter converts OpenAI Responses API requests to upstream HTTP calls and
// normalizes responses back to OpenAI Responses format.
type ResponsesAdapter interface {
	BuildUpstreamRequest(ctx *ChatContext, body *jsonutils.JSONDict, stream bool) (*HTTPRequest, error)
	NormalizeResponse(prov Provider, body []byte) ([]byte, error)
	ResponsesStreamPassthrough() bool
	NewStreamState(requestModel string, body *jsonutils.JSONDict) interface{}
	ConvertStreamPayload(state interface{}, payload []byte, endOfStream bool) ([]ResponsesStreamChunk, error)
	BuildSubResourceRequest(ctx *ChatContext, method, responseID, subAction string, query url.Values) (*HTTPRequest, error)
}
