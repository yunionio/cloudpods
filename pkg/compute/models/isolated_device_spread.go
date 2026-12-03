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

// spreadVirtualDeviceSlots expands free virtual slots across physical devices
// for UNLIMITED/MPS attach. Prefer one slot from each distinct device first
// (round-robin), then fill remaining capacity on those devices. Example:
// two cards with 2 free slots each → [A,B,A,B] instead of [A,A,B,B].
//
// physical[i] and freeCounts[i] must be paired; freeCounts <= 0 are skipped.
func spreadVirtualDeviceSlots(physical []SIsolatedDevice, freeCounts []int) []SIsolatedDevice {
	n := len(physical)
	if n == 0 {
		return nil
	}
	if len(freeCounts) < n {
		n = len(freeCounts)
	}
	remaining := make([]int, n)
	total := 0
	for i := 0; i < n; i++ {
		if freeCounts[i] > 0 {
			remaining[i] = freeCounts[i]
			total += freeCounts[i]
		}
	}
	if total == 0 {
		return nil
	}
	out := make([]SIsolatedDevice, 0, total)
	for {
		progressed := false
		for i := 0; i < n; i++ {
			if remaining[i] <= 0 {
				continue
			}
			out = append(out, physical[i])
			remaining[i]--
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return out
}
