package llm

import (
	"reflect"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/gotypes"
	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
)

func init() {
	gotypes.RegisterSerializable(reflect.TypeOf(&ExtendedKVCacheConfig{}), func() gotypes.ISerializable {
		return &ExtendedKVCacheConfig{}
	})
}

// Backend types for LLMModel
const (
	LLM_MODEL_BACKEND_VLLM   = "vllm"
	LLM_MODEL_BACKEND_OLLAMA = "ollama"
	LLM_MODEL_BACKEND_SGLANG = "sglang"
	LLM_MODEL_BACKEND_CUSTOM = "custom"
)

var LLM_MODEL_BACKENDS = sets.NewString(
	LLM_MODEL_BACKEND_VLLM,
	LLM_MODEL_BACKEND_OLLAMA,
	LLM_MODEL_BACKEND_SGLANG,
	LLM_MODEL_BACKEND_CUSTOM,
)

func IsLLMModelBackend(t string) bool {
	return LLM_MODEL_BACKENDS.Has(strings.ToLower(t))
}

// Placement strategies
const (
	LLM_MODEL_PLACEMENT_SPREAD  = "spread"
	LLM_MODEL_PLACEMENT_BINPACK = "binpack"
)

// Parallel modes for distributed inference.
const (
	LLM_DEPLOYMENT_PARALLEL_MODE_PP = "pp"
	LLM_DEPLOYMENT_PARALLEL_MODE_DP = "dp"
)

var LLM_DEPLOYMENT_PARALLEL_MODES = sets.NewString(
	LLM_DEPLOYMENT_PARALLEL_MODE_PP,
	LLM_DEPLOYMENT_PARALLEL_MODE_DP,
)

func IsLLMDeploymentParallelMode(t string) bool {
	return LLM_DEPLOYMENT_PARALLEL_MODES.Has(strings.ToLower(t))
}

// NormalizeLLMDeploymentParallelMode converts empty/unknown values to the
// default "pp" so legacy rows and omitted inputs behave consistently.
func NormalizeLLMDeploymentParallelMode(t string) string {
	if IsLLMDeploymentParallelMode(t) {
		return strings.ToLower(t)
	}
	return LLM_DEPLOYMENT_PARALLEL_MODE_PP
}

var LLM_MODEL_PLACEMENT_STRATEGIES = sets.NewString(
	LLM_MODEL_PLACEMENT_SPREAD,
	LLM_MODEL_PLACEMENT_BINPACK,
)

// Access policies
const (
	LLM_MODEL_ACCESS_PUBLIC        = "public"
	LLM_MODEL_ACCESS_AUTHED        = "authed"
	LLM_MODEL_ACCESS_ALLOWED_USERS = "allowed_users"
)

var LLM_MODEL_ACCESS_POLICIES = sets.NewString(
	LLM_MODEL_ACCESS_PUBLIC,
	LLM_MODEL_ACCESS_AUTHED,
	LLM_MODEL_ACCESS_ALLOWED_USERS,
)

// Model categories
const (
	LLM_MODEL_CATEGORY_LLM            = "llm"
	LLM_MODEL_CATEGORY_EMBEDDING      = "embedding"
	LLM_MODEL_CATEGORY_IMAGE          = "image"
	LLM_MODEL_CATEGORY_RERANKER       = "reranker"
	LLM_MODEL_CATEGORY_SPEECH_TO_TEXT = "speech_to_text"
	LLM_MODEL_CATEGORY_TEXT_TO_SPEECH = "text_to_speech"
)

var LLM_MODEL_CATEGORIES = sets.NewString(
	LLM_MODEL_CATEGORY_LLM,
	LLM_MODEL_CATEGORY_EMBEDDING,
	LLM_MODEL_CATEGORY_IMAGE,
	LLM_MODEL_CATEGORY_RERANKER,
	LLM_MODEL_CATEGORY_SPEECH_TO_TEXT,
	LLM_MODEL_CATEGORY_TEXT_TO_SPEECH,
)

// NormalizeLLMModelCategories lowercases, trims and deduplicates categories.
// An empty result falls back to ["llm"] so deployments without an explicit
// category keep their historical chat behavior.
func NormalizeLLMModelCategories(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		c := strings.ToLower(strings.TrimSpace(raw))
		if c == "" {
			continue
		}
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	if len(out) == 0 {
		return []string{LLM_MODEL_CATEGORY_LLM}
	}
	return out
}

