// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package container_device

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
)

func TestParseNvidiaComputeApps(t *testing.T) {
	input := "" +
		"pid, process_name, gpu_uuid, used_gpu_memory\n" +
		"1234, python, GPU-abc, 4096\n" +
		"88, train.py, GPU-def, [N/A]\n" +
		"\n" +
		"7, nvidia-cuda-mps, GPU-abc, 12\n" +
		"bad line\n"
	procs, err := parseNvidiaComputeApps(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 3 {
		t.Fatalf("procs = %#v", procs)
	}
	if procs[0].PID != 1234 || procs[0].Name != "python" || procs[0].GPUUUID != "GPU-abc" || procs[0].MemoryMb != 4096 {
		t.Fatalf("first = %#v", procs[0])
	}
	if procs[1].MemoryMb != 0 || procs[1].Name != "train.py" {
		t.Fatalf("second = %#v", procs[1])
	}
	if procs[2].Name != "nvidia-cuda-mps" {
		t.Fatalf("mps row should still parse, filter later: %#v", procs[2])
	}

	short, err := parseNvidiaComputeApps("55, python, GPU-abc\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(short) != 1 || short[0].MemoryMb != 0 || short[0].PID != 55 {
		t.Fatalf("short = %#v", short)
	}
}

func TestNvidiaForeignProcessesSkipMPS(t *testing.T) {
	procs := []nvidiaComputeProc{
		{PID: 1, Name: "python", GPUUUID: "GPU-a", MemoryMb: 100},
		{PID: 3, Name: nvidiaCudaMPSProcess, GPUUUID: "GPU-a", MemoryMb: 8},
		{PID: 4, Name: "other", GPUUUID: "GPU-b", MemoryMb: 1},
	}
	got := nvidiaForeignProcesses(procs)
	if len(got) != 2 {
		t.Fatalf("processes = %#v", got)
	}
	if got[0].Pid != 1 || got[0].Name != "python" || got[0].DeviceKey != "GPU-a" || got[0].MemoryMb != 100 {
		t.Fatalf("first = %#v", got[0])
	}
	if got[1].Pid != 4 || got[1].DeviceKey != "GPU-b" {
		t.Fatalf("second = %#v", got[1])
	}
}

func TestNvidiaProbeDeviceKey(t *testing.T) {
	probe := nvidiaForeignProbe{}
	nv := &nvidiaGPU{
		BaseDevice: NewBaseDevice(&isolated_device.PCIDevice{}, api.GPU_TYPE, "GPU-abc", api.DEVICE_SHARING_MODE_EXCLUSIVE, 1),
	}
	nv.EnableForeignTracking(api.GPU_RUNTIME_VENDOR_NVIDIA)
	if probe.DeviceKey(nv) != "GPU-abc" {
		t.Fatalf("nvidia key = %q", probe.DeviceKey(nv))
	}

	other := &nvidiaGPU{
		BaseDevice: NewBaseDevice(&isolated_device.PCIDevice{}, api.GPU_TYPE, "GPU-abc", api.DEVICE_SHARING_MODE_EXCLUSIVE, 1),
	}
	other.EnableForeignTracking("other")
	if probe.DeviceKey(other) != "" {
		t.Fatalf("other vendor key = %q", probe.DeviceKey(other))
	}

	plain := &nvidiaGPU{
		BaseDevice: NewBaseDevice(&isolated_device.PCIDevice{}, api.GPU_TYPE, "GPU-abc", api.DEVICE_SHARING_MODE_EXCLUSIVE, 1),
	}
	if probe.DeviceKey(plain) != "" {
		t.Fatalf("untracked key = %q", probe.DeviceKey(plain))
	}
}
