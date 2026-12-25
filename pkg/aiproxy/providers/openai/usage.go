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

// UsageDetails carries cache token details in OpenAI-compatible usage payloads.
type UsageDetails struct {
	CachedTokens        int `json:"cached_tokens,omitempty"`
	CacheCreationTokens int `json:"cache_creation_tokens,omitempty"`
}

// UsagePayload parses usage blocks from OpenAI Chat Completions, Responses and
// Anthropic Messages payloads so protocol adapters do not drop cache tokens.
type UsagePayload struct {
	PromptTokens             int           `json:"prompt_tokens,omitempty"`
	CompletionTokens         int           `json:"completion_tokens,omitempty"`
	TotalTokens              int           `json:"total_tokens,omitempty"`
	InputTokens              int           `json:"input_tokens,omitempty"`
	OutputTokens             int           `json:"output_tokens,omitempty"`
	CacheReadInputTokens     int           `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int           `json:"cache_creation_input_tokens,omitempty"`
	PromptCacheHitTokens     int           `json:"prompt_cache_hit_tokens,omitempty"`
	PromptTokensDetails      *UsageDetails `json:"prompt_tokens_details,omitempty"`
	InputTokensDetails       *UsageDetails `json:"input_tokens_details,omitempty"`
}

// ChatPromptTokens returns the total prompt token count from OpenAI-shaped usage.
func (u UsagePayload) ChatPromptTokens() int {
	if u.PromptTokens > 0 {
		return u.PromptTokens
	}
	if u.InputTokens > 0 {
		return u.InputTokens
	}
	return 0
}

// ChatCompletionTokens returns the completion token count from OpenAI-shaped usage.
func (u UsagePayload) ChatCompletionTokens() int {
	if u.CompletionTokens > 0 {
		return u.CompletionTokens
	}
	return u.OutputTokens
}

// CacheReadTokens returns cache read tokens across supported upstream field names.
func (u UsagePayload) CacheReadTokens() int {
	if u.CacheReadInputTokens > 0 {
		return u.CacheReadInputTokens
	}
	if u.PromptCacheHitTokens > 0 {
		return u.PromptCacheHitTokens
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens > 0 {
		return u.PromptTokensDetails.CachedTokens
	}
	if u.InputTokensDetails != nil && u.InputTokensDetails.CachedTokens > 0 {
		return u.InputTokensDetails.CachedTokens
	}
	return 0
}

// CacheCreationTokens returns cache write/create tokens across supported upstream field names.
func (u UsagePayload) CacheCreationTokens() int {
	if u.CacheCreationInputTokens > 0 {
		return u.CacheCreationInputTokens
	}
	if u.PromptTokensDetails != nil && u.PromptTokensDetails.CacheCreationTokens > 0 {
		return u.PromptTokensDetails.CacheCreationTokens
	}
	if u.InputTokensDetails != nil && u.InputTokensDetails.CacheCreationTokens > 0 {
		return u.InputTokensDetails.CacheCreationTokens
	}
	return 0
}

// NewChatUsage builds an OpenAI chat.completion usage object including cache details.
func NewChatUsage(promptTokens, completionTokens, totalTokens, cachedReadTokens, cacheCreationTokens int) map[string]interface{} {
	if totalTokens <= 0 {
		totalTokens = promptTokens + completionTokens
	}
	usage := map[string]interface{}{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      totalTokens,
	}
	if details := newUsageDetails(cachedReadTokens, cacheCreationTokens); details != nil {
		usage["prompt_tokens_details"] = details
	}
	return usage
}

// NewResponsesUsage builds an OpenAI Responses API usage object including cache details.
func NewResponsesUsage(inputTokens, outputTokens, totalTokens, cachedReadTokens, cacheCreationTokens int) map[string]interface{} {
	if totalTokens <= 0 {
		totalTokens = inputTokens + outputTokens
	}
	usage := map[string]interface{}{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"total_tokens":  totalTokens,
	}
	if details := newUsageDetails(cachedReadTokens, cacheCreationTokens); details != nil {
		usage["input_tokens_details"] = details
	}
	return usage
}

// NewAnthropicUsage builds an Anthropic Messages usage object including cache details.
// inputTokens is the uncached input token count (Anthropic semantics).
func NewAnthropicUsage(inputTokens, outputTokens, cachedReadTokens, cacheCreationTokens int) map[string]interface{} {
	usage := map[string]interface{}{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
	}
	if cachedReadTokens > 0 {
		usage["cache_read_input_tokens"] = cachedReadTokens
	}
	if cacheCreationTokens > 0 {
		usage["cache_creation_input_tokens"] = cacheCreationTokens
	}
	return usage
}

func newUsageDetails(cachedReadTokens, cacheCreationTokens int) map[string]interface{} {
	if cachedReadTokens <= 0 && cacheCreationTokens <= 0 {
		return nil
	}
	details := map[string]interface{}{}
	if cachedReadTokens > 0 {
		details["cached_tokens"] = cachedReadTokens
	}
	if cacheCreationTokens > 0 {
		details["cache_creation_tokens"] = cacheCreationTokens
	}
	return details
}

// NewUsageStreamChunk builds the final OpenAI stream chunk carrying usage only.
func NewUsageStreamChunk(model, id string, promptTokens, completionTokens, totalTokens, cachedReadTokens, cacheCreationTokens int) map[string]interface{} {
	return map[string]interface{}{
		"id":      id,
		"object":  "chat.completion.chunk",
		"created": jsonNowUnix(),
		"model":   model,
		"choices": []interface{}{},
		"usage":   NewChatUsage(promptTokens, completionTokens, totalTokens, cachedReadTokens, cacheCreationTokens),
	}
}

// OpenAIUsageToAnthropic converts OpenAI-style usage into Anthropic usage semantics.
func OpenAIUsageToAnthropic(u UsagePayload) map[string]interface{} {
	promptTotal := u.ChatPromptTokens()
	cachedRead := u.CacheReadTokens()
	cacheCreation := u.CacheCreationTokens()
	uncached := promptTotal - cachedRead - cacheCreation
	if uncached < 0 {
		uncached = 0
	}
	return NewAnthropicUsage(uncached, u.ChatCompletionTokens(), cachedRead, cacheCreation)
}

// OpenAIUsageToResponses converts OpenAI-style usage into Responses usage semantics.
func OpenAIUsageToResponses(u UsagePayload) map[string]interface{} {
	promptTotal := u.ChatPromptTokens()
	completion := u.ChatCompletionTokens()
	total := u.TotalTokens
	if total <= 0 {
		total = promptTotal + completion
	}
	return NewResponsesUsage(promptTotal, completion, total, u.CacheReadTokens(), u.CacheCreationTokens())
}

// AnthropicUsageToResponses converts Anthropic Messages usage into Responses usage semantics.
func AnthropicUsageToResponses(u UsagePayload) map[string]interface{} {
	cachedRead := u.CacheReadInputTokens
	if cachedRead <= 0 {
		cachedRead = u.CacheReadTokens()
	}
	cacheCreation := u.CacheCreationInputTokens
	if cacheCreation <= 0 {
		cacheCreation = u.CacheCreationTokens()
	}
	totalInput := u.InputTokens + cachedRead + cacheCreation
	output := u.OutputTokens
	if output <= 0 {
		output = u.ChatCompletionTokens()
	}
	return NewResponsesUsage(totalInput, output, totalInput+output, cachedRead, cacheCreation)
}
