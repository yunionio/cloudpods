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

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProviderCreateInputSupportsInitialKeyAndModels(t *testing.T) {
	payload, err := json.Marshal(AiProviderCreateInput{
		ProviderKey: ProviderKeyOpenAI,
		Key: &AiProviderCreateKeyInput{
			Name:     "primary",
			Secret:   "sk-test",
			Priority: 10,
			Weight:   80,
		},
		Models:    []AiProviderSetModelSpec{{ModelKey: "gpt-4o", Category: ModelCategoryLLM, Source: AiModelSourceUpstream}},
		ModelKeys: []string{"gpt-4o-mini"},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, want := range []string{`"key"`, `"secret":"sk-test"`, `"priority":10`, `"weight":80`, `"models"`, `"model_keys"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("provider create payload missing %s: %s", want, text)
		}
	}
}

func TestProviderDetailsAndSetModelsOutputContract(t *testing.T) {
	payload, err := json.Marshal(AiProviderDetails{
		ModelCount:        3,
		EnabledModelCount: 2,
		KeyCount:          2,
		UsableKeyCount:    1,
		Incomplete:        false,
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, want := range []string{`"model_count":3`, `"enabled_model_count":2`, `"key_count":2`, `"usable_key_count":1`, `"incomplete":false`} {
		if !strings.Contains(text, want) {
			t.Fatalf("provider details missing %s: %s", want, text)
		}
	}
	outPayload, err := json.Marshal(AiProviderSetModelsOutput{Added: []string{"m1"}, Skipped: []string{"m2"}, AddedCount: 1, SkippedCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	outText := string(outPayload)
	for _, want := range []string{`"added":["m1"]`, `"skipped":["m2"]`, `"added_count":1`, `"skipped_count":1`} {
		if !strings.Contains(outText, want) {
			t.Fatalf("set-models output missing %s: %s", want, outText)
		}
	}
}
