package models

import (
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestAppendDeploymentServerResources(t *testing.T) {
	res := &api.LLMDeploymentResourcesDetails{}
	instance := api.LLMDeploymentResourceInstance{
		Id:       "llm-1",
		ServerId: "server-1",
		HostId:   "host-1",
	}
	dev := computeapi.SIsolatedDevice{}
	dev.Id = "gpu-1"
	dev.Name = "GPU 1"
	dev.Model = "L20"
	dev.VendorDeviceId = "10de:1234"
	dev.Index = 2
	dev.Addr = "0000:01:00.0"
	dev.DevicePath = "/dev/nvidia2"
	dev.SharingMode = "HAMI"
	dev.MemorySize = 81920
	server := computeapi.ServerDetails{
		Containers: []*computeapi.PodContainerDesc{
			{Id: "ctr-1", Name: "main", Status: "running"},
			nil,
		},
		IsolatedDevices: []computeapi.SIsolatedDevice{dev},
		IsolatedDeviceAllocations: []computeapi.IsolatedDeviceAllocation{
			{IsolatedDeviceId: "gpu-1", DeviceMemorySize: 8192},
		},
	}
	deviceMap := map[string]computeapi.SIsolatedDevice{
		"gpu-1": func() computeapi.SIsolatedDevice {
			d := computeapi.SIsolatedDevice{}
			d.Id = "gpu-1"
			d.Name = "GPU 1"
			d.Model = "L20"
			d.VendorDeviceId = "10de:1234"
			d.Index = 2
			d.Addr = "0000:01:00.0"
			d.DevicePath = "/dev/nvidia2"
			d.SharingMode = "HAMI"
			d.MemorySize = 81920
			return d
		}(),
	}
	appendDeploymentServerResources(res, instance, server, deviceMap)
	if len(res.Resources.Gpus) != 1 {
		t.Fatalf("expected one gpu, got %+v", res.Resources.Gpus)
	}
	gpu := res.Resources.Gpus[0]
	if gpu.InstanceId != "llm-1" || gpu.ServerId != "server-1" || gpu.HostId != "host-1" ||
		gpu.IsolatedDeviceId != "gpu-1" || gpu.Index != 2 || gpu.AllocatedMemoryMB != 8192 ||
		gpu.MemorySizeMB != 81920 || gpu.DevicePath != "/dev/nvidia2" {
		t.Fatalf("unexpected gpu mapping: %+v", gpu)
	}
	if len(res.Resources.Containers) != 1 || res.Resources.Containers[0].Id != "ctr-1" ||
		res.Resources.Containers[0].InstanceId != "llm-1" {
		t.Fatalf("unexpected container mapping: %+v", res.Resources.Containers)
	}
}
