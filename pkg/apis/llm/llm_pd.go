package llm

import (
	"reflect"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/gotypes"
	"yunion.io/x/pkg/util/sets"
)

func init() {
	gotypes.RegisterSerializable(reflect.TypeOf(&PDDisaggregationConfig{}), func() gotypes.ISerializable {
		return &PDDisaggregationConfig{}
	})
	gotypes.RegisterSerializable(reflect.TypeOf(&ManualUnits{}), func() gotypes.ISerializable {
		return &ManualUnits{}
	})
}

// Prefill/decode disaggregation roles on SLLM instances.
const (
	LLM_PD_ROLE_PREFILL = "prefill"
	LLM_PD_ROLE_DECODE  = "decode"
	LLM_PD_ROLE_ROUTER  = "router"
)

var LLM_PD_ROLES = sets.NewString(
	LLM_PD_ROLE_PREFILL,
	LLM_PD_ROLE_DECODE,
	LLM_PD_ROLE_ROUTER,
)

func IsLLMPDRole(t string) bool {
	return LLM_PD_ROLES.Has(strings.ToLower(strings.TrimSpace(t)))
}

// PD disaggregation modes. MVP ships vllm-nixl only.
const (
	LLM_PD_MODE_VLLM_NIXL = "vllm-nixl"
)

var LLM_PD_MODES = sets.NewString(
	LLM_PD_MODE_VLLM_NIXL,
)

func IsLLMPDMode(t string) bool {
	return LLM_PD_MODES.Has(strings.ToLower(strings.TrimSpace(t)))
}

// KV load failure policies for vllm-nixl decode.
const (
	LLM_PD_KV_LOAD_FAIL      = "fail"
	LLM_PD_KV_LOAD_RECOMPUTE = "recompute"
)

var LLM_PD_KV_LOAD_FAILURE_POLICIES = sets.NewString(
	LLM_PD_KV_LOAD_FAIL,
	LLM_PD_KV_LOAD_RECOMPUTE,
)

// Router membership reconcile status on SLLMDeployment.
const (
	LLM_PD_MEMBERSHIP_DISABLED = "disabled"
	LLM_PD_MEMBERSHIP_PENDING  = "pending"
	LLM_PD_MEMBERSHIP_SYNCED   = "synced"
	LLM_PD_MEMBERSHIP_PARTIAL  = "partial"
	LLM_PD_MEMBERSHIP_FAILED   = "failed"
)

// Fixed in-pod NIXL side-channel port for PD members (each pod has its own netns).
const LLM_PD_NIXL_SIDE_CHANNEL_PORT = 5600

// Where the platform places PD role units.
const (
	LLM_PD_PLACEMENT_AUTO   = "auto"
	LLM_PD_PLACEMENT_MANUAL = "manual"
)

var LLM_PD_PLACEMENTS = sets.NewString(
	LLM_PD_PLACEMENT_AUTO,
	LLM_PD_PLACEMENT_MANUAL,
)

// PDRankPin is one rank of a manually placed PD unit.
type PDRankPin struct {
	HostId    string   `json:"host_id"`
	DeviceIds []string `json:"device_ids,omitempty"`
}

// PDUnitPin is one replica of a role. Followers are the extra ranks when that
// replica spans more than one host (PD pp >= 2, or distributed nnodes >= 2).
type PDUnitPin struct {
	HostId    string      `json:"host_id"`
	DeviceIds []string    `json:"device_ids,omitempty"`
	Followers []PDRankPin `json:"followers,omitempty"`
}

// ManualUnits is the caller-pinned layout for a non-PD deployment. One entry
// per replica. PD pins stay on each role's units.
type ManualUnits []PDUnitPin

func (s ManualUnits) String() string {
	return jsonutils.Marshal(s).String()
}

func (s ManualUnits) IsZero() bool {
	return len(s) == 0
}

