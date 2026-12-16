package llm

import "yunion.io/x/jsonutils"

// LLMCustomizedArg is one backend flag. vLLM and SGLang share the shape.
type LLMCustomizedArg struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// VllmCustomizedArg and SGLangCustomizedArg are the same arg shape.
type VllmCustomizedArg = LLMCustomizedArg
type SGLangCustomizedArg = LLMCustomizedArg

// DistMembership is one rank of a multi-host inference replica.
type DistMembership struct {
	Role       string `json:"dist_role,omitempty"`
	Rank       int    `json:"dist_rank,omitempty"`
	Nnodes     int    `json:"dist_nnodes,omitempty"`
	LeaderId   string `json:"dist_leader_id,omitempty"`
	Group      int    `json:"dist_group,omitempty"`
	MasterAddr string `json:"dist_master_addr,omitempty"`
	MasterPort int    `json:"dist_master_port,omitempty"`
	DPRPCPort  int    `json:"dist_dp_rpc_port,omitempty"`
}

func (m DistMembership) IsZero() bool {
	return m.Role == "" && m.Rank == 0 && m.Nnodes == 0 && m.LeaderId == "" &&
		m.Group == 0 && m.MasterAddr == "" && m.MasterPort == 0 && m.DPRPCPort == 0
}

// PDPlacement is the prefill / decode / router role of one instance.
type PDPlacement struct {
	Role string `json:"pd_role,omitempty"`
}

func (p PDPlacement) IsZero() bool {
	return p.Role == ""
}

// LLMEngineSpec is the shared runtime shape of a vLLM or SGLang spec.
// Instance membership (distributed placement / PD role) lives on SLLM columns,
// not in the backend spec.
type LLMEngineSpec struct {
	PreferredModel string              `json:"preferred_model"`
	CustomizedArgs []*LLMCustomizedArg `json:"customized_args,omitempty"`
	// Dist is the distributed inference membership of this instance.
	Dist DistMembership `json:"dist,omitempty"`
	// PD is the prefill/decode disaggregation role of this instance.
	PD PDPlacement `json:"pd,omitempty"`
}

func (e *LLMEngineSpec) IsZero() bool {
	if e == nil {
		return true
	}
	return e.PreferredModel == "" && len(e.CustomizedArgs) == 0 && e.Dist.IsZero() && e.PD.IsZero()
}

// Engine returns the vLLM or SGLang runtime spec. A spec that carries
// placement/membership wins so a stray empty backend object does not hide it.
func (s *LLMSpec) Engine() *LLMEngineSpec {
	if s == nil {
		return nil
	}
	if s.Vllm != nil && (!s.Vllm.Dist.IsZero() || !s.Vllm.PD.IsZero()) {
		return &s.Vllm.LLMEngineSpec
	}
	if s.SGLang != nil && (!s.SGLang.Dist.IsZero() || !s.SGLang.PD.IsZero()) {
		return &s.SGLang.LLMEngineSpec
	}
	if s.Vllm != nil && !s.Vllm.LLMEngineSpec.IsZero() {
		return &s.Vllm.LLMEngineSpec
	}
	if s.SGLang != nil && !s.SGLang.LLMEngineSpec.IsZero() {
		return &s.SGLang.LLMEngineSpec
	}
	if s.Vllm != nil {
		return &s.Vllm.LLMEngineSpec
	}
	if s.SGLang != nil {
		return &s.SGLang.LLMEngineSpec
	}
	return nil
}

// EnsureEngine returns the engine spec for llmType, creating the backend object when missing.
// Types other than sglang use the vLLM object; distributed inference is a vLLM/SGLang concern.
func (s *LLMSpec) EnsureEngine(llmType string) *LLMEngineSpec {
	if s == nil {
		return nil
	}
	switch LLMContainerType(llmType) {
	case LLM_CONTAINER_SGLANG:
		if s.SGLang == nil {
			s.SGLang = &LLMSpecSGLang{}
		}
		return &s.SGLang.LLMEngineSpec
	default:
		if s.Vllm == nil {
			s.Vllm = &LLMSpecVllm{}
		}
		return &s.Vllm.LLMEngineSpec
	}
}

// CloneLLMSpec deep-copies a spec so per-instance placement does not alias a shared template.
func CloneLLMSpec(s *LLMSpec) *LLMSpec {
	if s == nil {
		return &LLMSpec{}
	}
	out := &LLMSpec{}
	if err := jsonutils.Marshal(s).Unmarshal(out); err != nil {
		cp := *s
		return &cp
	}
	return out
}
