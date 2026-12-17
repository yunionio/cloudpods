package models

import (
	"context"
	"fmt"
	"sort"
	"strings"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

const (
	maxFailedReplicaReasonLength = 800
	maxDeploymentFailureLength   = 4000
)

func deploymentKeepsFailureReason(status string) bool {
	return IsLLMFailureStatus(status) || status == api.LLM_DEPLOYMENT_STATUS_PARTIAL
}

// collectDeploymentFailedReplicas returns all failed replicas of the
// deployment, resolving host placement best-effort. Scheduling failures have
// no host and are reported as unscheduled.
func (model *SLLMDeployment) collectDeploymentFailedReplicas(ctx context.Context, rows []distReplicaMemberRow) []api.LLMFailedReplica {
	if model == nil {
		return nil
	}
	cmpIds := make([]string, 0)
	for _, r := range rows {
		if isDeploymentReplicaFailureStatus(r.Status) && r.CmpId != "" {
			cmpIds = append(cmpIds, r.CmpId)
		}
	}
	servers := fetchDeploymentServerMap(ctx, cmpIds)
	return buildFailedReplicaDetails(rows, servers)
}

func buildFailedReplicaDetails(rows []distReplicaMemberRow, servers map[string]computeapi.ServerDetails) []api.LLMFailedReplica {
	out := make([]api.LLMFailedReplica, 0)
	for _, r := range rows {
		if !isDeploymentReplicaFailureStatus(r.Status) {
			continue
		}
		info := api.LLMFailedReplica{
			Id:     r.Id,
			Name:   r.Name,
			Status: r.Status,
			Role:   r.DistRole,
			Rank:   r.DistRank,
			Group:  r.DistGroup,
		}
		if info.Role == "" {
			info.Role = r.PDRole
		}
		reason := strings.TrimSpace(r.FailureReason)
		if srv, ok := servers[r.CmpId]; ok {
			info.HostId = srv.HostId
			info.Host = srv.Host
			info.Scheduled = srv.HostId != ""
		}
		if reason == "" {
			reason = r.Status
		}
		info.Reason = truncateFailureReason(reason, maxFailedReplicaReasonLength)
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		if out[i].Rank != out[j].Rank {
			return out[i].Rank < out[j].Rank
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Id < out[j].Id
	})
	return out
}

func formatDeploymentFailureReason(running, desired int, failed []api.LLMFailedReplica) string {
	base := fmt.Sprintf("ready_replicas=%d/%d", running, desired)
	if len(failed) == 0 {
		return base
	}
	parts := []string{base, fmt.Sprintf("%d failed replica(s)", len(failed))}
	for _, f := range failed {
		meta := make([]string, 0, 4)
		if f.Status != "" {
			meta = append(meta, f.Status)
		}
		if f.Role != "" {
			if f.Rank > 0 {
				meta = append(meta, fmt.Sprintf("%s#%d", f.Role, f.Rank))
			} else {
				meta = append(meta, f.Role)
			}
		}
		if f.Scheduled && f.Host != "" {
			meta = append(meta, "host="+f.Host)
		} else {
			meta = append(meta, "host=unscheduled")
		}
		reason := truncateFailureReason(f.Reason, maxFailedReplicaReasonLength)
		parts = append(parts, fmt.Sprintf("%s(%s): %s", f.Name, strings.Join(meta, ", "), reason))
	}
	return truncateFailureReason(strings.Join(parts, "; "), maxDeploymentFailureLength)
}

// TaskFailureReason enriches a deployment task failure with the concrete
// reasons of all failed child replicas. It is used by taskFailed helpers so a
// generic outer error (for example "llm X create failed") never hides the
// scheduling/container root cause.
func (model *SLLMDeployment) TaskFailureReason(ctx context.Context, cause error) string {
	causeText := ""
	if cause != nil {
		causeText = NormalizeLLMFailureReason(cause.Error())
	}
	rows, err := FetchDeploymentMemberRows(model.Id)
	if err != nil {
		if causeText != "" {
			return causeText
		}
		return "deployment task failed"
	}
	failed := model.collectDeploymentFailedReplicas(ctx, rows)
	if len(failed) == 0 {
		if causeText != "" {
			return causeText
		}
		return "deployment task failed"
	}
	if causeText == "" {
		return formatDeploymentFailureReason(model.ReadyReplicas, model.Replicas, failed)
	}
	summary := formatDeploymentFailureReason(model.ReadyReplicas, model.Replicas, failed)
	return truncateFailureReason(fmt.Sprintf("%s; %s", causeText, summary), maxDeploymentFailureLength)
}
