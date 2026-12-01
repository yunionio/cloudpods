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
	"encoding/json"
	"regexp"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

var (
	reMonitorTopN    = regexp.MustCompile(`(?i)(?:top\s*\d+|topn|前\s*\d+|排名第?\s*\d+)`)
	reMonitorLimitN  = regexp.MustCompile(`(?:只展示|仅展示|最多展示|最多|限制展示|限制|展示)\s*\d+\s*(?:条|个|台|线|序列)?`)
	reMonitorLineLim = regexp.MustCompile(`\d+\s*条线`)
)

const (
	intentShape1 = 1
	intentShape2 = 2
	intentShape3 = 3
	intentShape4 = 4
	intentShape5 = 5
)

type promptPayload struct {
	Description string `json:"需求描述"`
	Width       int    `json:"宽"`
	Height      int    `json:"高"`
	Language    string `json:"语言"`
}

// PreflightResult carries either readiness or questions for the client.
type PreflightResult struct {
	Ready          bool
	Message        string
	Questions      []api.DashboardPanelClarifyQuestion
	EnrichedPrompt string
	DetectedIntent int
	EffectiveDesc  string
}

func parsePromptPayload(prompt string) promptPayload {
	raw := strings.TrimSpace(prompt)
	var p promptPayload
	if raw == "" {
		return p
	}
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		p.Description = raw
		return p
	}
	if strings.TrimSpace(p.Description) == "" {
		p.Description = raw
	}
	return p
}

func containsAny(hay string, needles []string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(hay, n) {
			return true
		}
	}
	return false
}

var answerAppendLabels = map[string]string{
	"intent":               "数据意图",
	"shape3_resource":      "资源类型",
	"shape3_dimension":     "分布维度",
	"quota_view":           "配额展示",
	"shape4_target":        "监控对象",
	"shape4_metric":        "监控指标",
	"shape4_view":          "展示形式",
	"shape4_display_count": "展示条数",
	"usage_focus":          "用量侧重",
}

func monitorShowAllSpecified(desc string) bool {
	d := strings.ToLower(desc)
	return containsAny(d, []string{
		"展示全部", "显示全部", "全部展示", "所有序列", "所有主机", "不限制条数", "不限制数量",
		"完整展示", "全量展示", "show all", "all series",
	})
}

// monitorDisplayCountSpecified 用户已说明：全部、TopN（含 N）、或明确的「只展示 N 条」。
func monitorDisplayCountSpecified(desc string) bool {
	if monitorShowAllSpecified(desc) {
		return true
	}
	if reMonitorTopN.MatchString(desc) {
		return true
	}
	if reMonitorLimitN.MatchString(desc) {
		return true
	}
	if reMonitorLineLim.MatchString(desc) {
		return true
	}
	return false
}

func mergeAnswersIntoDescription(desc string, answers map[string]string) string {
	if len(answers) == 0 {
		return strings.TrimSpace(desc)
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(desc))
	for id, val := range answers {
		val = strings.TrimSpace(val)
		if val == "" {
			continue
		}
		label := answerAppendLabels[id]
		if label == "" {
			label = id
		}
		if b.Len() > 0 {
			b.WriteString("；")
		}
		b.WriteString(label)
		b.WriteString("：")
		b.WriteString(val)
	}
	return b.String()
}

func rebuildPromptJSON(p promptPayload, description string) string {
	p.Description = description
	out, err := json.Marshal(p)
	if err != nil {
		return description
	}
	return string(out)
}

func detectIntent(desc string) (int, bool) {
	d := strings.ToLower(desc)

	monitor := 0
	if containsAny(d, []string{"监控", "利用率", "时序", "telegraf", "趋势", "折线", "热力", "bps", "usage_active", "used_percent", "vm_cpu", "vm_mem", "vm_disk", "vm_netio", "unifiedmonitor", "agent_cpu", "agent_mem"}) {
		monitor++
	}
	if containsAny(d, []string{"cpu使用率", "cpu 使用率", "内存使用率", "磁盘使用率", "网络流量", "读写速率", "io速率", "agent"}) {
		monitor += 2
	}

	dist := 0
	if containsAny(d, []string{"各域", "各项目", "资源数量", "数量分布", "数量排行", "占用最多", "谁最多", "租户分布", "项目分布", "域分布", "scope-resources", "res_count", "库存台数"}) {
		dist++
	}
	if containsAny(d, []string{"虚拟机数量", "磁盘数量", "网络数量", "宿主机数量"}) && !containsAny(d, []string{"利用率", "使用率", "监控"}) {
		dist += 2
	}

	quota := 0
	if containsAny(d, []string{"配额", "quota", "上限", "已用配额", "配额余量"}) {
		quota += 3
	}

	alert := 0
	if containsAny(d, []string{"告警", "未恢复告警", "alertrecords", "告警统计"}) {
		alert += 3
	}

	ambiguous := false
	if monitor >= 1 && dist >= 1 {
		if containsAny(d, []string{"排行", "top", "前5", "前10"}) {
			ambiguous = true
		}
	}

	maxScore := monitor
	best := intentShape4
	if dist > maxScore {
		maxScore = dist
		best = intentShape3
	}
	if quota > maxScore {
		maxScore = quota
		best = intentShape2
	}
	if alert > maxScore {
		maxScore = alert
		best = intentShape5
	}
	if maxScore == 0 {
		return intentShape1, ambiguous
	}
	return best, ambiguous
}

