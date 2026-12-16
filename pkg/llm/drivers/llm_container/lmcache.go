package llm_container

import (
	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/llm/lmcache"
	"yunion.io/x/onecloud/pkg/llm/models"
)

// BuildLMCacheServerContainerSpec builds the server container for a cache pod.
func BuildLMCacheServerContainerSpec(image *models.SLLMImage, cmd lmcache.ServerCmd) computeapi.ContainerSpec {
	spec := computeapi.ContainerSpec{
		ContainerSpec: commonapi.ContainerSpec{
			Command:       []string{"/bin/sh", "-c"},
			Args:          []string{cmd.Shell()},
			EnableLxcfs:   true,
			AlwaysRestart: true,
			Envs: []*commonapi.ContainerKeyValue{
				{Key: "NVIDIA_VISIBLE_DEVICES", Value: "all"},
				{Key: "NVIDIA_DRIVER_CAPABILITIES", Value: "compute,utility"},
			},
		},
	}
	if image != nil {
		image.ApplyToContainerSpec(&spec.ContainerSpec)
	}
	spec.Capabilities = &commonapi.ContainerCapability{Add: []string{"IPC_LOCK"}}
	// Legacy CUDA IPC shares rendezvous files through /dev/shm, so the cache
	// server must use the host tmpfs rather than a private one. Isolated IPC
	// mode exchanges handles through the kernel driver and does not need it.
	if !cmd.IsolatedIPC {
		applySharedHostShm(&spec)
	}
	return spec
}

// BuildLMCacheCoordinatorContainerSpec builds the coordinator container.
func BuildLMCacheCoordinatorContainerSpec(image *models.SLLMImage, cmd lmcache.CoordinatorCmd) computeapi.ContainerSpec {
	spec := computeapi.ContainerSpec{
		ContainerSpec: commonapi.ContainerSpec{
			Command:       []string{"/bin/sh", "-c"},
			Args:          []string{cmd.Shell()},
			EnableLxcfs:   true,
			AlwaysRestart: true,
		},
	}
	if image != nil {
		image.ApplyToContainerSpec(&spec.ContainerSpec)
	}
	return spec
}
