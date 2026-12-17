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
	"path"
	"strings"

	"yunion.io/x/log"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// BuildLLMMetricsTarget describes how the host agent should scrape this llm pod
// for monitoring metrics. It returns nil for container types that are not
// inference backends (dify, comfyui, desktop, ...).
//
// The target is injected into the pod's guest metadata when the pod is created,
// so the host agent does not need to call back into the llm service.
func BuildLLMMetricsTarget(llm *SLLM, sku *SLLMSku) *api.LLMMetricsTarget {
	if llm == nil || sku == nil {
		return nil
	}
	// PD router is not an inference engine; skip host metrics scrape.
	if llm.IsPDRouter() {
		return nil
	}
	backend := strings.ToLower(strings.TrimSpace(sku.LLMType))
	switch backend {
	case string(api.LLM_CONTAINER_VLLM), string(api.LLM_CONTAINER_SGLANG), string(api.LLM_CONTAINER_OLLAMA), string(api.LLM_CONTAINER_LMCACHE):
	default:
		return nil
	}

	role := llm.GetDistRole()
	if llm.GetPDRole() != "" {
		role = llm.GetPDRole()
	}
	target := &api.LLMMetricsTarget{
		LLMId:        llm.Id,
		LLMName:      llm.Name,
		DeploymentId: llm.DeploymentId(),
		Backend:      backend,
		Role:         role,
		DistGroup:    llm.GetDistGroup(),
		DistRank:     llm.GetDistRank(),
		MetricsPath:  api.DefaultLLMMetricsPath,
	}
	if backend == string(api.LLM_CONTAINER_LMCACHE) {
		target.CacheRole = llm.CacheRole()
		if llm.IsCacheOwner() {
			_, cacheSvcId := llm.EffectiveOwner()
			target.CacheServiceId = cacheSvcId
			target.CacheServiceName = llmCacheServiceName(cacheSvcId)
		}
		target.MetricsPort = api.DefaultLLMMetricsPort(backend)
		// Coordinator has no Prometheus endpoint; only server pods expose
		// lmcache_mp_* metrics on the metrics HTTP port.
		target.Scrape = target.CacheRole == api.LLM_CACHE_INSTANCE_ROLE_SERVER
		return target
	}
	if target.DeploymentId != "" {
		if dep, err := GetLLMDeploymentManager().FetchById(target.DeploymentId); err == nil {
			if deployment, ok := dep.(*SLLMDeployment); ok && deployment != nil {
				target.DeploymentName = deployment.Name
				if cfg := deployment.GetExtendedKVCache(); cfg != nil && cfg.CacheServiceId != "" {
					target.CacheServiceId = cfg.CacheServiceId
					target.CacheServiceName = llmCacheServiceName(cfg.CacheServiceId)
				}
			}
		} else {
			log.Debugf("llm metrics: fetch deployment %s for llm %s: %v", target.DeploymentId, llm.Name, err)
		}
	}

	target.Model = llmMetricsServedModel(llm, sku)

	target.MetricsPort = api.DefaultLLMMetricsPort(backend)
	if target.MetricsPort <= 0 {
		target.MetricsPort = api.DefaultLLMMetricsPort(string(api.LLM_CONTAINER_VLLM))
	}

	// Followers run headless (vLLM DP) and never serve the business HTTP API,
	// so there is no /metrics to scrape. Pods without a mounted model run
	// "sleep infinity" instead of the engine. Ollama's /metrics is not stable.
	target.Scrape = llmMetricsScrapeDecision(backend, llm.IsDistFollower(), target.Model)
	return target
}

func llmCacheServiceName(cacheServiceId string) string {
	if strings.TrimSpace(cacheServiceId) == "" {
		return ""
	}
	obj, err := GetLLMCacheServiceManager().FetchById(cacheServiceId)
	if err != nil {
		return ""
	}
	if svc, ok := obj.(*SLLMCacheService); ok && svc != nil {
		return svc.Name
	}
	return ""
}

// llmMetricsScrapeDecision reports whether the host agent should scrape this
// pod's engine endpoint.
func llmMetricsScrapeDecision(backend string, isFollower bool, model string) bool {
	return api.SupportsLLMMetricsScrape(backend) && !isFollower && strings.TrimSpace(model) != ""
}

// llmMetricsServedModel returns the model name the engine reports in its
// metrics labels; it mirrors the upstream model key used by aiproxy.
func llmMetricsServedModel(llm *SLLM, sku *SLLMSku) string {
	if llm == nil || sku == nil {
		return ""
	}
	llmType := sku.LLMType
	infos, err := llm.FetchMountedModelInfo()
	if err == nil {
		for i := range infos {
			if key := upstreamModelKeyFromMountedInfo(llmType, &infos[i]); key != "" {
				return key
			}
		}
	}
	for _, m := range GetEffectiveMountedModels(llm, sku) {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if instMdl, _ := GetInstantModelManager().GetInstantModelById(m); instMdl != nil {
			if key := upstreamModelKeyFromInstantModel(llmType, instMdl); key != "" {
				return key
			}
		}
		if key := upstreamModelKeyForBackend(llmType, m, ""); key != "" {
			return key
		}
	}
	if key := UpstreamModelKeyFromLocalPathSku(llm, sku); key != "" {
		return key
	}
	if SkuHasLocalHostPathModel(sku) && strings.TrimSpace(sku.LocalPath) != "" {
		return path.Base(strings.TrimSpace(sku.LocalPath))
	}
	return ""
}

// AttachLLMMetricsTarget injects the encoded metrics target into the pod
// create input's metadata so it reaches the host agent through the guest desc.
func AttachLLMMetricsTarget(data *computeapi.ServerCreateInput, target *api.LLMMetricsTarget) error {
	if data == nil || target == nil {
		return nil
	}
	encoded, err := target.Encode()
	if err != nil {
		return err
	}
	if data.Metadata == nil {
		data.Metadata = make(map[string]string)
	}
	data.Metadata[api.LLMPodMetadataMetrics] = encoded
	return nil
}
