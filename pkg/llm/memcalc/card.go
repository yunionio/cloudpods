package memcalc

import (
	"math"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/httperrors"
)

const (
	driverShortfallBytes         = 768 << 20
	cardReserveMB                = 2048
	unifiedMemoryReserveFraction = 0.2
	utilizationStep              = 0.01
)

// MaxUtilizationForCard returns the highest utilization that still leaves the
// platform's card reserve untouched, rounded down to the requested step.
func MaxUtilizationForCard(totalMemoryMB int64, unified bool, step float64) (float64, bool) {
	if totalMemoryMB <= 0 {
		return 0, false
	}
	share := 1 - float64(cardReserveMB)/float64(totalMemoryMB)
	if unified {
		share = 1 - unifiedMemoryReserveFraction
	}
	if step > 0 {
		share = math.Floor(share/step+1e-9) * step
		share = math.Round(share*100) / 100
	}
	if share < 0 {
		return 0, true
	}
	return share, true
}

func maxAllowedUtilization(in Input) float64 {
	maxAllowed := MaxUtilization
	if !in.hamiSlice() {
		if cardCap, ok := MaxUtilizationForCard(in.GPUMemoryMB, in.unifiedMemory(), utilizationStep); ok && cardCap < maxAllowed {
			maxAllowed = cardCap
		}
	}
	return maxAllowed
}

func finalizeAutoUtilization(raw float64, in Input) (float64, error) {
	hami := in.hamiSlice()
	maxAllowed := maxAllowedUtilization(in)
	if raw > maxAllowed {
		if hami {
			log.Infof("auto gpu_memory_utilization clamp: raw=%.4f -> %.2f", raw, maxAllowed)
			raw = maxAllowed
		} else {
			return 0, errors.Wrapf(httperrors.ErrInputParameter,
				"model requires %.2f GPU memory utilization, exceeds max %.2f", raw, maxAllowed)
		}
	}
	if raw < MinUtilization {
		raw = MinUtilization
	}
	result := math.Ceil(raw*100) / 100
	if result > maxAllowed {
		result = maxAllowed
	}
	if result < MinUtilization {
		result = MinUtilization
	}
	return result, nil
}
