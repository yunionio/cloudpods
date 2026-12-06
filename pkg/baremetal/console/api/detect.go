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

package api

import (
	"context"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/httperrors"
)

// DetectBMCConsoles asks the manufacture driver (and optionally Redfish) whether
// Java JNLP and HTML5 consoles are available.
func DetectBMCConsoles(ctx context.Context, manufacture string, input *ConsoleJNLPInput, redfishJNLP func() (string, error)) (BMCConsoleSupport, error) {
	out := BMCConsoleSupport{}
	if input == nil || input.Host == "" {
		return out, httperrors.NewBadRequestError("bmc host is empty")
	}
	drv := GetDriver(manufacture)
	support, err := drv.DetectBMCConsoles(ctx, input)
	if err != nil {
		log.Infof("detect-bmc-consoles driver=%s host=%s: %v", drv.GetName(), input.Host, err)
	} else {
		out = support
	}
	if !out.Jnlp && redfishJNLP != nil {
		if jnlp, err := redfishJNLP(); err == nil && LooksLikeJNLP([]byte(jnlp)) {
			out.Jnlp = true
		} else if err != nil {
			log.Infof("detect-bmc-consoles redfish jnlp host=%s manufacture=%q: %v", input.Host, manufacture, err)
		}
	}
	return out, nil
}
