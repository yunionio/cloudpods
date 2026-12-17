package models

import (
	"context"
	"fmt"
	"strings"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

type LLMStatusResolution struct {
	Status string
	Reason string
	Update bool
}

type llmStatusResolution = LLMStatusResolution

func ResolveLLMStatusFromServerDetails(ctx context.Context, llm *SLLM, server *computeapi.ServerDetails) (LLMStatusResolution, error) {
	if llm == nil || server == nil {
		return LLMStatusResolution{}, nil
	}
	primaryContainer, err := getLLMPrimaryContainer(ctx, llm, server.Containers)
	if err != nil {
		return LLMStatusResolution{}, err
	}
	primaryStatus := ""
	if primaryContainer != nil {
		primaryStatus = primaryContainer.Status
	}
	// Detailed pod/container reasons are resolved best-effort from compute
	// operation logs by the watcher; compute rows only carry the status here.
	return resolveLLMStatusFromPod(llm.Status, server.Status, primaryStatus, "", ""), nil
}

func resolveLLMStatusFromPod(currentStatus string, serverStatus string, primaryContainerStatus string, serverReason string, primaryContainerReason string) llmStatusResolution {
	targetStatus := ""

	// Guest is still starting/stopping; container status is often stale (e.g. exited
	// from the previous shutdown while pod is start_start). Wait for a terminal state.
	if isLLMPodTransientStatus(serverStatus) {
		return llmStatusResolution{}
	}

	switch {
	case serverStatus == computeapi.VM_READY:
		targetStatus = api.LLM_STATUS_READY
	case isPrimaryContainerRunning(primaryContainerStatus):
		targetStatus = api.LLM_STATUS_RUNNING
	case serverStatus == computeapi.VM_RUNNING && primaryContainerStatus == computeapi.CONTAINER_STATUS_PROBING:
		targetStatus = api.LLM_STATUS_PROBING
	case serverStatus == computeapi.VM_SCHEDULE_FAILED:
		if currentStatus == commonapi.STATUS_CREATING || currentStatus == "" || currentStatus == api.LLM_STATUS_CREATE_FAIL {
			targetStatus = api.LLM_STATUS_CREATE_FAIL
		} else {
			return llmStatusResolution{}
		}
	case serverStatus == computeapi.POD_STATUS_CREATE_CONTAINER_FAILED:
		if currentStatus == commonapi.STATUS_CREATING || currentStatus == "" || currentStatus == api.LLM_STATUS_CREATE_FAIL {
			targetStatus = api.LLM_STATUS_CREATE_FAIL
		} else {
			targetStatus = api.LLM_STATUS_START_FAIL
		}
	case serverStatus == computeapi.POD_STATUS_START_CONTAINER_FAILED:
		targetStatus = api.LLM_STATUS_START_FAIL
	case isLLMPodCrashLoopStatus(serverStatus, primaryContainerStatus) || isLLMStartupProbeFailedStatus(primaryContainerStatus):
		if currentStatus == commonapi.STATUS_CREATING || currentStatus == api.LLM_STATUS_CREATE_FAIL {
			targetStatus = api.LLM_STATUS_CREATE_FAIL
		} else {
			targetStatus = api.LLM_STATUS_START_FAIL
		}
	case serverStatus == computeapi.POD_STATUS_CONTAINER_EXITED || primaryContainerStatus == computeapi.CONTAINER_STATUS_EXITED:
		targetStatus = api.LLM_STATUS_START_FAIL
	default:
		return llmStatusResolution{}
	}

	reason := buildLLMStatusReason(serverStatus, primaryContainerStatus, serverReason, primaryContainerReason, targetStatus)

	if targetStatus == currentStatus {
		if IsLLMFailureStatus(targetStatus) {
			// Status stays failed but the concrete pod/container reason may have
			// changed; still notify upward so the deployment summary refreshes.
			return llmStatusResolution{
				Status: targetStatus,
				Reason: reason,
				Update: true,
			}
		}
		return llmStatusResolution{}
	}
	if !canWatchUpdateLLMStatus(currentStatus, targetStatus) {
		return llmStatusResolution{}
	}
	return llmStatusResolution{
		Status: targetStatus,
		Reason: reason,
		Update: true,
	}
}

func buildLLMStatusReason(serverStatus, primaryContainerStatus, serverReason, primaryContainerReason, targetStatus string) string {
	reason := fmt.Sprintf("pod status=%s primary_container_status=%s", serverStatus, primaryContainerStatus)
	if !IsLLMFailureStatus(targetStatus) {
		return reason
	}
	detail := strings.TrimSpace(primaryContainerReason)
	if detail == "" {
		detail = strings.TrimSpace(serverReason)
	}
	if detail == "" {
		return reason
	}
	return attachLLMStatusFailureDetail(reason, detail)
}

// attachLLMStatusFailureDetail appends a concrete failure reason (for example
// from compute operation logs) without duplicating an already present detail.
func attachLLMStatusFailureDetail(reason, detail string) string {
	detail = NormalizeLLMFailureReason(detail)
	if detail == "" {
		return reason
	}
	if strings.Contains(reason, detail) {
		return reason
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return detail
	}
	return fmt.Sprintf("%s: %s", reason, detail)
}

func isLLMPodTransientStatus(serverStatus string) bool {
	switch serverStatus {
	case computeapi.VM_START_START,
		computeapi.VM_STARTING,
		computeapi.POD_STATUS_STARTING_CONTAINER,
		computeapi.POD_STATUS_CREATING_CONTAINER,
		computeapi.VM_START_STOP,
		computeapi.VM_STOPPING,
		computeapi.POD_STATUS_STOPPING_CONTAINER:
		return true
	default:
		return false
	}
}

func isLLMPodCrashLoopStatus(serverStatus string, primaryContainerStatus string) bool {
	if isPrimaryContainerRunning(primaryContainerStatus) {
		return false
	}
	return serverStatus == computeapi.POD_STATUS_CRASH_LOOP_BACK_OFF ||
		primaryContainerStatus == computeapi.CONTAINER_STATUS_CRASH_LOOP_BACK_OFF
}

func isPrimaryContainerRunning(status string) bool {
	return status == computeapi.CONTAINER_STATUS_RUNNING
}

func isLLMStartupProbeFailedStatus(status string) bool {
	return status == computeapi.CONTAINER_STATUS_PROBE_FAILED ||
		status == computeapi.CONTAINER_STATUS_NET_FAILED
}

func canWatchUpdateLLMStatus(currentStatus string, targetStatus string) bool {
	if currentStatus == commonapi.STATUS_CREATING && targetStatus == api.LLM_STATUS_CREATE_FAIL {
		return true
	}
	if currentStatus == commonapi.STATUS_CREATING && targetStatus == api.LLM_STATUS_PROBING {
		return true
	}
	if currentStatus == api.LLM_STATUS_START_RESTART && targetStatus == api.LLM_STATUS_PROBING {
		return true
	}

	switch currentStatus {
	case api.LLM_STATUS_READY,
		api.LLM_STATUS_RUNNING,
		api.LLM_STATUS_PROBING,
		api.LLM_STATUS_UNKNOWN,
		api.LLM_STATUS_START_SYNCSTATUS,
		api.LLM_STATUS_SYNCSTATUS,
		api.LLM_STATUS_CREATE_FAIL,
		api.LLM_STATUS_START_FAIL:
		return true
	}

	return false
}
