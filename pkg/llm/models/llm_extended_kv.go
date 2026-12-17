package models

import (
	"context"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/lmcache"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// GetExtendedKVCache returns the typed shared-cache config when enabled.
func (model *SLLMDeployment) GetExtendedKVCache() *api.ExtendedKVCacheConfig {
	if model == nil || model.ExtendedKVCache == nil || !model.ExtendedKVCache.Enabled {
		return nil
	}
	cp := *model.ExtendedKVCache
	cp.Normalize()
	return &cp
}

func validateExtendedKVCacheForDeployment(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	llmType string,
	backendVersion string,
	cfg *api.ExtendedKVCacheConfig,
) error {
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	if err := cfg.Validate(); err != nil {
		return httperrors.NewInputParameterError("%s", err.Error())
	}
	lt := strings.ToLower(strings.TrimSpace(llmType))
	if lt != string(api.LLM_CONTAINER_VLLM) && lt != api.LLM_MODEL_BACKEND_VLLM {
		return httperrors.NewInputParameterError("extended_kv_cache is only supported for vllm")
	}
	obj, err := GetLLMCacheServiceManager().FetchByIdOrName(ctx, userCred, cfg.CacheServiceId)
	if err != nil {
		return httperrors.NewResourceNotFoundError2(GetLLMCacheServiceManager().Keyword(), cfg.CacheServiceId)
	}
	svc := obj.(*SLLMCacheService)
	if err := cacheServiceVersionAttachable(svc); err != nil {
		return httperrors.NewInputParameterError("%s", err.Error())
	}
	if err := lmcache.Compatible(backendVersion, svc.Version); err != nil {
		return httperrors.NewInputParameterError("%s", err.Error())
	}
	cfg.CacheServiceId = svc.GetId()
	cfg.Normalize()
	return nil
}

// BackfillDeploymentCacheServiceID fills the indexed cache_service_id column
// from extended_kv_cache for rows created before the column existed.
func BackfillDeploymentCacheServiceID(ctx context.Context) error {
	var rows []SLLMDeployment
	if err := db.FetchModelObjects(GetLLMDeploymentManager(), GetLLMDeploymentManager().Query(), &rows); err != nil {
		return errors.Wrap(err, "list deployments")
	}
	for i := range rows {
		dep := &rows[i]
		want := ""
		if cfg := dep.GetExtendedKVCache(); cfg != nil {
			want = cfg.CacheServiceId
		}
		if dep.CacheServiceId == want {
			continue
		}
		if _, err := db.Update(dep, func() error {
			dep.CacheServiceId = want
			return nil
		}); err != nil {
			return errors.Wrapf(err, "backfill deployment %s cache_service_id", dep.Id)
		}
	}
	return nil
}

func listDeploymentsReferencingCacheService(cacheServiceId string) ([]string, error) {
	q := GetLLMDeploymentManager().Query().Equals("cache_service_id", cacheServiceId)
	var rows []SLLMDeployment
	if err := db.FetchModelObjects(GetLLMDeploymentManager(), q, &rows); err != nil {
		return nil, errors.Wrap(err, "list deployments")
	}
	out := make([]string, 0, len(rows))
	for i := range rows {
		out = append(out, rows[i].Id)
	}
	return out, nil
}
