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
	"os"
	"regexp"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

const nvidiaModuleVersionPath = "/sys/module/nvidia/version"

// Match both classic "CUDA Version: 12.2" and newer "CUDA UMD Version: 13.3"
// banners from nvidia-smi.
var nvidiaCudaVersionPattern = regexp.MustCompile(`(?i)CUDA(?:\s+UMD)?\s+Version\s*:\s*([0-9]+(?:\.[0-9]+){0,2})`)

// nvidiaRuntimeProbe reports the host NVIDIA driver and the CUDA version the
// driver supports. Both come from nvidia-smi once per host, not once per card.
type nvidiaRuntimeProbe struct{}

func (nvidiaRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_NVIDIA
}

func (nvidiaRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	driverOut, driverErr := procutils.NewRemoteCommandAsFarAsPossible(
		"nvidia-smi",
		"--query-gpu=driver_version",
		"--format=csv,noheader,nounits",
	).Output()
	module := ""
	if raw, err := os.ReadFile(nvidiaModuleVersionPath); err == nil {
		module = string(raw)
	}
	driver := nvidiaDriverVersion(string(driverOut), driverErr, module)
	banner, bannerErr := procutils.NewRemoteCommandAsFarAsPossible("nvidia-smi").Output()
	cuda := ""
	if bannerErr == nil {
		cuda = parseNvidiaCudaVersion(string(banner))
	}
	return nvidiaRuntime(driver, driverErr, cuda)
}

// nvidiaDriverVersion prefers nvidia-smi and falls back to the loaded kernel
// module when the query fails or returns nothing.
func nvidiaDriverVersion(smiOutput string, smiErr error, moduleVersion string) string {
	driver := ""
	if smiErr == nil {
		driver = parseNvidiaDriverVersion(smiOutput)
	}
	if driver == "" {
		driver = strings.TrimSpace(moduleVersion)
	}
	return driver
}

func nvidiaRuntime(driver string, driverErr error, cuda string) (isolated_device.AcceleratorRuntime, error) {
	driver = strings.TrimSpace(driver)
	cuda = strings.TrimSpace(cuda)
	if driver == "" && cuda == "" {
		if driverErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(driverErr, "nvidia-smi")
		}
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("nvidia runtime is empty")
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_NVIDIA,
		DriverVersion:  driver,
		RuntimeName:    api.GPU_RUNTIME_CUDA,
		RuntimeVersion: cuda,
	}, nil
}

func parseNvidiaDriverVersion(output string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.EqualFold(line, "driver_version") {
			continue
		}
		if i := strings.IndexByte(line, ','); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" || line == "[N/A]" || strings.EqualFold(line, "N/A") {
			continue
		}
		return line
	}
	return ""
}

func parseNvidiaCudaVersion(banner string) string {
	match := nvidiaCudaVersionPattern.FindStringSubmatch(banner)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}
