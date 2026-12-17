package llm_container

import (
	"testing"

	commonapi "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestApplyInferenceContainerShmAndCapabilities(t *testing.T) {
	spec := &commonapi.ContainerSpec{}
	applyInferenceContainerShmAndCapabilities(spec)
	if spec.ShmSizeMB != api.LLM_INFERENCE_SHM_SIZE_MB {
		t.Fatalf("shm = %d, want %d", spec.ShmSizeMB, api.LLM_INFERENCE_SHM_SIZE_MB)
	}
	if spec.Capabilities == nil || len(spec.Capabilities.Add) != 1 || spec.Capabilities.Add[0] != "IPC_LOCK" {
		t.Fatalf("capabilities = %+v, want [IPC_LOCK]", spec.Capabilities)
	}
}

func TestApplyInferenceContainerShmAndCapabilitiesMergesExtraCaps(t *testing.T) {
	spec := &commonapi.ContainerSpec{}
	applyInferenceContainerShmAndCapabilities(spec, "SYS_PTRACE")
	if spec.Capabilities == nil || len(spec.Capabilities.Add) != 2 ||
		spec.Capabilities.Add[0] != "IPC_LOCK" || spec.Capabilities.Add[1] != "SYS_PTRACE" {
		t.Fatalf("capabilities = %+v, want [IPC_LOCK SYS_PTRACE]", spec.Capabilities)
	}
}

func TestApplySharedHostShm(t *testing.T) {
	spec := &computeapi.ContainerSpec{
		ContainerSpec: commonapi.ContainerSpec{ShmSizeMB: api.LLM_INFERENCE_SHM_SIZE_MB},
	}
	applySharedHostShm(spec)
	if spec.ShmSizeMB != 0 {
		t.Fatalf("shm = %d, want 0 (host /dev/shm)", spec.ShmSizeMB)
	}
	if len(spec.VolumeMounts) != 1 {
		t.Fatalf("volume mounts = %d, want 1", len(spec.VolumeMounts))
	}
	mount := spec.VolumeMounts[0]
	if mount.MountPath != sharedHostShmPath || mount.Type != commonapi.CONTAINER_VOLUME_MOUNT_TYPE_HOST_PATH {
		t.Fatalf("mount = %+v", mount)
	}
	if mount.HostPath == nil || mount.HostPath.Path != sharedHostShmPath {
		t.Fatalf("host path = %+v", mount.HostPath)
	}
}
