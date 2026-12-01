// Copyright 2026 Yunion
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

package dashboardcodegen

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestPreflightMonitorMissing(t *testing.T) {
	in := api.DashboardPanelGenerateInput{
		Prompt: `{"需求描述":"看一下监控排行","宽":400,"高":200,"语言":"中文"}`,
	}
	r := Preflight(in)
	if r.Ready {
		t.Fatalf("expected needs_input for vague monitor prompt")
	}
	if len(r.Questions) == 0 {
		t.Fatalf("expected questions")
	}
	if r.Questions[0].Type != "hint" {
		t.Fatalf("expected hint type, got %q", r.Questions[0].Type)
	}
}

func TestPreflightMonitorCompleteInDesc(t *testing.T) {
	in := api.DashboardPanelGenerateInput{
		Prompt: `{"需求描述":"虚拟机 CPU 利用率近 6 小时时序折线图，按末点值 Top5","宽":400,"高":200,"语言":"中文"}`,
	}
	r := Preflight(in)
	if !r.Ready {
		t.Fatalf("expected ready for explicit monitor prompt, questions %#v", r.Questions)
	}
}

func TestPreflightMonitorMissingDisplayCount(t *testing.T) {
	in := api.DashboardPanelGenerateInput{
		Prompt: `{"需求描述":"虚拟机 CPU 利用率近 6 小时时序折线图","宽":400,"高":200,"语言":"中文"}`,
	}
	r := Preflight(in)
	if r.Ready {
		t.Fatal("expected needs_input without display count / topN / show all")
	}
	found := false
	for _, q := range r.Questions {
		if q.ID == "shape4_display_count" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected shape4_display_count question, got %#v", r.Questions)
	}
}

func TestPreflightMonitorShowAll(t *testing.T) {
	in := api.DashboardPanelGenerateInput{
		Prompt: `{"需求描述":"宿主机 CPU 利用率排行列表，展示全部","宽":400,"高":200,"语言":"中文"}`,
	}
	r := Preflight(in)
	if !r.Ready {
		t.Fatalf("expected ready with 展示全部, questions %#v", r.Questions)
	}
}

func TestPreflightScopeResources(t *testing.T) {
	in := api.DashboardPanelGenerateInput{
		Prompt: `{"需求描述":"各项目虚拟机数量分布柱状图","宽":400,"高":200,"语言":"中文"}`,
	}
	r := Preflight(in)
	if !r.Ready {
		t.Fatalf("should be ready for clear shape3: %#v", r.Questions)
	}
}