// ValidateLLMModelCategories rejects unknown category values.
func ValidateLLMModelCategories(in []string) error {
	for _, raw := range in {
		c := strings.ToLower(strings.TrimSpace(raw))
		if c == "" {
			continue
		}
		if !LLM_MODEL_CATEGORIES.Has(c) {
			return errors.Errorf("invalid category %q, must be one of %s", raw, strings.Join(LLM_MODEL_CATEGORIES.List(), ","))
		}
	}
	return nil
}

// HasLLMModelCategory reports whether cats contains want (case-insensitive).
func HasLLMModelCategory(cats []string, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	for _, c := range cats {
		if strings.ToLower(strings.TrimSpace(c)) == want {
			return true
		}
	}
	return false
}

// IsLLMEmbeddingCategory reports whether cats marks an embedding model.
func IsLLMEmbeddingCategory(cats []string) bool {
	return HasLLMModelCategory(cats, LLM_MODEL_CATEGORY_EMBEDDING)
}

// IsLLMRerankerCategory reports whether cats marks a reranker model.
func IsLLMRerankerCategory(cats []string) bool {
	return HasLLMModelCategory(cats, LLM_MODEL_CATEGORY_RERANKER)
}

// IsLLMOmniCategory reports whether cats needs vLLM-Omni (--omni):
// image or text_to_speech.
func IsLLMOmniCategory(cats []string) bool {
	return HasLLMModelCategory(cats, LLM_MODEL_CATEGORY_IMAGE) ||
		HasLLMModelCategory(cats, LLM_MODEL_CATEGORY_TEXT_TO_SPEECH)
}

// LLMDeploymentNets is a named slice type so it can be persisted on the
// SLLMDeployment row as a JSON column via sqlchemy.
type LLMDeploymentNets []*computeapi.NetworkConfig

// Intermediate deployment status values + their failure counterparts
const (
	LLM_DEPLOYMENT_STATUS_IMPORTING_MODEL     = "importing_model"
	LLM_DEPLOYMENT_STATUS_IMPORT_MODEL_FAILED = "import_model_failed"
	LLM_DEPLOYMENT_STATUS_CREATING_SKU        = "creating_sku"
	LLM_DEPLOYMENT_STATUS_CREATE_SKU_FAILED   = "create_sku_failed"
	// Instances created, waiting for them to come up to running.
	LLM_DEPLOYMENT_STATUS_DEPLOYING = "deploying"
	// Some replicas running but not all (e.g., one died, scale-up in progress).
	LLM_DEPLOYMENT_STATUS_PARTIAL = "partial"
	// Replica reconcile or syncstatus in progress.
	LLM_DEPLOYMENT_STATUS_SYNCING = "syncing"
	// Restart of all replicas in progress.
	LLM_DEPLOYMENT_STATUS_RESTARTING = "restarting"
	// Desired replicas is zero and no instances remain (scaled to zero / stopped).
	LLM_DEPLOYMENT_STATUS_STOPPED = "stopped"
)

// AiproxySyncStatus values stored on SLLMDeployment.AiproxySyncStatus.
const (
	AIPROXY_SYNC_STATUS_DISABLED = "disabled"
	AIPROXY_SYNC_STATUS_PENDING  = "pending"
	AIPROXY_SYNC_STATUS_SYNCING  = "syncing"
	AIPROXY_SYNC_STATUS_SYNCED   = "synced"
	AIPROXY_SYNC_STATUS_PARTIAL  = "partial"
	AIPROXY_SYNC_STATUS_FAILED   = "failed"
)

