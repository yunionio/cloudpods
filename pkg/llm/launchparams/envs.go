package launchparams

import (
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// ResolveEnvs merges environment-variable layers with last-wins semantics while
// keeping the position of the first occurrence.
func ResolveEnvs(layers ...[]api.LLMLaunchPreviewEnv) []api.LLMLaunchPreviewEnv {
	out := make([]api.LLMLaunchPreviewEnv, 0)
	index := map[string]int{}
	for _, layer := range layers {
		for _, env := range layer {
			key := strings.TrimSpace(env.Key)
			if key == "" {
				continue
			}
			env.Key = key
			if idx, ok := index[key]; ok {
				out[idx] = env
				continue
			}
			index[key] = len(out)
			out = append(out, env)
		}
	}
	return out
}

func resolvePreviewEnvs(eng Engine, req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewEnv {
	skuEnvs := make([]api.LLMLaunchPreviewEnv, 0, len(req.SKUEnvs))
	for _, env := range req.SKUEnvs {
		if strings.TrimSpace(env.Key) == "" {
			continue
		}
		skuEnvs = append(skuEnvs, api.LLMLaunchPreviewEnv{
			Key:    env.Key,
			Value:  env.Value,
			Source: SourceSKU,
			Reason: "configured on the SKU",
		})
	}
	deployEnvs := make([]api.LLMLaunchPreviewEnv, 0, len(req.DeploymentEnvs))
	for _, env := range req.DeploymentEnvs {
		if strings.TrimSpace(env.Key) == "" {
			continue
		}
		deployEnvs = append(deployEnvs, api.LLMLaunchPreviewEnv{
			Key:    env.Key,
			Value:  env.Value,
			Source: SourceDeploymentOverride,
			Reason: "deployment launch override",
		})
	}
	return ResolveEnvs(eng.DefaultEnvs(), eng.PlatformEnvs(req), skuEnvs, deployEnvs)
}

func distributedPreviewEnvs(req *api.LLMLaunchPreviewRequest) []api.LLMLaunchPreviewEnv {
	if req == nil || !req.Distributed {
		return nil
	}
	return []api.LLMLaunchPreviewEnv{
		{
			Key:    "NCCL_SOCKET_IFNAME",
			Value:  "eth0",
			Source: SourcePlatform,
			Locked: true,
			Reason: "multi-host distributed transport interface",
		},
		{
			Key:    "GLOO_SOCKET_IFNAME",
			Value:  "eth0",
			Source: SourcePlatform,
			Locked: true,
			Reason: "multi-host distributed transport interface",
		},
		{
			Key:    "VLLM_HOST_IP",
			Source: SourcePlatform,
			Locked: true,
			Reason: "resolved from the pod network at launch",
		},
	}
}
