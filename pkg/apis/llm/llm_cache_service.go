package llm

import (
	"strings"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/apis"
)

const (
	LLM_CACHE_MODE_SHARED = "shared"

	LLM_CACHE_INSTANCE_ROLE_SERVER      = "server"
	LLM_CACHE_INSTANCE_ROLE_COORDINATOR = "coordinator"

	LLM_CACHE_DEFAULT_MEMORY_MB = 20480
	LLM_CACHE_DEFAULT_CPU       = 2
	// LLM_CACHE_DEFAULT_MAX_WORKERS sizes both the GPU-affinity and CPU pools
	// of the MP server. One GPU worker is required per vLLM instance sharing
	// the cache server; the default keeps headroom for a few replicas per node.
	LLM_CACHE_DEFAULT_MAX_WORKERS = 4

	// LLM_CACHE_CONTAINER_OVERHEAD_MB is reserved on top of the L1 capacity
	// for the python runtime, the slab allocator and the HTTP/ZMQ frontends.
	// The pod memory limit must stay above --l1-size-gb, otherwise the cache
	// OOMs as soon as L1 fills up to its eviction watermark.
	LLM_CACHE_CONTAINER_OVERHEAD_MB = 4096

	// LLM_CACHE_TRANSPORT_ZMQ is the request transport spoken by the engine
	// connector (its `lmcache.mp.host` is a `tcp://` address). lmcache >= 0.5.9
	// defaults to gRPC, so the server args pin ZMQ explicitly.
	LLM_CACHE_TRANSPORT_ZMQ = "zmq"

	// Well-known in-pod ports for the shared KV cache server and coordinator.
	LLM_CACHE_ZMQ_PORT         = 5555
	LLM_CACHE_METRICS_PORT     = 8001
	LLM_CACHE_P2P_PORT         = 5560
	LLM_CACHE_COORDINATOR_PORT = 8265

	LLM_CACHE_STATUS_PENDING  = "pending"
	LLM_CACHE_STATUS_READY    = "ready"
	LLM_CACHE_STATUS_DEGRADED = "degraded"
	LLM_CACHE_STATUS_FAILED   = "failed"

	// Version probe status on cache_service (filled after containers start).
	LLM_CACHE_VERSION_PROBE_PENDING = "pending"
	LLM_CACHE_VERSION_PROBE_READY   = "ready"
	LLM_CACHE_VERSION_PROBE_FAILED  = "failed"
)

var LLM_CACHE_INSTANCE_ROLES = sets.NewString(
	LLM_CACHE_INSTANCE_ROLE_SERVER,
	LLM_CACHE_INSTANCE_ROLE_COORDINATOR,
)

func IsLLMCacheInstanceRole(t string) bool {
	return LLM_CACHE_INSTANCE_ROLES.Has(strings.ToLower(strings.TrimSpace(t)))
}

// LLMCacheConfig is the user-declared cache configuration shared by the
// create/update inputs and the details output.
type LLMCacheConfig struct {
	// Memory is the L1 cache capacity in MB, following LLM SKU's memory unit.
	Memory                   int     `json:"memory"`
	ChunkSize                int     `json:"chunk_size"`
	EnableP2P                bool    `json:"enable_p2p"`
	EvictionPolicy           string  `json:"eviction_policy"`
	EvictionTriggerWatermark float64 `json:"eviction_trigger_watermark"`
	EvictionRatio            float64 `json:"eviction_ratio"`
	// IsolatedIPC switches both sides to LMCache's isolated IPC mode, which
	// shares KV handles through the kernel driver instead of a common
	// /dev/shm. It must be enabled on the server and the engine connector
	// together; leave it off unless the engine image supports cuda-python.
	IsolatedIPC bool `json:"isolated_ipc"`
}

// LLMCacheConfigCreate is the create/PATCH form of LLMCacheConfig.
type LLMCacheConfigCreate struct {
	Memory                   int      `json:"memory"`
	ChunkSize                *int     `json:"chunk_size,omitempty"`
	EnableP2P                bool     `json:"enable_p2p"`
	EvictionPolicy           string   `json:"eviction_policy,omitempty"`
	EvictionTriggerWatermark *float64 `json:"eviction_trigger_watermark,omitempty"`
	EvictionRatio            *float64 `json:"eviction_ratio,omitempty"`
	IsolatedIPC              bool     `json:"isolated_ipc"`
}

