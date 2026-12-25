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

import "testing"

func TestNormalizeAiRouteStrategy(t *testing.T) {
	s, err := NormalizeAiRouteStrategy(nil)
	if err != nil || s.Type != AiRouteStrategyTypePriority || s.MaxAttempts != 3 {
		t.Fatalf("default strategy = %+v err=%v", s, err)
	}
	s, err = NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "decision", ModelID: "m1"})
	if err != nil {
		t.Fatalf("decision: %v", err)
	}
	if s.Preference != AiRoutingRouterPreferenceBalanced || s.TimeoutSeconds != 3 || s.OnError != AiRouteStrategyOnErrorPriority || s.MaxAttempts != 3 {
		t.Fatalf("decision defaults = %+v", s)
	}
	if _, err := NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "decision"}); err == nil {
		t.Fatal("decision without model_id must fail")
	}
	if _, err := NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "priority", MaxAttempts: 9}); err == nil {
		t.Fatal("max_attempts=9 must fail")
	}
	if _, err := NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "decision", ModelID: "m", TimeoutSeconds: 31}); err == nil {
		t.Fatal("timeout_seconds=31 must fail")
	}
	if _, err := NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "decision", ModelID: "m", OnError: "bogus"}); err == nil {
		t.Fatal("invalid on_error must fail")
	}
	if _, err := NormalizeAiRouteStrategy(&AiRouteStrategy{Type: "bogus"}); err == nil {
		t.Fatal("invalid type must fail")
	}
}
