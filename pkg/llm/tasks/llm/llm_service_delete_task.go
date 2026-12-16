package llm

import (
	"context"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

// LLMServiceDeleteTask cascades deletion of all SLLM instances under an LLM
// service (inference deployment or cache service), then deletes the service
// record and its managed SKU.
//
// Flow:
//  1. OnInit: enumerate all child SLLM instances.
//  2. Set stage to "OnInstancesDeleted" and start each child's delete task
//     with this task as parent.
//  3. Framework invokes OnInstancesDeleted after all child tasks complete.
//  4. OnInstancesDeleted calls RealDelete on the service record.
type LLMServiceDeleteTask struct {
	taskman.STask
}

func init() {
	taskman.RegisterTask(LLMServiceDeleteTask{})
}

func (task *LLMServiceDeleteTask) taskFailed(ctx context.Context, svc models.ILLMService, err error) {
	svc.SetStatus(ctx, task.UserCred, api.LLM_STATUS_DELETE_FAILED, err.Error())
	db.OpsLog.LogEvent(svc, db.ACT_DELETE_FAIL, err, task.UserCred)
	logclient.AddActionLogWithStartable(task, svc, logclient.ACT_DELETE, err, task.UserCred, false)
	task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
}

func (task *LLMServiceDeleteTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	svc, ok := obj.(models.ILLMService)
	if !ok {
		task.SetStageFailed(ctx, jsonutils.NewString("object is not an llm service"))
		return
	}
	if err := svc.SetStatus(ctx, task.UserCred, api.LLM_STATUS_DELETING, "service delete task started"); err != nil {
		task.taskFailed(ctx, svc, err)
		return
	}

	instances, err := models.ListServiceChildren(svc)
	if err != nil {
		task.taskFailed(ctx, svc, err)
		return
	}
	if len(instances) == 0 {
		task.deleteService(ctx, svc)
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
			log.Errorf("LLMServiceDeleteTask: start delete for %s: %s", inst.Id, err)
			continue
		}
		started++
	}
	if started == 0 {
		log.Warningf("LLMServiceDeleteTask: no child delete tasks started, delete %s directly", svc.GetId())
		task.deleteService(ctx, svc)
	}
}

func (task *LLMServiceDeleteTask) OnInstancesDeleted(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	svc, ok := obj.(models.ILLMService)
	if !ok {
		task.SetStageFailed(ctx, jsonutils.NewString("object is not an llm service"))
		return
	}
	task.deleteService(ctx, svc)
}

func (task *LLMServiceDeleteTask) OnInstancesDeletedFailed(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	svc, ok := obj.(models.ILLMService)
	if !ok {
		task.SetStageFailed(ctx, jsonutils.NewString("object is not an llm service"))
		return
	}
	// Even if some children failed to delete, keep going: failed instances stay
	// visible and can be cleaned up manually.
	log.Warningf("LLMServiceDeleteTask: some instances failed to delete: %s", body)
	task.deleteService(ctx, svc)
}

func (task *LLMServiceDeleteTask) deleteService(ctx context.Context, svc models.ILLMService) {
	skuId := svc.ManagedSkuId()

	if err := models.DeleteDeploymentAiproxyResources(ctx, svc.GetId()); err != nil {
		log.Warningf("LLMServiceDeleteTask: delete aiproxy resources for %s: %v", svc.GetName(), err)
	}

	if err := svc.RealDelete(ctx, task.UserCred); err != nil {
		log.Errorf("LLMServiceDeleteTask: RealDelete %s: %s", svc.GetId(), err)
		task.taskFailed(ctx, svc, err)
		return
	}
	logclient.AddActionLogWithStartable(task, svc, logclient.ACT_DELETE, nil, task.UserCred, true)

	task.cascadeDeleteSku(ctx, skuId)
	task.SetStageComplete(ctx, nil)
}

// cascadeDeleteSku tries to delete the SKU created for this service. If the SKU
// is still referenced (e.g., by another deployment's instances), the
// framework's ValidateDeleteCondition rejects it and we log + continue.
func (task *LLMServiceDeleteTask) cascadeDeleteSku(ctx context.Context, skuId string) {
	if skuId == "" {
		return
	}
	skuObj, err := models.GetLLMSkuManager().FetchById(skuId)
	if err != nil {
		log.Infof("LLMServiceDeleteTask: SKU %s not found (already deleted?), skip cascade", skuId)
		return
	}
	sku := skuObj.(*models.SLLMSku)
	if err := sku.ValidateDeleteCondition(ctx, nil); err != nil {
		log.Infof("LLMServiceDeleteTask: skip SKU %s delete: %s", skuId, err)
		return
	}
	if err := sku.Delete(ctx, task.UserCred); err != nil {
		log.Errorf("LLMServiceDeleteTask: delete SKU %s: %s", skuId, err)
		return
	}
	log.Infof("LLMServiceDeleteTask: cascade-deleted SKU %s", skuId)
}
