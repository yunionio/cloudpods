package llm

import (
	"context"
	"fmt"
	"sort"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// LLMDeploymentSyncReplicasTask reconciles SLLM instances on replica changes
// (scale up / scale down). It runs after the deployment's Replicas is updated
// or after an instance is unexpectedly deleted and the count drifts below the
// desired value.
//
// Unlike LLMDeploymentCreateTask, this task's body does NOT carry the original
// create-time payload (nets / auto_start / host_paths). Those fields are read
// from the deployment row, where PostCreate persisted them.
//
// PD deployments use replicas as a 0/1 switch: 0 deletes every member, 1
// recreates the group when none remain. Role counts stay in pd_config.
type LLMDeploymentSyncReplicasTask struct {
	taskman.STask
}

func init() {
	taskman.RegisterTask(LLMDeploymentSyncReplicasTask{})
}

func (task *LLMDeploymentSyncReplicasTask) taskFailed(ctx context.Context, model *models.SLLMDeployment, err error) {
	reason := model.TaskFailureReason(ctx, err)
	model.SetStatus(ctx, task.UserCred, api.LLM_STATUS_CREATE_FAIL, reason)
	task.SetStageFailed(ctx, jsonutils.NewString(reason))
}

func (task *LLMDeploymentSyncReplicasTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	model := obj.(*models.SLLMDeployment)
	if model.IsPDEnabled() {
		task.reconcilePD(ctx, model)
		return
	}

	err := reconcileReplicas(ctx, task.UserCred, model, task.GetParams())
	if err != nil {
		task.taskFailed(ctx, model, err)
		return
	}
	task.finishReplicaHealth(ctx, model)
}

func (task *LLMDeploymentSyncReplicasTask) reconcilePD(ctx context.Context, model *models.SLLMDeployment) {
	instances, err := fetchModelInstances(model.Id)
	if err != nil {
		task.taskFailed(ctx, model, errors.Wrap(err, "fetch PD instances"))
		return
	}
	if model.Replicas <= 0 {
		if err := deletePDMembers(ctx, task.UserCred, model, instances); err != nil {
			task.taskFailed(ctx, model, err)
			return
		}
		task.finishReplicaHealth(ctx, model)
		return
	}
	if len(instances) == 0 {
		task.SetStage("OnPDGroupComplete", nil)
		params := jsonutils.NewDict()
		pdTask, err := taskman.TaskManager.NewTask(ctx, "LLMPDGroupCreateTask", model, task.UserCred, params, task.GetTaskId(), "", nil)
		if err != nil {
			task.taskFailed(ctx, model, errors.Wrap(err, "NewTask LLMPDGroupCreateTask"))
			return
		}
		if err := pdTask.ScheduleRun(nil); err != nil {
			task.taskFailed(ctx, model, errors.Wrap(err, "schedule LLMPDGroupCreateTask"))
		}
		return
	}
	task.finishReplicaHealth(ctx, model)
}

func (task *LLMDeploymentSyncReplicasTask) OnPDGroupComplete(ctx context.Context, model *models.SLLMDeployment, body jsonutils.JSONObject) {
	task.finishReplicaHealth(ctx, model)
}

func (task *LLMDeploymentSyncReplicasTask) OnPDGroupCompleteFailed(ctx context.Context, model *models.SLLMDeployment, body jsonutils.JSONObject) {
	task.taskFailed(ctx, model, fmt.Errorf("PD group create failed: %s", body))
}

func (task *LLMDeploymentSyncReplicasTask) finishReplicaHealth(ctx context.Context, model *models.SLLMDeployment) {
	if err := model.SyncReadyReplicas(ctx, task.UserCred); err != nil {
		log.Warningf("LLMDeploymentSyncReplicasTask: SyncReadyReplicas for %s: %s", model.Name, err)
	}
	task.SetStageComplete(ctx, nil)
}

// deletePDMembers removes every PD instance. Followers go first so a
// distributed engine unit does not briefly keep a leader without its ranks.
func deletePDMembers(ctx context.Context, userCred mcclient.TokenCredential, model *models.SLLMDeployment, instances []instanceInfo) error {
	if _, err := db.Update(model, func() error {
		model.PDMembershipStatus = api.LLM_PD_MEMBERSHIP_PENDING
		return nil
	}); err != nil {
		return errors.Wrap(err, "set pd membership pending")
	}
	if len(instances) == 0 {
		return nil
	}
	ordered := append([]instanceInfo(nil), instances...)
	sort.SliceStable(ordered, func(i, j int) bool {
		return distRoleDeletePriority(ordered[i].DistRole) < distRoleDeletePriority(ordered[j].DistRole)
	})
	attempted := 0
	started := 0
	for _, inst := range ordered {
		if pdMemberDeleteInProgress(inst.Status) {
			continue
		}
		attempted++
		llmObj, err := models.GetLLMManager().FetchById(inst.Id)
		if err != nil {
			log.Errorf("reconcile: fetch PD instance %s for deletion: %s", inst.Id, err)
			continue
		}
		llm := llmObj.(*models.SLLM)
		if err := llm.StartDeleteTask(ctx, userCred, ""); err != nil {
			log.Errorf("reconcile: delete PD instance %s failed: %s", inst.Id, err)
			continue
		}
		started++
		log.Infof("reconcile: deleting PD instance %s (%s) for %s stop", inst.Name, inst.Id, model.Name)
	}
	if attempted > 0 && started == 0 {
		return fmt.Errorf("failed to delete any PD member")
	}
	return nil
}

func pdMemberDeleteInProgress(status string) bool {
	switch status {
	case api.LLM_STATUS_DELETING, api.LLM_STATUS_START_DELETE, api.LLM_STATUS_DELETED:
		return true
	default:
		return false
	}
}
