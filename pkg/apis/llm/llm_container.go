package llm

import (
	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/apis"
)

type LLMContainerType string

const (
	LLM_CONTAINER_OLLAMA       LLMContainerType = "ollama"
	LLM_CONTAINER_VLLM         LLMContainerType = "vllm"
	LLM_CONTAINER_SGLANG       LLMContainerType = "sglang"
	LLM_CONTAINER_DIFY         LLMContainerType = "dify"
	LLM_CONTAINER_COMFYUI      LLMContainerType = "comfyui"
	LLM_CONTAINER_OPENCLAW     LLMContainerType = "openclaw"
	LLM_CONTAINER_HERMES_AGENT LLMContainerType = "hermes-agent"
	LLM_CONTAINER_DESKTOP      LLMContainerType = "desktop"
	LLM_CONTAINER_LMCACHE      LLMContainerType = "lmcache"
)

var (
	LLM_CONTAINER_TYPES = sets.NewString(
		string(LLM_CONTAINER_OLLAMA),
		string(LLM_CONTAINER_VLLM),
		string(LLM_CONTAINER_SGLANG),
		string(LLM_CONTAINER_DIFY),
		string(LLM_CONTAINER_COMFYUI),
		string(LLM_CONTAINER_OPENCLAW),
		string(LLM_CONTAINER_HERMES_AGENT),
		string(LLM_CONTAINER_DESKTOP),
		string(LLM_CONTAINER_LMCACHE),
	)
	LLM_INSTANT_MODEL_TYPES = sets.NewString(
		string(LLM_CONTAINER_OLLAMA),
		string(LLM_CONTAINER_VLLM),
		string(LLM_CONTAINER_SGLANG),
		string(LLM_CONTAINER_COMFYUI),
		string(LLM_CONTAINER_OPENCLAW),
	)
	LLM_INFERENCE_TYPES = sets.NewString(
		string(LLM_CONTAINER_OLLAMA),
		string(LLM_CONTAINER_VLLM),
		string(LLM_CONTAINER_SGLANG),
	)
	// LLM_OPTIONAL_DISK_TYPES are container types that work without a data
	// disk. Desktop-like types (desktop / hermes-agent / openclaw) keep their
	// workspace on the data disk and still require one.
	LLM_OPTIONAL_DISK_TYPES = sets.NewString(
		string(LLM_CONTAINER_OLLAMA),
		string(LLM_CONTAINER_VLLM),
		string(LLM_CONTAINER_SGLANG),
		string(LLM_CONTAINER_COMFYUI),
		string(LLM_CONTAINER_DIFY),
		string(LLM_CONTAINER_LMCACHE),
	)
)

func IsLLMContainerType(t string) bool {
	return LLM_CONTAINER_TYPES.Has(t)
}

// IsLLMOptionalDiskType reports whether the container type may be created
// without a data disk.
func IsLLMOptionalDiskType(t string) bool {
	return LLM_OPTIONAL_DISK_TYPES.Has(t)
}

func IsLLMInstantModelType(t string) bool {
	return LLM_INSTANT_MODEL_TYPES.Has(t)
}

func IsLLMInferenceType(t string) bool {
	return LLM_INFERENCE_TYPES.Has(t)
}

func GetLLMInstantModelContainerType(t LLMContainerType) LLMContainerType {
	return t
}

func IsLLMInstantModelCompatible(instantModelType LLMContainerType, containerType LLMContainerType) bool {
	return GetLLMInstantModelContainerType(instantModelType) == containerType
}

type LLMContainerCreateInput struct {
	apis.VirtualResourceCreateInput
	LLMId string `json:"llm_id"`
	Type  string `json:"type"`
	CmpId string `json:"cmp_id"`
}
