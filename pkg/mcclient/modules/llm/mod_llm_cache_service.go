package llm

import (
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
)

type LLMCacheServiceManager struct {
	modulebase.ResourceManager
}

var (
	LLMCacheServices LLMCacheServiceManager
)

func init() {
	LLMCacheServices = LLMCacheServiceManager{
		ResourceManager: modules.NewLLMManager("llm_cache_service", "llm_cache_services",
			[]string{},
			[]string{},
		),
	}
	modules.Register(&LLMCacheServices)
}
