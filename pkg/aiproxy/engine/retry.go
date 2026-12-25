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

// FailureAction describes the credential/strategy action for an upstream failure.
type FailureAction struct {
	// MarkInvalid disables the credential until manual recovery.
	MarkInvalid bool
	// Cooldown is the short cooldown duration (0 = none).
	Cooldown time.Duration
	// Retry indicates whether to try another credential/target.
	Retry bool
}

var failureMatrix = map[ErrorClass]FailureAction{
	ErrorClassAuth:      {MarkInvalid: true, Retry: true},
	ErrorClassRateLimit: {Cooldown: 30 * time.Second, Retry: true},
	ErrorClassQuota:     {MarkInvalid: true, Retry: true},
	ErrorClassTimeout:   {Cooldown: 30 * time.Second, Retry: true},
	ErrorClassServer:    {Cooldown: 30 * time.Second, Retry: true},
	ErrorClassClient:    {Retry: false},
}

// FailureActionFor returns the normalized action for an error class.
func FailureActionFor(class ErrorClass) FailureAction {
	if action, ok := failureMatrix[class]; ok {
		return action
	}
	return FailureAction{}
}
