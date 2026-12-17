package models

import (
	"encoding/json"
	"strings"
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestNormalizeLLMFailureReasonSchedulerPayload(t *testing.T) {
	inner := `{"error":{"code":400,"details":"Error #01: genericScheduler.Schedule: No resource are avaliable that match all of the following predicates: filter by host_isolated_device(-1), session_id=\"1797311152079\"\n","request":{"body":{"name":"qj-qwen-0"},"headers":{"X-Auth-Token":"*"}}}}`
	payload := map[string]interface{}{
		"__reason__": map[string]interface{}{
			"reason": inner,
			"stage":  "OnScheduleComplete",
		},
		"__stage__":     "OnLLMRefreshStatusComplete",
		"__status__":    "error",
		"__task_name__": "GuestBatchCreateTask",
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	got := NormalizeLLMFailureReason(string(encoded))
	if !strings.Contains(got, "GuestBatchCreateTask/OnScheduleComplete") {
		t.Fatalf("reason %q missing task/stage context", got)
	}
	if !strings.Contains(got, "host_isolated_device(-1)") {
		t.Fatalf("reason %q missing scheduler detail", got)
	}
	if strings.Contains(got, "X-Auth-Token") || strings.Contains(got, "qj-qwen-0") {
		t.Fatalf("reason %q leaked request body/headers", got)
	}
	if len(got) > maxLLMFailureReasonLength {
		t.Fatalf("reason too long: %d", len(got))
	}
}

func TestNormalizeLLMFailureReasonArrayAndPlainText(t *testing.T) {
	got := NormalizeLLMFailureReason(`["No matching resources",{"error":{"details":"filter by host_isolated_device(-1)"}}]`)
	if !strings.Contains(got, "No matching resources") || !strings.Contains(got, "host_isolated_device(-1)") {
		t.Fatalf("array reason = %q", got)
	}
	plain := "start container failed: exit code 137"
	if got := NormalizeLLMFailureReason(plain); got != plain {
		t.Fatalf("plain reason = %q, want %q", got, plain)
	}
}

func TestBuildFailedReplicaDetailsAndFormat(t *testing.T) {
	rows := []distReplicaMemberRow{
		{
			Id:            "llm-0",
			Name:          "qj-qwen-0",
			Status:        api.LLM_STATUS_CREATE_FAIL,
			FailureReason: "调度失败[GuestBatchCreateTask/OnScheduleComplete]: filter by host_isolated_device(-1)",
		},
		{
			Id:            "llm-1",
			Name:          "qj-qwen-1",
			Status:        api.LLM_STATUS_START_FAIL,
			CmpId:         "srv-1",
			FailureReason: "exit code of died container ctr-1 is 137",
		},
		{
			Id:     "llm-2",
			Name:   "qj-qwen-2",
			Status: api.LLM_STATUS_RUNNING,
		},
	}
	srv := computeapi.ServerDetails{}
	srv.HostId = "host-1"
	srv.Host = "node-1"
	servers := map[string]computeapi.ServerDetails{
		"srv-1": srv,
	}
	failed := buildFailedReplicaDetails(rows, servers)
	if len(failed) != 2 {
		t.Fatalf("failed replicas = %d, want 2", len(failed))
	}
	if failed[0].Scheduled {
		t.Fatalf("scheduling failure must be unscheduled: %+v", failed[0])
	}
	if failed[1].Host != "node-1" || !failed[1].Scheduled {
		t.Fatalf("scheduled failure host = %+v", failed[1])
	}
	reason := formatDeploymentFailureReason(0, 2, failed)
	for _, want := range []string{"ready_replicas=0/2", "qj-qwen-0", "host=unscheduled", "host_isolated_device(-1)", "qj-qwen-1", "exit code of died container ctr-1 is 137"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("deployment reason %q missing %q", reason, want)
		}
	}
}

func TestExtractStatusFailureDetail(t *testing.T) {
	cases := []struct {
		notes string
		want  string
	}{
		{"creating=>create_container_failed: start container failed: image not found", "start container failed: image not found"},
		{"running=>crash_loop_back_off: exit code of died container ctr-1 is 137", "exit code of died container ctr-1 is 137"},
		{"running=>running: pod container started", ""},
		{"creating=>create_fail: {\"error\":{\"details\":\"filter by host_isolated_device(-1)\"}}", `{"error":{"details":"filter by host_isolated_device(-1)"}}`},
	}
	for _, tc := range cases {
		if got := extractStatusFailureDetail(tc.notes); got != tc.want {
			t.Fatalf("extractStatusFailureDetail(%q) = %q, want %q", tc.notes, got, tc.want)
		}
	}
}

func TestMergeLLMFailureReason(t *testing.T) {
	detailed := "GuestBatchCreateTask/OnScheduleComplete: filter by host_isolated_device(-1)"
	generic := "pod status=crash_loop_back_off primary_container_status=crash_loop_back_off"
	if got := mergeLLMFailureReason(detailed, generic); got != detailed {
		t.Fatalf("generic reason overwrote detailed reason: %q", got)
	}
	withDetail := generic + ": exit code is 137"
	if got := mergeLLMFailureReason(detailed, withDetail); got != withDetail {
		t.Fatalf("new detailed reason should replace old one: %q", got)
	}
	if got := mergeLLMFailureReason("", generic); got != generic {
		t.Fatalf("first failure reason = %q", got)
	}
}