// LLMCacheConfigUpdate is the PATCH form of LLMCacheConfig.
type LLMCacheConfigUpdate struct {
	Memory                   *int     `json:"memory,omitempty"`
	ChunkSize                *int     `json:"chunk_size,omitempty"`
	EnableP2P                *bool    `json:"enable_p2p,omitempty"`
	EvictionPolicy           *string  `json:"eviction_policy,omitempty"`
	EvictionTriggerWatermark *float64 `json:"eviction_trigger_watermark,omitempty"`
	EvictionRatio            *float64 `json:"eviction_ratio,omitempty"`
	IsolatedIPC              *bool    `json:"isolated_ipc,omitempty"`
}

// LLMCacheState is the observed cache runtime state.
type LLMCacheState struct {
	CacheStatus         string `json:"cache_status"`
	Version             string `json:"version"`
	VersionProbeStatus  string `json:"version_probe_status"`
	VersionProbeMessage string `json:"version_probe_message,omitempty"`
}

// LLMCacheServiceCreateInput creates a shared KV cache service.
type LLMCacheServiceCreateInput struct {
	apis.VirtualResourceCreateInput
	LLMServiceCreateBase

	// Image that provides the cache binaries (llm_type=lmcache). Version is probed after start.
	LLMImageId string `json:"llm_image_id"`
	// NetworkId is required when creating pods that are not co-located with an engine yet.
	NetworkId string `json:"network_id,omitempty"`

	LLMCacheConfigCreate
}

// LLMCacheServiceUpdateInput updates mutable cache-service fields.
type LLMCacheServiceUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput
	LLMServiceUpdateBase

	NetworkId *string `json:"network_id,omitempty"`

	LLMCacheConfigUpdate
}

// LLMCacheServiceListInput filters cache services.
type LLMCacheServiceListInput struct {
	apis.VirtualResourceListInput
}

// LLMCacheInstanceInfo is one running cache component (server or coordinator).
type LLMCacheInstanceInfo struct {
	Id              string `json:"id"`
	Name            string `json:"name"`
	Role            string `json:"role"`
	HostId          string `json:"host_id,omitempty"`
	Host            string `json:"host,omitempty"`
	Status          string `json:"status"`
	Ip              string `json:"ip,omitempty"`
	ZmqPort         int    `json:"zmq_port,omitempty"`
	MetricsPort     int    `json:"metrics_port,omitempty"`
	P2PPort         int    `json:"p2p_port,omitempty"`
	CoordinatorPort int    `json:"coordinator_port,omitempty"`
	ServerId        string `json:"server_id,omitempty"`
}

// LLMCacheServiceDetails is list/show output.
type LLMCacheServiceDetails struct {
	apis.VirtualResourceDetails
	LLMServiceDetailsBase

	LLMImageId   string `json:"llm_image_id"`
	LLMImageName string `json:"llm_image_name,omitempty"`
	NetworkId    string `json:"network_id,omitempty"`
	Network      string `json:"network,omitempty"`

	LLMCacheConfig
	LLMCacheState

	ReadyServers     int                    `json:"ready_servers"`
	DesiredServers   int                    `json:"desired_servers"`
	CoordinatorReady bool                   `json:"coordinator_ready"`
	Instances        []LLMCacheInstanceInfo `json:"instances,omitempty"`
}

// NormalizeLLMCacheServiceCreate applies defaults.
func NormalizeLLMCacheServiceCreate(input *LLMCacheServiceCreateInput) {
	if input == nil {
		return
	}
	if input.Memory <= 0 {
		input.Memory = LLM_CACHE_DEFAULT_MEMORY_MB
	}
	if strings.TrimSpace(input.EvictionPolicy) == "" {
		input.EvictionPolicy = "LRU"
	}
	if input.EvictionTriggerWatermark == nil {
		v := 0.85
		input.EvictionTriggerWatermark = &v
	}
	if input.EvictionRatio == nil {
		v := 0.1
		input.EvictionRatio = &v
	}
}

// ValidateLLMCacheServiceCreate validates create input after Normalize.
func ValidateLLMCacheServiceCreate(input *LLMCacheServiceCreateInput) error {
	if input == nil {
		return errors.Errorf("input is nil")
	}
	if strings.TrimSpace(input.LLMImageId) == "" {
		return errors.Errorf("llm_image_id is required")
	}
	if input.Memory < 1024 {
		return errors.Errorf("memory must be >= 1024 (MB)")
	}
	if input.ChunkSize != nil && *input.ChunkSize < 1 {
		return errors.Errorf("chunk_size must be >= 1")
	}
	if input.EvictionTriggerWatermark != nil {
		w := *input.EvictionTriggerWatermark
		if w < 0 || w > 1 {
			return errors.Errorf("eviction_trigger_watermark must be in [0,1]")
		}
	}
	if input.EvictionRatio != nil {
		r := *input.EvictionRatio
		if r < 0 || r > 1 {
			return errors.Errorf("eviction_ratio must be in [0,1]")
		}
	}
	return nil
}
