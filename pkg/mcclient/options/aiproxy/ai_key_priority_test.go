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

func TestAiKeyPriorityCLIOptions(t *testing.T) {
	create := &AiKeyCreateOptions{
		AiProviderId: "prov",
		Secret:       "sk-test",
		Priority:     10,
		Weight:       80,
	}
	params, err := create.Params()
	if err != nil {
		t.Fatalf("create params: %v", err)
	}
	if v, err := params.Int("priority"); err != nil || v != 10 {
		t.Fatalf("create priority = %d err=%v", v, err)
	}
	if v, err := params.Int("weight"); err != nil || v != 80 {
		t.Fatalf("create weight = %d err=%v", v, err)
	}

	priority := 20
	weight := 30
	update := &AiKeyUpdateOptions{Priority: &priority, Weight: &weight}
	params, err = update.Params()
	if err != nil {
		t.Fatalf("update params: %v", err)
	}
	if v, err := params.Int("priority"); err != nil || v != 20 {
		t.Fatalf("update priority = %d err=%v", v, err)
	}
	if v, err := params.Int("weight"); err != nil || v != 30 {
		t.Fatalf("update weight = %d err=%v", v, err)
	}
	omitted, err := (&AiKeyUpdateOptions{}).Params()
	if err != nil {
		t.Fatalf("omitted params: %v", err)
	}
	if omitted.Contains("priority") || omitted.Contains("weight") {
		t.Fatalf("omitted update must not send priority/weight: %s", omitted.String())
	}
	zero := 0
	explicit := &AiKeyUpdateOptions{Priority: &zero, Weight: &zero}
	params, err = explicit.Params()
	if err != nil {
		t.Fatalf("explicit zero params: %v", err)
	}
	if v, err := params.Int("priority"); err != nil || v != 0 {
		t.Fatalf("explicit zero priority = %d err=%v", v, err)
	}
	if v, err := params.Int("weight"); err != nil || v != 0 {
		t.Fatalf("explicit zero weight = %d err=%v", v, err)
	}
}
