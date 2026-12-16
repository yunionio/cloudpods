package models

import (
	"context"

	"yunion.io/x/log"
	"yunion.io/x/sqlchemy"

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
	if err := BackfillLLMServiceOwner(context.Background()); err != nil {
		log.Errorf("BackfillLLMServiceOwner: %s", err)
	}
	if err := MigrateMembershipColumnsToSpec(context.Background()); err != nil {
		log.Errorf("MigrateMembershipColumnsToSpec: %s", err)
	}
	if err := RebuildLLMSpecIndexes(context.Background()); err != nil {
		log.Errorf("RebuildLLMSpecIndexes: %s", err)
	}
	if err := BackfillDeploymentCacheServiceID(context.Background()); err != nil {
		log.Errorf("BackfillDeploymentCacheServiceID: %s", err)
	}
	if err := BackfillOrphanLLMDeployments(context.Background()); err != nil {
		log.Errorf("BackfillOrphanLLMDeployments: %s", err)
	}
	if err := ReconcileLLMEvalTasksOnStart(context.Background()); err != nil {
		log.Errorf("ReconcileLLMEvalTasksOnStart: %s", err)
	}
	// Cache services used to be rows of llm_deployments_tbl with kind=cache.
	// They now live in llm_cache_services_tbl; stale rows should be recreated.
	// The kind column is no longer part of the model, so use a raw query and
	// ignore the error when the column does not exist.
	var legacyCount []struct {
		Cnt int `json:"cnt"`
	}
	if err := sqlchemy.NewRawQuery(
		"SELECT COUNT(*) AS cnt FROM llm_deployments_tbl WHERE deleted = 0 AND kind = 'cache'",
		"cnt",
	).All(&legacyCount); err == nil && len(legacyCount) > 0 && legacyCount[0].Cnt > 0 {
		log.Warningf("found %d legacy kind=cache row(s) in llm_deployments_tbl; recreate those cache services", legacyCount[0].Cnt)
	}
	return nil
}
