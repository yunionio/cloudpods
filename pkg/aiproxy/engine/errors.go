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

import "time"

// ErrorClass is the provider-adapter normalized failure category.
type ErrorClass string

const (
	ErrorClassAuth      ErrorClass = "auth"
	ErrorClassRateLimit ErrorClass = "rate_limit"
	ErrorClassQuota     ErrorClass = "quota"
	ErrorClassTimeout   ErrorClass = "timeout"
	ErrorClassServer    ErrorClass = "server"
	ErrorClassClient    ErrorClass = "client"
	ErrorClassDecision  ErrorClass = "decision"
	ErrorClassInternal  ErrorClass = "internal"
)

// External error codes. Internal reasons are recorded only in request logs.
const (
	ErrCodeInvalidAPIKey        = "invalid_api_key"
	ErrCodeAPIKeyExpired        = "api_key_expired"
	ErrCodeAPIKeyRevoked        = "api_key_revoked"
	ErrCodeModelNotFound        = "model_not_found"
	ErrCodeEndpointNotSupported = "endpoint_not_supported"
	ErrCodeInvalidRequest       = "invalid_request"
	ErrCodeMaxTokensExceeded    = "max_tokens_exceeded"
	ErrCodeRateLimitExceeded    = "rate_limit_exceeded"
	ErrCodeQuotaExceeded        = "quota_exceeded"
	ErrCodeModelUnavailable     = "model_unavailable"
	ErrCodeDecisionFailed       = "decision_failed"
	ErrCodeUpstreamError        = "upstream_error"
	ErrCodeUpstreamTimeout      = "upstream_timeout"
	ErrCodeInternalError        = "internal_error"
)

type errorCodeMeta struct {
	status    int
	retryable bool
}

var errorCodeTable = map[string]errorCodeMeta{
	ErrCodeInvalidAPIKey:        {status: 401},
	ErrCodeAPIKeyExpired:        {status: 401},
	ErrCodeAPIKeyRevoked:        {status: 401},
	ErrCodeModelNotFound:        {status: 404},
	ErrCodeEndpointNotSupported: {status: 400},
	ErrCodeInvalidRequest:       {status: 400},
	ErrCodeMaxTokensExceeded:    {status: 400},
	ErrCodeRateLimitExceeded:    {status: 429, retryable: true},
	ErrCodeQuotaExceeded:        {status: 429, retryable: true},
	ErrCodeModelUnavailable:     {status: 503, retryable: true},
	ErrCodeDecisionFailed:       {status: 502, retryable: true},
	ErrCodeUpstreamError:        {status: 502, retryable: true},
	ErrCodeUpstreamTimeout:      {status: 504, retryable: true},
	ErrCodeInternalError:        {status: 500, retryable: true},
}

// HTTPStatus returns the public HTTP status for an error code.
func HTTPStatus(code string) int {
	if meta, ok := errorCodeTable[code]; ok {
		return meta.status
	}
	return 500
}

// Retryable reports whether a client may retry an error code.
func Retryable(code string) bool {
	return errorCodeTable[code].retryable
}

// PublicError is an external-facing error with a fixed code/status and internal reason.
type PublicError struct {
	Code       string
	Message    string
	Reason     string
	RetryAfter int
	ResetAt    time.Time
}

func (e *PublicError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

// NewPublicError creates a PublicError with the table HTTP status.
func NewPublicError(code, message string) *PublicError {
	return &PublicError{Code: code, Message: message}
}
