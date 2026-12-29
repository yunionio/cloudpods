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

package models

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/upstream"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestNormalizeProviderCreateModelsOnlySelected(t *testing.T) {
	models, err := normalizeProviderCreateModels(nil, nil)
	if err != nil || len(models) != 0 {
		t.Fatalf("empty provider create models = %v err=%v, want none", models, err)
	}

	models, err = normalizeProviderCreateModels(
		[]api.AiProviderSetModelSpec{{
			ModelKey:        "gpt-4o",
			Category:        "llm",
			Source:          "upstream",
			InputModalities: []string{"text", "image"},
		}},
		[]string{"gpt-4o-mini", "gpt-4o"},
	)
	if err != nil {
		t.Fatalf("normalize selected models: %v", err)
	}
	got := make([]string, 0, len(models))
	for _, m := range models {
		got = append(got, m.ModelKey)
	}
	if !reflect.DeepEqual(got, []string{"gpt-4o", "gpt-4o-mini"}) {
		t.Fatalf("selected models = %v", got)
	}
	if models[0].Source != api.AiModelSourceUpstream {
		t.Fatalf("explicit model source = %q", models[0].Source)
	}
	if models[1].Source != api.AiModelSourceManual {
		t.Fatalf("model key shorthand source = %q, want manual", models[1].Source)
	}

	if _, err := normalizeProviderCreateModels([]api.AiProviderSetModelSpec{{ModelKey: "m", Source: "unknown"}}, nil); err == nil {
		t.Fatal("invalid model source must be rejected")
	}
}

func TestNormalizeProviderCreateKeyDefaultsAndValidation(t *testing.T) {
	if got, err := normalizeProviderCreateKey(nil, ""); err != nil || got != nil {
		t.Fatalf("nil key = %v err=%v", got, err)
	}
	key, err := normalizeProviderCreateKey(&api.AiProviderCreateKeyInput{
		Secret:           " sk-test ",
		AllowedModelKeys: []string{"m1", " M1 ", "m2"},
		BlockedModelKeys: []string{"bad"},
	}, "")
	if err != nil {
		t.Fatalf("normalize key: %v", err)
	}
	if key.Name != "default" || key.Secret != "sk-test" || key.Priority != AiKeyDefaultPriority || key.Weight != 1 {
		t.Fatalf("normalized key = %+v", key)
	}
	if !reflect.DeepEqual(key.AllowedModelKeys, []string{"m1", "m2"}) {
		t.Fatalf("allowed model keys = %v", key.AllowedModelKeys)
	}
	if !reflect.DeepEqual(key.BlockedModelKeys, []string{"bad"}) {
		t.Fatalf("blocked model keys = %v", key.BlockedModelKeys)
	}

	cases := []api.AiProviderCreateKeyInput{
		{Secret: ""},
		{Secret: "sk", Priority: -1},
		{Secret: "sk", Priority: 1001},
		{Secret: "sk", Weight: -1},
		{Secret: "sk", Weight: 101},
	}
	for _, c := range cases {
		if _, err := normalizeProviderCreateKey(&c, ""); err == nil {
			t.Fatalf("expected invalid key error for %+v", c)
		}
	}
	ok, err := normalizeProviderCreateKey(&api.AiProviderCreateKeyInput{Secret: "sk", Priority: 1, Weight: 100}, "")
	if err != nil || ok.Priority != 1 || ok.Weight != 100 {
		t.Fatalf("boundary key = %+v err=%v", ok, err)
	}
}

func TestNormalizeProviderCreateKeyUsesProviderNameDefault(t *testing.T) {
	key, err := normalizeProviderCreateKey(&api.AiProviderCreateKeyInput{Secret: "sk-test"}, providerDefaultCredentialName("deepseek-prod"))
	if err != nil {
		t.Fatalf("normalize key: %v", err)
	}
	if key.Name != "deepseek-prod-key" {
		t.Fatalf("default key name = %q, want deepseek-prod-key", key.Name)
	}
	custom, err := normalizeProviderCreateKey(&api.AiProviderCreateKeyInput{Name: "primary", Secret: "sk-test"}, providerDefaultCredentialName("deepseek-prod"))
	if err != nil {
		t.Fatalf("normalize explicit key: %v", err)
	}
	if custom.Name != "primary" {
		t.Fatalf("explicit key name = %q, want primary", custom.Name)
	}
	createInput := &api.AiProviderCreateInput{
		ProviderKey: "openai",
		Key:         &api.AiProviderCreateKeyInput{Secret: "sk-test"},
	}
	createInput.GenerateName = "openai-prod"
	bundle, err := normalizeProviderCreateBundleInput(createInput)
	if err != nil {
		t.Fatalf("normalize bundle: %v", err)
	}
	if bundle.Key == nil || bundle.Key.Name != "openai-prod-key" {
		t.Fatalf("bundle default key = %+v", bundle.Key)
	}
}

