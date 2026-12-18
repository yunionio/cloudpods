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

package compute

import (
	"fmt"
	"strings"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/secrules"
)

// NormalizeSecurityGroupPorts converts CLI/MCP array-style ports such as
// "[10,20,30]" into the canonical "10,20,30" form.
func NormalizeSecurityGroupPorts(ports string) string {
	ports = strings.TrimSpace(ports)
	if strings.HasPrefix(ports, "[") && strings.HasSuffix(ports, "]") {
		return strings.TrimSpace(ports[1 : len(ports)-1])
	}
	return ports
}

// SplitSecurityGroupPorts splits discontinuous ports such as "10,20,30" or
// "80,443-445" into individual port items. A single port or range is returned
// unchanged. Empty comma segments are ignored. Duplicate items are dropped.
func SplitSecurityGroupPorts(ports string) ([]string, error) {
	ports = NormalizeSecurityGroupPorts(ports)
	if len(ports) == 0 || !strings.Contains(ports, ",") {
		return []string{ports}, nil
	}
	segs := strings.Split(ports, ",")
	ret := make([]string, 0, len(segs))
	seen := make(map[string]struct{}, len(segs))
	for _, seg := range segs {
		seg = strings.TrimSpace(seg)
		if len(seg) == 0 {
			continue
		}
		rule := secrules.SecurityRule{}
		if err := rule.ParsePorts(seg); err != nil {
			return nil, errors.Wrapf(err, "invalid ports %s", ports)
		}
		if _, ok := seen[seg]; ok {
			continue
		}
		seen[seg] = struct{}{}
		ret = append(ret, seg)
	}
	if len(ret) == 0 {
		return nil, fmt.Errorf("invalid ports %s", ports)
	}
	return ret, nil
}

// ExpandSecgroupRuleCreateInputs expands rules whose ports contain commas into
// multiple rules when the cloud cannot store discontinuous ports in one rule.
func ExpandSecgroupRuleCreateInputs(rules []SSecgroupRuleCreateInput, supportComma bool) ([]SSecgroupRuleCreateInput, error) {
	for i := range rules {
		rules[i].Ports = NormalizeSecurityGroupPorts(rules[i].Ports)
	}
	if supportComma || len(rules) == 0 {
		return rules, nil
	}
	ret := make([]SSecgroupRuleCreateInput, 0, len(rules))
	for i := range rules {
		rules[i].Ports = NormalizeSecurityGroupPorts(rules[i].Ports)
		parts, err := SplitSecurityGroupPorts(rules[i].Ports)
		if err != nil {
			return nil, err
		}
		for _, part := range parts {
			clone := rules[i]
			clone.Ports = part
			clone.SplitPorts = nil
			ret = append(ret, clone)
		}
	}
	return ret, nil
}