// PDRoleSpec is one PD role's replica shape.
type PDRoleSpec struct {
	// Replicas is the number of instances for this role (x of xPyD).
	Replicas int `json:"replicas"`
	// Nnodes is the legacy host count. New requests fold it into PP and store
	// only PP. A stored value is still read when PP is empty.
	Nnodes int `json:"nnodes,omitempty"`
	// TP is tensor-parallel GPUs on each rank. 0 uses the SKU device count.
	TP int `json:"tp,omitempty"`
	// PP is pipeline-parallel hosts per replica. 0 or 1 keeps the replica on
	// one host; >= 2 forces that many hosts and is planned as nnodes.
	PP int `json:"pp,omitempty"`
	// Units is the manual placement of each replica. Required when the
	// deployment placement_mode is manual; length must equal Replicas.
	Units []PDUnitPin `json:"units,omitempty"`
	// BackendParameters are role-specific CLI args (override deployment/SKU list when set).
	BackendParameters []string `json:"backend_parameters,omitempty"`
}

// PDDisaggregationConfig is the JSON body of LLMDeployment.PDConfig.
type PDDisaggregationConfig struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // "vllm-nixl"

	Prefill PDRoleSpec `json:"prefill"`
	Decode  PDRoleSpec `json:"decode"`

	// RouterCPU / RouterMemoryMb override the CPU-only router resource request.
	// Zero means default (2 vCPU / 2048 MiB).
	RouterCPU      float64 `json:"router_cpu,omitempty"`
	RouterMemoryMb int     `json:"router_memory_mb,omitempty"`

	// RouterImageId is the llm_image used by the CPU-only router. Empty keeps
	// the SKU engine image, which must then contain the vllm-router binary.
	RouterImageId string `json:"router_image_id,omitempty"`

	// KVLoadFailurePolicy is fail (default) or recompute; only valid for vllm-nixl.
	KVLoadFailurePolicy string `json:"kv_load_failure_policy,omitempty"`

	// Placement is legacy. New requests use LLMDeployment.PlacementMode and this
	// field is cleared before save.
	Placement string `json:"placement,omitempty"`
}

// Normalize fills defaults for a non-nil enabled config. Call after Validate.
func (c *PDDisaggregationConfig) Normalize() {
	if c == nil {
		return
	}
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Mode == "" {
		c.Mode = LLM_PD_MODE_VLLM_NIXL
	}
	if c.Prefill.Replicas <= 0 {
		c.Prefill.Replicas = 1
	}
	if c.Decode.Replicas <= 0 {
		c.Decode.Replicas = 1
	}
	policy := strings.ToLower(strings.TrimSpace(c.KVLoadFailurePolicy))
	if policy == "" {
		policy = LLM_PD_KV_LOAD_FAIL
	}
	c.KVLoadFailurePolicy = policy
	if c.RouterCPU <= 0 {
		c.RouterCPU = 2
	}
	if c.RouterMemoryMb <= 0 {
		c.RouterMemoryMb = 2048
	}
	foldRoleParallel(&c.Prefill)
	foldRoleParallel(&c.Decode)
	c.Placement = ""
}

// foldRoleParallel stores the host count only in PP. A legacy nnodes >= 2
// becomes PP when PP does not already name a host count. Conflicting values
// are left for Validate.
func foldRoleParallel(spec *PDRoleSpec) {
	if spec == nil {
		return
	}
	if spec.PP >= 2 && spec.Nnodes >= 2 && spec.PP != spec.Nnodes {
		return
	}
	if spec.PP < 2 && spec.Nnodes >= 2 {
		spec.PP = spec.Nnodes
	}
	spec.Nnodes = 0
}

// PlacementMode returns auto when placement is empty.
func (c *PDDisaggregationConfig) PlacementMode() string {
	if c == nil {
		return LLM_PD_PLACEMENT_AUTO
	}
	mode := strings.ToLower(strings.TrimSpace(c.Placement))
	if mode == "" {
		return LLM_PD_PLACEMENT_AUTO
	}
	return mode
}

// IsManualPlacement reports a caller-pinned host (and optional device) layout.
func (c *PDDisaggregationConfig) IsManualPlacement() bool {
	return c != nil && c.PlacementMode() == LLM_PD_PLACEMENT_MANUAL
}

// Role returns the prefill or decode spec. Unknown roles return a zero spec.
func (c *PDDisaggregationConfig) Role(role string) PDRoleSpec {
	if c == nil {
		return PDRoleSpec{}
	}
	switch strings.ToLower(strings.TrimSpace(role)) {
	case LLM_PD_ROLE_PREFILL:
		return c.Prefill
	case LLM_PD_ROLE_DECODE:
		return c.Decode
	default:
		return PDRoleSpec{}
	}
}

