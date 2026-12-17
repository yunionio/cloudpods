package isolatedmonitor

import (
	"context"
	"errors"
	"testing"

	apicompute "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/mcclient"
)

type fakeRepository struct {
	device      Device
	allocations []Allocation
	guests      map[string]Guest
	allocCalls  int
	usageIDs    []string
}

func (f *fakeRepository) GetDevice(ctx context.Context, userCred mcclient.TokenCredential, id string) (Device, error) {
	return f.device, nil
}

func (f *fakeRepository) ListAllocations(ctx context.Context, deviceID string) ([]Allocation, error) {
	f.allocCalls++
	return f.allocations, nil
}

func (f *fakeRepository) GetGuests(ctx context.Context, userCred mcclient.TokenCredential, guestIDs []string) map[string]Guest {
	f.usageIDs = append([]string(nil), guestIDs...)
	return f.guests
}

type fakeUsageReader struct {
	usage HAMiUsage
	err   error
	calls int
}

func (f *fakeUsageReader) ReadCurrentHAMiUsage(ctx context.Context, device Device, guestIDs []string) (HAMiUsage, error) {
	f.calls++
	return f.usage, f.err
}

func TestServiceSkipsDistributionForNonHAMi(t *testing.T) {
	repo := &fakeRepository{device: Device{ID: "dev-1", SharingMode: apicompute.DEVICE_SHARING_MODE_EXCLUSIVE}}
	usage := &fakeUsageReader{}
	svc := NewService(repo, usage)
	resp, err := svc.GetMemoryDistribution(context.Background(), nil, "dev-1")
	if err != nil {
		t.Fatalf("GetMemoryDistribution: %v", err)
	}
	if resp.Distribution != nil || resp.SharingMode != apicompute.DEVICE_SHARING_MODE_EXCLUSIVE {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if repo.allocCalls != 0 || usage.calls != 0 {
		t.Fatalf("non-HAMi device must not query allocations or usage: alloc=%d usage=%d", repo.allocCalls, usage.calls)
	}
}

func TestServiceBuildsDistributionForHAMi(t *testing.T) {
	repo := &fakeRepository{
		device: Device{ID: "dev-1", SharingMode: apicompute.DEVICE_SHARING_MODE_HAMI, MemorySizeMB: 16384},
		allocations: []Allocation{
			{GuestID: "guest-a", ClaimMB: 4096},
		},
		guests: map[string]Guest{
			"guest-a": {ID: "guest-a", Name: "a", Visible: true},
		},
	}
	usage := &fakeUsageReader{usage: HAMiUsage{
		UsedMB:            int64Ptr(3072),
		PerGuestMB:        map[string]int64{"guest-a": 2048},
		PerSliceSupported: true,
	}}
	svc := NewService(repo, usage)
	resp, err := svc.GetMemoryDistribution(context.Background(), nil, "dev-1")
	if err != nil {
		t.Fatalf("GetMemoryDistribution: %v", err)
	}
	if resp.Distribution == nil || resp.Distribution.BookedMB != 4096 || len(resp.Distribution.Slices) != 1 {
		t.Fatalf("unexpected distribution: %+v", resp.Distribution)
	}
	if resp.Distribution.Slices[0].ActualUsedMB == nil || *resp.Distribution.Slices[0].ActualUsedMB != 2048 {
		t.Fatalf("unexpected slice actual: %+v", resp.Distribution.Slices[0])
	}
	if resp.Distribution.UnattributedUsedMB == nil || *resp.Distribution.UnattributedUsedMB != 1024 {
		t.Fatalf("unexpected unattributed usage: %+v", resp.Distribution.UnattributedUsedMB)
	}
}

func TestServiceDegradesWhenUsageFails(t *testing.T) {
	repo := &fakeRepository{
		device:      Device{ID: "dev-1", SharingMode: apicompute.DEVICE_SHARING_MODE_HAMI, MemorySizeMB: 16384},
		allocations: []Allocation{{GuestID: "guest-a", ClaimMB: 4096}},
		guests:      map[string]Guest{"guest-a": {ID: "guest-a", Name: "a", Visible: true}},
	}
	usage := &fakeUsageReader{err: errors.New("monitor unavailable")}
	svc := NewService(repo, usage)
	resp, err := svc.GetMemoryDistribution(context.Background(), nil, "dev-1")
	if err != nil {
		t.Fatalf("usage failure must not fail allocation distribution: %v", err)
	}
	if resp.Distribution == nil || resp.Distribution.BookedMB != 4096 || resp.Distribution.MeasuredUsedMB != nil {
		t.Fatalf("unexpected degraded distribution: %+v", resp.Distribution)
	}
}
