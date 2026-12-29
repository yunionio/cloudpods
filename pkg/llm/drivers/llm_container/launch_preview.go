package llm_container

import (
	"context"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// PreviewLaunch delegates to the registered engine implementation. Drivers
// whose engine is not registered return an unsupported-engine result.
func (b *baseDriver) PreviewLaunch(ctx context.Context, userCred mcclient.TokenCredential, req *api.LLMLaunchPreviewRequest) (*api.LLMLaunchPreviewOutput, error) {
	_ = ctx
	_ = userCred
	return launchparams.Preview(req), nil
}
