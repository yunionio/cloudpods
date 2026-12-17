package llm_container

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/llm/pdmode"
	"yunion.io/x/pkg/errors"
)

// pdEnvScriptPrefix exports NIXL side-channel / UCX vars. Call after
// distributedStartScriptPrefix (or alone with that prefix prepended).
func pdEnvScriptPrefix() string {
	return strings.Join([]string{
		`export UCX_NET_DEVICES="${UCX_NET_DEVICES:-${NCCL_SOCKET_IFNAME:-eth0}}"`,
		fmt.Sprintf(`export VLLM_NIXL_SIDE_CHANNEL_PORT="${VLLM_NIXL_SIDE_CHANNEL_PORT:-%d}"`, api.LLM_PD_NIXL_SIDE_CHANNEL_PORT),
		`export VLLM_NIXL_SIDE_CHANNEL_HOST="${VLLM_NIXL_SIDE_CHANNEL_HOST:-$VLLM_HOST_IP}"`,
	}, "\n")
}

// pdStartScriptPrefix resolves iface/IP then NIXL env for single-host PD engines.
func pdStartScriptPrefix() string {
	return distributedStartScriptPrefix() + "\n" + pdEnvScriptPrefix()
}

func appendPDEngineEnv(envs []*commonapi.ContainerKeyValue, injection pdmode.Injection, llm *models.SLLM) []*commonapi.ContainerKeyValue {
	for k, v := range injection.Env {
		// Host is resolved at runtime when the pod IP is not yet known.
		if k == "VLLM_NIXL_SIDE_CHANNEL_HOST" && (llm == nil || strings.TrimSpace(llm.LLMIp) == "") {
			continue
		}
		if k == "VLLM_NIXL_SIDE_CHANNEL_HOST" && llm != nil && strings.TrimSpace(llm.LLMIp) != "" {
			v = strings.TrimSpace(llm.LLMIp)
		}
		if strings.Contains(v, "{{") {
			continue
		}
		envs = append(envs, &commonapi.ContainerKeyValue{Key: k, Value: v})
	}
	return envs
}

func deploymentPDConfig(llm *models.SLLM) *api.PDDisaggregationConfig {
	if llm == nil || llm.DeploymentId() == "" {
		return nil
	}
	obj, err := models.GetLLMDeploymentManager().FetchById(llm.DeploymentId())
	if err != nil {
		return nil
	}
	return obj.(*models.SLLMDeployment).GetPDConfig()
}

func pdKVLoadFailure(cfg *api.PDDisaggregationConfig) string {
	if cfg == nil {
		return api.LLM_PD_KV_LOAD_FAIL
	}
	if cfg.KVLoadFailurePolicy != "" {
		return cfg.KVLoadFailurePolicy
	}
	return api.LLM_PD_KV_LOAD_FAIL
}

func buildPDEngineInjection(llm *models.SLLM) (pdmode.Injection, bool, error) {
	if llm == nil || !llm.IsPDEngine() {
		return pdmode.Injection{}, false, nil
	}
	cfg := deploymentPDConfig(llm)
	modeName := api.LLM_PD_MODE_VLLM_NIXL
	if cfg != nil && cfg.Mode != "" {
		modeName = cfg.Mode
	}
	mode, ok := pdmode.Get(modeName)
	if !ok {
		return pdmode.Injection{}, false, errors.Errorf("unknown pd mode %q", modeName)
	}
	inj, err := pdmode.RenderEngineInjection(mode, llm.GetPDRole(), pdmode.Variables{
		WorkerIP:        strings.TrimSpace(llm.LLMIp),
		SideChannelPort: api.LLM_PD_NIXL_SIDE_CHANNEL_PORT,
		KVLoadFailure:   pdKVLoadFailure(cfg),
	})
	if err != nil {
		return pdmode.Injection{}, false, err
	}
	return inj, true, nil
}

