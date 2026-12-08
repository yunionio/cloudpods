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
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(theadRuntimeProbe{})
}

type theadRuntimeProbe struct{}

func (theadRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_THEAD
}

func (theadRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	driverOut, driverErr := runPpuSmi("--query-ppu=driver_version", "--format=csv,noheader,nounits")
	versionOut, versionErr := runPpuSmi("-q", "-d", "VERSION")
	return theadRuntime(driverOut, driverErr, versionOut, versionErr)
}

// theadRuntime reports the PPU kernel driver and the host HGGC runtime.
// An N/A HGGC version is left empty. CUDA is not parsed.
func theadRuntime(driverOut string, driverErr error, versionOut string, versionErr error) (isolated_device.AcceleratorRuntime, error) {
	driver := ""
	if driverErr == nil {
		driver = parseNvidiaDriverVersion(driverOut)
	}
	hggc := ""
	if versionErr == nil {
		hggc = parseHGGCRuntimeVersion(versionOut)
	}
	if driver == "" && hggc == "" {
		if driverErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(driverErr, "ppu-smi driver_version")
		}
		if versionErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(versionErr, "ppu-smi -q -d VERSION")
		}
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("t-head runtime is empty")
	}
	name := ""
	if hggc != "" {
		name = api.GPU_RUNTIME_HGGC
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_THEAD,
		DriverVersion:  driver,
		RuntimeName:    name,
		RuntimeVersion: hggc,
	}, nil
}

func parseHGGCRuntimeVersion(out string) string {
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "HGGC Runtime Version") {
			continue
		}
		version := strings.TrimSpace(value)
		if version == "" || strings.EqualFold(version, "N/A") {
			return ""
		}
		return strings.TrimPrefix(strings.TrimPrefix(version, "v"), "V")
	}
	return ""
}
