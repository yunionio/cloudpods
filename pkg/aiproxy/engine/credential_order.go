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

import "sort"

const defaultCredentialPriority = 100

func credentialPriority(c CredentialView) int {
	if c.Priority <= 0 {
		return defaultCredentialPriority
	}
	return c.Priority
}

// WeightedCredentialPicker orders credentials by priority tiers (smaller
// numeric priority first), then weight without replacement within each tier.
// Non-positive weights are eligible only if all candidates have none.
type WeightedCredentialPicker struct {
	Rand RandSource
}

func (p WeightedCredentialPicker) Order(cands []CredentialView) []CredentialView {
	if len(cands) <= 1 {
		out := make([]CredentialView, len(cands))
		copy(out, cands)
		return out
	}
	randSrc := p.Rand
	if randSrc == nil {
		randSrc = DefaultRandSource{}
	}
	tiers := make(map[int][]CredentialView)
	priorities := make([]int, 0, len(cands))
	for _, c := range cands {
		priority := credentialPriority(c)
		if _, ok := tiers[priority]; !ok {
			priorities = append(priorities, priority)
		}
		tiers[priority] = append(tiers[priority], c)
	}
	sort.Ints(priorities)
	out := make([]CredentialView, 0, len(cands))
	for _, priority := range priorities {
		out = append(out, weightedOrderCredentialTier(tiers[priority], randSrc)...)
	}
	return out
}

func weightedOrderCredentialTier(cands []CredentialView, randSrc RandSource) []CredentialView {
	out := make([]CredentialView, len(cands))
	copy(out, cands)
	if len(out) <= 1 {
		return out
	}
	for i := 0; i < len(out)-1; i++ {
		total := 0
		for j := i; j < len(out); j++ {
			w := out[j].Weight
			if w > 0 {
				total += w
			}
		}
		pick := i
		if total > 0 {
			r := randSrc.Intn(total)
			acc := 0
			for j := i; j < len(out); j++ {
				w := out[j].Weight
				if w <= 0 {
					continue
				}
				acc += w
				if r < acc {
					pick = j
					break
				}
			}
		}
		if pick != i {
			out[i], out[pick] = out[pick], out[i]
		}
	}
	return out
}
