package llm

import (
	"yunion.io/x/onecloud/cmd/climc/shell"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/llm"
	options "yunion.io/x/onecloud/pkg/mcclient/options/llm"
)

func init() {
	cmd := shell.NewResourceCmd(&modules.LLMCacheServices)
	cmd.List(new(options.LLMCacheServiceListOptions))
	cmd.Show(new(options.LLMCacheServiceIdOptions))
	cmd.Create(new(options.LLMCacheServiceCreateOptions))
	cmd.Update(new(options.LLMCacheServiceUpdateOptions))
	cmd.Delete(new(options.LLMCacheServiceDeleteOptions))
	cmd.Perform("syncstatus", new(options.LLMCacheServiceSyncstatusOptions))
}