// LLMDeploymentCreateInput is the input for creating a new LLMDeployment deployment.
//
// Three modes are supported (mutually exclusive on LLMSkuId vs SkuSpec):
//
//	Mode A: LLMSkuId is set        → reuse existing SKU (ignore SkuSpec/ModelSpec)
//	Mode B: SkuSpec is set         → auto-create SKU (reuse existing mounted models)
//	Mode C: SkuSpec + ModelSpec    → auto-create InstantModel first, then SKU
type LLMDeploymentCreateInput struct {
	apis.VirtualResourceCreateInput
	LLMServiceCreateBase

	// Mode A: reference existing SKU
	LLMSkuId string `json:"llm_sku_id,omitempty"`

	// Mode B: spec to auto-create SKU
	SkuSpec *LLMSkuCreateInput `json:"sku_spec,omitempty"`

	// Mode C: spec to auto-create InstantModel before SKU
	// (only meaningful when SkuSpec is set)
	ModelSpec *InstantModelImportInput `json:"model_spec,omitempty"`

	// Network config for instances (required)
	Nets []*computeapi.NetworkConfig `json:"nets"`
	// Prefer specific host
	PreferHost string `json:"prefer_host"`
	// Host path mounts for instances.
	HostPaths *HostPaths `json:"host_paths,omitempty"`

	// Expected number of replicas (SLLM instances)
	Replicas int `json:"replicas"`
	// Placement strategy: spread or binpack. Used only when PlacementMode is auto.
	PlacementStrategy string `json:"placement_strategy"`
	// PlacementMode is auto (default) or manual for standard, distributed, and PD.
	PlacementMode string `json:"placement_mode,omitempty"`
	// ManualUnits pins hosts for a non-PD deployment. PD pins live on role units.
	ManualUnits *ManualUnits `json:"manual_units,omitempty"`
	// Allow CPU offloading for partial GPU models
	CpuOffloading *bool `json:"cpu_offloading"`
	// Allow distributed inference across multiple hosts
	DistributedInference *bool `json:"distributed_inference"`
	// Nnodes pins the number of pods per logical replica: 0 = auto (prefer a
	// single host), >= 2 = force distributed inference with exactly this many
	// homogeneous nodes. Requires distributed_inference; 1 is rejected because
	// distributed inference needs at least two nodes.
	Nnodes int `json:"nnodes,omitempty"`
	// ParallelMode selects the distributed inference layout for multi-node
	// deployments: "pp" (pipeline parallel, default) or "dp" (data parallel).
	// It only takes effect when distributed_inference is true and there are
	// multiple nodes; single-node pipeline parallelism is still controlled by
	// PipelineParallelSize.
	ParallelMode string `json:"parallel_mode,omitempty"`
	// PipelineParallelSize pins the pipeline parallelism (vLLM
	// --pipeline-parallel-size / SGLang --pp-size): 0 = auto, >= 2 = pin.
	// Overrides the SKU backend parameters; valid without
	// distributed_inference (single-node pipeline parallelism).
	PipelineParallelSize int `json:"pipeline_parallel_size,omitempty"`
	// Deployment-level backend startup parameter overrides (e.g. --max-model-len=8192).
	// Values are merged after the SKU/catalog preset and before platform-owned flags.
	BackendParameters []string `json:"backend_parameters,omitempty"`
	// Deployment-level environment variable overrides applied last to the
	// primary engine container.
	BackendEnvs Envs `json:"backend_envs,omitempty"`
	// Manual GPU selection (JSON)
	GpuSelector *GpuSelector `json:"gpu_selector"`
	// Explicit GPU memory utilization fraction for inference backend.
	GpuMemoryUtilization *float64 `json:"gpu_memory_utilization,omitempty"`
	// Calculate GPU memory utilization from mounted model VRAM and GPU memory
	// (default true for supported backends; pass false to disable).
	AutoGpuMemoryUtilization *bool `json:"auto_gpu_memory_utilization,omitempty"`
	// Host label selector for scheduling (JSON)
	WorkerSelector map[string]string `json:"worker_selector"`
	// Restart instance on error
	RestartOnError *bool `json:"restart_on_error"`
	// Extended KV cache config (JSON)
	ExtendedKVCache *ExtendedKVCacheConfig `json:"extended_kv_cache"`
	// Speculative decoding config (JSON)
	SpeculativeConfig *SpeculativeDecodingConfig `json:"speculative_config"`
	// Access policy: public, authed, allowed_users
	AccessPolicy string `json:"access_policy"`

	// AutoRegisterAiproxy registers running replicas with aiproxy catalog when true (default true; pass false to disable).
	AutoRegisterAiproxy *bool `json:"auto_register_aiproxy"`
	// AiproxyModelPrefix is deprecated and no longer affects client model alias.
	AiproxyModelPrefix string `json:"aiproxy_model_prefix"`

	// PDConfig enables prefill/decode disaggregation. When enabled, Replicas is
	// treated as a 0/1 service switch and role counts come from PDConfig.
	PDConfig *PDDisaggregationConfig `json:"pd_config,omitempty"`
}

