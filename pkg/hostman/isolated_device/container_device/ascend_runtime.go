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
	"path/filepath"
	"regexp"
	"strings"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

var (
	ascendLabeledVersionPattern = regexp.MustCompile(`(?i)(?:driver\s+version|version)\s*:\s*([0-9]+(?:\.[0-9]+)*(?:\.[A-Za-z][A-Za-z0-9]*)?)`)
	ascendLooseVersionPattern   = regexp.MustCompile(`(?i)[0-9]+(?:\.[0-9]+)*(?:\.(?:rc[0-9]+|[a-z][a-z0-9]*))?`)
	ascendCANNVersionPattern    = regexp.MustCompile(`(?im)CANN(?:\s+Version)?\s*[:=]\s*([0-9]+(?:\.[0-9]+){1,2})`)
	ascendGenericVersionPattern = regexp.MustCompile(`(?im)version\s*[:=]\s*([0-9]+(?:\.[0-9]+){1,2})`)
)

func init() {
	isolated_device.RegisterAcceleratorRuntimeProbe(ascendRuntimeProbe{})
}

type ascendRuntimeProbe struct{}

func (ascendRuntimeProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_ASCEND
}

func (ascendRuntimeProbe) QueryRuntime() (isolated_device.AcceleratorRuntime, error) {
	banner, bannerErr := procutils.NewRemoteCommandAsFarAsPossible("npu-smi", "info").Output()
	cann := ascendCANNVersion(readAscendCANNTexts())
	return ascendRuntime(string(banner), bannerErr, cann)
}

func ascendRuntime(banner string, bannerErr error, cann string) (isolated_device.AcceleratorRuntime, error) {
	driver := ""
	if bannerErr == nil || strings.TrimSpace(banner) != "" {
		driver = parseAscendDriverVersion(banner)
	}
	cann = strings.TrimSpace(cann)
	if driver == "" && cann == "" {
		if bannerErr != nil {
			return isolated_device.AcceleratorRuntime{}, errors.Wrap(bannerErr, "npu-smi info")
		}
		return isolated_device.AcceleratorRuntime{}, errors.Errorf("ascend runtime is empty")
	}
	name := ""
	if cann != "" {
		name = api.GPU_RUNTIME_CANN
	}
	return isolated_device.AcceleratorRuntime{
		Vendor:         api.GPU_RUNTIME_VENDOR_ASCEND,
		DriverVersion:  driver,
		RuntimeName:    name,
		RuntimeVersion: cann,
	}, nil
}

// parseAscendDriverVersion takes the Version field on the npu-smi info banner.
// "npu-smi 26.1.1 Version: 26.1.1" becomes "26.1.1".
func parseAscendDriverVersion(banner string) string {
	for _, line := range strings.Split(banner, "\n") {
		if !strings.Contains(strings.ToLower(line), "npu-smi") {
			continue
		}
		if match := ascendLabeledVersionPattern.FindStringSubmatch(line); len(match) > 1 {
			return normalizeAscendVersion(match[1])
		}
		if match := ascendLooseVersionPattern.FindString(line); match != "" {
			return normalizeAscendVersion(match)
		}
	}
	return ""
}

func normalizeAscendVersion(value string) string {
	parts := strings.Split(value, ".")
	for i, part := range parts {
		if strings.EqualFold(part, "rc1") {
			parts[i] = "RC1"
		}
	}
	return strings.Join(parts, ".")
}

func parseCANNFrameworkVersion(text string) string {
	if match := ascendCANNVersionPattern.FindStringSubmatch(text); len(match) > 1 {
		return strings.TrimSpace(match[1])
	}
	if match := ascendGenericVersionPattern.FindStringSubmatch(text); len(match) > 1 {
		return strings.TrimSpace(match[1])
	}
	return ""
}

func ascendCANNVersion(texts []string) string {
	for _, text := range texts {
		if version := parseCANNFrameworkVersion(text); version != "" {
			return version
		}
	}
	return ""
}

func readAscendCANNTexts() []string {
	paths := ascendCANNPaths()
	texts := make([]string, 0, len(paths)+1)
	for _, path := range paths {
		text, err := readHostText(path)
		if err != nil {
			continue
		}
		texts = append(texts, text)
	}
	if text, err := ascendCANNGlobText(); err == nil && strings.TrimSpace(text) != "" {
		texts = append(texts, text)
	}
	return texts
}

func ascendCANNPaths() []string {
	paths := []string{}
	if home := strings.TrimSpace(os.Getenv("ASCEND_HOME_PATH")); home != "" {
		paths = append(paths,
			filepath.Join(home, "version.info"),
			filepath.Join(home, "ascend_toolkit_install.info"),
		)
	}
	paths = append(paths,
		"/usr/local/Ascend/ascend-toolkit/latest/version.info",
		"/usr/local/Ascend/ascend-toolkit/latest/aarch64-linux/ascend_toolkit_install.info",
		"/usr/local/Ascend/ascend-toolkit/latest/x86_64-linux/ascend_toolkit_install.info",
		"/usr/local/Ascend/ascend-toolkit/latest/arm64-linux/ascend_toolkit_install.info",
	)
	return paths
}

func ascendCANNGlobText() (string, error) {
	script := `for f in /usr/local/Ascend/cann-*/version.info /usr/local/Ascend/cann-*/aarch64-linux/ascend_toolkit_install.info /usr/local/Ascend/cann-*/x86_64-linux/ascend_toolkit_install.info; do [ -f "$f" ] && cat "$f"; echo; done`
	out, err := procutils.NewRemoteCommandAsFarAsPossible("sh", "-c", script).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
