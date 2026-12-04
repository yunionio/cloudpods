package models

import (
	"context"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

func InitDB() error {
	for _, manager := range []db.IModelManager{
		db.Metadata,

		// DifyManager,
		// LLMManager,
	} {
		err := manager.InitializeData()
		if err != nil {
			log.Errorf("Manager %s initializeData fail %s", manager.Keyword(), err)
			return err
		} else {
			log.Infof("Manager %s initializeData PASS!", manager.Keyword())
		}
	}
	if err := BackfillOrphanLLMDeployments(context.Background()); err != nil {
		log.Errorf("BackfillOrphanLLMDeployments: %s", err)
	}
	if err := ReconcileLLMEvalTasksOnStart(context.Background()); err != nil {
		log.Errorf("ReconcileLLMEvalTasksOnStart: %s", err)
	}
	return nil
}