// EffectiveNodes is the host count of one replica: PP >= 2, else Nnodes >= 2,
// else a single host. PP == 1 does not inherit deployment nnodes.
func (s PDRoleSpec) EffectiveNodes() int {
	if s.PP >= 2 {
		return s.PP
	}
	if s.PP == 1 {
		return 1
	}
	if s.Nnodes >= 2 {
		return s.Nnodes
	}
	return 1
}

// Validate checks structural rules for an enabled PD config.
func (c *PDDisaggregationConfig) Validate() error {
	if c == nil || !c.Enabled {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	if mode == "" {
		mode = LLM_PD_MODE_VLLM_NIXL
	}
	if !IsLLMPDMode(mode) {
		return errors.Errorf("pd_config.mode must be one of %s", strings.Join(LLM_PD_MODES.List(), ", "))
	}
	if c.Prefill.Replicas < 0 {
		return errors.Error("pd_config.prefill.replicas must be >= 0")
	}
	if c.Decode.Replicas < 0 {
		return errors.Error("pd_config.decode.replicas must be >= 0")
	}
	// Zero replicas are filled to 1 by Normalize; an explicit all-zero after
	// normalize is still a valid 1P1D default.
	for _, role := range []struct {
		name string
		spec PDRoleSpec
	}{
		{"prefill", c.Prefill},
		{"decode", c.Decode},
	} {
		if role.spec.Nnodes < 0 {
			return errors.Errorf("pd_config.%s.nnodes must be >= 0", role.name)
		}
		if role.spec.Nnodes == 1 {
			return errors.Errorf("pd_config.%s.nnodes=1 is not distributed; leave nnodes empty or set >= 2", role.name)
		}
		if role.spec.TP < 0 {
			return errors.Errorf("pd_config.%s.tp must be >= 0", role.name)
		}
		if role.spec.PP < 0 {
			return errors.Errorf("pd_config.%s.pp must be >= 0", role.name)
		}
		if role.spec.PP == 1 && role.spec.Nnodes >= 2 {
			return errors.Errorf("pd_config.%s.pp=1 is a single host and conflicts with nnodes=%d", role.name, role.spec.Nnodes)
		}
		if role.spec.PP >= 2 && role.spec.Nnodes >= 2 && role.spec.PP != role.spec.Nnodes {
			return errors.Errorf("pd_config.%s.pp=%d conflicts with nnodes=%d", role.name, role.spec.PP, role.spec.Nnodes)
		}
	}
	if c.Prefill.TP > 0 && c.Decode.TP > 0 && c.Decode.TP < c.Prefill.TP {
		return errors.Errorf("pd_config.decode.tp %d must be >= prefill.tp %d", c.Decode.TP, c.Prefill.TP)
	}
	placement := strings.ToLower(strings.TrimSpace(c.Placement))
	if placement != "" && !LLM_PD_PLACEMENTS.Has(placement) {
		return errors.Errorf("pd_config.placement must be one of %s", strings.Join(LLM_PD_PLACEMENTS.List(), ", "))
	}
	policy := strings.ToLower(strings.TrimSpace(c.KVLoadFailurePolicy))
	if policy != "" && !LLM_PD_KV_LOAD_FAILURE_POLICIES.Has(policy) {
		return errors.Errorf("pd_config.kv_load_failure_policy must be one of %s",
			strings.Join(LLM_PD_KV_LOAD_FAILURE_POLICIES.List(), ", "))
	}
	if c.RouterCPU < 0 {
		return errors.Error("pd_config.router_cpu must be >= 0")
	}
	if c.RouterMemoryMb < 0 {
		return errors.Error("pd_config.router_memory_mb must be >= 0")
	}
	return nil
}

// IsEnabled reports whether PD is turned on.
func (c *PDDisaggregationConfig) IsEnabled() bool {
	return c != nil && c.Enabled
}

// String implements gotypes.ISerializable so sqlchemy can store pd_config as JSON.
func (c *PDDisaggregationConfig) String() string {
	if c == nil {
		return ""
	}
	return jsonutils.Marshal(c).String()
}

// IsZero implements gotypes.ISerializable. A disabled config is stored as NULL.
func (c *PDDisaggregationConfig) IsZero() bool {
	return c == nil || !c.Enabled
}
