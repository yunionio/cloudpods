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
	"reflect"
	"testing"
)

func TestSplitSecurityGroupPorts(t *testing.T) {
	cases := []struct {
		in      string
		want    []string
		wantErr bool
	}{
		{in: "", want: []string{""}},
		{in: "22", want: []string{"22"}},
		{in: "100-200", want: []string{"100-200"}},
		{in: "10,20,30,40,50", want: []string{"10", "20", "30", "40", "50"}},
		{in: "80, 443-445", want: []string{"80", "443-445"}},
		{in: "80,80,443", want: []string{"80", "443"}},
		{in: "80,", want: []string{"80"}},
		{in: "80,abc", wantErr: true},
		{in: "[10,20,30]", want: []string{"10", "20", "30"}},
	}
	for _, c := range cases {
		got, err := SplitSecurityGroupPorts(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("SplitSecurityGroupPorts(%q) expected error", c.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("SplitSecurityGroupPorts(%q) error: %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("SplitSecurityGroupPorts(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestExpandSecgroupRuleCreateInputs(t *testing.T) {
	rules := []SSecgroupRuleCreateInput{
		{SSecgroupRuleResource: SSecgroupRuleResource{Ports: "10,20", Protocol: "tcp"}},
		{SSecgroupRuleResource: SSecgroupRuleResource{Ports: "22", Protocol: "tcp"}},
	}
	kept, err := ExpandSecgroupRuleCreateInputs(rules, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 || kept[0].Ports != "10,20" {
		t.Fatalf("supportComma should keep original rules, got %#v", kept)
	}

	got, err := ExpandSecgroupRuleCreateInputs(rules, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 expanded rules, got %d", len(got))
	}
	want := []string{"10", "20", "22"}
	for i := range want {
		if got[i].Ports != want[i] {
			t.Errorf("rule %d ports = %s, want %s", i, got[i].Ports, want[i])
		}
	}
}
