package models

import (
	"strings"
	"testing"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestResolveLLMStatusFromPod(t *testing.T) {
	cases := []struct {
		name                   string
		currentStatus          string
		serverStatus           string
		primaryContainerStatus string
		serverReason           string
		primaryContainerReason string
		wantStatus             string
		wantUpdate             bool
		wantReasonContains     string
	}{
		{
			name:                   "server ready container exited after start_fail sync",
			currentStatus:          api.LLM_STATUS_START_FAIL,
			serverStatus:           computeapi.VM_READY,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_EXITED,
			wantStatus:             api.LLM_STATUS_READY,
			wantUpdate:             true,
		},
		{
			name:                   "server ready stale probe_failed after start_fail sync",
			currentStatus:          api.LLM_STATUS_START_FAIL,
			serverStatus:           computeapi.VM_READY,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_PROBE_FAILED,
			wantStatus:             api.LLM_STATUS_READY,
			wantUpdate:             true,
		},
		{
			name:                   "already ready no update",
			currentStatus:          api.LLM_STATUS_READY,
			serverStatus:           computeapi.VM_READY,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_EXITED,
			wantUpdate:             false,
		},
		{
			name:                   "running with probe failed is start_fail",
			currentStatus:          api.LLM_STATUS_RUNNING,
			serverStatus:           computeapi.VM_RUNNING,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_PROBE_FAILED,
			wantStatus:             api.LLM_STATUS_START_FAIL,
			wantUpdate:             true,
		},
		{
			name:                   "running container running",
			currentStatus:          api.LLM_STATUS_PROBING,
			serverStatus:           computeapi.VM_RUNNING,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_RUNNING,
			wantStatus:             api.LLM_STATUS_RUNNING,
			wantUpdate:             true,
		},
		{
			name:                   "running container exited is start_fail",
			currentStatus:          api.LLM_STATUS_RUNNING,
			serverStatus:           computeapi.VM_RUNNING,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_EXITED,
			wantStatus:             api.LLM_STATUS_START_FAIL,
			wantUpdate:             true,
		},
		{
			name:                   "start_fail recovers when server crash_loop but container running",
			currentStatus:          api.LLM_STATUS_START_FAIL,
			serverStatus:           computeapi.POD_STATUS_CRASH_LOOP_BACK_OFF,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_RUNNING,
			wantStatus:             api.LLM_STATUS_RUNNING,
			wantUpdate:             true,
		},
		{
			name:                   "start_fail recovers when server and container running",
			currentStatus:          api.LLM_STATUS_START_FAIL,
			serverStatus:           computeapi.VM_RUNNING,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_RUNNING,
			wantStatus:             api.LLM_STATUS_RUNNING,
			wantUpdate:             true,
		},
		{
			name:                   "running degrades when container crash_loop",
			currentStatus:          api.LLM_STATUS_RUNNING,
			serverStatus:           computeapi.VM_RUNNING,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_CRASH_LOOP_BACK_OFF,
			wantStatus:             api.LLM_STATUS_START_FAIL,
			wantUpdate:             true,
		},
		{
			name:                   "start_start with stale exited is not start_fail",
			currentStatus:          api.LLM_STATUS_READY,
			serverStatus:           computeapi.VM_START_START,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_EXITED,
			wantUpdate:             false,
		},
		{
			name:                   "starting_container with stale exited is not start_fail",
			currentStatus:          api.LLM_STATUS_READY,
			serverStatus:           computeapi.POD_STATUS_STARTING_CONTAINER,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_EXITED,
			wantUpdate:             false,
		},
		{
			name:                   "start_start with stale probe_failed is not start_fail",
			currentStatus:          api.LLM_STATUS_READY,
			serverStatus:           computeapi.VM_START_START,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_PROBE_FAILED,
			wantUpdate:             false,
		},
		{
			name:                   "container reason is propagated on crash",
			currentStatus:          commonapi.STATUS_CREATING,
			serverStatus:           computeapi.POD_STATUS_CRASH_LOOP_BACK_OFF,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_CRASH_LOOP_BACK_OFF,
			serverReason:           "pod status=crash_loop_back_off",
			primaryContainerReason: "exit code of died container ctr-1 is 137",
			wantStatus:             api.LLM_STATUS_CREATE_FAIL,
			wantUpdate:             true,
			wantReasonContains:     "exit code of died container ctr-1 is 137",
		},
		{
			name:                   "server reason is fallback when container reason empty",
			currentStatus:          commonapi.STATUS_CREATING,
			serverStatus:           computeapi.POD_STATUS_CRASH_LOOP_BACK_OFF,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_CRASH_LOOP_BACK_OFF,
			serverReason:           "exit code is 1",
			wantStatus:             api.LLM_STATUS_CREATE_FAIL,
			wantUpdate:             true,
			wantReasonContains:     "exit code is 1",
		},
		{
			name:                   "scheduling failure marks create_fail",
			currentStatus:          commonapi.STATUS_CREATING,
			serverStatus:           computeapi.VM_SCHEDULE_FAILED,
			primaryContainerStatus: "",
			serverReason:           `["No matching resources",{"error":{"details":"No resource are avaliable filter by host_isolated_device(-1)"}}]`,
			wantStatus:             api.LLM_STATUS_CREATE_FAIL,
			wantUpdate:             true,
			wantReasonContains:     "host_isolated_device(-1)",
		},
		{
			name:                   "failed status refreshes when reason changes",
			currentStatus:          api.LLM_STATUS_CREATE_FAIL,
			serverStatus:           computeapi.POD_STATUS_CRASH_LOOP_BACK_OFF,
			primaryContainerStatus: computeapi.CONTAINER_STATUS_CRASH_LOOP_BACK_OFF,
			primaryContainerReason: "exit code is 2",
			wantStatus:             api.LLM_STATUS_CREATE_FAIL,
			wantUpdate:             true,
			wantReasonContains:     "exit code is 2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveLLMStatusFromPod(tc.currentStatus, tc.serverStatus, tc.primaryContainerStatus, tc.serverReason, tc.primaryContainerReason)
			if got.Update != tc.wantUpdate {
				t.Fatalf("Update = %v, want %v", got.Update, tc.wantUpdate)
			}
			if tc.wantUpdate && got.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q", got.Status, tc.wantStatus)
			}
			if tc.wantReasonContains != "" && !strings.Contains(got.Reason, tc.wantReasonContains) {
				t.Fatalf("Reason = %q, want contains %q", got.Reason, tc.wantReasonContains)
			}
		})
	}
}
