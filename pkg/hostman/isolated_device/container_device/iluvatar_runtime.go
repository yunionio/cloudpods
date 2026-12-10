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
	"encoding/xml"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(iluvatarRuntimeProbe{})
}

type iluvatarRuntimeProbe struct{}

func (iluvatarRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_ILUVATAR
}

func (iluvatarRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	out, err := runIxsmi("-q", "-x")
	return iluvatarRuntime(out, err)
}

type iluvatarSmiLog struct {
	Driver string `xml:"driver_version"`
	CUDA   string `xml:"cuda_version"`
}

func iluvatarRuntime(xmlText string, cmdErr error) (isolated_device.AcceleratorRuntime, error) {
	if cmdErr != nil {
		return isolated_device.AcceleratorRuntime{}, errors.Wrap(cmdErr, "ixsmi -q -x")
	}
	driver, cuda := parseIluvatarVersions(xmlText)
	if driver == "" && cuda == "" {
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("iluvatar runtime is empty")
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_ILUVATAR,
		DriverVersion:  driver,
		RuntimeName:    api.GPU_RUNTIME_CUDA,
		RuntimeVersion: cuda,
	}, nil
}

func parseIluvatarVersions(xmlText string) (string, string) {
	var log iluvatarSmiLog
	if err := xml.Unmarshal([]byte(xmlWithoutDoctype(xmlText)), &log); err != nil {
		return "", ""
	}
	return strings.TrimSpace(log.Driver), strings.TrimSpace(log.CUDA)
}
