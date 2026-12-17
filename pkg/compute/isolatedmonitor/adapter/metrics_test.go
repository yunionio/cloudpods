package adapter

import (
	"testing"

	monitorapi "yunion.io/x/onecloud/pkg/apis/monitor"
	"yunion.io/x/onecloud/pkg/compute/isolatedmonitor"
)

func TestBuildSnapshotQuerySpecs(t *testing.T) {
	device := isolatedmonitor.Device{HostID: "host-1", Index: 2, Vendor: "NVIDIA"}
	specs := buildSnapshotQuerySpecs(device, []string{"guest-1", "guest-2"})
	byKey := map[string]snapshotQuerySpec{}
	for _, spec := range specs {
		byKey[spec.Key] = spec
	}
	if byKey["memory_used"].Measurement != "nvidia_smi" || byKey["memory_used"].Field != "memory_used" {
		t.Fatalf("unexpected memory_used spec: %+v", byKey["memory_used"])
	}
	if byKey["memory_total"].Measurement != "nvidia_smi" {
		t.Fatalf("unexpected memory_total spec: %+v", byKey["memory_total"])
	}
	slice := byKey["slice_memory_used"]
	if slice.Measurement != "pod_nvidia_gpu" || slice.Field != "mem" || len(slice.GroupBy) != 1 || slice.GroupBy[0] != "id" {
		t.Fatalf("unexpected slice spec: %+v", slice)
	}
	tagMap := map[string]string{}
	for _, tag := range slice.Tags {
		tagMap[tag.Key] = tag.Value
	}
	if tagMap["host_id"] != "host-1" || tagMap["physical_index"] != "2" || tagMap["id"] != "/^(guest-1|guest-2)$/" {
		t.Fatalf("unexpected slice tags: %+v", tagMap)
	}
}

func TestBuildSnapshotQuerySpecsWithoutGuests(t *testing.T) {
	specs := buildSnapshotQuerySpecs(isolatedmonitor.Device{HostID: "host-1", Index: 0}, nil)
	for _, spec := range specs {
		if spec.Key == "slice_memory_used" {
			t.Fatalf("no guest must not query pod metrics: %+v", spec)
		}
	}
}

func TestLatestValuesFromSeries(t *testing.T) {
	val1 := 1.0
	val2 := 2.4
	val3 := 3.6
	result := &monitorapi.MetricsQueryResult{
		Series: monitorapi.TimeSeriesSlice{
			{
				Tags: map[string]string{"id": "guest-1"},
				Points: monitorapi.TimeSeriesPoints{
					{&val1, float64(1000)},
					{&val2, float64(2000)},
					{&val3, float64(3000)},
				},
			},
		},
	}
	if got := latestMB(result); got == nil || *got != 4 {
		t.Fatalf("unexpected latest MB: %v", got)
	}
	byTag := latestBySeriesTag(result, "id")
	if byTag["guest-1"] != 4 {
		t.Fatalf("unexpected latest by tag: %+v", byTag)
	}
}
