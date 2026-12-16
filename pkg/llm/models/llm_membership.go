package models

import (
	"context"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

// localEngineSpec returns the backend spec that carries placement.
func (llm *SLLM) localEngineSpec() *api.LLMEngineSpec {
	if llm == nil || llm.LLMSpec == nil {
		return nil
	}
	return llm.LLMSpec.Engine()
}

// SpecDist returns the distributed membership declared in llm_spec.
func (llm *SLLM) SpecDist() api.DistMembership {
	if e := llm.localEngineSpec(); e != nil {
		return e.Dist
	}
	return api.DistMembership{}
}

// Dist returns the membership declared in llm_spec.
func (llm *SLLM) Dist() api.DistMembership {
	return llm.SpecDist()
}

func (llm *SLLM) DistRole() string    { return llm.Dist().Role }
func (llm *SLLM) GetDistRole() string { return llm.DistRole() }
func (llm *SLLM) GetDistRank() int    { return llm.Dist().Rank }
func (llm *SLLM) GetDistNnodes() int  { return llm.Dist().Nnodes }
func (llm *SLLM) GetDistLeaderId() string {
	return llm.Dist().LeaderId
}
func (llm *SLLM) GetDistGroup() int { return llm.Dist().Group }
func (llm *SLLM) GetDistMasterAddr() string {
	return llm.Dist().MasterAddr
}
func (llm *SLLM) GetDistMasterPort() int { return llm.Dist().MasterPort }
func (llm *SLLM) GetDistDPRPCPort() int  { return llm.Dist().DPRPCPort }

// GetPDRole returns the PD role declared in llm_spec.
func (llm *SLLM) GetPDRole() string {
	if llm == nil {
		return ""
	}
	if e := llm.localEngineSpec(); e != nil {
		if role := strings.ToLower(strings.TrimSpace(e.PD.Role)); api.IsLLMPDRole(role) {
			return role
		}
	}
	return ""
}

// specCacheRole returns the cache role declared in llm_spec.
func (llm *SLLM) specCacheRole() string {
	if llm == nil || llm.LLMSpec == nil || llm.LLMSpec.LMCache == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(llm.LLMSpec.LMCache.Role))
}

// CacheRole returns the cache pod role (server/coordinator) from llm_spec.
func (llm *SLLM) CacheRole() string {
	if role := llm.specCacheRole(); api.IsLLMCacheInstanceRole(role) {
		return role
	}
	return ""
}

// SyncSpecIndex rebuilds the filterable spec index for this instance.
func (llm *SLLM) SyncSpecIndex(ctx context.Context) error {
	if llm == nil || llm.Id == "" {
		return nil
	}
	return SyncLLMSpecIndex(ctx, llm)
}

// PatchCreateInputEngine clones the create spec and patches the engine for llmType.
func PatchCreateInputEngine(input *api.LLMCreateInput, llmType string, patch func(e *api.LLMEngineSpec)) {
	if input == nil || patch == nil {
		return
	}
	spec := api.CloneLLMSpec(input.LLMSpec)
	patch(spec.EnsureEngine(llmType))
	input.LLMSpec = spec
}

// WithMembership stamps distributed membership on an instance (tests/helpers).
func WithMembership(llm *SLLM, dist api.DistMembership, pd ...api.PDPlacement) *SLLM {
	if llm == nil {
		llm = &SLLM{}
	}
	nnodes := dist.Nnodes
	rank := dist.Rank
	if dist.Role != "" {
		if nnodes < 2 {
			nnodes = 2
		}
		if dist.Role == api.LLM_DIST_ROLE_FOLLOWER && rank == 0 {
			rank = 1
		}
	}
	dist.Nnodes = nnodes
	dist.Rank = rank
	if llm.LLMSpec == nil {
		llm.LLMSpec = &api.LLMSpec{}
	}
	e := llm.LLMSpec.EnsureEngine(string(api.LLM_CONTAINER_VLLM))
	e.Dist = dist
	if len(pd) > 0 {
		e.PD = pd[0]
	}
	return llm
}

func memberRowFromLLM(llm *SLLM) distReplicaMemberRow {
	if llm == nil {
		return distReplicaMemberRow{}
	}
	d := llm.Dist()
	return distReplicaMemberRow{
		Id:              llm.Id,
		Name:            llm.Name,
		Status:          llm.Status,
		DistRole:        d.Role,
		DistRank:        d.Rank,
		DistNnodes:      d.Nnodes,
		DistLeaderId:    d.LeaderId,
		DistGroup:       d.Group,
		CmpId:           llm.CmpId,
		LLMIp:           llm.LLMIp,
		LLMDeploymentId: llm.DeploymentId(),
		PDRole:          llm.GetPDRole(),
		FailureReason:   llm.FailureReason,
	}
}

// FetchDeploymentMemberRows loads instances of the given deployments.
func FetchDeploymentMemberRows(deploymentIds ...string) ([]distReplicaMemberRow, error) {
	if len(deploymentIds) == 0 {
		return nil, nil
	}
	q := GetLLMManager().Query().In("llm_deployment_id", deploymentIds)
	llms := []SLLM{}
	if err := db.FetchModelObjects(GetLLMManager(), q, &llms); err != nil {
		return nil, err
	}
	rows := make([]distReplicaMemberRow, 0, len(llms))
	for i := range llms {
		rows = append(rows, memberRowFromLLM(&llms[i]))
	}
	return rows, nil
}
