package launchparams

import "strings"

const (
	vllmArgEnableAutoToolChoice = "enable-auto-tool-choice"
	vllmArgToolCallParser       = "tool-call-parser"
	vllmArgReasoningParser      = "reasoning-parser"
)

type vllmToolCallProfile struct {
	parser          string
	reasoningParser string
	match           func([]string) bool
}

var vllmToolCallProfiles = []vllmToolCallProfile{
	{parser: "qwen3_xml", match: candidatesContainAll("qwen", "qwen3-coder")},
	{parser: "deepseek_v31", match: candidatesContainAny("deepseek-v3.1", "deepseek_v3.1")},
	{parser: "granite-20b-fc", match: candidatesContainAny("granite-20b-functioncalling")},
	{parser: "granite4", match: candidatesContainAny("granite-4.", "granite4")},
	{parser: "granite", match: candidatesContainAny("granite-3.", "granite3")},
	{parser: "xlam", match: candidatesContainAny("salesforce/xlam", "xlam")},
	{parser: "hermes", match: candidatesContainAny("nousresearch/hermes", "hermes-2-", "hermes-3-", "qwen/qwen2.5", "qwen2.5-", "qwen/qwq", "qwq-")},
	{parser: "mistral", match: candidatesContainAny("mistralai/mistral-7b-instruct-v0.3", "mistral-7b-instruct-v0.3")},
	{parser: "internlm", match: candidatesContainAny("internlm/internlm2_5", "internlm2_5")},
	{parser: "jamba", match: candidatesContainAny("ai21-jamba-1.5", "jamba-1.5")},
	{parser: "llama4_pythonic", match: candidatesContainAny("llama-4", "llama4")},
	{parser: "llama3_json", match: candidatesContainAny("llama-3.1", "llama3.1", "llama-3.2", "llama3.2", "llama-3.3", "llama3.3")},
	{parser: "deepseek_v3", match: candidatesContainAny("deepseek-v3", "deepseek_v3", "deepseek-r1-0528")},
	{parser: "kimi_k2", match: candidatesContainAll("kimi-k2", "instruct")},
	{parser: "openai", match: candidatesContainAny("openai/gpt-oss", "gpt-oss-")},
	{parser: "hunyuan_a13b", reasoningParser: "hunyuan_a13b", match: candidatesContainAll("hunyuan-a13b", "instruct")},
	{parser: "cohere_command3", reasoningParser: "cohere_command3", match: candidatesContainAny("command-a-reasoning")},
	{parser: "longcat", match: candidatesContainAny("meituan-longcat/longcat", "longcat-flash")},
	{parser: "glm47", match: candidatesContainAny("glm-4.7", "glm4.7", "glm47")},
	{parser: "glm45", match: candidatesContainAny("glm-4.5", "glm4.5", "glm45", "glm-4.6", "glm4.6", "glm46")},
	{parser: "functiongemma", match: candidatesContainAny("google/functiongemma", "functiongemma")},
	{parser: "olmo3", match: candidatesContainAny("olmo-3", "olmo3")},
	{parser: "gigachat3", match: candidatesContainAny("gigachat3", "gigachat-3")},
	{parser: "apertus", match: candidatesContainAny("apertus")},
	{parser: "pythonic", match: candidatesContainAny("toolace", "ultravoxai/ultravox-v0_5")},
}

func normalizeToolCallCandidate(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

func normalizePreviewCandidates(items []string) []string {
	out := make([]string, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		item = normalizeToolCallCandidate(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func resolveVLLMToolCallProfile(candidates []string) (vllmToolCallProfile, bool) {
	for _, profile := range vllmToolCallProfiles {
		if profile.match != nil && profile.match(candidates) {
			return profile, true
		}
	}
	return vllmToolCallProfile{}, false
}

func candidatesContainAny(needles ...string) func([]string) bool {
	normalized := normalizeNeedles(needles)
	return func(candidates []string) bool {
		for _, candidate := range candidates {
			for _, needle := range normalized {
				if strings.Contains(candidate, needle) {
					return true
				}
			}
		}
		return false
	}
}

func candidatesContainAll(needles ...string) func([]string) bool {
	normalized := normalizeNeedles(needles)
	return func(candidates []string) bool {
		for _, candidate := range candidates {
			matchedAll := true
			for _, needle := range normalized {
				if !strings.Contains(candidate, needle) {
					matchedAll = false
					break
				}
			}
			if matchedAll {
				return true
			}
		}
		return false
	}
}

func normalizeNeedles(needles []string) []string {
	out := make([]string, 0, len(needles))
	for _, needle := range needles {
		needle = normalizeToolCallCandidate(needle)
		if needle != "" {
			out = append(out, needle)
		}
	}
	return out
}
