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

	"yunion.io/x/onecloud/pkg/util/procutils"
)

// readHostText reads a file on the host the probes run against.
func readHostText(path string) (string, error) {
	out, err := procutils.NewRemoteCommandAsFarAsPossible("cat", path).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// xmlWithoutDoctype drops a DOCTYPE line. encoding/xml rejects it.
func xmlWithoutDoctype(raw string) string {
	lines := strings.Split(raw, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "<!DOCTYPE") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
