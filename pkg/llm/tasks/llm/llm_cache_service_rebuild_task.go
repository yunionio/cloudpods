package llm

import (
	"context"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/llm/models"
)

// LLMCacheServiceRebuildTask deletes every cache pod and reconciles the service
// afterwards so the pods are recreated from the current container template.
//
// Flow:
//  1. OnInit: delete all child server/coordinator pods with this task as parent.
//  2. Framework invokes OnInstancesDeleted after the child tasks complete.
//  3. Reconcile recreates the pods (fresh args, /dev/shm mode and GPU env).
type LLMCacheServiceRebuildTask struct {
	taskman.STask
}

func init() {
	taskman.RegisterTask(LLMCacheServiceRebuildTask{})
}

func (task *LLMCacheServiceRebuildTask) taskFailed(ctx context.Context, svc *models.SLLMCacheService, err error) {
	svc.SetStatus(ctx, task.UserCred, api.LLM_STATUS_START_FAIL, err.Error())
	task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
}

func (task *LLMCacheServiceRebuildTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	svc := obj.(*models.SLLMCacheService)
	instances, err := models.ListServiceChildren(svc)
	if err != nil {
		task.taskFailed(ctx, svc, err)
		return
	}
	if len(instances) == 0 {
		task.rebuild(ctx, svc)
		return
	}

	task.SetStage("OnInstancesDeleted", nil)
	started := 0
	for i := range instances {
		inst := &instances[i]
		if models.IsLLMDeleting(inst.Status) {
			continue
		}
		if err := inst.StartDeleteTask(ctx, task.UserCred, task.GetTaskId()); err != nil {
			log.Errorf("LLMCacheServiceRebuildTask: delete cache pod %s: %s", inst.Id, err)
			continue
		}
		started++
	}
	if started == 0 {
		log.Warningf("LLMCacheServiceRebuildTask: no cache pod delete tasks started, reconciling %s directly", svc.Id)
		task.rebuild(ctx, svc)
	}
}

func (task *LLMCacheServiceRebuildTask) OnInstancesDeleted(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	task.rebuild(ctx, obj.(*models.SLLMCacheService))
}

func (task *LLMCacheServiceRebuildTask) OnInstancesDeletedFailed(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	log.Warningf("LLMCacheServiceRebuildTask: some cache pods failed to delete: %v", body)
	task.rebuild(ctx, obj.(*models.SLLMCacheService))
}

func (task *LLMCacheServiceRebuildTask) rebuild(ctx context.Context, svc *models.SLLMCacheService) {
	if err := svc.SyncChildren(ctx, task.UserCred); err != nil {
		task.taskFailed(ctx, svc, err)
		return
	}
	// Recreated cache pods get new pod IPs; wait until they are running before
	// restarting referencing deployments so the new engine specs resolve the
	// current endpoint instead of a stale pod IP.
	if err := models.WaitForCacheServiceServersRunning(ctx, svc.Id); err != nil {
		task.taskFailed(ctx, svc, err)
		return
	}
	if err := models.RestartDeploymentsUsingCacheService(ctx, task.UserCred, svc.Id); err != nil {
		log.Warningf("LLMCacheServiceRebuildTask: restart referencing deployments for %s: %v", svc.Id, err)
	}
	task.SetStageComplete(ctx, nil)
}
