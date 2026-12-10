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

package candidate

import (
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/scheduler/core"
)

func TestAvailableIsolatedDevicesSkipsForeignOccupied(t *testing.T) {
	h := &BaseHostDesc{}
	h.IsolatedDevices = []*core.IsolatedDeviceDesc{
		{ID: "free", VirtualNum: 1},
		{
			ID:               "busy",
			VirtualNum:       1,
			MemorySize:       81920,
			ForeignOccupied:  true,
			ForeignProcesses: []computeapi.IsolatedDeviceForeignProcess{{Pid: 9, Name: "python", MemoryMb: 1024}},
		},
	}
	got := h.AvailableIsolatedDevices()
	if len(got) != 1 || got[0].ID != "free" {
		t.Fatalf("available = %#v", got)
	}
}
