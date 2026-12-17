package llm

import (
	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/mcclient/options"
)

type LLMCacheServiceListOptions struct {
	options.BaseListOptions
}

func (o *LLMCacheServiceListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

type LLMCacheServiceIdOptions struct {
	ID string `help:"cache service id or name" json:"-" positional:"true"`
}

func (o *LLMCacheServiceIdOptions) GetId() string { return o.ID }

func (o *LLMCacheServiceIdOptions) Params() (jsonutils.JSONObject, error) {
	return nil, nil
}

type LLMCacheServiceCreateOptions struct {
	options.BaseCreateOptions
	LLMImageId     string   `help:"llm image id (llm_type=lmcache); version probed after start" json:"llm_image_id" required:"true"`
	PreferHosts    []string `help:"prefer host ids" json:"prefer_hosts"`
	NetworkId      string   `help:"network id for cache pods" json:"network_id"`
	Memory         int      `help:"L1 memory in MB" json:"memory"`
	ChunkSize      int      `help:"chunk size in tokens" json:"chunk_size"`
	EnableP2P      bool     `help:"enable peer-to-peer reads via coordinator" json:"enable_p2p"`
	EvictionPolicy string   `help:"eviction policy" json:"eviction_policy"`
}

func (o *LLMCacheServiceCreateOptions) Params() (jsonutils.JSONObject, error) {
	return options.StructToParams(o)
}

type LLMCacheServiceUpdateOptions struct {
	LLMCacheServiceIdOptions
	PreferHosts *[]string `help:"prefer host ids" json:"prefer_hosts"`
	NetworkId   *string   `help:"network id" json:"network_id"`
	Memory      *int      `help:"L1 memory in MB" json:"memory"`
	ChunkSize   *int      `help:"chunk size" json:"chunk_size"`
	EnableP2P   *bool     `help:"enable p2p" json:"enable_p2p"`
}

func (o *LLMCacheServiceUpdateOptions) Params() (jsonutils.JSONObject, error) {
	return options.StructToParams(o)
}

type LLMCacheServiceDeleteOptions struct {
	LLMCacheServiceIdOptions
}

type LLMCacheServiceSyncstatusOptions struct {
	LLMCacheServiceIdOptions
}
