package isolatedmonitor

import (
	"context"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	apicompute "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/mcclient"
)

type Service interface {
	GetMemoryDistribution(ctx context.Context, userCred mcclient.TokenCredential, deviceID string) (*apicompute.IsolatedDeviceMemoryDistribution, error)
}

type service struct {
	repo  DeviceRepository
	usage UsageReader
}

func NewService(repo DeviceRepository, usage UsageReader) Service {
	return &service{repo: repo, usage: usage}
}

func (s *service) GetMemoryDistribution(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	deviceID string,
) (*apicompute.IsolatedDeviceMemoryDistribution, error) {
	device, err := s.repo.GetDevice(ctx, userCred, deviceID)
	if err != nil {
		return nil, errors.Wrap(err, "GetDevice")
	}
	resp := &apicompute.IsolatedDeviceMemoryDistribution{
		DeviceId:    device.ID,
		SharingMode: device.SharingMode,
	}
	if !strings.EqualFold(device.SharingMode, apicompute.DEVICE_SHARING_MODE_HAMI) {
		return resp, nil
	}

	allocations, err := s.repo.ListAllocations(ctx, device.ID)
	if err != nil {
		return nil, errors.Wrap(err, "ListAllocations")
	}
	guestIDs := make([]string, 0, len(allocations))
	seen := map[string]struct{}{}
	for _, alloc := range allocations {
		if alloc.GuestID == "" {
			continue
		}
		if _, ok := seen[alloc.GuestID]; ok {
			continue
		}
		seen[alloc.GuestID] = struct{}{}
		guestIDs = append(guestIDs, alloc.GuestID)
	}
	guests := s.repo.GetGuests(ctx, userCred, guestIDs)

	usage, err := s.usage.ReadCurrentHAMiUsage(ctx, device, guestIDs)
	if err != nil {
		// Allocation records still describe the card when usage is unavailable.
		log.Warningf("read HAMi usage of isolated device %s: %s", device.ID, err)
	}
	resp.Distribution = buildGPUMemoryDistribution(device.MemorySizeMB, allocations, guests, usage)
	return resp, nil
}
