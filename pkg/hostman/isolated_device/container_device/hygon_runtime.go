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
	"yunion.io/x/onecloud/pkg/hostman/options"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

const (
	hygonHycuVersionPath  = "/sys/module/hycu/version"
	hygonHydcuVersionPath = "/sys/module/hydcu/version"
	hygonDtkSmiPath       = "/opt/dtk/bin/hy-smi"
	hygonHyhalSmiPath     = "/opt/hyhal/bin/hy-smi"
)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(hygonRuntimeProbe{})
}

type hygonRuntimeProbe struct{}

func (hygonRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_HYGON
}

func (hygonRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	driver := ""
	for _, path := range []string{hygonHycuVersionPath, hygonHydcuVersionPath} {
		text, err := readHostText(path)
		if err != nil {
			continue
		}
		if version := strings.TrimSpace(text); version != "" {
			driver = version
			break
		}
	}
	bin, binErr := resolveHygonSmiPath()
	var driverErr error
	if driver == "" {
		if binErr != nil {
			driverErr = binErr
		} else {
			out, err := runHySmi(bin, "--showdriverversion")
			driverErr = err
			if err == nil {
				driver = parseHygonLabeledVersion(out, []string{"driver version"})
			}
		}
	}
	dtk := ""
	var versionErr error
	if binErr == nil {
		out, err := runHySmi(bin, "--showversion")
		versionErr = err
		if err == nil {
			dtk = parseHygonLabeledVersion(out, []string{"dtk version", "rocm runtime version", "rocm version"})
		}
	} else {
		versionErr = binErr
	}
	return hygonRuntime(driver, driverErr, dtk, versionErr)
}

func hygonRuntime(driver string, driverErr error, dtk string, versionErr error) (isolated_device.AcceleratorRuntime, error) {
	driver = strings.TrimSpace(driver)
	dtk = strings.TrimSpace(dtk)
	if driver == "" && dtk == "" {
		if driverErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(driverErr, "hy-smi")
		}
		if versionErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(versionErr, "hy-smi --showversion")
		}
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("hygon runtime is empty")
	}
	name := ""
	if dtk != "" {
		name = api.GPU_RUNTIME_DTK
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_HYGON,
		DriverVersion:  driver,
		RuntimeName:    name,
		RuntimeVersion: dtk,
	}, nil
}

func parseHygonLabeledVersion(out string, labels []string) string {
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(strings.Trim(parts[0], "|")))
		for _, label := range labels {
			if strings.Contains(key, label) {
				return strings.TrimSpace(strings.Trim(parts[1], "|"))
			}
		}
	}
	return ""
}

func resolveHygonSmiPath() (string, error) {
	seen := map[string]struct{}{}
	var tried []string
	candidates := []string{options.HostOptions.HygonHySmiPath, hygonHyhalSmiPath, hygonDtkSmiPath}
	for _, path := range candidates {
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
		tried = []string{hygonHyhalSmiPath}
	}
	return "", errors.Errorf("hy-smi not found at %s", strings.Join(tried, ", "))
}

func runHySmi(bin string, args ...string) (string, error) {
	out, err := procutils.NewRemoteCommandAsFarAsPossible(bin, args...).Output()
	if err != nil {
		return string(out), errors.Wrapf(err, "hy-smi %s", strings.Join(args, " "))
	}
	return string(out), nil
}
