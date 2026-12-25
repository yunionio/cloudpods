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

package engine

import (
	"context"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"
)

// ExecutionResult is the outcome of Execute including the full attempt chain.
type ExecutionResult struct {
	Target        TargetView
	Credential    CredentialView
	Result        *AttemptResult
	Attempts      []AttemptRecord
	AttemptsCount int
	FallbackCount int
	Error         error
}

// AttemptRecord describes one business upstream attempt.
type AttemptRecord struct {
	Seq            int
	Stage          string
	TargetID       string
	CredentialID   string
	Outcome        string
	ErrorClass     ErrorClass
	StatusCode     int
	LatencyMs      int64
	FallbackReason string
}

// Executor runs target/credential fallback according to the failure matrix.
type Executor struct {
	Upstream UpstreamInvoker
	Health   HealthStore
	Clock    Clock
	// DefaultRequestTimeout is used when strategy.request_timeout_seconds is 0.
	DefaultRequestTimeout time.Duration
}

// Execute performs business upstream calls until success, client error, or max_attempts.
func (e *Executor) Execute(ctx context.Context, plan *RequestPlan, req AttemptRequest) (*ExecutionResult, error) {
	if plan == nil || plan.Route.ID == "" {
		return nil, errors.Wrap(errors.Error("nil request plan"), "Executor.Execute")
	}
	if e == nil || e.Upstream == nil {
		return nil, errors.Wrap(errors.Error("executor upstream invoker is nil"), "Executor.Execute")
	}
	maxAttempts := plan.Route.Strategy.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	timeout := e.DefaultRequestTimeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if sec := plan.Route.Strategy.RequestTimeoutSeconds; sec > 0 {
		timeout = time.Duration(sec) * time.Second
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out := &ExecutionResult{}
	var lastErr error
	attemptSeq := 0
	lastFallbackReason := ""
	for _, target := range plan.Targets {
		creds := plan.Credentials[target.ID]
		for _, cred := range creds {
			if attemptSeq >= maxAttempts {
				out.Error = lastErr
				return out, lastErr
			}
			if execCtx.Err() != nil {
				lastErr = NewPublicError(ErrCodeUpstreamTimeout, "request timed out")
				out.Error = lastErr
				return out, lastErr
			}
			attemptSeq++
			startedAt := time.Now().UTC()
			if e.Clock != nil {
				startedAt = e.Clock.Now().UTC()
			}
			attemptReq := req
			attemptReq.Route = plan.Route
			attemptReq.Target = target
			attemptReq.Credential = cred
			attemptReq.Attempt = attemptSeq
			attemptReq.Stage = "business"
			if attemptReq.RequestID == "" {
				attemptReq.RequestID = plan.Route.ID
			}
			res, err := e.Upstream.Invoke(execCtx, attemptReq)
			rec := AttemptRecord{
				Seq:            attemptSeq,
				Stage:          "business",
				TargetID:       target.ID,
				CredentialID:   cred.ID,
				FallbackReason: lastFallbackReason,
			}
			if err != nil && res == nil {
				res = &AttemptResult{Error: err.Error(), ErrorClass: ErrorClassServer}
			}
			if res == nil {
				res = &AttemptResult{ErrorClass: ErrorClassInternal}
			}
			rec.StatusCode = res.StatusCode
			rec.ErrorClass = res.ErrorClass
			rec.LatencyMs = res.LatencyMs
			if err == nil && isSuccessResult(res) {
				rec.Outcome = "success"
				out.Attempts = append(out.Attempts, rec)
				out.AttemptsCount = attemptSeq
				out.Target = target
				out.Credential = cred
				out.Result = res
				if e.Health != nil && cred.ID != "" {
					_ = e.Health.MarkSuccess(execCtx, "key", cred.ID, startedAt)
				}
				return out, nil
			}
			rec.Outcome = "failure"
			lastErr = mapAttemptResultError(res, err)
			class := res.ErrorClass
			if class == "" {
				class = ErrorClassServer
			}
			if class == ErrorClassClient {
				out.Attempts = append(out.Attempts, rec)
				out.AttemptsCount = attemptSeq
				out.Target = target
				out.Credential = cred
				out.Result = res
				out.Error = NewPublicError(ErrCodeInvalidRequest, "invalid upstream request")
				return out, out.Error
			}
			action := FailureActionFor(class)
			now := startedAt
			if e.Clock != nil {
				now = e.Clock.Now().UTC()
			}
			if e.Health != nil && cred.ID != "" && (action.MarkInvalid || action.Cooldown > 0) {
				until := time.Time{}
				if action.Cooldown > 0 {
					until = now.Add(action.Cooldown)
				}
				_, _ = e.Health.MarkFailure(execCtx, "key", cred.ID, class, until, attemptReq.RequestID)
			}
			out.Attempts = append(out.Attempts, rec)
			lastFallbackReason = string(class)
			if !action.Retry {
				break
			}
		}
		if attemptSeq >= maxAttempts {
			break
		}
	}
	out.AttemptsCount = attemptSeq
	out.Error = lastErr
	if out.Error == nil {
		out.Error = NewPublicError(ErrCodeModelUnavailable, "no available target")
	}
	return out, out.Error
}

func isSuccessResult(res *AttemptResult) bool {
	if res == nil {
		return false
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return true
	}
	return res.StatusCode == 0 && res.ErrorClass == "" && res.Error == ""
}

func mapAttemptResultError(res *AttemptResult, err error) error {
	if res != nil {
		switch res.ErrorClass {
		case ErrorClassTimeout:
			return NewPublicError(ErrCodeUpstreamTimeout, "upstream timeout")
		case ErrorClassClient:
			return NewPublicError(ErrCodeInvalidRequest, "invalid upstream request")
		case ErrorClassInternal:
			return NewPublicError(ErrCodeInternalError, "internal error")
		case ErrorClassAuth, ErrorClassRateLimit, ErrorClassQuota:
			return NewPublicError(ErrCodeModelUnavailable, "no available upstream credential")
		default:
			if res.StatusCode >= 200 && res.StatusCode < 300 {
				return nil
			}
			return NewPublicError(ErrCodeUpstreamError, "upstream error")
		}
	}
	msg := ""
	if err != nil {
		msg = strings.TrimSpace(err.Error())
	}
	_ = msg
	return NewPublicError(ErrCodeUpstreamError, "upstream error")
}
