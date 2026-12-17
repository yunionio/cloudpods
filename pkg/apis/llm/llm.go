package llm

import (
	"time"

	"yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
)

const (
	SERVICE_TYPE    = "llm"
	SERVICE_VERSION = ""
)

type LLMBaseListDetails struct {
	apis.VirtualResourceDetails

	// AccessInfo []AccessInfoListOutput
	Volume Volume `json:"volume"`

	LLMImage      string `json:"llm_image"`
	LLMImageLable string `json:"llm_image_lable"`
	LLMImageName  string `json:"llm_image_name"`
	AppName       string `json:"app_name"`

	VcpuCount  int      `json:"vcpu_count"`
	VmemSizeMb int      `json:"vmem_size_mb"`
	Devices    *Devices `json:"devices"`

	NetworkType string `json:"network_type"`
	NetworkId   string `json:"network_id"`
	Network     string `json:"network"`

	EffectBandwidthMbps int       `json:"effect_bandwidth_mbps"`
	StartTime           time.Time `json:"start_time"`

	LLMStatus string `json:"llm_status"`

	Server string `json:"server"`

	HostInfo

	Zone   string `json:"zone"`
	ZoneId string `json:"zone_id"`

	AdbPublic string `json:"adb_public"`
	AdbAccess string `json:"adb_access"`
}

type MountedModelInfo struct {
	FullName string `json:"fullname"` // 模型全名，如: qwen3:8b
	ModelId  string `json:"model_id"` // 模型ID，如: 500a1f067a9f
	Id       string `json:"id"`       // 秒装包的 ID 主键
}

type LLMListDetails struct {
	LLMBaseListDetails

	LLMSku  string `json:"llm_sku"`
	LLMType string `json:"llm_type"`

	// OwnerKind/OwnerId identify the parent service (llm_deployment or
	// llm_cache_service). LLMDeploymentId is kept for compatibility and is
	// derived from the owner pair for deployment-owned instances.
	OwnerKind       string `json:"owner_kind"`
	OwnerId         string `json:"owner_id"`
	LLMDeploymentId string `json:"llm_deployment_id"`
	LLMDeployment   string `json:"llm_deployment"`

	MountedModelInfos []MountedModelInfo `json:"mounted_model_infos"`

	// Distributed inference membership (empty DistRole means single-pod replica).
	DistRole       string `json:"dist_role"`
	DistRank       int    `json:"dist_rank"`
	DistNnodes     int    `json:"dist_nnodes"`
	DistLeaderId   string `json:"dist_leader_id"`
	DistGroup      int    `json:"dist_group"`
	DistMasterAddr string `json:"dist_master_addr"`
	// Leader host's mapped ports for hostlocal networks (0 = in-pod port).
	DistMasterPort int `json:"dist_master_port"`
	DistDPRPCPort  int `json:"dist_dp_rpc_port"`

	// Prefill/decode disaggregation role (empty = non-PD instance).
	PDRole string `json:"pd_role"`

	// Shared KV cache pod role on the owning cache service (server/coordinator).
	LMCacheRole string `json:"lmcache_role"`

	// FailureReason is the normalized root cause of the current failure status.
	FailureReason string `json:"failure_reason,omitempty"`
}

type LLMBaseCreateInput struct {
	apis.VirtualResourceCreateInput

	PreferHost string `json:"prefer_host"`
	AutoStart  bool   `json:"auto_start"`

	Nets []*computeapi.NetworkConfig `json:"nets"`

	BandwidthMB   int  `json:"bandwidth_mb"`
	DebugMode     bool `json:"debug_mode"`
	RootfsUnlimit bool `json:"rootfs_unlimit"`
}

type LLMCreateInput struct {
	LLMBaseCreateInput
	// MountedModels overrides the SKU's mounted_models when non-empty.
	MountedModelResourceCreateInput

	LLMSkuId        string   `json:"llm_sku_id"`
	LLMImageId      string   `json:"llm_image_id"`
	LLMDeploymentId string   `json:"llm_deployment_id"`
	LLMSpec         *LLMSpec `json:"llm_spec,omitempty"`

	// Parent service ownership. Set by the parent task; the legacy
	// llm_deployment_id is kept in sync during the rollout window.
	OwnerKind string `json:"owner_kind,omitempty"`
	OwnerId   string `json:"owner_id,omitempty"`

	// Devices/HostPaths override the corresponding sku fields when set.
	HostPaths *HostPaths `json:"host_paths,omitempty"`
	Devices   *Devices   `json:"devices,omitempty"`
}

// LLMUpdateInput is the request body for updating an LLM (including llm_spec overrides).
type LLMUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput
	// MountedModels overrides the SKU's mounted_models when non-empty.
	MountedModelResourceUpdateInput

	InstantModelQuotaGb *int     `json:"instant_model_quota_gb,omitempty"`
	LLMSpec             *LLMSpec `json:"llm_spec,omitempty"`

	// Devices/HostPaths override the corresponding sku fields when set.
	HostPaths *HostPaths `json:"host_paths,omitempty"`
	Devices   *Devices   `json:"devices,omitempty"`
}

type LLMBaseListInput struct {
	apis.VirtualResourceListInput
	apis.EnabledResourceBaseListInput

	Host   string   `json:"host"`
	Status []string `json:"status"`

	NetworkType string `json:"network_type"`
	NetworkId   string `json:"network_id"`

	NoVolume   *bool  `json:"no_volume"`
	ListenPort int    `json:"listen_port"`
	PublicIp   string `json:"public_ip"`
	VolumeId   string `json:"volume_id"`
	Unused     *bool  `json:"unused"`
}

