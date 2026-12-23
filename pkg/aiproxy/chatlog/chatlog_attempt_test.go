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

package chatlog

import "testing"

func TestRecordAttemptHelpers(t *testing.T) {
	rec := &Record{}
	if got := rec.BusinessAttemptCount(); got != 1 {
		t.Fatalf("legacy business attempts = %d, want 1", got)
	}
	rec.Attempts = []AttemptRecord{
		{Seq: 1, Stage: "resolve", Outcome: "skipped", ErrorClass: "credential_cooldown"},
		{Seq: 2, Stage: "business", Outcome: "failure", ErrorCode: "rate_limit", HttpStatus: 429},
		{Seq: 3, Stage: "business", Outcome: "success"},
	}
	if got := rec.BusinessAttemptCount(); got != 2 {
		t.Fatalf("business attempts = %d, want 2", got)
	}
	last := rec.LastFailedAttempt()
	if last == nil || last.Seq != 2 || last.ErrorCode != "rate_limit" {
		t.Fatalf("last failed attempt = %#v", last)
	}
	rec.Attempts = rec.Attempts[:0]
	if rec.LastFailedAttempt() != nil {
		t.Fatal("expected no failed attempt")
	}
}
