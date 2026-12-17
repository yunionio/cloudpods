package isolatedmonitor

import (
	"testing"

	apicompute "yunion.io/x/onecloud/pkg/apis/compute"
)

func int64Ptr(v int64) *int64 {
	return &v
}

func TestBuildGPUMemoryDistribution(t *testing.T) {
	allocations := []Allocation{
		{GuestID: "guest-a", ClaimMB: 20480},
		{GuestID: "guest-b", ClaimMB: 10240},
		{GuestID: "guest-hidden", ClaimMB: 5120},
	}
	guests := map[string]Guest{
		"guest-a":      {ID: "guest-a", Name: "a", Visible: true},
		"guest-b":      {ID: "guest-b", Name: "b", Visible: true},
		"guest-hidden": {ID: "guest-hidden", Visible: false},
	}
	usage := HAMiUsage{
		UsedMB:            int64Ptr(30720),
		TotalMB:           int64Ptr(81920),
		PerGuestMB:        map[string]int64{"guest-a": 10240, "guest-b": 8192, "guest-hidden": 7168},
		PerSliceSupported: true,
	}
	dist := buildGPUMemoryDistribution(81920, allocations, guests, usage)
	if dist.BookedMB != 35840 || dist.UnallocatedMB != 46080 || dist.OvercommitMB != 0 {
		t.Fatalf("unexpected allocation totals: %+v", dist)
	}
	if len(dist.Slices) != 3 {
		t.Fatalf("expected 2 visible slices and 1 other slice, got %+v", dist.Slices)
	}
	if dist.Slices[0].Id != "guest-a" || dist.Slices[0].ClaimMB != 20480 || dist.Slices[0].ActualUsedMB == nil || *dist.Slices[0].ActualUsedMB != 10240 {
		t.Fatalf("unexpected first slice: %+v", dist.Slices[0])
	}
	other := dist.Slices[2]
	if other.Kind != apicompute.GPUMemoryAllocationKindOther || other.Name != "" || other.ClaimMB != 5120 || other.ActualUsedMB == nil || *other.ActualUsedMB != 7168 {
		t.Fatalf("hidden workloads must be aggregated without names: %+v", other)
	}
	if dist.MeasuredUsedMB == nil || *dist.MeasuredUsedMB != 30720 || dist.MeasuredFreeMB == nil || *dist.MeasuredFreeMB != 51200 {
		t.Fatalf("unexpected measured totals: %+v", dist)
	}
	if dist.UnattributedUsedMB == nil || *dist.UnattributedUsedMB != 5120 {
		t.Fatalf("unexpected unattributed usage: %+v", dist.UnattributedUsedMB)
	}
	if !dist.PerSliceActual {
		t.Fatal("per-slice actual must be marked supported")
	}
}

func TestBuildGPUMemoryDistributionOvercommitAndUnknowns(t *testing.T) {
	allocations := []Allocation{
		{GuestID: "guest-a", ClaimMB: 9000},
		{GuestID: "guest-hidden", ClaimMB: 9000},
	}
	guests := map[string]Guest{
		"guest-a":      {ID: "guest-a", Name: "a", Visible: true},
		"guest-hidden": {ID: "guest-hidden", Visible: false},
	}
	usage := HAMiUsage{
		UsedMB:            int64Ptr(6144),
		TotalMB:           int64Ptr(8192),
		PerGuestMB:        map[string]int64{"guest-a": 4096},
		PerSliceSupported: true,
	}
	dist := buildGPUMemoryDistribution(0, allocations, guests, usage)
	if dist.CapacityMB != 8192 || dist.OvercommitMB != 9808 || dist.UnallocatedMB != 0 {
		t.Fatalf("unexpected overcommit: %+v", dist)
	}
	other := dist.Slices[1]
	if other.ActualUsedMB != nil {
		t.Fatalf("incomplete hidden actual must be unknown: %+v", other)
	}
	if dist.UnattributedUsedMB == nil || *dist.UnattributedUsedMB != 2048 {
		t.Fatalf("unexpected unattributed usage: %+v", dist.UnattributedUsedMB)
	}
}

func TestBuildGPUMemoryDistributionWithoutMetrics(t *testing.T) {
	dist := buildGPUMemoryDistribution(
		16384,
		[]Allocation{{GuestID: "g", ClaimMB: 4096}},
		map[string]Guest{"g": {ID: "g", Name: "g", Visible: true}},
		HAMiUsage{},
	)
	if dist.CapacityMB != 16384 || dist.MeasuredUsedMB != nil || dist.MeasuredFreeMB != nil || dist.UnattributedUsedMB != nil {
		t.Fatalf("missing metrics must stay unknown: %+v", dist)
	}
	if dist.Slices[0].ActualUsedMB != nil {
		t.Fatalf("missing slice metrics must stay unknown: %+v", dist.Slices[0])
	}
}
