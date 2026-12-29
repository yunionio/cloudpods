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

package aiproxy

// AiRouteTargetStatsInput requests hourly rollup aggregation for one route.
type AiRouteTargetStatsInput struct {
	SinceHour string `json:"since_hour,omitempty"`
	UntilHour string `json:"until_hour,omitempty"`
}

// AiRouteTargetStat is the aggregated traffic and health summary for one route target.
// ConfiguredShare and Share are percentages in the range 0-100.
type AiRouteTargetStat struct {
	TargetId            string  `json:"target_id"`
	ModelId             string  `json:"model_id"`
	ModelKey            string  `json:"model_key"`
	ModelName           string  `json:"model_name,omitempty"`
	ProviderId          string  `json:"provider_id"`
	ProviderKey         string  `json:"provider_key,omitempty"`
	ProviderName        string  `json:"provider_name,omitempty"`
	Priority            int     `json:"priority"`
	Weight              int     `json:"weight"`
	ConfiguredShare     float64 `json:"configured_share"`
	Enabled             bool    `json:"enabled"`
	HealthStatus        string  `json:"health_status,omitempty"`
	HealthReason        string  `json:"health_reason,omitempty"`
	IsHistoryOnly       bool    `json:"is_history_only"`
	Requests            int64   `json:"requests"`
	Successes           int64   `json:"successes"`
	Failures            int64   `json:"failures"`
	Attempts            int64   `json:"attempts"`
	AttemptSuccesses    int64   `json:"attempt_successes"`
	AttemptFailures     int64   `json:"attempt_failures"`
	SkippedCount        int64   `json:"skipped_count"`
	FallbackCount       int64   `json:"fallback_count"`
	HealthSkippedCount  int64   `json:"health_skipped_count"`
	UncachedInputTokens int64   `json:"uncached_input_tokens"`
	CachedReadTokens    int64   `json:"cached_read_tokens"`
	CacheWriteTokens    int64   `json:"cache_write_tokens"`
	OutputTokens        int64   `json:"output_tokens"`
	ReasoningTokens     int64   `json:"reasoning_tokens"`
	CostMicro           int64   `json:"cost_micro"`
	Currency            string  `json:"currency,omitempty"`
	LatencyAvgMs        float64 `json:"latency_avg_ms"`
	LatencyMaxMs        int64   `json:"latency_max_ms"`
	AttemptLatencyAvgMs float64 `json:"attempt_latency_avg_ms"`
	LastErrorClass      string  `json:"last_error_class,omitempty"`
	LastErrorMessage    string  `json:"last_error_message,omitempty"`
	Share               float64 `json:"share"`
}

// AiRouteTargetStatsOutput is the route-level target traffic distribution.
type AiRouteTargetStatsOutput struct {
	RouteId                  string              `json:"route_id"`
	RouteName                string              `json:"route_name"`
	ModelKey                 string              `json:"model_key,omitempty"`
	SinceHour                string              `json:"since_hour"`
	UntilHour                string              `json:"until_hour"`
	TotalRequests            int64               `json:"total_requests"`
	TotalSuccesses           int64               `json:"total_successes"`
	TotalFailures            int64               `json:"total_failures"`
	TotalAttempts            int64               `json:"total_attempts"`
	TotalAttemptSuccesses    int64               `json:"total_attempt_successes"`
	TotalAttemptFailures     int64               `json:"total_attempt_failures"`
	TotalSkippedCount        int64               `json:"total_skipped_count"`
	TotalFallbackCount       int64               `json:"total_fallback_count"`
	TotalHealthSkippedCount  int64               `json:"total_health_skipped_count"`
	TotalUncachedInputTokens int64               `json:"total_uncached_input_tokens"`
	TotalCachedReadTokens    int64               `json:"total_cached_read_tokens"`
	TotalCacheWriteTokens    int64               `json:"total_cache_write_tokens"`
	TotalOutputTokens        int64               `json:"total_output_tokens"`
	TotalReasoningTokens     int64               `json:"total_reasoning_tokens"`
	TotalCostMicro           int64               `json:"total_cost_micro"`
	Truncated                bool                `json:"truncated,omitempty"`
	Targets                  []AiRouteTargetStat `json:"targets"`
}
