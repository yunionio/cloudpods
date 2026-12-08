// Package pdmode is the closed catalog of prefill/decode disaggregation
// recipes. Business code reads Mode data; it does not hard-code engine flags.
package pdmode

import (
	"encoding/json"
	"fmt"
	"strings"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// Mode is one PD recipe: engine, KV connector, router CLI, and env templates.
type Mode struct {
	Name             string
	Engine           string
	Vendor           string
	KVLeaseSeconds   int
	MinEngineVersion string

	Prefill Role
	Decode  Role
	Router  Router
}

// Role describes one engine role's connector and environment.
type Role struct {
	Name      string
	KVRole    string // kv_producer | kv_consumer
	Connector string // NixlConnector
	Env       map[string]string
}

// Router describes the upstream router process.
type Router struct {
	Entrypoint []string
	Args       []string
	// MembershipUpdate is "dynamic" when POST/DELETE /workers is usable.
	MembershipUpdate string
	Protocol         string // two_hop
}

// Injection is the rendered result for one engine instance.
type Injection struct {
	Env  map[string]string
	Args []string
}

// RouterPlan is the rendered router command line.
type RouterPlan struct {
	Entrypoint []string
	Args       []string
}

var modes = map[string]Mode{
	api.LLM_PD_MODE_VLLM_NIXL: {
		Name:             api.LLM_PD_MODE_VLLM_NIXL,
		Engine:           api.LLM_MODEL_BACKEND_VLLM,
		Vendor:           computeapi.GPU_RUNTIME_VENDOR_NVIDIA,
		KVLeaseSeconds:   60,
		MinEngineVersion: "0.27.1",
		Prefill: Role{
			Name:      api.LLM_PD_ROLE_PREFILL,
			KVRole:    "kv_producer",
			Connector: "NixlConnector",
			Env: map[string]string{
				"VLLM_NIXL_SIDE_CHANNEL_HOST": "{{worker_ip}}",
				"VLLM_NIXL_SIDE_CHANNEL_PORT": "{{side_channel_port}}",
				"UCX_NET_DEVICES":             "{{net_device}}",
			},
		},
		Decode: Role{
			Name:      api.LLM_PD_ROLE_DECODE,
			KVRole:    "kv_consumer",
			Connector: "NixlConnector",
			Env: map[string]string{
				"VLLM_NIXL_SIDE_CHANNEL_HOST": "{{worker_ip}}",
				"VLLM_NIXL_SIDE_CHANNEL_PORT": "{{side_channel_port}}",
				"UCX_NET_DEVICES":             "{{net_device}}",
			},
		},
		Router: Router{
			Entrypoint:       []string{"vllm-router"},
			MembershipUpdate: "dynamic",
			Protocol:         "two_hop",
			Args: []string{
				"--enable-igw",
				"--vllm-pd-disaggregation",
				"--kv-connector", "nixl",
				"--host", "{{worker_ip}}",
				"--port", "{{port}}",
				"--prefill-policy", "cache_aware",
				"--decode-policy", "round_robin",
			},
		},
	},
}

// Get returns a known mode by name.
func Get(name string) (Mode, bool) {
	m, ok := modes[strings.ToLower(strings.TrimSpace(name))]
	return m, ok
}

// MustGet returns a mode or panics (tests / init only).
func MustGet(name string) Mode {
	m, ok := Get(name)
	if !ok {
		panic("unknown pd mode: " + name)
	}
	return m
}

// Variables for template rendering.
type Variables struct {
	WorkerIP        string
	SideChannelPort int
	NetDevice       string
	Port            int
	KVLoadFailure   string
	KVLeaseSeconds  int
	PrefillURLs     []string
	DecodeURLs      []string
}

// RenderEngineInjection builds env and --kv-transfer-config for a P/D role.
func RenderEngineInjection(mode Mode, roleName string, vars Variables) (Injection, error) {
	var role Role
	switch roleName {
	case api.LLM_PD_ROLE_PREFILL:
		role = mode.Prefill
	case api.LLM_PD_ROLE_DECODE:
		role = mode.Decode
	default:
		return Injection{}, fmt.Errorf("pdmode: role %q is not an engine role", roleName)
	}

	lease := vars.KVLeaseSeconds
	if lease <= 0 {
		lease = mode.KVLeaseSeconds
	}
	policy := strings.TrimSpace(vars.KVLoadFailure)
	if policy == "" {
		policy = api.LLM_PD_KV_LOAD_FAIL
	}

	ctx := renderContext(vars, lease)
	env := make(map[string]string, len(role.Env))
	for k, v := range role.Env {
		env[k] = render(v, ctx)
	}

	descriptor := map[string]interface{}{
		"kv_connector":           role.Connector,
		"kv_role":                role.KVRole,
		"kv_load_failure_policy": policy,
		"kv_connector_extra_config": map[string]interface{}{
			"kv_lease_duration": lease,
		},
	}
	raw, err := json.Marshal(descriptor)
	if err != nil {
		return Injection{}, err
	}
	return Injection{
		Env:  env,
		Args: []string{"--kv-transfer-config", string(raw)},
	}, nil
}

// RenderRouterPlan builds the vllm-router argv including peer URLs.
func RenderRouterPlan(mode Mode, vars Variables) (RouterPlan, error) {
	if len(vars.PrefillURLs) == 0 || len(vars.DecodeURLs) == 0 {
		return RouterPlan{}, fmt.Errorf("pdmode: router requires at least one prefill and one decode URL")
	}
	ctx := renderContext(vars, mode.KVLeaseSeconds)
	args := make([]string, 0, len(mode.Router.Args)+2*(len(vars.PrefillURLs)+len(vars.DecodeURLs)))
	for _, a := range mode.Router.Args {
		args = append(args, render(a, ctx))
	}
	for _, u := range vars.PrefillURLs {
		args = append(args, "--prefill", u)
	}
	for _, u := range vars.DecodeURLs {
		args = append(args, "--decode", u)
	}
	entry := make([]string, len(mode.Router.Entrypoint))
	copy(entry, mode.Router.Entrypoint)
	return RouterPlan{Entrypoint: entry, Args: args}, nil
}

func renderContext(vars Variables, lease int) map[string]string {
	netDev := strings.TrimSpace(vars.NetDevice)
	if netDev == "" {
		netDev = "eth0"
	}
	port := vars.Port
	if port <= 0 {
		port = api.LLM_VLLM_DEFAULT_PORT
	}
	side := vars.SideChannelPort
	if side <= 0 {
		side = api.LLM_PD_NIXL_SIDE_CHANNEL_PORT
	}
	return map[string]string{
		"worker_ip":         strings.TrimSpace(vars.WorkerIP),
		"side_channel_port": fmt.Sprintf("%d", side),
		"net_device":        netDev,
		"port":              fmt.Sprintf("%d", port),
		"kv_lease_duration": fmt.Sprintf("%d", lease),
	}
}

func render(tmpl string, ctx map[string]string) string {
	out := tmpl
	for k, v := range ctx {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

// ProtectedVLLMKeys must not be set by user backend_parameters under PD.
func ProtectedVLLMKeys() map[string]struct{} {
	return map[string]struct{}{
		"kv-transfer-config": {},
	}
}
