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

const (
	amdgpuVersionPath  = "/sys/module/amdgpu/version"
	rocmVersionPath    = "/opt/rocm/.info/version"
	rocmVersionDevPath = "/opt/rocm/.info/version-dev"
)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(amdRuntimeProbe{})
}

type amdRuntimeProbe struct{}

func (amdRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_AMD
}

func (amdRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	driver := ""
	if text, err := readHostText(amdgpuVersionPath); err == nil {
		driver = text
	}
	rocm := ""
	for _, path := range []string{rocmVersionPath, rocmVersionDevPath} {
		text, err := readHostText(path)
		if err != nil {
			continue
		}
		if version := strings.TrimSpace(text); version != "" {
			rocm = version
			break
		}
	}
	return amdRuntime(driver, rocm)
}

func amdRuntime(driver, rocm string) (isolated_device.AcceleratorRuntime, error) {
	driver = strings.TrimSpace(driver)
	rocm = strings.TrimSpace(rocm)
	if driver == "" && rocm == "" {
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("amd runtime is empty")
	}
	name := ""
	if rocm != "" {
		name = api.GPU_RUNTIME_ROCM
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_AMD,
		DriverVersion:  driver,
		RuntimeName:    name,
		RuntimeVersion: rocm,
	}, nil
}
