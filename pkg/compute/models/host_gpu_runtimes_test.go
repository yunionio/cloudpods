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

package models

import (
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

func TestApplyHostGPURuntimeKeepsKnownVersion(t *testing.T) {
	row := SHostGPURuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_NVIDIA,
		DriverVersion:  "535.129.03",
		RuntimeName:    api.GPU_RUNTIME_CUDA,
		RuntimeVersion: "12.2",
	}
	applyHostGPURuntime(&row, api.HostGPURuntime{Vendor: api.GPU_RUNTIME_VENDOR_NVIDIA, DriverVersion: "550.54.15"})
	if row.DriverVersion != "550.54.15" || row.RuntimeVersion != "12.2" || row.RuntimeName != api.GPU_RUNTIME_CUDA {
		t.Fatalf("partial = %#v", row)
	}
	applyHostGPURuntime(&row, api.HostGPURuntime{RuntimeVersion: "12.4"})
	if row.DriverVersion != "550.54.15" || row.RuntimeVersion != "12.4" {
		t.Fatalf("updated = %#v", row)
	}
}

func TestReviveHostGPURuntimeClearsDeleted(t *testing.T) {
	row := SHostGPURuntime{
		Vendor:        api.GPU_RUNTIME_VENDOR_NVIDIA,
		DriverVersion: "535.129.03",
	}
	row.Deleted = true
	reviveHostGPURuntime(&row, api.HostGPURuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_NVIDIA,
		DriverVersion:  "550.54.15",
		RuntimeName:    api.GPU_RUNTIME_CUDA,
		RuntimeVersion: "12.4",
	})
	if row.Deleted || row.DriverVersion != "550.54.15" || row.RuntimeVersion != "12.4" {
		t.Fatalf("row = %#v", row)
	}
}

func TestAbsentGPURuntimeVendors(t *testing.T) {
	have := []string{api.GPU_RUNTIME_VENDOR_NVIDIA, api.GPU_RUNTIME_VENDOR_ASCEND, api.GPU_RUNTIME_VENDOR_HYGON}
	scanned := []string{api.GPU_RUNTIME_VENDOR_NVIDIA, api.GPU_RUNTIME_VENDOR_ASCEND}
	present := []string{api.GPU_RUNTIME_VENDOR_NVIDIA}
	got := absentGPURuntimeVendors(have, present, scanned)
	if len(got) != 1 || got[0] != api.GPU_RUNTIME_VENDOR_ASCEND {
		t.Fatalf("absent = %#v", got)
	}
	if got := absentGPURuntimeVendors(have, []string{}, nil); len(got) != 0 {
		t.Fatalf("unscanned probe deleted %#v", got)
	}
	got = absentGPURuntimeVendors(have, []string{}, scanned)
	if len(got) != 2 {
		t.Fatalf("empty present = %#v", got)
	}
}

func TestGPURuntimeVendor(t *testing.T) {
	if got := gpuRuntimeVendor("10de", ""); got != api.GPU_RUNTIME_VENDOR_NVIDIA {
		t.Fatalf("vendor id = %q", got)
	}
	if got := gpuRuntimeVendor("10de:20b2", ""); got != api.GPU_RUNTIME_VENDOR_NVIDIA {
		t.Fatalf("vendor device id = %q", got)
	}
	if got := gpuRuntimeVendor("", api.GPU_VENDOR_NVIDIA); got != api.GPU_RUNTIME_VENDOR_NVIDIA {
		t.Fatalf("vendor name = %q", got)
	}
	if got := gpuRuntimeVendor("", api.GPU_VENDOR_HUAWEI); got != api.GPU_RUNTIME_VENDOR_ASCEND {
		t.Fatalf("huawei alias = %q", got)
	}
	if got := gpuRuntimeVendor("1d22", ""); got != api.GPU_RUNTIME_VENDOR_KUNLUNXIN {
		t.Fatalf("kunlunxin = %q", got)
	}
	if got := gpuRuntimeVendor("1e3e:0000", api.GPU_VENDOR_ILUVATAR); got != api.GPU_RUNTIME_VENDOR_ILUVATAR {
		t.Fatalf("iluvatar = %q", got)
	}
	if got := gpuRuntimeVendor("1ed5", ""); got != api.GPU_RUNTIME_VENDOR_MTHREADS {
		t.Fatalf("mthreads = %q", got)
	}
	if got := gpuRuntimeVendor("", api.GPU_VENDOR_THEAD); got != api.GPU_RUNTIME_VENDOR_THEAD {
		t.Fatalf("thead = %q", got)
	}
	if got := gpuRuntimeVendor("1002", api.GPU_VENDOR_AMD); got != api.GPU_RUNTIME_VENDOR_AMD {
		t.Fatalf("amd = %q", got)
	}
	if got := gpuRuntimeVendor("1d6a", "Intel"); got != "" {
		t.Fatalf("other vendor = %q", got)
	}
	if isAcceleratorDevType(api.USB_TYPE) || !isAcceleratorDevType(api.GPU_TYPE) || !isAcceleratorDevType(api.NPU_TYPE) {
		t.Fatal("accelerator type check")
	}
}

func TestHostGPUModelsFromDevices(t *testing.T) {
	devs := []SIsolatedDevice{
		{DevType: api.GPU_TYPE, Model: "GeForce RTX 5060 Ti"},
		{DevType: api.GPU_TYPE, Model: "GeForce RTX 5060 Ti"},
		{DevType: api.USB_TYPE, Model: "USB Hub"},
		{DevType: api.NPU_TYPE, Model: "Ascend 910B"},
		{DevType: api.GPU_TYPE, Model: "  "},
	}
	got := hostGPUModelsFromDevices(devs)
	if len(got) != 2 {
		t.Fatalf("models = %#v", got)
	}
	if got[0].Model != "GeForce RTX 5060 Ti" || got[0].Count != 2 {
		t.Fatalf("gpu = %#v", got[0])
	}
	if got[1].Model != "Ascend 910B" || got[1].Count != 1 {
		t.Fatalf("npu = %#v", got[1])
	}
	if hostGPUModelsFromDevices(nil) != nil {
		t.Fatal("empty should be nil")
	}
}

func TestHostGPURuntimesFromMap(t *testing.T) {
	got := hostGPURuntimesFromMap(map[string]SHostGPURuntime{
		api.GPU_RUNTIME_VENDOR_NVIDIA: {
			Vendor:         api.GPU_RUNTIME_VENDOR_NVIDIA,
			DriverVersion:  "610.57.04",
			RuntimeName:    api.GPU_RUNTIME_CUDA,
			RuntimeVersion: "13.3",
		},
		api.GPU_RUNTIME_VENDOR_ASCEND: {
			Vendor:        api.GPU_RUNTIME_VENDOR_ASCEND,
			DriverVersion: "24.0",
			RuntimeName:   api.GPU_RUNTIME_CANN,
		},
	})
	if len(got) != 2 {
		t.Fatalf("runtimes = %#v", got)
	}
	if got[0].Vendor != api.GPU_RUNTIME_VENDOR_ASCEND || got[1].Vendor != api.GPU_RUNTIME_VENDOR_NVIDIA {
		t.Fatalf("sorted = %#v", got)
	}
	if hostGPURuntimesFromMap(nil) != nil {
		t.Fatal("empty should be nil")
	}
}
