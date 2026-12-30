package llm

// LLMLaunchPreviewArg is one resolved engine argument shown in the launch
// preview. Source is one of: platform, model_preset, engine_default, sku,
// deployment_override.
type LLMLaunchPreviewArg struct {
	Key         string `json:"key"`
	Flag        string `json:"flag"`
	Value       string `json:"value,omitempty"`
	Rendered    string `json:"rendered"`
	Source      string `json:"source"`
	Locked      bool   `json:"locked"`
	Overridable bool   `json:"overridable"`
	Reason      string `json:"reason,omitempty"`
}

// LLMLaunchPreviewEnv is one environment variable visible to the inference
// container. Source follows the same vocabulary as LLMLaunchPreviewArg.
type LLMLaunchPreviewEnv struct {
	Key    string `json:"key"`
	Value  string `json:"value,omitempty"`
	Source string `json:"source"`
	Locked bool   `json:"locked"`
	Reason string `json:"reason,omitempty"`
}

type LLMLaunchPreviewWarning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Arg     string `json:"arg,omitempty"`
}

type LLMLaunchPreviewError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Arg     string `json:"arg,omitempty"`
}

// LLMLaunchPreviewOutput describes the command and effective arguments that a
// deployment will start with. It is side-effect free and uses the same resolver
// as the runtime container spec builder.
type LLMLaunchPreviewOutput struct {
	Engine         string                    `json:"engine"`
	BackendVersion string                    `json:"backend_version,omitempty"`
	Image          string                    `json:"image,omitempty"`
	Command        string                    `json:"command,omitempty"`
	Args           []LLMLaunchPreviewArg     `json:"args"`
	Envs           []LLMLaunchPreviewEnv     `json:"envs"`
	Warnings       []LLMLaunchPreviewWarning `json:"warnings,omitempty"`
	Errors         []LLMLaunchPreviewError   `json:"errors,omitempty"`
}

// LLMLaunchPreviewRequest is the driver-facing request consumed by vLLM and
// SGLang to resolve arguments before creating a deployment.
type LLMLaunchPreviewRequest struct {
	Engine               string
	BackendVersion       string
	Image                string
	Categories           []string
	ModelCandidates      []string
	ModelPath            string
	ServedName           string
	Port                 int
	GPUCount             int
	Distributed          bool
	Nnodes               int
	ParallelMode         string
	PipelineParallelSize int
	PresetParameters     []string
	SKUParameters        []string
	SKUEngineParameters  []LLMLaunchPreviewArg
	SKUEnvs              []Env
	DeploymentEnvs       []Env
	DeploymentParameters []string
	// ResolvedParameters are platform/deployment defaults resolved by the same
	// runtime rules (for example default max-model-len) before user overrides.
	ResolvedParameters       []LLMLaunchPreviewArg
	GpuMemoryUtilization     *float64
	GpuMemoryUtilizationAuto bool
	PDEnabled                bool
	ExtendedKVCacheEnabled   bool
}

// LLMDeploymentLaunchPreviewInput is the request body for launch preview. It
// accepts either a deployment draft (llm_sku_id or sku_spec) or an existing
// deployment referenced by llm_deployment_id, with optional field overrides
// used while editing the deployment.
type LLMDeploymentLaunchPreviewInput struct {
	LLMDeploymentCreateInput
	LLMDeploymentId string `json:"llm_deployment_id,omitempty"`
}
