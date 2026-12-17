package models

import (
	"context"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	loggermodules "yunion.io/x/onecloud/pkg/mcclient/modules/logger"
)

const computeActionLogQueryLimit = 20

// fetchComputeFailureDetailFromActionLogs reads the most recent compute
// status-change operation log for the LLM's pod and primary container. This
// keeps the root cause lookup in the LLM service without adding columns to
// compute models. It is best-effort: missing logs or logger errors fall back to
// the caller's status-based reason.
func fetchComputeFailureDetailFromActionLogs(ctx context.Context, llm *SLLM, server *computeapi.ServerDetails) string {
	if server == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	session := auth.GetAdminSession(ctx, options.Options.Region)
	if session == nil {
		return ""
	}
	type target struct {
		objType string
		objId   string
	}
	targets := make([]target, 0, len(server.Containers)+1)
	if llm != nil {
		if primary, err := getLLMPrimaryContainer(ctx, llm, server.Containers); err == nil && primary != nil && primary.Id != "" {
			targets = append(targets, target{"container", primary.Id})
		}
	}
	for _, ctr := range server.Containers {
		if ctr == nil || ctr.Id == "" {
			continue
		}
		duplicated := false
		for _, t := range targets {
			if t.objType == "container" && t.objId == ctr.Id {
				duplicated = true
				break
			}
		}
		if !duplicated {
			targets = append(targets, target{"container", ctr.Id})
		}
	}
	if server.Id != "" {
		targets = append(targets, target{"server", server.Id})
	}

	for _, target := range targets {
		if detail := queryLatestComputeFailureDetail(session, target.objType, target.objId); detail != "" {
			if normalized := NormalizeLLMFailureReason(detail); normalized != "" {
				return normalized
			}
			return detail
		}
	}
	return ""
}

func queryLatestComputeFailureDetail(session *mcclient.ClientSession, objType, objId string) string {
	params := jsonutils.NewDict()
	params.Set("obj_id", jsonutils.NewString(objId))
	params.Set("obj_type", jsonutils.NewStringArray([]string{objType}))
	params.Set("limit", jsonutils.NewInt(computeActionLogQueryLimit))
	params.Set("scope", jsonutils.NewString("system"))
	params.Set("order", jsonutils.NewString("desc"))
	list, err := loggermodules.Actions.List(session, params)
	if err != nil {
		log.Warningf("LLM failure detail: list %s %s actions: %s", objType, objId, err)
		return ""
	}
	for _, raw := range list.Data {
		action, _ := raw.GetString("action")
		if action != "update_status" {
			continue
		}
		notes, _ := raw.GetString("notes")
		if detail := extractStatusFailureDetail(notes); detail != "" {
			return detail
		}
	}
	return ""
}

// extractStatusFailureDetail parses statusBaseSetStatus notes in the form
// "old=>new: reason" and returns reason only for failure-like target statuses.
func extractStatusFailureDetail(notes string) string {
	notes = strings.TrimSpace(notes)
	if notes == "" {
		return ""
	}
	arrow := strings.Index(notes, "=>")
	if arrow < 0 {
		return ""
	}
	rest := notes[arrow+2:]
	target := rest
	detail := ""
	if idx := strings.Index(rest, ":"); idx >= 0 {
		target = rest[:idx]
		detail = strings.TrimSpace(rest[idx+1:])
	}
	target = strings.TrimSpace(target)
	if !isComputeFailureStatusName(target) {
		return ""
	}
	return detail
}

func isComputeFailureStatusName(status string) bool {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		return false
	}
	return strings.Contains(status, "fail") ||
		strings.Contains(status, "crash") ||
		strings.Contains(status, "exited")
}
