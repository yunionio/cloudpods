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
	"regexp"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
)

// mthreads-gmi -q --json has no version. The text header does:
// "Driver Version:3.3.8-server".
var mthreadsDriverVersionPattern = regexp.MustCompile(`(?i)Driver\s+Version\s*:\s*(\S+)`)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(mthreadsRuntimeProbe{})
}

type mthreadsRuntimeProbe struct{}

func (mthreadsRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_MTHREADS
}

func (mthreadsRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	out, err := runMthreadsGmi()
	return mthreadsRuntime(out, err)
}

func mthreadsRuntime(header string, cmdErr error) (isolated_device.AcceleratorRuntime, error) {
	if cmdErr != nil {
		return isolated_device.AcceleratorRuntime{}, errors.Wrap(cmdErr, "mthreads-gmi")
	}
	driver := parseMthreadsDriverVersion(header)
	if driver == "" {
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("mthreads driver version is empty")
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:        api.GPU_RUNTIME_VENDOR_MTHREADS,
		DriverVersion: driver,
	}, nil
}

func parseMthreadsDriverVersion(header string) string {
	match := mthreadsDriverVersionPattern.FindStringSubmatch(header)
	if len(match) < 2 {
		return ""
	}
	return strings.TrimSpace(match[1])
}
