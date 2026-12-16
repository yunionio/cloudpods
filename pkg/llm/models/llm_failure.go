package models

import (
	"encoding/json"
	"fmt"
	"strings"
)

// maxLLMFailureReasonLength keeps operation log notes and status reasons
// readable. The full task error remains in the task log.
const maxLLMFailureReasonLength = 4000

// IsLLMFailureStatus reports whether status represents a failed state whose
// reason should be retained on the resource.
func IsLLMFailureStatus(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return false
	}
	return strings.Contains(status, "fail") || strings.Contains(status, "crash")
}

// NormalizeLLMFailureReason turns a task failure payload into a short,
// human-readable reason. Task failures are often nested JSON:
//
//	{"__reason__":{"reason":"{\"error\":{\"details\":\"...\"}}","stage":"..."},
//	 "__stage__":"...", "__task_name__":"GuestBatchCreateTask"}
//
// Large scheduler request bodies/headers must not be copied into status
// reasons or deployment operation logs, so only the error description is kept.
func NormalizeLLMFailureReason(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var value interface{}
	if err := json.Unmarshal([]byte(raw), &value); err == nil {
		if text, context := normalizeFailureValue(value, 0); strings.TrimSpace(text) != "" {
			return truncateFailureReason(formatFailureContext(context, text), maxLLMFailureReasonLength)
		}
	}
	return truncateFailureReason(normalizeFailureText(raw), maxLLMFailureReasonLength)
}

func normalizeFailureValue(value interface{}, depth int) (string, []string) {
	if depth > 8 {
		return "", nil
	}
	switch v := value.(type) {
	case nil:
		return "", nil
	case string:
		return normalizeFailureString(v, depth)
	case []interface{}:
		texts := make([]string, 0, len(v))
		context := make([]string, 0, 2)
		seen := make(map[string]struct{})
		for i := range v {
			text, ctx := normalizeFailureValue(v[i], depth+1)
			text = strings.TrimSpace(text)
			if text == "" {
				continue
			}
			if _, ok := seen[text]; ok {
				continue
			}
			seen[text] = struct{}{}
			texts = append(texts, text)
			context = appendUniqueStrings(context, ctx...)
		}
		return strings.Join(texts, "; "), context
	case map[string]interface{}:
		return normalizeFailureMap(v, depth)
	default:
		return fmt.Sprintf("%v", v), nil
	}
}

func normalizeFailureString(raw string, depth int) (string, []string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") || strings.HasPrefix(raw, "\"") {
		var value interface{}
		if err := json.Unmarshal([]byte(raw), &value); err == nil {
			if text, context := normalizeFailureValue(value, depth+1); strings.TrimSpace(text) != "" {
				return text, context
			}
		}
	}
	return normalizeFailureText(raw), nil
}

func normalizeFailureMap(v map[string]interface{}, depth int) (string, []string) {
	task := failureString(v, "__task_name__")
	if task == "" {
		task = failureString(v, "task_name")
	}
	stage := failureString(v, "__stage__")
	if stage == "" {
		stage = failureString(v, "stage")
	}

	if reason, ok := v["__reason__"]; ok {
		text, context := normalizeFailureValue(reason, depth+1)
		if task != "" {
			context = append([]string{task}, context...)
		}
		if stage != "" && len(context) == 0 {
			context = append(context, stage)
		}
		if strings.TrimSpace(text) != "" {
			return text, appendUniqueStrings(nil, context...)
		}
	}

	if errValue, ok := v["error"]; ok {
		text, context := normalizeFailureValue(errValue, depth+1)
		if stage != "" {
			context = append([]string{stage}, context...)
		}
		if strings.TrimSpace(text) != "" {
			return text, appendUniqueStrings(nil, context...)
		}
	}

	for _, key := range []string{"details", "message", "info", "reason", "__reason__"} {
		if raw, ok := v[key]; ok {
			text, context := normalizeFailureValue(raw, depth+1)
			if stage != "" {
				context = append([]string{stage}, context...)
			}
			if strings.TrimSpace(text) != "" {
				return text, appendUniqueStrings(nil, context...)
			}
		}
	}

	// Never copy a request/response body or headers into a status reason.
	if hasFailureSensitiveKey(v) {
		return "", nil
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return "", nil
	}
	return truncateFailureReason(string(encoded), 500), nil
}

func normalizeFailureText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// Handle wrapped JSON, for example `schedule llm-1: {...}`.
	for _, open := range []byte{'{', '['} {
		idx := strings.IndexByte(raw, open)
		if idx < 0 {
			continue
		}
		var value interface{}
		if err := json.Unmarshal([]byte(raw[idx:]), &value); err != nil {
			continue
		}
		text, context := normalizeFailureValue(value, 0)
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		prefix := strings.TrimSpace(strings.TrimRight(raw[:idx], ":"))
		if prefix != "" {
			return formatFailureContext(context, prefix+": "+text)
		}
		return formatFailureContext(context, text)
	}
	return raw
}

func failureString(v map[string]interface{}, key string) string {
	if raw, ok := v[key]; ok {
		if s, ok := raw.(string); ok {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func hasFailureSensitiveKey(v map[string]interface{}) bool {
	for _, key := range []string{"request", "response", "headers", "body"} {
		if _, ok := v[key]; ok {
			return true
		}
	}
	return false
}

func appendUniqueStrings(dst []string, values ...string) []string {
	seen := make(map[string]struct{}, len(dst)+len(values))
	for _, s := range dst {
		seen[s] = struct{}{}
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		dst = append(dst, value)
	}
	return dst
}

func formatFailureContext(context []string, text string) string {
	context = appendUniqueStrings(nil, context...)
	text = strings.TrimSpace(text)
	if len(context) == 0 {
		return text
	}
	return fmt.Sprintf("%s: %s", strings.Join(context, "/"), text)
}

func truncateFailureReason(reason string, max int) string {
	reason = strings.TrimSpace(reason)
	if max <= 0 {
		return reason
	}
	runes := []rune(reason)
	if len(runes) <= max {
		return reason
	}
	return string(runes[:max]) + "..."
}

// mergeLLMFailureReason keeps an already detailed failure reason when a later
// watcher event only carries the generic pod/container status text.
func mergeLLMFailureReason(oldReason, newReason string) string {
	oldReason = strings.TrimSpace(oldReason)
	newReason = strings.TrimSpace(newReason)
	if newReason == "" {
		return oldReason
	}
	if oldReason == "" || oldReason == newReason {
		return newReason
	}
	if isGenericPodStatusReason(newReason) && !isGenericPodStatusReason(oldReason) {
		return oldReason
	}
	return newReason
}

func isGenericPodStatusReason(reason string) bool {
	return strings.HasPrefix(strings.TrimSpace(reason), "pod status=") &&
		!strings.Contains(reason, ": ")
}
