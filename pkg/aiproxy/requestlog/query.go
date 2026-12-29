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

import (
	"strings"
	"time"
)

// Query is the backend-agnostic request log query.
type Query struct {
	Start time.Time
	End   time.Time

	// Instance maps to the legacy object-name instance filter for S3 backends.
	// Empty means the backend default instance; set AllInstances to scan all.
	Instance     string
	AllInstances bool

	RequestID         string
	ClientRequestID   string
	TraceID           string
	UpstreamRequestID string

	RouteID         string
	TargetID        string
	AttemptTargetID string
	ModelID         string
	ProviderID      string
	CredentialID    string

	APIKeyID  string
	Model     string
	Provider  string
	Source    string
	AuthIndex string

	ProjectID   string
	DomainID    string
	Status      string
	Result      string
	ErrorCode   string
	IsTest      *bool
	HasFallback *bool

	Limit  int
	Offset int

	// IncludePayload controls whether heavy request/response payloads are returned.
	IncludePayload bool
	OrderDesc      bool

	// MaxScanRecords bounds scan-style backends. Zero applies a backend default.
	MaxScanRecords int
	MaxScanObjects int

	// Filter is an optional legacy predicate evaluated after typed filters.
	Filter func(Record) bool
}

// QueryResult is the backend-agnostic query result.
type QueryResult struct {
	Records    []Record `json:"records"`
	Total      int      `json:"total"`
	Truncated  bool     `json:"truncated"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

// Capabilities describes backend query capabilities.
type Capabilities struct {
	RequiresTimeRange  bool          `json:"requires_time_range"`
	MaxRange           time.Duration `json:"max_range"`
	SupportsPushdown   bool          `json:"supports_pushdown"`
	SupportsExactTotal bool          `json:"supports_exact_total"`
	SupportsCursor     bool          `json:"supports_cursor"`
	MaxLimit           int           `json:"max_limit"`
}

func modelOf(rec *Record) string {
	if rec.ModelFinal != "" {
		return rec.ModelFinal
	}
	if rec.ModelRequested != "" {
		return rec.ModelRequested
	}
	return "unknown"
}

func boolMatches(actual bool, expected *bool) bool {
	return expected == nil || *expected == actual
}

// Match evaluates backend-agnostic query filters against one record.
func Match(rec *Record, q *Query) bool {
	if rec == nil || q == nil {
		return rec != nil
	}
	if !q.Start.IsZero() && rec.Timestamp.Before(q.Start) {
		return false
	}
	if !q.End.IsZero() && rec.Timestamp.After(q.End) {
		return false
	}
	if v := strings.TrimSpace(q.RequestID); v != "" && rec.RequestID != v {
		return false
	}
	if v := strings.TrimSpace(q.ClientRequestID); v != "" && rec.ClientRequestID != v {
		return false
	}
	if v := strings.TrimSpace(q.TraceID); v != "" && rec.TraceID != v {
		return false
	}
	if v := strings.TrimSpace(q.UpstreamRequestID); v != "" && rec.UpstreamRequestID != v {
		return false
	}
	if v := strings.TrimSpace(q.RouteID); v != "" && rec.RouteId != v {
		return false
	}
	if v := strings.TrimSpace(q.TargetID); v != "" && rec.TargetId != v {
		return false
	}
	if v := strings.TrimSpace(q.AttemptTargetID); v != "" {
		matched := false
		for i := range rec.Attempts {
			if rec.Attempts[i].TargetId == v {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if v := strings.TrimSpace(q.ModelID); v != "" && rec.AiModelId != v {
		return false
	}
	if v := strings.TrimSpace(q.ProviderID); v != "" && rec.AiProviderId != v {
		return false
	}
	if v := strings.TrimSpace(q.CredentialID); v != "" && rec.AiKey != v {
		return false
	}
	if v := strings.TrimSpace(q.APIKeyID); v != "" && rec.VirtualKey != v {
		return false
	}
	if v := strings.TrimSpace(q.Model); v != "" && modelOf(rec) != v {
		return false
	}
	if v := strings.TrimSpace(q.Provider); v != "" && rec.Provider != v {
		return false
	}
	if v := strings.TrimSpace(q.Source); v != "" && rec.Path != v {
		return false
	}
	if v := strings.TrimSpace(q.AuthIndex); v != "" && rec.AiKey != v {
		return false
	}
	if v := strings.TrimSpace(q.ProjectID); v != "" && rec.ProjectID != v {
		return false
	}
	if v := strings.TrimSpace(q.DomainID); v != "" && rec.DomainID != v {
		return false
	}
	if !boolMatches(rec.IsTest, q.IsTest) {
		return false
	}
	if !boolMatches(rec.HasFallback || rec.FallbackCount > 0, q.HasFallback) {
		return false
	}
	if v := strings.ToLower(strings.TrimSpace(firstNonEmpty(q.Status, q.Result))); v != "" {
		status := rec.Status()
		switch v {
		case "success":
			if status != StatusSuccess {
				return false
			}
		case "degraded":
			if status != StatusDegraded {
				return false
			}
		case "failure", "failed":
			if status != StatusFailure {
				return false
			}
		}
	}
	if v := strings.TrimSpace(q.ErrorCode); v != "" && rec.ErrorCode != v {
		return false
	}
	if q.Filter != nil && !q.Filter(*rec) {
		return false
	}
	return true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// StripPayload returns a copy without large request/response payload fields.
// List queries use this so list responses stay small.
func StripPayload(rec Record) Record {
	if len(rec.Attempts) > 0 {
		attempts := make([]AttemptRecord, len(rec.Attempts))
		copy(attempts, rec.Attempts)
		for i := range attempts {
			attempts[i].ResponseBody = ""
		}
		rec.Attempts = attempts
	}
	rec.RequestInput = ""
	rec.ResponseOutput = ""
	rec.DecisionRequest = ""
	rec.DecisionResponse = ""
	rec.ToolCalls = nil
	rec.Metadata = nil
	return rec
}
