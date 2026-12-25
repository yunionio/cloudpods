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
	"context"
	"sort"
)

// PrioritySelector orders targets by priority tier and weighted random within a tier.
type PrioritySelector struct {
	Rand RandSource
}

func (s PrioritySelector) Select(ctx context.Context, route RouteView, req RequestView, targets []TargetView) (Selection, error) {
	eligible := make([]TargetView, 0, len(targets))
	for _, t := range targets {
		if t.Enabled {
			eligible = append(eligible, t)
		}
	}
	tiers := make(map[int][]TargetView)
	keys := make([]int, 0)
	for _, t := range eligible {
		if _, ok := tiers[t.Priority]; !ok {
			keys = append(keys, t.Priority)
		}
		tiers[t.Priority] = append(tiers[t.Priority], t)
	}
	sort.Ints(keys)
	ordered := make([]TargetView, 0, len(eligible))
	rng := s.Rand
	if rng == nil {
		rng = DefaultRandSource{}
	}
	for _, p := range keys {
		ordered = append(ordered, weightedOrderTargets(tiers[p], rng)...)
	}
	return Selection{Targets: ordered}, nil
}

func weightedOrderTargets(in []TargetView, rng RandSource) []TargetView {
	out := make([]TargetView, len(in))
	copy(out, in)
	for i := 0; i < len(out)-1; i++ {
		total := 0
		for j := i; j < len(out); j++ {
			if out[j].Weight > 0 {
				total += out[j].Weight
			}
		}
		pick := i
		if total > 0 {
			r := rng.Intn(total)
			acc := 0
			for j := i; j < len(out); j++ {
				if out[j].Weight <= 0 {
					continue
				}
				acc += out[j].Weight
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

func init() {
	_ = RegisterTargetSelector(StrategyTypePriority, PrioritySelector{})
}