func TestProviderInitialKeyCreateData(t *testing.T) {
	key, err := normalizeProviderCreateKey(&api.AiProviderCreateKeyInput{
		Name:             "primary",
		Secret:           "sk-test",
		Priority:         10,
		Weight:           80,
		AllowedModelKeys: []string{"m1"},
		BlockedModelKeys: []string{"m2"},
	}, "")
	if err != nil {
		t.Fatalf("normalize key: %v", err)
	}
	dict := buildProviderInitialKeyCreateData("prov-1", key)
	if dict == nil {
		t.Fatal("expected create data")
	}
	if v, _ := dict.GetString("ai_provider_id"); v != "prov-1" {
		t.Fatalf("provider id = %q", v)
	}
	if v, _ := dict.GetString("generate_name"); v != "primary" {
		t.Fatalf("key generate_name = %q", v)
	}
	if dict.Contains("name") {
		t.Fatalf("key create data must rely on generate_name, got %s", dict.String())
	}
	if v, _ := dict.GetString("secret"); v != "sk-test" {
		t.Fatalf("key secret = %q", v)
	}
	if v, _ := dict.Int("priority"); v != 10 {
		t.Fatalf("key priority = %d", v)
	}
	if v, _ := dict.Int("weight"); v != 80 {
		t.Fatalf("key weight = %d", v)
	}
	if v, _ := dict.GetString("source"); v != api.AiKeySourceProviderCreate {
		t.Fatalf("key source = %q", v)
	}
	if v, _ := dict.Bool("enabled"); !v {
		t.Fatal("key should be enabled")
	}
	if !dict.Contains("allowed_model_keys") || !dict.Contains("blocked_model_keys") {
		t.Fatalf("key restrictions missing: %s", dict.String())
	}
	if buildProviderInitialKeyCreateData("prov-1", nil) != nil {
		t.Fatal("nil key should produce nil data")
	}
}

func TestProviderInitialKeyGenerateNameTruncates(t *testing.T) {
	longName := strings.Repeat("a", maxAiKeyNameLen)
	got := providerInitialKeyGenerateName(longName)
	if len(got) != maxAiKeyGenerateBaseLen {
		t.Fatalf("generate name len = %d, want %d", len(got), maxAiKeyGenerateBaseLen)
	}
	if got := providerInitialKeyGenerateName("  "); got != "default" {
		t.Fatalf("blank generate name = %q, want default", got)
	}
}

func TestAiKeySourceHasCreateField(t *testing.T) {
	field, ok := reflect.TypeOf(SAiKey{}).FieldByName("Source")
	if !ok {
		t.Fatal("SAiKey.Source field missing")
	}
	if tag := field.Tag.Get("create"); tag != "optional" {
		t.Fatalf("SAiKey.Source create tag = %q, want optional", tag)
	}
}

func TestProviderCreateBundleInputRoundTrip(t *testing.T) {
	normalized, err := normalizeProviderCreateBundleInput(&api.AiProviderCreateInput{
		ProviderKey: "openai",
		Config: &api.SAiProviderConfig{
			Version: api.AiProviderConfigVersion,
			BaseURL: "https://api.openai.com/v1",
			APIMode: api.ProviderAPIModeOpenAI,
		},
		Key: &api.AiProviderCreateKeyInput{
			Name:             "primary",
			Secret:           "sk-test",
			Priority:         10,
			Weight:           80,
			AllowedModelKeys: []string{"gpt-4o"},
		},
		Models: []api.AiProviderSetModelSpec{{
			ModelKey: "gpt-4o",
			Category: "llm",
			Source:   "upstream",
		}},
	})
	if err != nil {
		t.Fatalf("normalize bundle: %v", err)
	}

	raw := jsonutils.NewDict()
	raw.Set("provider_key", jsonutils.NewString("openai"))
	raw.Set("key", jsonutils.Marshal(normalized.Key))
	raw.Set("models", jsonutils.Marshal(normalized.Models))
	parsedRaw, err := parseProviderCreateBundleInput(raw)
	if err != nil {
		t.Fatalf("parse raw bundle: %v", err)
	}
	if parsedRaw.Key == nil || parsedRaw.Key.Name != "primary" || parsedRaw.Key.Secret != "sk-test" {
		t.Fatalf("parsed raw key = %+v", parsedRaw.Key)
	}
	if len(parsedRaw.Models) != 1 || parsedRaw.Models[0].ModelKey != "gpt-4o" || parsedRaw.Models[0].Source != api.AiModelSourceUpstream {
		t.Fatalf("parsed raw models = %+v", parsedRaw.Models)
	}

	// PostCreate receives the merged ValidateCreateData output, which is marshaled
	// with MarshalAll (all fields, including omitempty ones) before unmarshaling.
	merged := jsonutils.MarshalAll(*normalized).(*jsonutils.JSONDict)
	parsedMerged, err := parseProviderCreateBundleInput(merged)
	if err != nil {
		t.Fatalf("parse merged bundle: %v", err)
	}
	if parsedMerged.Config == nil || parsedMerged.Config.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("parsed merged config = %+v", parsedMerged.Config)
	}
	if parsedMerged.Key == nil || parsedMerged.Key.Name != "primary" || parsedMerged.Key.Secret != "sk-test" {
		t.Fatalf("parsed merged key = %+v", parsedMerged.Key)
	}
	if len(parsedMerged.Models) != 1 || parsedMerged.Models[0].ModelKey != "gpt-4o" || parsedMerged.Models[0].Category != api.ModelCategoryLLM {
		t.Fatalf("parsed merged models = %+v", parsedMerged.Models)
	}
}