// LLMDeploymentUpdateInput is the input for updating an existing LLMModel.
type LLMDeploymentUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput
	LLMServiceUpdateBase

	Replicas             *int         `json:"replicas,omitempty"`
	PlacementStrategy    *string      `json:"placement_strategy,omitempty"`
	PlacementMode        *string      `json:"placement_mode,omitempty"`
	ManualUnits          *ManualUnits `json:"manual_units,omitempty"`
	CpuOffloading        *bool        `json:"cpu_offloading,omitempty"`
	DistributedInference *bool        `json:"distributed_inference,omitempty"`
	Nnodes               *int         `json:"nnodes,omitempty"`
	ParallelMode         *string      `json:"parallel_mode,omitempty"`
	PipelineParallelSize *int         `json:"pipeline_parallel_size,omitempty"`
	BackendParameters    *[]string    `json:"backend_parameters,omitempty"`
	BackendEnvs          *Envs        `json:"backend_envs,omitempty"`
	// RestartInstances controls whether launch config updates restart existing
	// replicas. Defaults to true when omitted.
	RestartInstances         *bool                      `json:"restart_instances,omitempty"`
	GpuSelector              *GpuSelector               `json:"gpu_selector,omitempty"`
	GpuMemoryUtilization     *float64                   `json:"gpu_memory_utilization,omitempty"`
	AutoGpuMemoryUtilization *bool                      `json:"auto_gpu_memory_utilization,omitempty"`
	WorkerSelector           *map[string]string         `json:"worker_selector,omitempty"`
	RestartOnError           *bool                      `json:"restart_on_error,omitempty"`
	ExtendedKVCache          *ExtendedKVCacheConfig     `json:"extended_kv_cache,omitempty"`
	SpeculativeConfig        *SpeculativeDecodingConfig `json:"speculative_config,omitempty"`
	AccessPolicy             *string                    `json:"access_policy,omitempty"`
	AutoRegisterAiproxy      *bool                      `json:"auto_register_aiproxy,omitempty"`
	AiproxyModelPrefix       *string                    `json:"aiproxy_model_prefix,omitempty"`
	PDConfig                 *PDDisaggregationConfig    `json:"pd_config,omitempty"`

	Nets *LLMDeploymentNets `json:"nets,omitempty"`
}

type LLMDeploymentRestartInput struct {
	Force bool `json:"force"`
}

// LLMDeploymentStopInput stops a deployment by scaling replicas to zero.
type LLMDeploymentStopInput struct {
}

// LLMDeploymentStartInput starts a stopped deployment by scaling replicas up.
// When Replicas is nil or <= 0, the target defaults to 1.
type LLMDeploymentStartInput struct {
	Replicas *int `json:"replicas"`
}

type LLMDeploymentSyncstatusInput struct {
}

// Model source types
const (
	LLM_MODEL_SOURCE_HUGGINGFACE = "huggingface"
	LLM_MODEL_SOURCE_MODEL_SCOPE = "model_scope"
	LLM_MODEL_SOURCE_LOCAL_PATH  = "local_path"
)

var LLM_MODEL_SOURCES = sets.NewString(
	LLM_MODEL_SOURCE_HUGGINGFACE,
	LLM_MODEL_SOURCE_MODEL_SCOPE,
	LLM_MODEL_SOURCE_LOCAL_PATH,
)

// LLMDeploymentListInput is the input for listing LLMDeployments.
type LLMDeploymentListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	PlacementStrategy string `json:"placement_strategy"`
	AccessPolicy      string `json:"access_policy"`
	LLMSku            string `json:"llm_sku"` // filter by SKU id or name
	// Filter by the distributed inference flag (legacy rows with NULL do not
	// match either true or false).
	DistributedInference *bool `json:"distributed_inference,omitempty"`
}

