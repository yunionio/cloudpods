package llm

// LLM owner kinds. The value is the keyword of the manager that owns the
// child instance, so SLLM can resolve the parent without a type switch.
const (
	LLMOwnerKindDeployment   = "llm_deployment"
	LLMOwnerKindCacheService = "llm_cache_service"
)

// LLMServiceCreateBase carries fields shared by every LLM service create body.
type LLMServiceCreateBase struct {
	// PreferHosts seeds host placement. Inference deployments also use it for
	// local_path scheduling; cache services use it as the initial server set.
	PreferHosts []string `json:"prefer_hosts,omitempty"`
}

// LLMServiceUpdateBase is the PATCH form of LLMServiceCreateBase.
type LLMServiceUpdateBase struct {
	PreferHosts *[]string `json:"prefer_hosts,omitempty"`
}

// LLMServiceDetailsBase is the list/show view shared by every LLM service.
type LLMServiceDetailsBase struct {
	// ServiceKind is the manager keyword of the resource itself
	// (llm_deployment | llm_cache_service).
	ServiceKind string   `json:"service_kind"`
	PreferHosts []string `json:"prefer_hosts,omitempty"`
	LLMSkuId    string   `json:"llm_sku_id,omitempty"`
	LLMSku      string   `json:"llm_sku,omitempty"`
	// ChildCount is the number of non-deleted SLLM instances owned by this
	// service, including distributed followers and cache pods.
	ChildCount int `json:"child_count"`
}
