package llm

type LLMDeploymentResourcesSummary struct {
	InstanceCount  int `json:"instance_count"`
	GpuCount       int `json:"gpu_count"`
	ContainerCount int `json:"container_count"`
}

type LLMDeploymentResourceInstance struct {
	Id         string `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	DistRole   string `json:"dist_role,omitempty"`
	DistRank   int    `json:"dist_rank,omitempty"`
	PdRole     string `json:"pd_role,omitempty"`
	ServerId   string `json:"server_id,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	HostId     string `json:"host_id,omitempty"`
	HostName   string `json:"host_name,omitempty"`
}

type LLMDeploymentResourceGPU struct {
	IsolatedDeviceId  string `json:"isolated_device_id"`
	InstanceId        string `json:"instance_id"`
	ServerId          string `json:"server_id,omitempty"`
	HostId            string `json:"host_id,omitempty"`
	Name              string `json:"name"`
	Model             string `json:"model"`
	Vendor            string `json:"vendor"`
	Index             int    `json:"index"`
	Addr              string `json:"addr,omitempty"`
	DevicePath        string `json:"device_path,omitempty"`
	SharingMode       string `json:"sharing_mode,omitempty"`
	MemorySizeMB      int    `json:"memory_size_mb"`
	AllocatedMemoryMB int    `json:"allocated_memory_mb"`
}

type LLMDeploymentResourceContainer struct {
	Id         string `json:"id"`
	InstanceId string `json:"instance_id"`
	ServerId   string `json:"server_id,omitempty"`
	Name       string `json:"name"`
	Status     string `json:"status,omitempty"`
}

type LLMDeploymentResourceSet struct {
	Instances  []LLMDeploymentResourceInstance  `json:"instances"`
	Gpus       []LLMDeploymentResourceGPU       `json:"gpus"`
	Containers []LLMDeploymentResourceContainer `json:"containers"`
}

type LLMDeploymentResourcesDetails struct {
	DeploymentId string                        `json:"deployment_id"`
	Summary      LLMDeploymentResourcesSummary `json:"summary"`
	Resources    LLMDeploymentResourceSet      `json:"resources"`
}