func qHint(id, label, hint string) api.DashboardPanelClarifyQuestion {
	return api.DashboardPanelClarifyQuestion{
		ID:       id,
		Type:     "hint",
		Label:    label,
		Hint:     hint,
		Required: false,
	}
}

func collectMissing(intent int, ambiguous bool, desc string, ctx *api.DashboardPanelGenerateContext) []api.DashboardPanelClarifyQuestion {
	d := strings.ToLower(desc)
	var qs []api.DashboardPanelClarifyQuestion

	if ambiguous {
		if !containsAny(d, []string{"监控指标", "库存数量", "时序", "unifiedmonitor", "scope-resources", "资源数量分布"}) {
			qs = append(qs, qHint("intent", "数据类型",
				"如：监控指标（CPU/内存等时序或排行），或各域/各项目资源库存数量分布"))
		}
		return qs
	}

	switch intent {
	case intentShape2:
		if !containsAny(d, []string{"单域", "九宫格", "一个域", "当前域", "多域", "对比", "多个域", "各域对比"}) {
			qs = append(qs, qHint("quota_view", "配额展示方式",
				"如：单域/单项目配额九宫格，或多域/多项目对比"))
		}
	case intentShape3:
		if !containsAny(d, []string{"servers", "disks", "networks", "hosts", "虚拟机", "磁盘", "网络", "宿主机", "存储", "镜像", "桶", "buckets"}) {
			qs = append(qs, qHint("shape3_resource", "统计哪种资源",
				"如：虚拟机、磁盘、网络、宿主机、镜像、对象存储桶"))
		}
		hasDomain := containsAny(d, []string{"各域", "按域", "域分布", "domain"})
		hasProject := containsAny(d, []string{"各项目", "按项目", "项目分布", "tenant", "租户"})
		if !hasDomain && !hasProject {
			qs = append(qs, qHint("shape3_dimension", "分布维度",
				"如：按域汇总，或按项目汇总"))
		}
	case intentShape4:
		if !containsAny(d, []string{
			"虚拟机", "vm", "云主机", "guest", "server", "宿主机", "物理机", "host", "裸金属", "baremetal",
			"agent", "计算节点",
		}) {
			qs = append(qs, qHint("shape4_target", "监控哪类资源",
				"如：虚拟机（vm_cpu/agent 指标）、宿主机、裸金属；Guest Agent 与宿主机/agent 指标需写明"))
		}
		if !containsAny(d, []string{
			"cpu", "内存", "磁盘", "网络", "mem", "disk", "net", "利用率", "使用率", "流量", "io", "读写",
			"agent", "vm_cpu", "vm_mem", "vm_disk", "agent_cpu", "agent_mem", "agent_disk", "diskio", "netio", "bps", "usage_active",
		}) {
			qs = append(qs, qHint("shape4_metric", "哪项监控指标",
				"如：CPU 利用率（vm_cpu）、Agent CPU/内存（agent_cpu/agent_mem）、磁盘利用率、网络收发速率（read_bps/bps_recv）"))
		}
		if !containsAny(d, []string{"排行", "列表", "进度", "折线", "趋势", "热力", "柱状", "柱图", "对比柱", "snap", "时序"}) {
			qs = append(qs, qHint("shape4_view", "如何展示",
				"如：快照排行列表、时序折线图、时序热力图、快照柱状图（资源名横轴）；可写时间范围如近 6 小时"))
		}
		if !monitorDisplayCountSpecified(desc) {
			qs = append(qs, qHint("shape4_display_count", "展示多少条",
				"请说明：① 全部展示；② 按指标排序后的前几名（写明个数与方向，如 CPU 最高 Top5、内存最低 3 台）；③ 时序折线若只画部分线，写明条数（如「展示 8 条线」）。"))
		}
	case intentShape5:
		// 告警类描述已较明确，通常无需追问
	default:
		if len([]rune(desc)) < 8 {
			qs = append(qs, qHint("usage_focus", "用量磁贴侧重",
				"如：虚拟机 CPU/内存/磁盘用量，宿主机资源，或镜像/存储等其它用量"))
		}
	}

	_ = ctx
	return qs
}

// Preflight checks requirement completeness before LLM codegen.
func Preflight(input api.DashboardPanelGenerateInput) PreflightResult {
	payload := parsePromptPayload(input.Prompt)
	effective := mergeAnswersIntoDescription(payload.Description, input.Answers)
	intent, ambiguous := detectIntent(effective)
	questions := collectMissing(intent, ambiguous, effective, input.Context)

	enriched := rebuildPromptJSON(payload, effective)
	res := PreflightResult{
		Ready:          len(questions) == 0,
		EnrichedPrompt: enriched,
		DetectedIntent: intent,
		EffectiveDesc:  effective,
	}
	if res.Ready {
		res.Message = ""
		return res
	}
	res.Message = "请在上方「需求描述」中补充下列信息，保存后再次点击生成"
	res.Questions = questions
	return res
}
