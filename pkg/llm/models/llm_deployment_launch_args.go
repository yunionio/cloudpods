package models

import (
	"context"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// ApplyDeploymentBackendParameters folds deployment-level startup overrides into
// the per-instance engine spec. Deployment values win over SKU/engine-spec values
// with the same flag key.
func ApplyDeploymentBackendParameters(deploy *SLLMDeployment, sku *SLLMSku, spec *api.LLMSpec) (*api.LLMSpec, error) {
	if deploy == nil || sku == nil || len(deploy.BackendParameters) == 0 {
		return spec, nil
	}
	params := launchparams.FilterIncompatibleParameters(sku.LLMType, sku.Categories, deploy.BackendParameters)
	if len(params) == 0 {
		return spec, nil
	}
	keys, values, err := launchparams.ToCustomizedArgs(sku.LLMType, params)
	if err != nil {
		return nil, errors.Wrap(err, "parse deployment backend parameters")
	}
	if len(keys) == 0 {
		return spec, nil
	}
	if spec == nil {
		spec = &api.LLMSpec{}
	}
	eng, ok := launchparams.Get(sku.LLMType)
	if !ok {
		return spec, nil
	}
	return eng.MergeCustomizedArgs(spec, keys, values), nil
}

// BuildDeploymentLaunchLLMSpec resolves the complete deployment-managed engine
// spec: automatic GPU utilization/stage overrides plus deployment backend
// parameter overrides. Both creation and restart use this single path.
func BuildDeploymentLaunchLLMSpec(ctx context.Context, userCred mcclient.TokenCredential, deploy *SLLMDeployment, sku *SLLMSku) (*api.LLMSpec, error) {
	resolved, err := BuildDeploymentResolvedGpuMemoryLLMSpec(ctx, userCred, deploy, sku)
	if err != nil {
		return nil, err
	}
	return ApplyDeploymentBackendParameters(deploy, sku, resolved)
}
