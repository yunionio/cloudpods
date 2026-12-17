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

func init() {
	taskman.RegisterTask(LLMCacheServiceSyncTask{})
}

type LLMCacheServiceSyncTask struct {
	taskman.STask
}

func (task *LLMCacheServiceSyncTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	svc := obj.(*models.SLLMCacheService)
	if err := svc.SyncChildren(ctx, task.UserCred); err != nil {
		svc.SetStatus(ctx, task.UserCred, api.LLM_STATUS_START_FAIL, err.Error())
		task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
		return
	}
	if err := models.ProbeCacheServiceVersion(ctx, task.UserCred, svc); err != nil {
		log.Warningf("cache service %s probe version: %v", svc.Id, err)
	}
	task.SetStageComplete(ctx, nil)
}
