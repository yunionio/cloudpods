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

import (
	"strings"
	"testing"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

func TestForeignOccupiedIsNotSchedulable(t *testing.T) {
	procs := []api.IsolatedDeviceForeignProcess{{Pid: 1234, Name: "python", MemoryMb: 4096}}
	for _, mode := range []string{api.DEVICE_SHARING_MODE_EXCLUSIVE, api.DEVICE_SHARING_MODE_HAMI} {
		dev := &SIsolatedDevice{
			SharingMode:      mode,
			VirtualNum:       1,
			MemorySize:       81920,
			ForeignOccupied:  true,
			ForeignProcesses: jsonutils.Marshal(procs),
		}
		dev.Id = "gpu-1"
		if dev.IsEnough(1024) {
			t.Fatalf("%s device with a foreign process should not be enough", mode)
		}
		if !dev.IsFull() {
			t.Fatalf("%s device with a foreign process should be full", mode)
		}
		err := dev.errNotEnough()
		if err == nil || !strings.Contains(err.Error(), "python(pid=1234, 4096MiB)") {
			t.Fatalf("%s err = %v", mode, err)
		}
	}
}
