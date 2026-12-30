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

package models

import (
	"testing"

	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/apis/monitor"
)

func TestShouldKeepMeasurementTag(t *testing.T) {
	cases := []struct {
		measurement string
		tag         string
		want        bool
	}{
		{cloudAccountBalanceMeasurement, "status", true},
		{cloudAccountBalanceMeasurement, "source", false},
		{"vm_cpu", "status", false},
		{"", "status", false},
	}
	for _, c := range cases {
		if got := shouldKeepMeasurementTag(c.measurement, c.tag); got != c.want {
			t.Fatalf("shouldKeepMeasurementTag(%q, %q) = %v, want %v", c.measurement, c.tag, got, c.want)
		}
	}
}

func TestFilterRtnTagsKeepCloudAccountStatus(t *testing.T) {
	output := &monitor.InfluxMeasurement{
		Measurement: cloudAccountBalanceMeasurement,
		TagValue: map[string][]string{
			"status":            {"connected", "disconnected"},
			"cloudaccount_name": {"corpaliyun"},
			"brand":             {"Aliyun"},
			"source":            {"meter"},
		},
	}
	(&SDataSourceManager{}).filterRtnTags(output)

	if _, ok := output.TagValue["status"]; !ok {
		t.Fatalf("expected status tag to be kept for %s", cloudAccountBalanceMeasurement)
	}
	if _, ok := output.TagValue["source"]; ok {
		t.Fatalf("expected source tag to be filtered")
	}
	hasStatus := false
	for _, key := range output.TagKey {
		if key == "status" {
			hasStatus = true
		}
	}
	if !hasStatus {
		t.Fatalf("expected TagKey to contain status, got %v", output.TagKey)
	}
}

func TestFilterRtnTagsKeepStatusForOtherMeasurement(t *testing.T) {
	output := &monitor.InfluxMeasurement{
		Measurement: "vm_cpu",
		TagValue: map[string][]string{
			"status":  {"running"},
			"vm_name": {"vm1"},
		},
	}
	(&SDataSourceManager{}).filterRtnTags(output)

	if _, ok := output.TagValue["status"]; !ok {
		t.Fatalf("expected status tag to be kept for metric-measurement")
	}
	if _, ok := output.TagValue["vm_name"]; !ok {
		t.Fatalf("expected unrelated tag to be kept")
	}
}

func TestFillSerieTagsKeepCloudAccountStatus(t *testing.T) {
	series := monitor.TimeSeriesSlice{
		{
			Tags: map[string]string{
				"status":            "connected",
				"cloudaccount_name": "corpaliyun",
				"source":            "meter",
			},
		},
	}
	fillSerieTags(&series, sets.NewString(cloudAccountBalanceMeasurement))
	if series[0].Tags["status"] != "connected" {
		t.Fatalf("expected status tag to be kept, got %v", series[0].Tags)
	}
	if _, ok := series[0].Tags["source"]; ok {
		t.Fatalf("expected source tag to be filtered")
	}
}

func TestFillSerieTagsKeepGroupedCloudAccountStatus(t *testing.T) {
	series := monitor.TimeSeriesSlice{
		{
			Tags: map[string]string{
				"status": "disconnected",
			},
		},
	}
	fillSerieTags(&series, sets.NewString(cloudAccountBalanceMeasurement))
	if series[0].Tags["status"] != "disconnected" {
		t.Fatalf("expected grouped status tag to be kept, got %v", series[0].Tags)
	}
}

func TestFillSerieTagsHideStatusForOtherMeasurement(t *testing.T) {
	series := monitor.TimeSeriesSlice{
		{
			Tags: map[string]string{
				"status":  "running",
				"vm_name": "vm1",
			},
		},
	}
	fillSerieTags(&series, sets.NewString("vm_cpu"))
	if _, ok := series[0].Tags["status"]; ok {
		t.Fatalf("expected status tag to be filtered for vm_cpu")
	}
	if series[0].Tags["vm_name"] != "vm1" {
		t.Fatalf("expected unrelated tag to be kept")
	}
}
