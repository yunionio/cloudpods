package llm_container

import (
	"context"
	"encoding/json"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/llm/pdmode"
)

// buildSharedCacheInjection resolves the node-local cache server for an engine
// and returns env/args. PD decode roles intentionally skip attachment.
//
// When the cache server is not running yet the injection is skipped with a
// warning (the deployment may still be starting); when the server exists but
// cannot be reached from the engine's network the error is returned so the
// engine start fails loudly instead of silently running without a cache.
func buildSharedCacheInjection(ctx context.Context, llm *models.SLLM) (pdmode.Injection, *models.SLLMCacheService, bool, error) {
	if llm == nil || llm.DeploymentId() == "" || llm.IsPDRouter() {
		return pdmode.Injection{}, nil, false, nil
	}
	// Shared MP under PD is only safe on prefill.
	if llm.IsPDEngine() && llm.GetPDRole() != api.LLM_PD_ROLE_PREFILL {
		return pdmode.Injection{}, nil, false, nil
	}
	depObj, err := models.GetLLMDeploymentManager().FetchById(llm.DeploymentId())
	if err != nil {
		return pdmode.Injection{}, nil, false, errors.Wrap(err, "fetch deployment for shared cache")
	}
	dep := depObj.(*models.SLLMDeployment)
	cfg := dep.GetExtendedKVCache()
	if cfg == nil {
		return pdmode.Injection{}, nil, false, nil
	}
	svcObj, err := models.GetLLMCacheServiceManager().FetchById(cfg.CacheServiceId)
	if err != nil {
		return pdmode.Injection{}, nil, false, errors.Wrap(err, "fetch cache service for shared cache")
	}
	svc := svcObj.(*models.SLLMCacheService)

	hostId := ""
	if llm.CmpId != "" {
		hostId = models.FetchLLMHostIdsByCmpIds(ctx, []string{llm.CmpId})[llm.CmpId]
	}
	// At pod create time CmpId is not assigned yet; the scheduler pins the pod
	// to PlacementHostId (prefer_host), which the deployment planner already
	// chose together with the cache server's host set.
	if strings.TrimSpace(hostId) == "" {
		hostId = strings.TrimSpace(llm.PlacementHostId)
	}
	if strings.TrimSpace(hostId) == "" {
		log.Warningf("llm %s: shared cache skipped, host unknown (container not placed yet)", llm.Id)
		return pdmode.Injection{}, nil, false, nil
	}
	server, err := models.FindRunningCacheServerLLMOnHost(cfg.CacheServiceId, hostId)
	if err != nil {
		return pdmode.Injection{}, nil, false, errors.Wrap(err, "find running cache server")
	}
	if server == nil {
		log.Warningf("llm %s: shared cache skipped, no running server on host %s", llm.Id, hostId)
		return pdmode.Injection{}, nil, false, nil
	}
	endpoint, err := models.ResolveCacheServerEndpoint(ctx, llm, server)
	if err != nil {
		return pdmode.Injection{}, nil, false, errors.Wrapf(err, "resolve shared cache endpoint for llm %s", llm.Id)
	}
	desc := pdmode.LocalSharedMPDescriptorWithIsolatedIPC(endpoint.Ip, endpoint.ZmqPort, svc.IsolatedIPC)
	raw, err := pdmode.MarshalKVTransferConfig(desc)
	if err != nil {
		return pdmode.Injection{}, nil, false, err
	}
	return pdmode.Injection{
		Env: map[string]string{
			"PYTHONHASHSEED": "0",
		},
		Args: []string{"--kv-transfer-config", raw, "--shutdown-timeout", "20"},
	}, svc, true, nil
}

func mergePDAndCacheInjection(pdInj pdmode.Injection, hasPD bool, cacheInj pdmode.Injection, hasCache bool) (pdmode.Injection, bool, error) {
	if !hasPD && !hasCache {
		return pdmode.Injection{}, false, nil
	}
	if hasPD && !hasCache {
		return pdInj, true, nil
	}
	if !hasPD && hasCache {
		return cacheInj, true, nil
	}

	pdDesc, err := parseKVTransferArg(pdInj.Args)
	if err != nil {
		return pdmode.Injection{}, false, err
	}
	cacheDesc, err := parseKVTransferArg(cacheInj.Args)
	if err != nil {
		return pdmode.Injection{}, false, err
	}
	role, _ := pdDesc["kv_role"].(string)
	if role == "" {
		role = "kv_producer"
	}
	composed, err := pdmode.ComposeKVTransfer(pdDesc, cacheDesc, role)
	if err != nil {
		return pdmode.Injection{}, false, err
	}
	raw, err := pdmode.MarshalKVTransferConfig(composed)
	if err != nil {
		return pdmode.Injection{}, false, err
	}
	env := map[string]string{}
	for k, v := range pdInj.Env {
		env[k] = v
	}
	for k, v := range cacheInj.Env {
		env[k] = v
	}
	args := []string{"--kv-transfer-config", raw}
	// Keep shutdown-timeout from cache injection when composing.
	for i := 0; i+1 < len(cacheInj.Args); i++ {
		if cacheInj.Args[i] == "--shutdown-timeout" {
			args = append(args, "--shutdown-timeout", cacheInj.Args[i+1])
		}
	}
	return pdmode.Injection{Env: env, Args: args}, true, nil
}

func parseKVTransferArg(args []string) (map[string]interface{}, error) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--kv-transfer-config" {
			out := map[string]interface{}{}
			if err := json.Unmarshal([]byte(args[i+1]), &out); err != nil {
				return nil, err
			}
			return out, nil
		}
	}
	return nil, errors.Errorf("missing --kv-transfer-config")
}

func cacheServiceIsolatedIPC(svc *models.SLLMCacheService) bool {
	return svc != nil && svc.IsolatedIPC
}

func deploymentHasSharedCache(llm *models.SLLM) bool {
	if llm == nil || llm.DeploymentId() == "" {
		return false
	}
	depObj, err := models.GetLLMDeploymentManager().FetchById(llm.DeploymentId())
	if err != nil {
		return false
	}
	return depObj.(*models.SLLMDeployment).GetExtendedKVCache() != nil
}

func appendCacheEngineEnv(envs []*commonapi.ContainerKeyValue, inj pdmode.Injection) []*commonapi.ContainerKeyValue {
	for k, v := range inj.Env {
		envs = append(envs, &commonapi.ContainerKeyValue{Key: k, Value: v})
	}
	return envs
}

func appendInjectionArgsToScript(startScript string, inj pdmode.Injection) string {
	if len(inj.Args) == 0 {
		return startScript
	}
	extra := make([]string, 0, len(inj.Args))
	for _, a := range inj.Args {
		extra = append(extra, shellQuoteSingle(a))
	}
	return startScript + " " + strings.Join(extra, " ")
}
