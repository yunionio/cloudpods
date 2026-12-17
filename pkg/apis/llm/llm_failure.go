package llm

// LLMFailedReplica describes one replica (or distributed/PD member) that is
// currently in a failure status. It is computed from the child SLLM rows so a
// deployment list/show can expose every failure reason without opening each
// replica and its pod's operation log.
type LLMFailedReplica struct {
	Id     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`

	// Distributed/PD membership, empty for a single-pod replica.
	Role  string `json:"role,omitempty"`
	Rank  int    `json:"rank,omitempty"`
	Group int    `json:"group,omitempty"`

	// Placement. Scheduled is false when the failure happened before the pod
	// was assigned a host (for example, scheduler no-resource failures).
	HostId    string `json:"host_id,omitempty"`
	Host      string `json:"host,omitempty"`
	Scheduled bool   `json:"scheduled"`

	Reason string `json:"reason,omitempty"`
}
