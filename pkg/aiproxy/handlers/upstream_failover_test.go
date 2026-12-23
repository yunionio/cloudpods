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

package handlers

import (
	"context"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
)

func TestIsRetryableUpstreamCredentialFailure(t *testing.T) {
	cases := []struct {
		name string
		uerr *upstream.Error
		want bool
	}{
		{"auth", &upstream.Error{StatusCode: 401, ErrorClass: "auth"}, true},
		{"forbidden", &upstream.Error{StatusCode: 403, ErrorClass: "auth"}, true},
		{"quota 402", &upstream.Error{StatusCode: 402, ErrorClass: "quota"}, true},
		{"rate limit", &upstream.Error{StatusCode: 429, ErrorClass: "rate_limit"}, true},
		{"server", &upstream.Error{StatusCode: 502, ErrorClass: "server"}, true},
		{"timeout", &upstream.Error{StatusCode: 502, ErrorClass: "timeout"}, true},
		{"network", &upstream.Error{StatusCode: 502, ErrorClass: "network_error"}, true},
		{"client 400", &upstream.Error{StatusCode: 400, ErrorClass: "client"}, false},
		{"client 404", &upstream.Error{StatusCode: 404, ErrorClass: "client"}, false},
		{"client 422", &upstream.Error{StatusCode: 422, ErrorClass: "client"}, false},
		{"request error", &upstream.Error{StatusCode: 400, ErrorClass: "request_error"}, false},
	}
	for _, c := range cases {
		if got := isRetryableUpstreamCredentialFailure(c.uerr); got != c.want {
			t.Fatalf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if isRetryableUpstreamCredentialFailure(nil) {
		t.Fatal("nil upstream error must not be credential retryable")
	}
}

func TestUpstreamCredentialFailureHealthStatus(t *testing.T) {
	cases := []struct {
		uerr *upstream.Error
		want int
	}{
		{&upstream.Error{StatusCode: 401, ErrorClass: "auth"}, 401},
		{&upstream.Error{StatusCode: 402, ErrorClass: "quota"}, 402},
		{&upstream.Error{StatusCode: 400, ErrorClass: "quota"}, 402},
		{&upstream.Error{StatusCode: 400, ErrorClass: "rate_limit"}, 429},
		{&upstream.Error{StatusCode: 502, ErrorClass: "timeout"}, 502},
		{&upstream.Error{StatusCode: 0, ErrorClass: "timeout"}, 504},
		{&upstream.Error{StatusCode: 503, ErrorClass: "server"}, 503},
	}
	for _, c := range cases {
		if got := upstreamCredentialFailureHealthStatus(c.uerr); got != c.want {
			t.Fatalf("health status for %+v = %d, want %d", c.uerr, got, c.want)
		}
	}
}

func TestAdvanceUpstreamFailoverStopsAtAttemptLimit(t *testing.T) {
	up := &models.ChatUpstream{
		TargetId:    "target-high",
		AiKeyId:     "key-high",
		MaxAttempts: 1,
	}
	att := up.NewAttemptRecord("business")
	idx := up.AppendAttempt(att)
	uerr := &upstream.Error{StatusCode: 402, ErrorClass: "quota"}
	if advanceUpstreamFailover(context.Background(), up, uerr, 0, idx, map[string]bool{"key-high": true}) {
		t.Fatal("must not switch when max attempts is reached")
	}
	if got := up.Attempts[idx].FallbackReason; got != "attempt_limit_reached" {
		t.Fatalf("fallback reason = %q, want attempt_limit_reached", got)
	}
}

func TestAdvanceUpstreamFailoverStopsWhenCanceled(t *testing.T) {
	up := &models.ChatUpstream{
		TargetId:    "target-high",
		AiKeyId:     "key-high",
		MaxAttempts: 3,
	}
	att := up.NewAttemptRecord("business")
	idx := up.AppendAttempt(att)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	uerr := &upstream.Error{StatusCode: 404, ErrorClass: "client"}
	if advanceUpstreamFailover(ctx, up, uerr, 0, idx, map[string]bool{"key-high": true}) {
		t.Fatal("must not switch when request context is canceled")
	}
	if got := up.Attempts[idx].FallbackReason; got != "request_canceled" {
		t.Fatalf("fallback reason = %q, want request_canceled", got)
	}
}

func TestAdvanceUpstreamFailoverClientErrorWithoutNextTarget(t *testing.T) {
	up := &models.ChatUpstream{
		TargetId:    "target-high",
		AiKeyId:     "key-high",
		MaxAttempts: 3,
	}
	att := up.NewAttemptRecord("business")
	idx := up.AppendAttempt(att)
	uerr := &upstream.Error{StatusCode: 404, ErrorClass: "client"}
	if advanceUpstreamFailover(context.Background(), up, uerr, 0, idx, map[string]bool{"key-high": true}) {
		t.Fatal("must stop when no fallback target exists")
	}
	if got := up.Attempts[idx].FallbackReason; got != "no_available_credential_or_target" {
		t.Fatalf("fallback reason = %q", got)
	}
}

func TestFillAttemptErrorClassifiesRateLimitAndNetwork(t *testing.T) {
	att := &chatlog.AttemptRecord{}
	fillAttemptError(att, &upstream.Error{
		StatusCode: 429,
		Message:    "rate limit exceeded",
		Body:       []byte(`{"error":{"code":"rate_limit_exceeded","message":"rate limit exceeded"}}`),
		ErrorClass: "rate_limit",
	})
	if att.Outcome != "failure" || att.HttpStatus != 429 || att.ErrorClass != "rate_limit" || att.ErrorMessage != "rate limit exceeded" || att.ResponseBody == "" {
		t.Fatalf("rate limit attempt = %#v", att)
	}

	att = &chatlog.AttemptRecord{}
	fillAttemptError(att, &upstream.Error{
		StatusCode: 502,
		Message:    `Post "http://192.168.6.60:20277/v1/chat/completions": read tcp 10.40.170.210:52076->192.168.6.60:20277: read: connection reset by peer`,
		ErrorClass: "network_error",
	})
	if att.ErrorClass != "network_error" || att.ErrorCode != "network_error" {
		t.Fatalf("network attempt = %#v", att)
	}
	if att.ErrorMessage == "" {
		t.Fatal("expected connection reset message")
	}
}

func TestRecordBuildAttemptFailure(t *testing.T) {
	up := &models.ChatUpstream{TargetId: "target-1", AiModelId: "model-1", UpstreamModel: "moonshot-v1-128k", ProviderKey: "moonshot"}
	uerr := recordBuildAttemptFailure(up, &testBuildError{})
	if uerr == nil || uerr.ErrorClass != "request_error" || len(up.Attempts) != 1 {
		t.Fatalf("uerr=%#v attempts=%#v", uerr, up.Attempts)
	}
	if up.Attempts[0].ErrorCode != "build_request_failed" || up.Attempts[0].Outcome != "failure" {
		t.Fatalf("attempt = %#v", up.Attempts[0])
	}
}

type testBuildError struct{}

func (e *testBuildError) Error() string { return "build failed" }

func TestUpstreamFailureReason(t *testing.T) {
	if got := upstreamFailureReason(&upstream.Error{Message: "account suspended due to insufficient balance"}); got != "account suspended due to insufficient balance" {
		t.Fatalf("message reason = %q", got)
	}
	if got := upstreamFailureReason(&upstream.Error{Body: []byte(`{"error":{"message":"quota exhausted"}}`)}); got != "quota exhausted" {
		t.Fatalf("body reason = %q", got)
	}
	if got := upstreamFailureReason(&upstream.Error{StatusCode: 500}); got != "upstream HTTP 500" {
		t.Fatalf("fallback reason = %q", got)
	}
	if got := upstreamFailureReason(nil); got != "" {
		t.Fatalf("nil reason = %q", got)
	}
}

func TestRecordUpstreamErrorUsesLastFailedAttempt(t *testing.T) {
	rec := &chatlog.Record{Attempts: []chatlog.AttemptRecord{
		{Seq: 1, Stage: "business", Outcome: "failure", ErrorCode: "rate_limit", ErrorClass: "rate_limit", ErrorMessage: "rate limit exceeded", HttpStatus: 429},
		{Seq: 2, Stage: "business", Outcome: "failure", ErrorCode: "network_error", ErrorClass: "network_error", ErrorMessage: "connection reset by peer", HttpStatus: 502},
	}}
	recordUpstreamError(rec, &upstream.Error{StatusCode: 502, Message: "connection reset by peer", ErrorClass: "network_error"})
	if rec.ErrorCode != "network_error" || rec.ErrorClass != "network_error" || rec.ErrorMessage != "connection reset by peer" {
		t.Fatalf("record = %#v", rec)
	}
}