type LLMListInput struct {
	LLMBaseListInput

	LLMSku        string   `json:"llm_sku"`
	LLMImage      string   `json:"llm_image"`
	LLMTypes      []string `json:"llm_types"`      // filter by linked SKU's llm_types (e.g. [dify, openclaw])
	LLMType       string   `json:"llm_type"`       // filter by linked SKU's llm_type (e.g. dify)
	LLMDeployment string   `json:"llm_deployment"` // filter by LLMDeployment deployment

	// Parent service filters. LLMDeploymentId is the legacy spelling and maps
	// to OwnerKind=llm_deployment + OwnerId.
	OwnerKind       string `json:"owner_kind"`
	OwnerId         string `json:"owner_id"`
	LLMDeploymentId string `json:"llm_deployment_id"`

	// Spec attribute filters. DistRole/DistGroup/... are typed aliases of the
	// EAV spec index; SpecFilter accepts arbitrary registered keys in the form
	// key:value.
	DistRole     string `json:"dist_role"`
	DistGroup    *int   `json:"dist_group"`
	DistRank     *int   `json:"dist_rank"`
	DistNnodes   *int   `json:"dist_nnodes"`
	DistLeaderId string `json:"dist_leader_id"`
	PDRole       string `json:"pd_role"`
	LMCacheRole  string `json:"lmcache_role"`
	// ExcludeCachePods hides shared-KV cache service children from the generic
	// inference instance list. Show/detail requests leave it unset so cache pods
	// remain fetchable by id.
	ExcludeCachePods bool     `json:"exclude_cache_pods"`
	SpecFilter       []string `json:"spec_filter"`
}

type ModelInfo struct {
	// 秒装模型ID
	Id string `json:"id"`
	// 秒装模型 ModelId
	ModelId string `json:"model_id"`
	// 秒装模型展示的名称，如: Qwen-7B
	DisplayName string `json:"display_name"`
	// 秒装模型 tag，如: 7b
	Tag string `json:"tag"`
	// 秒装模型 LLM 类型
	LlmType string `json:"llm_type"`
}

type LLMPerformQuickModelsInput struct {
	Models []ModelInfo       `json:"models"`
	Method TQuickModelMethod `json:"method"`
}

type LLMBatchPerformOutput struct {
	Data []LLMPerformOutput `json:"data"`
	Task *taskman.STask     `json:"task"`
}

type LLMPerformOutput struct {
	Id            string `json:"id"`
	Name          string `json:"name"`
	RequestStatus int    `json:"request_status"`
	Msg           string `json:"msg"`
	TaskId        string `json:"task_id"`
}

type LLMSyncModelTaskInput struct {
	LLMPerformQuickModelsInput

	LLMStatus         string   `json:"llm_status"`
	InstallModelIds   []string `json:"install_model_ids"`
	InstallDirs       []string `json:"install_dirs"`
	UninstallModelIds []string `json:"uninstall_model_ids"`
}

type LLMMountDirInfo struct {
	ImageId   string `json:"image_id"`
	Host      string `json:"host"`
	Container string `json:"container"`
}

func (info LLMMountDirInfo) ToOverlay() apis.ContainerVolumeMountDiskPostOverlay {
	// uid := int64(1000)
	// gid := int64(1000)
	if len(info.ImageId) > 0 {
		return apis.ContainerVolumeMountDiskPostOverlay{
			Image: &apis.ContainerVolumeMountDiskPostImageOverlay{
				Id: info.ImageId,
			},
			// FsUser:  &uid,
			// FsGroup: &gid,
		}
	}
	return apis.ContainerVolumeMountDiskPostOverlay{
		ContainerTargetDir: info.Container,
		HostLowerDir:       []string{info.Host},
		// FsUser:             &uid,
		// FsGroup:            &gid,
	}
}

type LLMSyncStatusInput struct {
}

type LLMRestartInput struct {
	Force bool `json:"force"`
}

type LLMRestartTaskInput struct {
	LLMId         string
	ResetDataDisk bool
	LLMStatus     string
	SkuId         string
	ImageId       string
	BackupName    string
	Property      []string

	RebindVolumeId string
	OnlyStop       bool
	Force          bool `json:"force"`
}

type LLMChangeNetworkInput struct {
	BandwidthMb   int      `json:"bandwidth_mb"`
	WhitePrefxies []string `json:"white_prefxies"`
}

type LLMVolumeInput struct {
	LLMId     string `json:"llm_id"`
	VolumeId  string `json:"volume_id"`
	AutoStart bool   `json:"auto_start"`
}

type LLMAccessUrlInfo struct {
	LoginUrl    string `json:"login_url"`
	PublicUrl   string `json:"public_url"`
	InternalUrl string `json:"internal_url"`
}

// LLMAccessInfo is the response for GET /llms/<id>/login-info: login URL and credentials.
type LLMAccessInfo struct {
	LLMAccessUrlInfo

	Username string            `json:"username,omitempty"`
	Password string            `json:"password,omitempty"`
	Extra    map[string]string `json:"extra,omitempty"`
}

type LLMProviderModelsInput struct {
	URL          string        `json:"url"`
	ProviderType LLMClientType `json:"provider_type"`
}

type LLMProviderModelsOutput struct {
	ProviderType LLMClientType `json:"provider_type"`
	URL          string        `json:"url"`
	Models       []string      `json:"models"`
}