func TestNormalizeProviderCreateBundleInputShorthands(t *testing.T) {
	normalized, err := normalizeProviderCreateBundleInput(&api.AiProviderCreateInput{
		Secret:    "sk-short",
		ModelKeys: []string{"m1", "m2"},
	})
	if err != nil {
		t.Fatalf("normalize shorthands: %v", err)
	}
	if normalized.Key == nil || normalized.Key.Secret != "sk-short" || normalized.Key.Name != "default" {
		t.Fatalf("shorthand key = %+v", normalized.Key)
	}
	if normalized.Secret != "" {
		t.Fatalf("shorthand secret should be cleared, got %q", normalized.Secret)
	}
	if len(normalized.Models) != 2 || normalized.Models[0].ModelKey != "m1" || normalized.Models[0].Source != api.AiModelSourceManual {
		t.Fatalf("shorthand models = %+v", normalized.Models)
	}
	if len(normalized.ModelKeys) != 0 {
		t.Fatalf("shorthand model_keys should be cleared, got %v", normalized.ModelKeys)
	}
	if _, err := normalizeProviderCreateBundleInput(&api.AiProviderCreateInput{
		Key: &api.AiProviderCreateKeyInput{Secret: " "},
	}); err == nil {
		t.Fatal("empty key secret must be rejected")
	}
	if _, err := normalizeProviderCreateBundleInput(&api.AiProviderCreateInput{
		Models: []api.AiProviderSetModelSpec{{ModelKey: "m1", Source: "bad"}},
	}); err == nil {
		t.Fatal("invalid model source must be rejected")
	}
}

func TestProviderSummaryKeyUsableRules(t *testing.T) {
	now := time.Now().UTC()
	newKey := func() *SAiKey {
		k := &SAiKey{Secret: "sk", Weight: 1, Priority: 100}
		k.SetEnabled(true)
		return k
	}
	if !keyUsableForProviderSummary(newKey(), now) {
		t.Fatal("active key should be usable")
	}
	disabled := newKey()
	disabled.SetEnabled(false)
	if keyUsableForProviderSummary(disabled, now) {
		t.Fatal("disabled key should not be usable")
	}
	emptySecret := newKey()
	emptySecret.Secret = " "
	if keyUsableForProviderSummary(emptySecret, now) {
		t.Fatal("empty secret key should not be usable")
	}
	invalid := newKey()
	invalid.HealthStatus = HealthStatusInvalid
	if keyUsableForProviderSummary(invalid, now) {
		t.Fatal("invalid key should not be usable")
	}
	quota := newKey()
	quota.HealthStatus = HealthStatusQuotaExhausted
	if keyUsableForProviderSummary(quota, now) {
		t.Fatal("quota key should not be usable")
	}
	cooling := newKey()
	cooling.HealthStatus = HealthStatusCooldown
	cooling.CooldownUntil = now.Add(time.Minute)
	if keyUsableForProviderSummary(cooling, now) {
		t.Fatal("cooling key should not be usable")
	}
	expired := newKey()
	expired.HealthStatus = HealthStatusCooldown
	expired.CooldownUntil = now.Add(-time.Second)
	if !keyUsableForProviderSummary(expired, now) {
		t.Fatal("expired cooldown key should be usable")
	}

	restricted := newKey()
	restricted.AllowedModelKeys = []string{"gpt-4o"}
	if providerHasUsableCredentialFromKeys([]*SAiKey{restricted}, "other", now) {
		t.Fatal("allowed model restriction should exclude model")
	}
	if !providerHasUsableCredentialFromKeys([]*SAiKey{restricted}, "gpt-4o", now) {
		t.Fatal("matching allowed model should be usable")
	}
	restricted.BlockedModelKeys = []string{"gpt-4o"}
	if providerHasUsableCredentialFromKeys([]*SAiKey{restricted}, "gpt-4o", now) {
		t.Fatal("blocked model should override allowed model")
	}
}

