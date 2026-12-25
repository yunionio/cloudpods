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
	"yunion.io/x/onecloud/pkg/aiproxy/providers/spec"
)

// catalogSeedModel is a known upstream model id for built-in provider_key values.
// ModelKey is the id sent to the upstream API (no "provider/" prefix).
// ContextWindow is 0 when unknown.
type catalogSeedModel struct {
	ModelKey        string
	Description     string
	ContextWindow   int
	InputModalities []string
}

func catalogSeedModelFromSpec(m spec.CatalogModel) catalogSeedModel {
	return catalogSeedModel{
		ModelKey:        m.ModelKey,
		Description:     m.Description,
		ContextWindow:   m.ContextWindow,
		InputModalities: append([]string(nil), m.InputModalities...),
	}
}

// catalogSeedModelsForProvider returns known public model ids for a provider_key.
// Used when creating ai_provider (PostCreate) and connectivity-test catalog fallback.
// Providers without a list return nil and a placeholder model_key "default" is used.
func catalogSeedModelsForProvider(providerKey string) []catalogSeedModel {
	entries := spec.Get(providerKey).CatalogModels()
	if len(entries) == 0 {
		return nil
	}
	out := make([]catalogSeedModel, len(entries))
	for i := range entries {
		out[i] = catalogSeedModelFromSpec(entries[i])
	}
	return out
}

// CatalogSeedDescription returns a known description for modelKey from built-in seed catalogs.
func CatalogSeedDescription(modelKey string) string {
	return spec.CatalogSeedDescription(modelKey)
}

// CatalogContextWindow returns the known context window for modelKey from the
// built-in catalog (seed rows plus extra official ids not yet seeded). 0 means unknown.
// Looks up by model_key across all known catalogs, including offline ones (aliyun qwen
// etc.), so connectivity test / set-models can prefill context_window for custom providers.
func CatalogContextWindow(modelKey string) int {
	return spec.CatalogContextWindow(modelKey)
}

// CatalogSeedInputModalities returns known input modalities for modelKey from the
// built-in seed catalogs. Unknown models return nil.
func CatalogSeedInputModalities(modelKey string) []string {
	return spec.CatalogSeedInputModalities(modelKey)
}
