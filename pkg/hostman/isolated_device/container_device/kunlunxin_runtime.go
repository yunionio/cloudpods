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
	"yunion.io/x/onecloud/pkg/util/procutils"
)

const kunlunxinSDKSmiPath = "/usr/local/xpu/bin/xpu-smi"

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(kunlunxinRuntimeProbe{})
}

type kunlunxinRuntimeProbe struct{}

func (kunlunxinRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_KUNLUNXIN
}

func (kunlunxinRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	out, err := runXpuSmi("-q", "-x")
	return kunlunxinRuntime(out, err)
}

type kunlunSmiLog struct {
	Driver string `xml:"driver_version"`
}

// kunlunxinRuntime reads driver_version from xpu-smi -q -x.
// cuda_version is a CUDA compatibility facade, not the XRE version.
func kunlunxinRuntime(xmlText string, cmdErr error) (isolated_device.AcceleratorRuntime, error) {
	if cmdErr != nil {
		return isolated_device.AcceleratorRuntime{}, errors.Wrap(cmdErr, "xpu-smi -q -x")
	}
	driver := parseKunlunxinDriverVersion(xmlText)
	if driver == "" {
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("kunlunxin driver version is empty")
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:        api.GPU_RUNTIME_VENDOR_KUNLUNXIN,
		DriverVersion: driver,
		RuntimeName:   api.GPU_RUNTIME_XRE,
	}, nil
}

func parseKunlunxinDriverVersion(xmlText string) string {
	var log kunlunSmiLog
	if err := xml.Unmarshal([]byte(xmlWithoutDoctype(xmlText)), &log); err != nil {
		return ""
	}
	return strings.TrimSpace(log.Driver)
}

// resolveKunlunxinXpuSmiPath returns the configured xpu-smi, or the XRE SDK copy.
func resolveKunlunxinXpuSmiPath() (string, error) {
	seen := map[string]struct{}{}
	var tried []string
	for _, path := range []string{kunlunxinXpuSmiPath(), kunlunxinSDKSmiPath} {
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		tried = append(tried, path)
		if hygonPathExists(path) {
			return path, nil
		}
	}
	if len(tried) == 0 {
		tried = []string{defaultKunlunxinXpuSmiPath}
	}
	return "", errors.Errorf("xpu-smi not found at %s", strings.Join(tried, ", "))
}

func runXpuSmiAt(smiPath string, args ...string) (string, error) {
	cmd := procutils.NewRemoteCommandAsFarAsPossible(smiPath, args...)
	cmd.SetEnv([]string{"LD_LIBRARY_PATH=" + kunlunxinXpuLDLibraryPath()})
	out, err := cmd.Output()
	if err != nil {
		return string(out), errors.Wrapf(err, "xpu-smi %s", strings.Join(args, " "))
	}
	return string(out), nil
}