func TestNormalizeProviderSetModelsIdempotentSpecs(t *testing.T) {
	specs, err := normalizeProviderModelSpecs(api.AiProviderSetModelsInput{
		Models: []api.AiProviderSetModelSpec{
			{ModelKey: "m1", Source: "catalog"},
			{ModelKey: "m1", Source: "upstream"},
			{ModelKey: "m2"},
		},
	})
	if err != nil {
		t.Fatalf("normalize specs: %v", err)
	}
	if len(specs) != 2 || specs[0].ModelKey != "m1" || specs[0].Source != api.AiModelSourceCatalog || specs[1].Source != api.AiModelSourceManual {
		t.Fatalf("normalized specs = %+v", specs)
	}
}

func TestConnectivityModelMetadata(t *testing.T) {
	embedding := enrichProviderUpstreamModel(api.AiProviderUpstreamModel{ModelKey: "text-embedding-3-small"})
	if embedding.Category != api.ModelCategoryEmbedding || embedding.ContextWindow <= 0 {
		t.Fatalf("embedding metadata = %+v", embedding)
	}
	if len(embedding.InputModalities) != 1 || embedding.InputModalities[0] != "text" {
		t.Fatalf("embedding modalities = %v", embedding.InputModalities)
	}
	if !strings.Contains(strings.ToLower(embedding.Description), "embedding") {
		t.Fatalf("embedding description = %q", embedding.Description)
	}
	vision := enrichProviderUpstreamModel(api.AiProviderUpstreamModel{ModelKey: "qwen-vl-max"})
	if vision.Category != api.ModelCategoryLLM || len(vision.InputModalities) != 2 || vision.InputModalities[1] != "image" {
		t.Fatalf("vision metadata = %+v", vision)
	}
	deepseekFlash := enrichProviderUpstreamModel(api.AiProviderUpstreamModel{ModelKey: "deepseek-flash"})
	if deepseekFlash.Category != api.ModelCategoryLLM ||
		!reflect.DeepEqual(deepseekFlash.InputModalities, []string{"text", "image"}) {
		t.Fatalf("deepseek flash metadata = %+v", deepseekFlash)
	}
	deepseekPro := enrichProviderUpstreamModel(api.AiProviderUpstreamModel{ModelKey: "deepseek-v4-pro"})
	if !reflect.DeepEqual(deepseekPro.InputModalities, []string{"text"}) {
		t.Fatalf("deepseek pro modalities = %v", deepseekPro.InputModalities)
	}
	fromEntries := providerUpstreamModelsFromEntries([]upstream.ModelListEntry{
		{ID: "deepseek-flash"},
		{ID: "deepseek-v4-pro"},
	})
	if len(fromEntries) != 2 ||
		!reflect.DeepEqual(fromEntries[0].InputModalities, []string{"text", "image"}) ||
		!reflect.DeepEqual(fromEntries[1].InputModalities, []string{"text"}) {
		t.Fatalf("deepseek upstream entries metadata = %+v", fromEntries)
	}
}

func TestNormalizeProviderModelSpecsFillsCatalogModalities(t *testing.T) {
	specs, err := normalizeProviderModelSpecs(api.AiProviderSetModelsInput{
		Models: []api.AiProviderSetModelSpec{
			{ModelKey: "deepseek-flash", Category: api.ModelCategoryLLM},
			{ModelKey: "deepseek-v4-flash", Category: api.ModelCategoryLLM, InputModalities: []string{"text"}},
			{ModelKey: "deepseek-v4-pro", Category: api.ModelCategoryLLM},
		},
	})
	if err != nil {
		t.Fatalf("normalize specs: %v", err)
	}
	if !reflect.DeepEqual(specs[0].InputModalities, []string{"text", "image"}) {
		t.Fatalf("deepseek-flash modalities = %v", specs[0].InputModalities)
	}
	if !reflect.DeepEqual(specs[1].InputModalities, []string{"text"}) {
		t.Fatalf("explicit modalities overwritten: %v", specs[1].InputModalities)
	}
	if len(specs[2].InputModalities) != 0 {
		t.Fatalf("deepseek-v4-pro modalities = %v", specs[2].InputModalities)
	}
}
