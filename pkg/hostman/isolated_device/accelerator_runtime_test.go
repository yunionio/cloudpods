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

package isolated_device

import (
	"errors"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

type stubRuntimeProbe struct {
	name string
	rt   AcceleratorRuntime
	err  error
}

func (p stubRuntimeProbe) Name() string { return p.name }

func (p stubRuntimeProbe) QueryRuntime() (AcceleratorRuntime, error) {
	return p.rt, p.err
}

func TestCollectSkipsFailedAndEmptyProbes(t *testing.T) {
	got := collectAcceleratorRuntimes([]AcceleratorRuntimeProbe{
		stubRuntimeProbe{name: "down", err: errors.New("nvidia-smi: not found")},
		stubRuntimeProbe{name: "empty", rt: AcceleratorRuntime{Vendor: api.GPU_RUNTIME_VENDOR_NVIDIA, RuntimeName: api.GPU_RUNTIME_CUDA}},
		stubRuntimeProbe{name: "nvidia", rt: AcceleratorRuntime{
			Vendor: api.GPU_VENDOR_NVIDIA, DriverVersion: "535.129.03", RuntimeName: "CUDA", RuntimeVersion: "12.2",
		}},
	})
	if len(got) != 1 {
		t.Fatalf("runtimes = %#v", got)
	}
	if got[0].Vendor != api.GPU_RUNTIME_VENDOR_NVIDIA || got[0].DriverVersion != "535.129.03" || got[0].RuntimeName != api.GPU_RUNTIME_CUDA || got[0].RuntimeVersion != "12.2" {
		t.Fatalf("runtime = %#v", got[0])
	}
}
