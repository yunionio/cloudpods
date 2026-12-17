package adapter

import (
	"context"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/compute/isolatedmonitor"
	"yunion.io/x/onecloud/pkg/compute/models"
	"yunion.io/x/onecloud/pkg/mcclient"
)

type Repository struct{}

func NewRepository() *Repository {
	return &Repository{}
}

func (r *Repository) GetDevice(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	id string,
) (isolatedmonitor.Device, error) {
	model, err := models.IsolatedDeviceManager.FetchById(id)
	if err != nil {
		return isolatedmonitor.Device{}, errors.Wrap(err, "FetchById")
	}
	dev, ok := model.(*models.SIsolatedDevice)
	if !ok {
		return isolatedmonitor.Device{}, errors.Error("unexpected isolated device model")
	}
	if err := db.IsObjectRbacAllowed(ctx, dev, userCred, policy.PolicyActionGet); err != nil {
		return isolatedmonitor.Device{}, errors.Wrap(err, "IsObjectRbacAllowed")
	}
	vendor := models.GetVendorByVendorDeviceId(dev.VendorDeviceId)
	return isolatedmonitor.Device{
		ID:           dev.Id,
		Name:         dev.Name,
		Model:        dev.Model,
		Vendor:       vendor,
		HostID:       dev.HostId,
		Index:        dev.Index,
		SharingMode:  dev.SharingMode,
		MemorySizeMB: int64(dev.MemorySize),
	}, nil
}

func (r *Repository) ListAllocations(ctx context.Context, deviceID string) ([]isolatedmonitor.Allocation, error) {
	rows := make([]models.SGuestIsolatedDevice, 0)
	q := models.GuestIsolatedDeviceManager.Query().Equals("isolated_device_id", deviceID)
	if err := db.FetchModelObjects(models.GuestIsolatedDeviceManager, q, &rows); err != nil {
		return nil, errors.Wrap(err, "FetchModelObjects")
	}
	ret := make([]isolatedmonitor.Allocation, 0, len(rows))
	for _, row := range rows {
		ret = append(ret, isolatedmonitor.Allocation{
			GuestID: row.GuestId,
			ClaimMB: int64(row.DeviceMemorySize),
		})
	}
	return ret, nil
}

func (r *Repository) GetGuests(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	guestIDs []string,
) map[string]isolatedmonitor.Guest {
	ret := map[string]isolatedmonitor.Guest{}
	if len(guestIDs) == 0 {
		return ret
	}
	guests := map[string]models.SGuest{}
	if err := db.FetchStandaloneObjectsByIds(models.GuestManager, guestIDs, &guests); err != nil {
		log.Warningf("fetch guests for isolated device monitor: %s", err)
		return ret
	}
	for _, guestID := range guestIDs {
		info := isolatedmonitor.Guest{ID: guestID}
		if guest, ok := guests[guestID]; ok {
			info.Name = guest.Name
			guestCopy := guest
			info.Visible = db.IsObjectRbacAllowed(ctx, &guestCopy, userCred, policy.PolicyActionGet) == nil
		}
		ret[guestID] = info
	}
	return ret
}
