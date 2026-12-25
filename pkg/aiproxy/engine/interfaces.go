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
	"math/rand"
	"time"
)

// APIKeyStore authenticates a client API key secret.
type APIKeyStore interface {
	Authenticate(ctx context.Context, secret string) (*APIKeyView, error)
}

// RouteStore reads route/target/credential configuration. Implemented by models.
type RouteStore interface {
	FindRoute(ctx context.Context, projectID, name string) (*RouteView, error)
	ListTargets(ctx context.Context, routeID string) ([]TargetView, error)
	ListCredentials(ctx context.Context, providerID, modelKey string) ([]CredentialView, error)
}

// TargetSelector selects and orders targets for a strategy. Registered by strategy type.
type TargetSelector interface {
	Select(ctx context.Context, route RouteView, req RequestView, targets []TargetView) (Selection, error)
}

// CredentialPicker orders eligible credentials for weighted load balancing.
type CredentialPicker interface {
	Order(cands []CredentialView) []CredentialView
}

// RandSource is the injectable randomness required by weighted selection.
type RandSource interface {
	Intn(n int) int
}

// DefaultRandSource adapts math/rand.Intn to RandSource.
type DefaultRandSource struct{}

func (DefaultRandSource) Intn(n int) int { return rand.Intn(n) }

// UpstreamInvoker executes one upstream call. Implemented by provider adapters.
type UpstreamInvoker interface {
	Invoke(ctx context.Context, attempt AttemptRequest) (*AttemptResult, error)
}

// DecisionBackend selects one candidate target. Implemented by decision protocol adapters.
type DecisionBackend interface {
	Decide(ctx context.Context, in DecisionInput) (*DecisionOutput, error)
}

// ErrorClassifier maps an upstream error to the normalized error class.
// Implemented by provider adapters; the engine never inspects error strings.
type ErrorClassifier interface {
	Classify(err error) ErrorClass
}

// HealthStore persists credential/strategy health transitions.
type HealthStore interface {
	MarkSuccess(ctx context.Context, scopeType, scopeID string, attemptStartedAt time.Time) error
	MarkFailure(ctx context.Context, scopeType, scopeID string, class ErrorClass, until time.Time, requestID string) (HealthEvent, error)
}

// Limiter checks admission limits before executing a request.
type Limiter interface {
	Admit(ctx context.Context, apiKeyID string, now time.Time) error
}

// RouteHealthStore persists route strategy health transitions.
type RouteHealthStore interface {
	MarkSuccess(ctx context.Context, routeID string, attemptStartedAt time.Time) error
	MarkFailure(ctx context.Context, routeID, reason, requestID string) error
}

// UsageSettler settles one request idempotently (ai_usage_ledger transaction).
type UsageSettler interface {
	Settle(ctx context.Context, entry LedgerEntry) error
}

// RequestRecorder appends asynchronous observability records.
type RequestRecorder interface {
	Record(ctx context.Context, rec RequestRecord) error
}

// Clock is the injectable time source.
type Clock interface {
	Now() time.Time
}

// SystemClock uses the real wall clock.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }
