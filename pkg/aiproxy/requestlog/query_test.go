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
	"testing"
	"time"
)

func TestMatchTypedFilters(t *testing.T) {
	base := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	rec := &Record{
		RequestID:       "req-1",
		Timestamp:       base.Add(time.Minute),
		RouteId:         "route-1",
		TargetId:        "target-1",
		AiModelId:       "model-1",
		AiProviderId:    "provider-1",
		AiKey:           "key-1",
		VirtualKey:      "vk-1",
		ModelFinal:      "qwen",
		Provider:        "vllm",
		Path:            "/v1/chat/completions",
		ProjectID:       "proj-1",
		DomainID:        "dom-1",
		Success:         false,
		ErrorCode:       "rate_limit",
		IsTest:          true,
		HasFallback:     true,
		RequestInput:    "input",
		ResponseOutput:  "output",
		DecisionRequest: "decision-in",
		ToolCalls:       []byte(`[{"id":"call"}]`),
		Attempts: []AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "failure", TargetId: "target-2", ResponseBody: "raw"},
		},
	}
	trueVal := true
	cases := []struct {
		name  string
		query Query
		want  bool
	}{
		{"match all", Query{Start: base, End: base.Add(time.Hour)}, true},
		{"out of range", Query{Start: base.Add(2 * time.Minute)}, false},
		{"request id", Query{RequestID: "req-1"}, true},
		{"request id miss", Query{RequestID: "req-2"}, false},
		{"route", Query{RouteID: "route-1"}, true},
		{"target", Query{TargetID: "target-1"}, true},
		{"attempt target", Query{AttemptTargetID: "target-2"}, true},
		{"attempt target miss", Query{AttemptTargetID: "target-x"}, false},
		{"model id", Query{ModelID: "model-1"}, true},
		{"provider id", Query{ProviderID: "provider-1"}, true},
		{"credential", Query{CredentialID: "key-1"}, true},
		{"api key", Query{APIKeyID: "vk-1"}, true},
		{"model", Query{Model: "qwen"}, true},
		{"model requested fallback", Query{Model: "unknown"}, false},
		{"provider", Query{Provider: "vllm"}, true},
		{"source", Query{Source: "/v1/chat/completions"}, true},
		{"auth index", Query{AuthIndex: "key-1"}, true},
		{"project", Query{ProjectID: "proj-1"}, true},
		{"domain", Query{DomainID: "dom-1"}, true},
		{"is test", Query{IsTest: &trueVal}, true},
		{"status failure", Query{Status: "failure"}, true},
		{"result failed", Query{Result: "failed"}, true},
		{"status success miss", Query{Status: "success"}, false},
		{"error code", Query{ErrorCode: "rate_limit"}, true},
		{"has fallback", Query{HasFallback: &trueVal}, true},
	}
	for _, tc := range cases {
		if got := Match(rec, &tc.query); got != tc.want {
			t.Errorf("%s: Match = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestMatchDegradedStatus(t *testing.T) {
	rec := &Record{
		Success:       true,
		FallbackCount: 1,
		Attempts: []AttemptRecord{
			{Seq: 1, Stage: "business", Outcome: "failure", HttpStatus: 502},
			{Seq: 2, Stage: "business", Outcome: "success"},
		},
	}
	if got := rec.Status(); got != StatusDegraded {
		t.Fatalf("status = %q, want degraded", got)
	}
	if !Match(rec, &Query{Status: "degraded"}) {
		t.Fatal("degraded record should match status=degraded")
	}
	if Match(rec, &Query{Status: "success"}) {
		t.Fatal("degraded record must not match status=success")
	}
	if Match(rec, &Query{Status: "failure"}) {
		t.Fatal("degraded record must not match status=failure")
	}
	clean := &Record{Success: true}
	if clean.Status() != StatusSuccess || Match(clean, &Query{Status: "degraded"}) || !Match(clean, &Query{Status: "success"}) {
		t.Fatalf("clean status = %q", clean.Status())
	}
	legacyFallback := &Record{Success: true, FallbackCount: 1}
	if legacyFallback.Status() != StatusDegraded {
		t.Fatalf("legacy fallback status = %q, want degraded", legacyFallback.Status())
	}
}

func TestStripPayloadRemovesHeavyFields(t *testing.T) {
	rec := Record{
		RequestID:        "req-1",
		RequestInput:     "input",
		ResponseOutput:   "output",
		DecisionRequest:  "decision-in",
		DecisionResponse: "decision-out",
		ToolCalls:        []byte(`[{"id":"call"}]`),
		Metadata:         map[string]interface{}{"user": "u1"},
		Attempts:         []AttemptRecord{{Seq: 1, ResponseBody: "raw"}},
	}
	stripped := StripPayload(rec)
	if stripped.RequestInput != "" || stripped.ResponseOutput != "" ||
		stripped.DecisionRequest != "" || stripped.DecisionResponse != "" ||
		stripped.ToolCalls != nil || stripped.Metadata != nil {
		t.Fatalf("payload not stripped: %+v", stripped)
	}
	if stripped.Attempts[0].ResponseBody != "" {
		t.Fatalf("attempt response body not stripped: %+v", stripped.Attempts[0])
	}
	if stripped.RequestID != "req-1" {
		t.Fatalf("summary field lost: %+v", stripped)
	}
	if rec.Attempts[0].ResponseBody != "raw" {
		t.Fatalf("StripPayload mutated original attempts: %+v", rec.Attempts[0])
	}
}

func TestNormalizeAndEnrichDerived(t *testing.T) {
	rec := &Record{
		Attempts: []AttemptRecord{
			{Seq: 1, Stage: "resolve", Outcome: "skipped"},
			{Seq: 2, Stage: "business", Outcome: "failure"},
			{Seq: 3, Stage: "business", Outcome: "success"},
		},
		FallbackCount: 1,
		UsageMissing:  true,
		RoutingMethod: "priority_fallback",
	}
	rec.Normalize()
	if rec.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema version = %d", rec.SchemaVersion)
	}
	rec.EnrichDerived()
	if rec.AttemptsCount != 2 {
		t.Fatalf("attempts_count = %d, want 2", rec.AttemptsCount)
	}
	if rec.HealthSkippedCount != 1 {
		t.Fatalf("health_skipped_count = %d, want 1", rec.HealthSkippedCount)
	}
	if !rec.HasFallback {
		t.Fatal("expected has_fallback")
	}
	if rec.UsageSource != "missing" {
		t.Fatalf("usage_source = %q", rec.UsageSource)
	}
	if rec.DecisionPriorityFallbacks != 1 {
		t.Fatalf("decision_priority_fallbacks = %d", rec.DecisionPriorityFallbacks)
	}
}
