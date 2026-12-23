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
	"reflect"
	"strings"
	"testing"
)

func assertNoFields(t *testing.T, typ reflect.Type, fields ...string) {
	t.Helper()
	for _, name := range fields {
		if _, ok := typ.FieldByName(name); ok {
			t.Fatalf("%s must not expose removed field %s", typ.Name(), name)
		}
	}
}

func assertHasField(t *testing.T, typ reflect.Type, field string) {
	t.Helper()
	if _, ok := typ.FieldByName(field); !ok {
		t.Fatalf("%s must retain field %s", typ.Name(), field)
	}
}

func TestRefactorAPIContractFields(t *testing.T) {
	legacyRouteFields := []string{
		"Priority", "ModelPattern", "AiProxyNodeId", "RouterEnabled", "RouterBackend",
		"RouterAiProviderId", "RouterAiModelId", "RouterOnUnmatched", "RouterUrl",
		"RouterRoutePath", "RouterTimeoutSeconds", "RouterFallbackPolicy", "RouterPreference",
	}
	for _, typ := range []reflect.Type{
		reflect.TypeOf(AiRoutingCreateInput{}),
		reflect.TypeOf(AiRoutingUpdateInput{}),
		reflect.TypeOf(AiRoutingDetails{}),
		reflect.TypeOf(AiRoutingListInput{}),
	} {
		assertNoFields(t, typ, legacyRouteFields...)
		assertHasField(t, typ, "ModelKey")
	}
	assertNoFields(t, reflect.TypeOf(AiRoutingModelCreateInput{}), "AiProviderId", "ModelPattern", "CostTier", "CapabilityTier")
	assertNoFields(t, reflect.TypeOf(AiRoutingModelUpdateInput{}), "AiProviderId", "ModelPattern", "CostTier", "CapabilityTier")
	assertNoFields(t, reflect.TypeOf(AiRoutingModelDetails{}), "AiProviderId", "ModelPattern", "CostTier", "CapabilityTier")
	assertNoFields(t, reflect.TypeOf(AiKeyCreateInput{}), "Routing")
	assertNoFields(t, reflect.TypeOf(AiKeyUpdateInput{}), "Routing")
	assertNoFields(t, reflect.TypeOf(AiKeyDetails{}), "Routing")
	for _, typ := range []reflect.Type{
		reflect.TypeOf(AiModelCreateInput{}),
		reflect.TypeOf(AiModelUpdateInput{}),
		reflect.TypeOf(AiModelDetails{}),
	} {
		assertNoFields(t, typ, "VisualProviderId", "VisualModelKey", "VisualProviderName", "VisualProviderKey", "VisualActive")
	}
	assertNoFields(t, reflect.TypeOf(SAiModelConfig{}), "Extensions")
	for _, field := range []string{"Key", "Models", "ModelKeys"} {
		assertHasField(t, reflect.TypeOf(AiProviderCreateInput{}), field)
	}
	assertNoFields(t, reflect.TypeOf(AiProviderSetModelsInput{}), "ModelKeys")
	if typ, ok := reflect.TypeOf(AiRoutingModelItem{}).FieldByName("Weight"); !ok || typ.Type.Kind() != reflect.Ptr {
		t.Fatalf("AiRoutingModelItem.Weight must use pointer semantics, got %v", typ.Type)
	}
}

func TestRefactorAPIJSONDoesNotExposeRemovedFields(t *testing.T) {
	payload, err := json.Marshal(AiRoutingDetails{
		ModelKey: "auto",
		Strategy: &AiRouteStrategy{Type: AiRouteStrategyTypePriority},
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	if !strings.Contains(text, `"model_key":"auto"`) {
		t.Fatalf("route details must expose model_key: %s", text)
	}
	for _, removed := range []string{"model_pattern", "router_", "ai_proxy_node_id"} {
		if strings.Contains(text, removed) {
			t.Fatalf("route details JSON leaked removed field %q: %s", removed, text)
		}
	}
}
