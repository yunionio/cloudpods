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

package isolated_device

import (
	"reflect"
	"testing"
)

func Test_parseLspci(t *testing.T) {
	type args struct {
		line string
	}
	tests := []struct {
		name          string
		args          args
		memSizeMB     int
		want          *PCIDevice
		wantModelName string
	}{
		{
			name:      "3D controller",
			args:      args{`02:00.0 "3D controller [0302]" "NVIDIA Corporation [10de]" "GM108M [GeForce 940MX] [134d]" -ra2 "Lenovo [17aa]" "GM108M [GeForce 940MX] [505e]`},
			memSizeMB: 0,
			want: &PCIDevice{
				Addr:          "02:00.0",
				ClassName:     "3D controller",
				ClassCode:     "0302",
				VendorName:    "NVIDIA Corporation",
				VendorId:      "10de",
				DeviceName:    "GM108M [GeForce 940MX]",
				DeviceId:      "134d",
				SubvendorName: "Lenovo",
				SubvendorId:   "17aa",
				SubdeviceName: "GM108M [GeForce 940MX]",
				SubdeviceId:   "505e",
				ModelName:     "GeForce 940MX",
			},
			wantModelName: "GeForce 940MX",
		},
		{
			name:      "VGA",
			args:      args{`05:00.0 "VGA compatible controller [0300]" "Advanced Micro Devices, Inc. [AMD/ATI] [1002]" "Oland [Radeon HD 8570 / R7 240/340 OEM] [6611]" "Dell [1028]" "Radeon R5 240 OEM [210b]"`},
			memSizeMB: 0,
			want: &PCIDevice{
				Addr:          "05:00.0",
				ClassName:     "VGA compatible controller",
				ClassCode:     "0300",
				VendorName:    "Advanced Micro Devices, Inc. [AMD/ATI]",
				VendorId:      "1002",
				DeviceName:    "Oland [Radeon HD 8570 / R7 240/340 OEM]",
				DeviceId:      "6611",
				SubvendorName: "Dell",
				SubvendorId:   "1028",
				SubdeviceName: "Radeon R5 240 OEM",
				SubdeviceId:   "210b",
				ModelName:     "Radeon HD 8570 / R7 240/340 OEM",
			},
			wantModelName: "Radeon HD 8570 / R7 240/340 OEM",
		},
		{
			name:      "910B",
			args:      args{`01:00.0 "Processing accelerators [1200]" "Huawei Technologies Co., Ltd. [19e5]" "Device [d802]" -r20 -p00 "Huawei Technologies Co., Ltd. [19e5]" "Device [3003]"`},
			memSizeMB: 64000,
			want: &PCIDevice{
				Addr:          "01:00.0",
				ClassName:     "Processing accelerators",
				ClassCode:     "1200",
				VendorName:    "Huawei Technologies Co., Ltd.",
				VendorId:      "19e5",
				DeviceName:    "Device",
				DeviceId:      "d802",
				SubvendorName: "Huawei Technologies Co., Ltd.",
				SubvendorId:   "19e5",
				SubdeviceName: "Device",
				SubdeviceId:   "3003",
				ModelName:     "910B",
			},
			wantModelName: "910B",
		},
		{
			name:      "910B4-1",
			args:      args{`01:00.0 "Processing accelerators [1200]" "Huawei Technologies Co., Ltd. [19e5]" "Device [d802]" -r20 -p00 "Huawei Technologies Co., Ltd. [19e5]" "Device [3005]"`},
			memSizeMB: 32000,
			want: &PCIDevice{
				Addr:          "01:00.0",
				ClassName:     "Processing accelerators",
				ClassCode:     "1200",
				VendorName:    "Huawei Technologies Co., Ltd.",
				VendorId:      "19e5",
				DeviceName:    "Device",
				DeviceId:      "d802",
				SubvendorName: "Huawei Technologies Co., Ltd.",
				SubvendorId:   "19e5",
				SubdeviceName: "Device",
				SubdeviceId:   "3005",
				ModelName:     "910B4-1",
			},
			wantModelName: "910B4-1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseLspci(tt.args.line, tt.memSizeMB, 1); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseLspci() = %#v, want %#v", got, tt.want)
			} else {
				dev := NewBaseDevice(got, "gpu", "shared")
				if dev.GetModelName() != tt.wantModelName {
					t.Errorf("parseLspci() model name = %#v, want %#v", dev.GetModelName(), tt.wantModelName)
				}
			}
		})
	}
}
