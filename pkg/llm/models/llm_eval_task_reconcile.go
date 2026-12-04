// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package models

import (
	"context"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

// An evaluation is driven by a taskman task running in this process. A row
// still in a live state when the service starts has therefore lost its driver:
// the instance that started it died mid-run. Left alone it would report progress
// forever, and a task that looks busy refuses both a retry and a delete, so the
// only way out of it is the database.

var llmEvalOrphanStates = []string{
	api.LLMEvalStatePending,
	api.LLMEvalStateQueued,
	api.LLMEvalStateRunning,
	api.LLMEvalStateEvaluating,
}

func isLLMEvalOrphanState(state string) bool {
	return utils.IsInStringArray(state, llmEvalOrphanStates)
}

// ReconcileLLMEvalTasksOnStart closes evaluations that a restart interrupted.
// It runs before the API serves, so no run can be in flight yet and every live
// row it finds is genuinely stranded.
func ReconcileLLMEvalTasksOnStart(ctx context.Context) error {
	// A slave node never drove these runs, and closing rows it did not start
	// would wipe the progress of the instance that did.
	if options.Options.IsSlaveNode {
		return nil
	}
	man := GetLLMEvalTaskManager()
	tasks := make([]SLLMEvalTask, 0)
	q := man.Query().In("state", llmEvalOrphanStates).IsFalse("pending_deleted")
	if err := db.FetchModelObjects(man, q, &tasks); err != nil {
		return errors.Wrap(err, "list interrupted evaluations")
	}
	if len(tasks) == 0 {
		return nil
	}
	userCred := auth.AdminCredential()
	for i := range tasks {
		task := &tasks[i]
		if !isLLMEvalOrphanState(task.State) {
			continue
		}
		log.Warningf("evaluation %s(%s) was left %s by a service restart", task.Name, task.Id, task.State)
		if err := task.SetMessage(
			ctx, "evaluation interrupted by an llm service restart, retry to run it again"); err != nil {
			log.Errorf("record interrupted evaluation %s: %s", task.Id, err)
		}
		if err := task.SetState(ctx, userCred, api.LLMEvalStateError); err != nil {
			log.Errorf("close interrupted evaluation %s: %s", task.Id, err)
			continue
		}
		if task.KeepRunner {
			// Keeping the container is what the caller asked for, and the next
			// run reuses it together with its cached predictions.
			continue
		}
		if err := task.DeleteRunnerServer(ctx, userCred); err != nil {
			// A runner that outlives its task is visible in the console and
			// costs its memory, but the row is already closed and retryable.
			log.Warningf("release runner of interrupted evaluation %s: %s", task.Id, err)
		}
	}
	return nil
}
