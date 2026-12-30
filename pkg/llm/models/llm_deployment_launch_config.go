package models

import (
	"fmt"
	"sort"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/httperrors"
)

func isValidDeploymentEnvKey(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

// normalizeDeploymentBackendEnvs trims keys, rejects malformed and duplicate
// keys, and preserves the caller's order and values.
func normalizeDeploymentBackendEnvs(envs api.Envs) (api.Envs, error) {
	if len(envs) == 0 {
		return api.Envs{}, nil
	}
	out := make(api.Envs, 0, len(envs))
	seen := make(map[string]struct{}, len(envs))
	for i, env := range envs {
		key := strings.TrimSpace(env.Key)
		if key == "" {
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "backend_envs[%d].key is required", i)
		}
		if !isValidDeploymentEnvKey(key) {
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "backend_envs[%d].key %q must contain only letters, digits and underscores and must not start with a digit", i, key)
		}
		if _, ok := seen[key]; ok {
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "duplicate backend_envs key %q", key)
		}
		seen[key] = struct{}{}
		out = append(out, api.Env{Key: key, Value: env.Value})
	}
	return out, nil
}

func isSensitiveDeploymentEnvKey(key string) bool {
	upper := strings.ToUpper(strings.TrimSpace(key))
	for _, needle := range []string{
		"SECRET",
		"TOKEN",
		"PASSWORD",
		"PASSWD",
		"API_KEY",
		"APIKEY",
		"ACCESS_KEY",
		"PRIVATE_KEY",
		"CREDENTIAL",
	} {
		if strings.Contains(upper, needle) {
			return true
		}
	}
	return false
}

func deploymentEnvDisplay(key, value string) string {
	if isSensitiveDeploymentEnvKey(key) {
		return fmt.Sprintf("%s=[redacted]", key)
	}
	return fmt.Sprintf("%s=%s", key, value)
}

func mapDeploymentEnvs(items api.Envs) ([]string, map[string]string) {
	order := make([]string, 0, len(items))
	values := make(map[string]string, len(items))
	for _, env := range items {
		key := strings.TrimSpace(env.Key)
		if key == "" {
			continue
		}
		if _, exists := values[key]; !exists {
			order = append(order, key)
		}
		values[key] = env.Value
	}
	return order, values
}

func diffDeploymentBackendEnvs(oldItems, newItems api.Envs) []string {
	oldOrder, oldValues := mapDeploymentEnvs(oldItems)
	newOrder, newValues := mapDeploymentEnvs(newItems)
	changes := make([]string, 0)
	for _, key := range newOrder {
		next := newValues[key]
		oldVal, exists := oldValues[key]
		if !exists {
			changes = append(changes, fmt.Sprintf("add %s", deploymentEnvDisplay(key, next)))
			continue
		}
		if oldVal == next {
			continue
		}
		if isSensitiveDeploymentEnvKey(key) {
			changes = append(changes, fmt.Sprintf("%s changed ([redacted])", key))
			continue
		}
		changes = append(changes, fmt.Sprintf("%s: %s -> %s", key, oldVal, next))
	}
	for _, key := range oldOrder {
		if _, exists := newValues[key]; exists {
			continue
		}
		if isSensitiveDeploymentEnvKey(key) {
			changes = append(changes, fmt.Sprintf("remove %s ([redacted])", key))
			continue
		}
		changes = append(changes, fmt.Sprintf("remove %s", deploymentEnvDisplay(key, oldValues[key])))
	}
	return changes
}

func parseDeploymentParamsForLog(items []string) ([]string, map[string]string) {
	order := make([]string, 0, len(items))
	values := make(map[string]string, len(items))
	for _, raw := range items {
		key, value, ok := splitBackendParameterFlag(raw)
		if !ok || strings.TrimSpace(key) == "" {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			key = normalizeRuntimeArgKey(trimmed)
			value = ""
		}
		key = normalizeRuntimeArgKey(key)
		if key == "" {
			continue
		}
		if _, exists := values[key]; !exists {
			order = append(order, key)
		}
		values[key] = value
	}
	return order, values
}

func formatDeploymentParam(key, value string) string {
	if value == "" {
		return "--" + key
	}
	return fmt.Sprintf("--%s=%s", key, value)
}

func diffDeploymentBackendParameters(oldParams, newParams []string) []string {
	oldOrder, oldValues := parseDeploymentParamsForLog(oldParams)
	newOrder, newValues := parseDeploymentParamsForLog(newParams)
	changes := make([]string, 0)
	for _, key := range newOrder {
		next := newValues[key]
		oldVal, exists := oldValues[key]
		if !exists {
			changes = append(changes, fmt.Sprintf("add %s", formatDeploymentParam(key, next)))
			continue
		}
		if oldVal == next {
			continue
		}
		changes = append(changes, fmt.Sprintf("--%s: %s -> %s", key, oldVal, next))
	}
	for _, key := range oldOrder {
		if _, exists := newValues[key]; exists {
			continue
		}
		changes = append(changes, fmt.Sprintf("remove %s", formatDeploymentParam(key, oldValues[key])))
	}
	sort.Strings(changes)
	return changes
}

func describeDeploymentGpuConfig(util *float64, auto *bool) string {
	if util != nil {
		return fmt.Sprintf("gpu_memory_utilization=%.4g", *util)
	}
	if auto != nil {
		if *auto {
			return "auto_gpu_memory_utilization=true"
		}
		return "auto_gpu_memory_utilization=false"
	}
	return "gpu_memory_utilization=default"
}

// buildDeploymentLaunchConfigUpdateLog returns a human-readable summary of
// launch configuration changes, or "" when nothing actually changed.
func buildDeploymentLaunchConfigUpdateLog(old *SLLMDeployment, input *api.LLMDeploymentUpdateInput) string {
	if old == nil || input == nil {
		return ""
	}
	sections := make([]string, 0, 3)
	if input.BackendParameters != nil {
		if changes := diffDeploymentBackendParameters(old.BackendParameters, *input.BackendParameters); len(changes) > 0 {
			sections = append(sections, "launch parameters: "+strings.Join(changes, "; "))
		}
	}
	if input.BackendEnvs != nil {
		var oldEnvs api.Envs
		if old.BackendEnvs != nil {
			oldEnvs = *old.BackendEnvs
		}
		if changes := diffDeploymentBackendEnvs(oldEnvs, *input.BackendEnvs); len(changes) > 0 {
			sections = append(sections, "environment variables: "+strings.Join(changes, "; "))
		}
	}
	if input.GpuMemoryUtilization != nil || input.AutoGpuMemoryUtilization != nil {
		oldDesc := describeDeploymentGpuConfig(old.GpuMemoryUtilization, old.AutoGpuMemoryUtilization)
		newUtil := old.GpuMemoryUtilization
		newAuto := old.AutoGpuMemoryUtilization
		if input.GpuMemoryUtilization != nil {
			newUtil = input.GpuMemoryUtilization
			newAuto = nil
		} else if input.AutoGpuMemoryUtilization != nil {
			newAuto = input.AutoGpuMemoryUtilization
			newUtil = nil
		}
		newDesc := describeDeploymentGpuConfig(newUtil, newAuto)
		if oldDesc != newDesc {
			sections = append(sections, fmt.Sprintf("gpu memory utilization: %s -> %s", oldDesc, newDesc))
		}
	}
	if len(sections) == 0 {
		return ""
	}
	return "update deployment launch config:\n- " + strings.Join(sections, "\n- ")
}
