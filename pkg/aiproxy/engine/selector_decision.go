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
	"fmt"
	"strings"
)

// DecisionSelector asks a DecisionBackend to pick one target, with priority fallback.
type DecisionSelector struct {
	Backend DecisionBackend
	Rand    RandSource
}

func (s DecisionSelector) Select(ctx context.Context, route RouteView, req RequestView, targets []TargetView) (Selection, error) {
	eligible := filterDecisionCandidates(route, targets)
	if len(eligible) == 0 {
		return Selection{}, fmt.Errorf("decision selector: no eligible targets")
	}
	if s.Backend == nil {
		return s.fallback(ctx, route, req, eligible, Selection{
			SkippedReason: "decision backend unavailable",
		}, fmt.Errorf("decision backend unavailable"))
	}
	candidates := buildDecisionCandidates(eligible)
	out, err := s.Backend.Decide(ctx, DecisionInput{
		Route:      route,
		Request:    req,
		Candidates: candidates,
		Preference: route.Strategy.Preference,
		TimeoutSec: route.Strategy.TimeoutSeconds,
	})
	if err != nil || out == nil {
		return s.fallback(ctx, route, req, eligible, Selection{}, err)
	}
	var chosen *TargetView
	for i := range eligible {
		if eligible[i].ID == out.TargetID {
			chosen = &eligible[i]
			break
		}
	}
	if chosen == nil && strings.TrimSpace(out.Label) != "" {
		for i := range candidates {
			if strings.EqualFold(candidates[i].Label, out.Label) {
				for j := range eligible {
					if eligible[j].ID == candidates[i].TargetID {
						chosen = &eligible[j]
						break
					}
				}
				break
			}
		}
	}
	if chosen == nil {
		return s.fallback(ctx, route, req, eligible, Selection{}, fmt.Errorf("decision selected unknown target"))
	}

	restSel, _ := PrioritySelector{Rand: s.Rand}.Select(ctx, route, req, removeTarget(eligible, chosen.ID))
	ordered := append([]TargetView{*chosen}, restSel.Targets...)
	sel := Selection{
		Targets:       ordered,
		DecisionModel: route.Strategy.ModelID,
		Reason:        out.Reason,
		Confidence:    out.Confidence,
		LatencyMs:     out.LatencyMs,
	}
	return sel, nil
}

func (s DecisionSelector) fallback(ctx context.Context, route RouteView, req RequestView, targets []TargetView, sel Selection, cause error) (Selection, error) {
	if route.Strategy.OnError == StrategyOnErrorFail {
		return sel, cause
	}
	fallback, err := PrioritySelector{Rand: s.Rand}.Select(ctx, route, req, targets)
	if err != nil {
		return sel, err
	}
	fallback.SkippedReason = "decision_fallback:" + errString(cause)
	return fallback, nil
}

func errString(err error) string {
	if err == nil {
		return "unknown"
	}
	return err.Error()
}

func filterDecisionCandidates(route RouteView, targets []TargetView) []TargetView {
	out := make([]TargetView, 0, len(targets))
	for _, t := range targets {
		if !t.Enabled {
			continue
		}
		if route.Strategy.ModelID != "" && t.ModelID == route.Strategy.ModelID {
			continue
		}
		out = append(out, t)
	}
	return out
}

func buildDecisionCandidates(targets []TargetView) []DecisionCandidate {
	out := make([]DecisionCandidate, 0, len(targets))
	seen := make(map[string]int, len(targets))
	for _, t := range targets {
		label := strings.TrimSpace(t.ModelKey)
		if label == "" {
			label = t.ID
		}
		key := strings.ToLower(label)
		if seen[key] > 0 {
			suffix := t.ID
			if len(suffix) > 8 {
				suffix = suffix[:8]
			}
			label = label + "#" + suffix
		}
		seen[key]++
		out = append(out, DecisionCandidate{
			TargetID: t.ID,
			Label:    label,
			Priority: t.Priority,
		})
	}
	return out
}

func removeTarget(targets []TargetView, id string) []TargetView {
	out := make([]TargetView, 0, len(targets))
	for _, t := range targets {
		if t.ID != id {
			out = append(out, t)
		}
	}
	return out
}
