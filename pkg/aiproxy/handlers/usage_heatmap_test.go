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

package handlers

import (
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestBuildUsageHeatmapTimezoneAndStreaks(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, loc)
	end := time.Date(2026, 12, 25, 23, 59, 59, 0, loc)
	records := []chatlog.Record{
		{Timestamp: time.Date(2026, 12, 20, 10, 0, 0, 0, loc), PromptTokens: 10, CompletionTokens: 5, Success: true},
		{Timestamp: time.Date(2026, 12, 21, 10, 0, 0, 0, loc), PromptTokens: 20, CompletionTokens: 5, Success: true},
		// UTC date is 22nd but Asia/Shanghai date is 23rd.
		{Timestamp: time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC), PromptTokens: 30, CompletionTokens: 5, Success: true},
		{Timestamp: time.Date(2026, 12, 23, 11, 0, 0, 0, loc), PromptTokens: 40, CompletionTokens: 5, Success: false},
		{Timestamp: time.Date(2026, 12, 25, 11, 0, 0, 0, loc), PromptTokens: 50, CompletionTokens: 5, Success: true},
	}
	heatmap := buildUsageHeatmap(records, usageFilter{
		Start:    start,
		End:      end,
		Timezone: "Asia/Shanghai",
	}, true)
	if len(heatmap.Days) != 6 {
		t.Fatalf("days=%d want 6", len(heatmap.Days))
	}
	if heatmap.Days[0].Date != "2026-12-20" || heatmap.Days[5].Date != "2026-12-25" {
		t.Fatalf("dates=%+v", heatmap.Days)
	}
	if heatmap.Days[3].Date != "2026-12-23" || heatmap.Days[3].RequestCount != 2 {
		t.Fatalf("timezone bucket=%+v", heatmap.Days[3])
	}
	if heatmap.Days[2].Date != "2026-12-22" || heatmap.Days[2].RequestCount != 0 {
		t.Fatalf("zero-filled day=%+v", heatmap.Days[2])
	}
	if heatmap.Summary.TotalRequests != 5 || heatmap.Summary.ActiveDays != 4 {
		t.Fatalf("summary=%+v", heatmap.Summary)
	}
	if heatmap.Summary.CurrentStreak != 1 || heatmap.Summary.LongestStreak != 2 {
		t.Fatalf("streaks=%+v", heatmap.Summary)
	}
	if !heatmap.Truncated || heatmap.Timezone != "Asia/Shanghai" {
		t.Fatalf("meta=%+v", heatmap)
	}
}

func TestBuildUsageHeatmapCurrentStreakEndingAtWindowEnd(t *testing.T) {
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 23, 23, 59, 59, 0, time.UTC)
	records := []chatlog.Record{
		{Timestamp: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), PromptTokens: 1, Success: true},
		{Timestamp: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC), PromptTokens: 1, Success: true},
		{Timestamp: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), PromptTokens: 1, Success: true},
	}
	heatmap := buildUsageHeatmap(records, usageFilter{Start: start, End: end, Timezone: "UTC"}, false)
	if len(heatmap.Days) != 4 {
		t.Fatalf("days=%d", len(heatmap.Days))
	}
	if heatmap.Summary.CurrentStreak != 1 || heatmap.Summary.LongestStreak != 2 {
		t.Fatalf("summary=%+v", heatmap.Summary)
	}
}

func TestUsageHeatmapResource(t *testing.T) {
	items := aiProxyUsage.List()
	for _, item := range items {
		if item.ID == "heatmap" && item.Path == "/api/v2/ai_proxy_usage/heatmap" {
			return
		}
	}
	t.Fatalf("heatmap resource not registered: %+v", items)
}

func TestBuildUsageHeatmapFromRollupDays(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	start := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC) // 2026-12-25 00:00 +08
	end := time.Date(2026, 12, 25, 15, 59, 59, 0, time.UTC)
	dayMap := map[string]*api.UsageHeatmapDay{
		"2026-12-25": {
			Date:         "2026-12-25",
			RequestCount: 3,
			SuccessCount: 2,
			FailureCount: 1,
			InputTokens:  100,
			OutputTokens: 20,
			TokenCount:   120,
		},
	}
	heatmap := buildUsageHeatmapFromDays(dayMap, usageFilter{Start: start, End: end, Timezone: loc.String()}, false)
	if len(heatmap.Days) != 1 || heatmap.Days[0].Date != "2026-12-25" || heatmap.Days[0].TokenCount != 120 {
		t.Fatalf("days=%+v", heatmap.Days)
	}
	if heatmap.Summary.TotalRequests != 3 || heatmap.Summary.TotalTokens != 120 || heatmap.Summary.ActiveDays != 1 {
		t.Fatalf("summary=%+v", heatmap.Summary)
	}
}

func TestRollupHeatmapSupportedFilters(t *testing.T) {
	if !rollupHeatmapSupported(usageFilter{Provider: "deepseek", Model: "deepseek-v4", APIKeyID: "vk1"}) {
		t.Fatal("expected provider/model/api key filters to use rollups")
	}
	for _, filter := range []usageFilter{
		{Source: "/v1/chat/completions"},
		{AuthIndex: "ak1"},
		{Result: "failed"},
	} {
		if rollupHeatmapSupported(filter) {
			t.Fatalf("expected filter to require logs: %+v", filter)
		}
	}
}
