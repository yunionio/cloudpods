package models

import (
	"context"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/launchparams"
)

func findPreviewArg(args []api.LLMLaunchPreviewArg, key string) *api.LLMLaunchPreviewArg {
	for i := range args {
		if args[i].Key == key {
			return &args[i]
		}
	}
	return nil
}

func TestPreviewResolvedDeploymentArgsIncludesDefaultMaxModelLen(t *testing.T) {
	sku := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_RERANKER},
	}
	args := previewResolvedDeploymentArgs(context.Background(), nil, &SLLMDeployment{}, sku, string(api.LLM_CONTAINER_VLLM))
	arg := findPreviewArg(args, "max-model-len")
	if arg == nil || arg.Value != "8192" || arg.Source != launchparams.SourcePlatform || arg.Locked || !arg.Overridable {
		t.Fatalf("resolved args = %#v", args)
	}

	// Explicit deployment GPU utilization override must still keep the default
	// context limit in preview.
	deploy := &SLLMDeployment{BackendParameters: []string{"--gpu-memory-utilization=0.50"}}
	args = previewResolvedDeploymentArgs(context.Background(), nil, deploy, sku, string(api.LLM_CONTAINER_VLLM))
	if arg := findPreviewArg(args, "max-model-len"); arg == nil || arg.Value != "8192" {
		t.Fatalf("resolved args with explicit gpu util = %#v", args)
	}
}

func TestPreviewResolvedDeploymentArgsSkipsExplicitMaxModelLen(t *testing.T) {
	skuExplicit := &SLLMSku{
		LLMType:           string(api.LLM_CONTAINER_VLLM),
		Categories:        []string{api.LLM_MODEL_CATEGORY_RERANKER},
		BackendParameters: []string{"--max-model-len=4096"},
	}
	if args := previewResolvedDeploymentArgs(context.Background(), nil, &SLLMDeployment{}, skuExplicit, string(api.LLM_CONTAINER_VLLM)); len(args) != 0 {
		t.Fatalf("sku explicit max-model-len should not add default: %#v", args)
	}

	sku := &SLLMSku{
		LLMType:    string(api.LLM_CONTAINER_VLLM),
		Categories: []string{api.LLM_MODEL_CATEGORY_RERANKER},
	}
	deployExplicit := &SLLMDeployment{BackendParameters: []string{"--max-model-len=4096"}}
	if args := previewResolvedDeploymentArgs(context.Background(), nil, deployExplicit, sku, string(api.LLM_CONTAINER_VLLM)); len(args) != 0 {
		t.Fatalf("deployment explicit max-model-len should not add default: %#v", args)
	}
}