// LLMDeploymentDetails is the output for LLMDeployment list/show responses.
type LLMDeploymentDetails struct {
	apis.VirtualResourceDetails
	LLMServiceDetailsBase

	Source               string      `json:"source"`
	HuggingfaceRepoId    string      `json:"huggingface_repo_id"`
	HuggingfaceFilename  string      `json:"huggingface_filename"`
	ModelScopeModelId    string      `json:"model_scope_model_id"`
	ModelScopeFilePath   string      `json:"model_scope_file_path"`
	LocalPath            string      `json:"local_path"`
	Categories           []string    `json:"categories,omitempty"`
	Backend              string      `json:"backend"`
	BackendVersion       string      `json:"backend_version"`
	Replicas             int         `json:"replicas"`
	ReadyReplicas        int         `json:"ready_replicas"`
	PlacementStrategy    string      `json:"placement_strategy"`
	PlacementMode        string      `json:"placement_mode"`
	ManualUnits          []PDUnitPin `json:"manual_units,omitempty"`
	CpuOffloading        *bool       `json:"cpu_offloading,omitempty"`
	DistributedInference *bool       `json:"distributed_inference,omitempty"`
	Nnodes               int         `json:"nnodes"`
	ParallelMode         string      `json:"parallel_mode"`
	PipelineParallelSize int         `json:"pipeline_parallel_size"`
	BackendParameters    []string    `json:"backend_parameters,omitempty"`
	BackendEnvs          Envs        `json:"backend_envs,omitempty"`
	GpuMemoryUtilization *float64    `json:"gpu_memory_utilization,omitempty"`

	// Derived parallel layout of the deployment. Empty for single-host
	// deployments where pipeline parallelism is not pinned.
	TensorParallelSize       int    `json:"tensor_parallel_size,omitempty"`
	DataParallelSize         int    `json:"data_parallel_size,omitempty"`
	DistShape                string `json:"dist_shape,omitempty"`
	AutoGpuMemoryUtilization *bool  `json:"auto_gpu_memory_utilization,omitempty"`
	RestartOnError           *bool  `json:"restart_on_error,omitempty"`
	AccessPolicy             string `json:"access_policy"`

	// Computed: count of running SLLM instances (physical pods, including
	// distributed followers).
	RunningInstances int `json:"running_instances"`

	// FailureReason is the aggregated reason of the deployment's current
	// failure status (replica reasons and task/scheduler errors).
	FailureReason string `json:"failure_reason,omitempty"`
	// FailedReplicas lists every replica currently in a failure status with
	// its normalized failure reason, including replicas that were never
	// scheduled to a host.
	FailedReplicas []LLMFailedReplica `json:"failed_replicas,omitempty"`

	// Computed: multi-host replica topology. DistributedNnodes is the number
	// of pods per logical replica, GpusPerNode the homogeneous GPU count of
	// each pod, and DistGroups the per-replica member/rank/status breakdown.
	// They are empty for single-host deployments.
	DistributedNnodes int                 `json:"distributed_nnodes,omitempty"`
	GpusPerNode       int                 `json:"gpus_per_node,omitempty"`
	DistGroups        []*LLMDistGroupInfo `json:"dist_groups,omitempty"`

	AutoRegisterAiproxy bool   `json:"auto_register_aiproxy"`
	AiproxyModelPrefix  string `json:"aiproxy_model_prefix"`
	AiproxyRoutingId    string `json:"aiproxy_routing_id"`
	AiproxySyncStatus   string `json:"aiproxy_sync_status"`

	PDConfig           *PDDisaggregationConfig `json:"pd_config,omitempty"`
	PDMembershipStatus string                  `json:"pd_membership_status,omitempty"`

	ExtendedKVCache *ExtendedKVCacheConfig `json:"extended_kv_cache,omitempty"`
}

// LLMDistMemberInfo describes one pod (leader or follower) of a multi-host
// replica group.
type LLMDistMemberInfo struct {
	Id     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	Rank   int    `json:"rank"`
	Status string `json:"status"`
	LlmIp  string `json:"llm_ip"`
	Gpus   int    `json:"gpus"`
	HostId string `json:"host_id"`
	Host   string `json:"host"`
}

