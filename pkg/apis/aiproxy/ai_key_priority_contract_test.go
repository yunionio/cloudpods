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
	"reflect"
	"strings"
	"testing"

	"yunion.io/x/jsonutils"
)

func assertIntField(t *testing.T, typ reflect.Type, name string, wantPtr bool) {
	t.Helper()
	f, ok := typ.FieldByName(name)
	if !ok {
		t.Fatalf("%s missing field %s", typ.Name(), name)
	}
	if wantPtr {
		if f.Type.Kind() != reflect.Ptr || f.Type.Elem().Kind() != reflect.Int {
			t.Fatalf("%s.%s must be *int, got %v", typ.Name(), name, f.Type)
		}
	} else if f.Type.Kind() != reflect.Int {
		t.Fatalf("%s.%s must be int, got %v", typ.Name(), name, f.Type)
	}
	if !strings.Contains(f.Tag.Get("json"), strings.ToLower(name)) {
		t.Fatalf("%s.%s json tag = %q", typ.Name(), name, f.Tag.Get("json"))
	}
}

func TestAiKeyPriorityAPIContract(t *testing.T) {
	assertIntField(t, reflect.TypeOf(AiKeyCreateInput{}), "Priority", false)
	assertIntField(t, reflect.TypeOf(AiKeyCreateInput{}), "Weight", false)
	assertIntField(t, reflect.TypeOf(AiKeyUpdateInput{}), "Priority", true)
	assertIntField(t, reflect.TypeOf(AiKeyUpdateInput{}), "Weight", true)
	assertIntField(t, reflect.TypeOf(AiKeyDetails{}), "Priority", false)
	assertIntField(t, reflect.TypeOf(AiKeyDetails{}), "Weight", false)
	assertIntField(t, reflect.TypeOf(AiKeyListInput{}), "Priority", false)
	assertIntField(t, reflect.TypeOf(AiKeyListInput{}), "Weight", false)
}
func TestAiKeyUpdateInputDistinguishesOmittedAndExplicitZero(t *testing.T) {
	omitted := jsonutils.Marshal(AiKeyUpdateInput{})
	if omitted.Contains("priority") || omitted.Contains("weight") {
		t.Fatalf("omitted update must not include priority/weight: %s", omitted.String())
	}
	zero := 0
	explicit := jsonutils.Marshal(AiKeyUpdateInput{Priority: &zero, Weight: &zero})
	if !explicit.Contains("priority") || !explicit.Contains("weight") {
		t.Fatalf("explicit zero update must include priority/weight: %s", explicit.String())
	}
	if v, err := explicit.Int("priority"); err != nil || v != 0 {
		t.Fatalf("explicit priority = %d err=%v", v, err)
	}
	if v, err := explicit.Int("weight"); err != nil || v != 0 {
		t.Fatalf("explicit weight = %d err=%v", v, err)
	}
}