func listPDPeerURLs(deploymentId, role string) ([]string, error) {
	q := models.GetLLMManager().Query("id", "status", "llm_ip", "pd_role", "dist_role").
		Equals("llm_deployment_id", deploymentId).
		Equals("pd_role", role).
		Equals("status", api.LLM_STATUS_RUNNING)
	type row struct {
		Id       string
		Status   string
		LLMIp    string
		PDRole   string
		DistRole string
	}
	var rows []row
	if err := q.All(&rows); err != nil {
		return nil, err
	}
	urls := make([]string, 0, len(rows))
	for _, r := range rows {
		// Only HTTP endpoints (single-pod or distributed leaders) join the router.
		if r.DistRole == api.LLM_DIST_ROLE_FOLLOWER {
			continue
		}
		ip := strings.TrimSpace(r.LLMIp)
		if ip == "" {
			continue
		}
		urls = append(urls, "http://"+net.JoinHostPort(ip, strconv.Itoa(api.LLM_VLLM_DEFAULT_PORT)))
	}
	return urls, nil
}

func buildPDRouterPlan(llm *models.SLLM) (pdmode.RouterPlan, error) {
	cfg := deploymentPDConfig(llm)
	modeName := api.LLM_PD_MODE_VLLM_NIXL
	if cfg != nil && cfg.Mode != "" {
		modeName = cfg.Mode
	}
	mode, ok := pdmode.Get(modeName)
	if !ok {
		return pdmode.RouterPlan{}, errors.Errorf("unknown pd mode %q", modeName)
	}
	prefill, err := listPDPeerURLs(llm.DeploymentId(), api.LLM_PD_ROLE_PREFILL)
	if err != nil {
		return pdmode.RouterPlan{}, errors.Wrap(err, "list prefill peers")
	}
	decode, err := listPDPeerURLs(llm.DeploymentId(), api.LLM_PD_ROLE_DECODE)
	if err != nil {
		return pdmode.RouterPlan{}, errors.Wrap(err, "list decode peers")
	}
	host := strings.TrimSpace(llm.LLMIp)
	if host == "" {
		host = "0.0.0.0"
	}
	return pdmode.RenderRouterPlan(mode, pdmode.Variables{
		WorkerIP:    host,
		Port:        api.LLM_VLLM_DEFAULT_PORT,
		PrefillURLs: prefill,
		DecodeURLs:  decode,
	})
}

func buildPDRouterStartScript(llm *models.SLLM) (string, error) {
	plan, err := buildPDRouterPlan(llm)
	if err != nil {
		return "", err
	}
	parts := make([]string, 0, len(plan.Entrypoint)+len(plan.Args))
	parts = append(parts, plan.Entrypoint...)
	for _, a := range plan.Args {
		parts = append(parts, shellQuoteSingle(a))
	}
	// Bind on all interfaces when pod IP was unknown at create time.
	cmd := strings.Join(parts, " ")
	prefix := strings.Join([]string{
		distributedStartScriptPrefix(),
		`# rewrite --host 0.0.0.0 is already set when LLMIp was empty`,
	}, "\n")
	return prefix + "\n" + "exec " + cmd, nil
}

func filterBackendParametersForPD(items []string) []string {
	protected := pdmode.ProtectedVLLMKeys()
	out := make([]string, 0, len(items))
	for _, item := range items {
		key := distributedParameterKey(item)
		if _, ok := protected[key]; ok {
			continue
		}
		switch key {
		case "tensor-parallel-size", "tp", "tp-size",
			"pipeline-parallel-size", "pp", "pp-size":
			// Role TP is the planned device count. Role PP is injected after this filter.
			continue
		}
		out = append(out, item)
	}
	return out
}

func distributedParameterKey(item string) string {
	s := strings.TrimSpace(item)
	s = strings.TrimPrefix(s, "--")
	if i := strings.IndexAny(s, " ="); i >= 0 {
		s = s[:i]
	}
	return s
}
