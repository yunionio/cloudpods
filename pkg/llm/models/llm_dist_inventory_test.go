package models

import (
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
)

func TestFreeSlotsForIsolatedDeviceUnlimitedPartialUse(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode:    computeapi.DEVICE_SHARING_MODE_UNLIMITED,
		VirtualNum:     2,
		AllocatedCount: 1,
		MemorySize:     16384,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_UNLIMITED, 0)
	if got != 1 {
		t.Fatalf("partial UNLIMITED card free slots = %d, want 1", got)
	}
}

func TestFreeSlotsForIsolatedDeviceUnlimitedFull(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode:    computeapi.DEVICE_SHARING_MODE_UNLIMITED,
		VirtualNum:     2,
		AllocatedCount: 2,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_UNLIMITED, 0)
	if got != 0 {
		t.Fatalf("full UNLIMITED card free slots = %d, want 0", got)
	}
}

func TestFreeSlotsForIsolatedDeviceUnlimitedEmptyDefaultsVirtualNum(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode:    computeapi.DEVICE_SHARING_MODE_UNLIMITED,
		VirtualNum:     0,
		AllocatedCount: 0,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_UNLIMITED, 0)
	if got != 1 {
		t.Fatalf("VirtualNum=0 free slots = %d, want 1", got)
	}
}

func TestFreeSlotsForIsolatedDeviceSharingModeMismatch(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode:    computeapi.DEVICE_SHARING_MODE_UNLIMITED,
		VirtualNum:     2,
		AllocatedCount: 0,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_EXCLUSIVE, 0)
	if got != 0 {
		t.Fatalf("mode mismatch free slots = %d, want 0", got)
	}
}

func TestFreeSlotsForIsolatedDeviceHamiRemainingVRAM(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode:     computeapi.DEVICE_SHARING_MODE_HAMI,
		MemorySize:      24576,
		MemoryAllocated: 8192,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_HAMI, 8192)
	if got != 2 {
		t.Fatalf("HAMI free slices = %d, want 2", got)
	}
	got = freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_HAMI, 20000)
	if got != 0 {
		t.Fatalf("HAMI free slices with large claim = %d, want 0", got)
	}
}

func TestFreeSlotsForIsolatedDeviceExclusiveUnused(t *testing.T) {
	row := isolatedDeviceCapacityRow{
		SharingMode: computeapi.DEVICE_SHARING_MODE_EXCLUSIVE,
		VirtualNum:  1,
	}
	got := freeSlotsForIsolatedDevice(row, computeapi.DEVICE_SHARING_MODE_EXCLUSIVE, 0)
	if got != 1 {
		t.Fatalf("exclusive free slots = %d, want 1", got)
	}
}
