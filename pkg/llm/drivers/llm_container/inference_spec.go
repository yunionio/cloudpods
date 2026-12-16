package llm_container

import (
	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// sharedHostShmPath is the host tmpfs that LMCache's legacy CUDA IPC path uses
// as the rendezvous point between engine and cache server containers.
const sharedHostShmPath = "/dev/shm"

// applyInferenceContainerShmAndCapabilities sets the /dev/shm size and
// IPC_LOCK capability recommended by the vLLM GPUDirect RDMA guidance
// (https://docs.vllm.ai/en/latest/serving/parallelism_scaling/): a large
// /dev/shm for NCCL IPC plus IPC_LOCK to allow locking memory pages.
// extraCaps (e.g. SYS_PTRACE for Hygon) are merged into the same list.
func applyInferenceContainerShmAndCapabilities(spec *commonapi.ContainerSpec, extraCaps ...string) {
	spec.ShmSizeMB = api.LLM_INFERENCE_SHM_SIZE_MB
	caps := append([]string{"IPC_LOCK"}, extraCaps...)
	spec.Capabilities = &commonapi.ContainerCapability{Add: caps}
}

// applySharedHostShm replaces the private 16G /dev/shm tmpfs with the host's
// /dev/shm. The host agent mounts a per-container tmpfs whenever ShmSizeMB is
// set, even for HostIPC pods, so CUDA IPC handles exported by one container
// cannot be resolved by the other. Clearing ShmSizeMB and bind-mounting the
// host path makes both containers share the same tmpfs.
func applySharedHostShm(spec *computeapi.ContainerSpec) {
	if spec == nil {
		return
	}
	spec.ShmSizeMB = 0
	spec.VolumeMounts = append(spec.VolumeMounts, &commonapi.ContainerVolumeMount{
		UniqueName: "shared-host-dev-shm",
		Type:       commonapi.CONTAINER_VOLUME_MOUNT_TYPE_HOST_PATH,
		MountPath:  sharedHostShmPath,
		HostPath: &commonapi.ContainerVolumeMountHostPath{
			Type: commonapi.CONTAINER_VOLUME_MOUNT_HOST_PATH_TYPE_DIRECTORY,
			Path: sharedHostShmPath,
		},
	})
}
