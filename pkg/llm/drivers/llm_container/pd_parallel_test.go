package llm_container

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/models"
)

func TestFilterBackendParametersForPDDropsTensorParallel(t *testing.T) {
	got := filterBackendParametersForPD([]string{
		"--tensor-parallel-size 4",
		"--pipeline-parallel-size 2",
		"--pp-size 2",
		"--max-model-len 2048",
	})
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "tensor-parallel-size") || strings.Contains(joined, "pipeline-parallel-size") || strings.Contains(joined, "pp-size") {
		t.Fatalf("parallel flag leaked: %v", got)
	}
	if !strings.Contains(joined, "max-model-len") {
		t.Fatalf("unrelated flag dropped: %v", got)
	}
}

func TestPDRolePipelineUsesPlannedDeviceCount(t *testing.T) {
	devs := api.Devices{{Model: "A10", DevType: "GPU"}}
	llm := models.WithMembership(&models.SLLM{}, api.DistMembership{Role: api.LLM_DIST_ROLE_LEADER, Nnodes: 2, Rank: 0}, api.PDPlacement{Role: api.LLM_PD_ROLE_PREFILL})
	llm.Devices = &devs
	tp, flags, _, err := buildVLLMDistributedFlags(llm, nil, []string{"--pipeline-parallel-size 2"})
	if err != nil {
		t.Fatalf("flags: %v", err)
	}
	if tp != 1 {
		t.Fatalf("tensor parallel = %d", tp)
	}
	joined := strings.Join(flags, " ")
	if !strings.Contains(joined, "--pipeline-parallel-size 2") {
		t.Fatalf("flags = %v", flags)
	}
	if !strings.Contains(joined, "--nnodes 2") {
		t.Fatalf("flags = %v", flags)
	}
}
