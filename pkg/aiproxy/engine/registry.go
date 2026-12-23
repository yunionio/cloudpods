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
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	selectorMu sync.RWMutex
	selectors  = map[string]TargetSelector{}
)

// RegisterTargetSelector registers a selector for a strategy type.
func RegisterTargetSelector(strategyType string, selector TargetSelector) error {
	key := strings.ToLower(strings.TrimSpace(strategyType))
	if key == "" {
		return fmt.Errorf("target selector type is empty")
	}
	if selector == nil {
		return fmt.Errorf("target selector %q is nil", key)
	}
	selectorMu.Lock()
	defer selectorMu.Unlock()
	selectors[key] = selector
	return nil
}

// GetTargetSelector returns the registered selector for a strategy type.
func GetTargetSelector(strategyType string) (TargetSelector, error) {
	key := strings.ToLower(strings.TrimSpace(strategyType))
	selectorMu.RLock()
	selector, ok := selectors[key]
	selectorMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unsupported strategy type %q", strategyType)
	}
	return selector, nil
}

// RegisteredTargetSelectors lists registered selector types (for diagnostics/tests).
func RegisteredTargetSelectors() []string {
	selectorMu.RLock()
	out := make([]string, 0, len(selectors))
	for k := range selectors {
		out = append(out, k)
	}
	selectorMu.RUnlock()
	sort.Strings(out)
	return out
}
