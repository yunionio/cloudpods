package isolatedmonitor

import (
	"sort"

	apicompute "yunion.io/x/onecloud/pkg/apis/compute"
)

func buildGPUMemoryDistribution(
	capacityMB int64,
	allocations []Allocation,
	guests map[string]Guest,
	usage HAMiUsage,
) *apicompute.GPUMemoryDistribution {
	if capacityMB <= 0 && usage.TotalMB != nil {
		capacityMB = *usage.TotalMB
	}
	dist := &apicompute.GPUMemoryDistribution{
		Mode:           apicompute.DEVICE_SHARING_MODE_HAMI,
		CapacityMB:     capacityMB,
		PerSliceActual: usage.PerSliceSupported,
		Slices:         make([]apicompute.GPUMemorySlice, 0, len(allocations)+1),
	}

	hiddenClaim := int64(0)
	hiddenActual := int64(0)
	hiddenCount := 0
	hiddenAllKnown := true

	for _, alloc := range allocations {
		dist.BookedMB += alloc.ClaimMB
		guest := guests[alloc.GuestID]
		actualMB := sliceActualMB(usage.PerGuestMB, alloc.GuestID)
		if !guest.Visible {
			hiddenCount++
			hiddenClaim += alloc.ClaimMB
			if actualMB == nil {
				hiddenAllKnown = false
			} else {
				hiddenActual += *actualMB
			}
			continue
		}
		dist.Slices = append(dist.Slices, apicompute.GPUMemorySlice{
			Id:           alloc.GuestID,
			Name:         guest.Name,
			Kind:         apicompute.GPUMemoryAllocationKindWorkload,
			ClaimMB:      alloc.ClaimMB,
			ActualUsedMB: actualMB,
		})
	}
	if hiddenCount > 0 {
		var hiddenActualPtr *int64
		if hiddenAllKnown {
			hiddenActualPtr = &hiddenActual
		}
		dist.Slices = append(dist.Slices, apicompute.GPUMemorySlice{
			Id:           apicompute.GPUMemoryAllocationKindOther,
			Kind:         apicompute.GPUMemoryAllocationKindOther,
			ClaimMB:      hiddenClaim,
			ActualUsedMB: hiddenActualPtr,
		})
	}
	sort.SliceStable(dist.Slices, func(i, j int) bool {
		if dist.Slices[i].Kind != dist.Slices[j].Kind {
			return dist.Slices[i].Kind == apicompute.GPUMemoryAllocationKindWorkload
		}
		return dist.Slices[i].ClaimMB > dist.Slices[j].ClaimMB
	})

	if capacityMB > 0 {
		if dist.BookedMB > capacityMB {
			dist.OvercommitMB = dist.BookedMB - capacityMB
		} else {
			dist.UnallocatedMB = capacityMB - dist.BookedMB
		}
	}

	dist.MeasuredUsedMB = usage.UsedMB
	if usage.UsedMB != nil && capacityMB > 0 {
		free := capacityMB - *usage.UsedMB
		if free < 0 {
			free = 0
		}
		dist.MeasuredFreeMB = &free
	}
	if usage.UsedMB != nil {
		knownSliceActual := int64(0)
		for _, slice := range dist.Slices {
			if slice.ActualUsedMB != nil {
				knownSliceActual += *slice.ActualUsedMB
			}
		}
		unattributed := *usage.UsedMB - knownSliceActual
		if unattributed < 0 {
			unattributed = 0
		}
		dist.UnattributedUsedMB = &unattributed
	}
	return dist
}

func sliceActualMB(values map[string]int64, guestID string) *int64 {
	value, ok := values[guestID]
	if !ok {
		return nil
	}
	ret := value
	return &ret
}