// LLMDistGroupInfo describes one logical multi-host replica and its members.
type LLMDistGroupInfo struct {
	Group   int                 `json:"group"`
	Leader  string              `json:"leader"`
	Ready   bool                `json:"ready"`
	Members []LLMDistMemberInfo `json:"members"`
}

// Per-replica aiproxy binding sync status (AiproxyInstanceBinding.sync_status).
const (
	AIPROXY_BINDING_SYNC_PENDING = "pending"
	AIPROXY_BINDING_SYNC_SYNCED  = "synced"
	AIPROXY_BINDING_SYNC_FAILED  = "failed"
)

// AiproxyInstanceBinding records one llm replica registered in aiproxy.
type AiproxyInstanceBinding struct {
	LlmId            string `json:"llm_id"`
	ClientModelAlias string `json:"client_model_alias"`
	AiProviderId     string `json:"ai_provider_id"`
	AiProviderName   string `json:"ai_provider_name"`
	BaseURL          string `json:"base_url"`
	SyncStatus       string `json:"sync_status"`
	LastError        string `json:"last_error,omitempty"`
}

// GpuSelector defines manual GPU selection for scheduling.
type GpuSelector struct {
	// GPU IDs in "host:type:index" format
	GpuIds []string `json:"gpu_ids,omitempty"`
	// Number of GPUs per replica
	GpusPerReplica int `json:"gpus_per_replica,omitempty"`
}

// ExtendedKVCacheConfig attaches a shared KV cache service to a deployment.
// Capacity and chunk size live on the referenced CacheService; local
// process-in-engine offload is not supported.
type ExtendedKVCacheConfig struct {
	Enabled bool `json:"enabled"`
	// Mode is "shared" (default when enabled). Other modes are rejected.
	Mode string `json:"mode,omitempty"`
	// CacheServiceId is required when Enabled is true.
	CacheServiceId string `json:"cache_service_id,omitempty"`

	// Deprecated local-sizing fields are ignored for shared mode; kept for
	// forward-compatible JSON unmarshaling of older payloads.
	RamRatio  *float64 `json:"ram_ratio,omitempty"`
	RamSize   *int     `json:"ram_size,omitempty"`
	ChunkSize *int     `json:"chunk_size,omitempty"`
}

// NormalizeExtendedKVCache fills defaults when enabled.
func (c *ExtendedKVCacheConfig) Normalize() {
	if c == nil || !c.Enabled {
		return
	}
	if strings.TrimSpace(c.Mode) == "" {
		c.Mode = LLM_CACHE_MODE_SHARED
	}
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	c.CacheServiceId = strings.TrimSpace(c.CacheServiceId)
}

// ValidateExtendedKVCache checks shared-mode constraints.
func (c *ExtendedKVCacheConfig) Validate() error {
	if c == nil || !c.Enabled {
		return nil
	}
	c.Normalize()
	if c.Mode != LLM_CACHE_MODE_SHARED {
		return errors.Errorf("extended_kv_cache.mode must be %q", LLM_CACHE_MODE_SHARED)
	}
	if c.CacheServiceId == "" {
		return errors.Errorf("extended_kv_cache.cache_service_id is required when enabled")
	}
	return nil
}

// String implements gotypes.ISerializable so sqlchemy can store extended_kv_cache as JSON.
func (c *ExtendedKVCacheConfig) String() string {
	if c == nil {
		return ""
	}
	return jsonutils.Marshal(c).String()
}

// IsZero implements gotypes.ISerializable. A disabled config is stored as NULL.
func (c *ExtendedKVCacheConfig) IsZero() bool {
	return c == nil || !c.Enabled
}

// SpeculativeDecodingConfig configures speculative decoding.
type SpeculativeDecodingConfig struct {
	Enabled             bool   `json:"enabled"`
	Algorithm           string `json:"algorithm,omitempty"` // eagle3, mtp, ngram
	DraftModel          string `json:"draft_model,omitempty"`
	NumDraftTokens      *int   `json:"num_draft_tokens,omitempty"`
	NgramMinMatchLength *int   `json:"ngram_min_match_length,omitempty"`
	NgramMaxMatchLength *int   `json:"ngram_max_match_length,omitempty"`
}
