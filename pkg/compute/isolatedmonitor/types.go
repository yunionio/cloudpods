package isolatedmonitor

import (
	"context"

	"yunion.io/x/onecloud/pkg/mcclient"
)

type Device struct {
	ID           string
	Name         string
	Model        string
	Vendor       string
	HostID       string
	Index        int
	SharingMode  string
	MemorySizeMB int64
}

type Allocation struct {
	GuestID string
	ClaimMB int64
}

type Guest struct {
	ID      string
	Name    string
	Visible bool
}

type HAMiUsage struct {
	UsedMB            *int64
	TotalMB           *int64
	PerGuestMB        map[string]int64
	PerSliceSupported bool
}

type DeviceRepository interface {
	GetDevice(ctx context.Context, userCred mcclient.TokenCredential, id string) (Device, error)
	ListAllocations(ctx context.Context, deviceID string) ([]Allocation, error)
	GetGuests(ctx context.Context, userCred mcclient.TokenCredential, guestIDs []string) map[string]Guest
}

type UsageReader interface {
	ReadCurrentHAMiUsage(ctx context.Context, device Device, guestIDs []string) (HAMiUsage, error)
}
