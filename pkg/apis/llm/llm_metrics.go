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

package llm

import (
	"strings"

	"yunion.io/x/jsonutils"
)

// LLMPodMetadataMetrics is the guest metadata key that carries the encoded
// LLMMetricsTarget of an llm pod. The llm service writes it into
// ServerCreateInput.Metadata (the "__meta__" channel) when creating the pod, so
// the host agent can find the inference engine's metrics endpoint without
// calling back into the llm service.
const LLMPodMetadataMetrics = "llm_metrics_target"

// LLM metrics scrape status reported by the host agent as the llm_scrape.status
// field.
const (
	LLMMetricsScrapeStatusFailure = 0
	LLMMetricsScrapeStatusSuccess = 1
)

// LLMMetricsTarget describes how the host agent should scrape an llm pod.
type LLMMetricsTarget struct {
	LLMId   string `json:"llm_id"`
	LLMName string `json:"llm_name"`

	DeploymentId   string `json:"deployment_id,omitempty"`
	DeploymentName string `json:"deployment_name,omitempty"`

	// CacheServiceId/CacheServiceName identify the shared KV cache service:
	// for lmcache pods it is the owning service, for inference pods it is the
	// cache service referenced by extended_kv_cache (when attached).
	CacheServiceId   string `json:"cache_service_id,omitempty"`
	CacheServiceName string `json:"cache_service_name,omitempty"`
	// CacheRole is the lmcache pod role (server/coordinator).
	CacheRole string `json:"cache_role,omitempty"`

	// Backend is the container type: vllm, sglang, ollama or lmcache.
	Backend string `json:"backend"`
	// Role is leader/follower for distributed members, empty for a
	// single-pod replica.
	Role      string `json:"role,omitempty"`
	DistGroup int    `json:"dist_group"`
	DistRank  int    `json:"dist_rank"`

	// Model is the served model name reported by the engine.
	Model string `json:"model,omitempty"`

	// Scrape is false for pods that do not expose engine metrics: distributed
	// followers (headless vLLM DP workers), pods without a mounted model, and
	// backends whose metrics endpoint is not stable (ollama).
	Scrape bool `json:"scrape"`

	MetricsPort int    `json:"metrics_port"`
	MetricsPath string `json:"metrics_path,omitempty"`
}

// Encode serializes the target for the guest metadata channel.
func (t *LLMMetricsTarget) Encode() (string, error) {
	return jsonutils.Marshal(t).String(), nil
}

// DecodeLLMMetricsTarget parses a target written by Encode. Empty input returns
// nil, nil so callers can treat "no target" as "not an llm pod".
func DecodeLLMMetricsTarget(raw string) (*LLMMetricsTarget, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	target := new(LLMMetricsTarget)
	obj, err := jsonutils.ParseString(raw)
	if err != nil {
		return nil, err
	}
	if err := obj.Unmarshal(target); err != nil {
		return nil, err
	}
	if target.LLMId == "" && target.LLMName == "" {
		return nil, nil
	}
	if target.MetricsPath == "" {
		target.MetricsPath = DefaultLLMMetricsPath
	}
	if target.MetricsPort <= 0 {
		target.MetricsPort = DefaultLLMMetricsPort(target.Backend)
	}
	return target, nil
}

// DefaultLLMMetricsPath is the Prometheus exposition path of every supported
// inference backend.
const DefaultLLMMetricsPath = "/metrics"

// DefaultLLMMetricsPort returns the in-pod API port that also serves /metrics
// for the given backend.
func DefaultLLMMetricsPort(backend string) int {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case string(LLM_CONTAINER_VLLM):
		return LLM_VLLM_DEFAULT_PORT
	case string(LLM_CONTAINER_SGLANG):
		return LLM_SGLANG_DEFAULT_PORT
	case string(LLM_CONTAINER_OLLAMA):
		return LLM_OLLAMA_DEFAULT_PORT
	case string(LLM_CONTAINER_LMCACHE):
		return LLM_CACHE_METRICS_PORT
	}
	return 0
}

// SupportsLLMMetricsScrape reports whether the backend exposes a metrics
// endpoint with stable names.
func SupportsLLMMetricsScrape(backend string) bool {
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case string(LLM_CONTAINER_VLLM), string(LLM_CONTAINER_SGLANG), string(LLM_CONTAINER_LMCACHE):
		return true
	}
	return false
}
