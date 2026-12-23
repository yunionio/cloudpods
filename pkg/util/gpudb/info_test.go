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

package gpudb

import "testing"

func TestGPUInfosIncludesEveryVendor(t *testing.T) {
	sum := 0
	for _, infos := range gpuInfoList {
		if len(infos) == 0 {
			t.Fatal("gpuInfoList contains an empty vendor slice")
		}
		sum += len(infos)
	}
	if len(gpuInfoList) != 14 {
		t.Fatalf("vendor slices = %d, want 14", len(gpuInfoList))
	}
	if len(GPUInfos) != sum {
		t.Fatalf("GPUInfos = %d, vendor slices sum = %d", len(GPUInfos), sum)
	}
}

func TestGetGPUInfoRequiresVendorID(t *testing.T) {
	cases := []struct {
		vendorId string
		device   string
		name     string
	}{
		{"10de", "20b2", "A100-SXM4-80GB"},
		{"10DE", "20B2", "A100-SXM4-80GB"},
		{"10de", "26ba", "L20"},
		{"10de", "26b7", "L20"},
		{"10de", "2329", "H20"},
		{"10de", "232c", "H20-3e"},
		{"10de", "2e12", "GB10"},
		{"10de", "2bb2", "RTX PRO 6000D Blackwell Workstation Edition"},
		{"10de", "2bb9", "RTX PRO 6000D"},
		{"19e5", "d500", "Atlas 300I Duo"},
		{"19e5", "d806", "Ascend 950DT"},
		{"1d94", "54b7", "Z100"},
		{"1d94", "55b7", "Z100L"},
		{"1d94", "6210", "K100_AI"},
		{"1d94", "6211", "K100_AI"},
		{"1d94", "62b7", "K100"},
		{"1d94", "6310", "BW200"},
		{"1d94", "6320", "BW1000"},
		{"1d94", "6370", "BW100"},
		{"cabc", "0370", "MLU370-S8"},
		{"1e36", "c035", "S60"},
		{"9999", "4001", "曦云C500"},
		{"1ed5", "0323", "MTT S4000"},
		{"1ee0", "0004", "Biren 0004"},
	}
	for _, tc := range cases {
		gpu := GetGPUInfo(tc.vendorId, tc.device, 0, 0)
		if gpu == nil {
			t.Errorf("GetGPUInfo(%q, %q) = nil", tc.vendorId, tc.device)
			continue
		}
		if gpu.Name != tc.name {
			t.Errorf("GetGPUInfo(%q, %q) = %q, want %q", tc.vendorId, tc.device, gpu.Name, tc.name)
		}
	}
	ascend950pr := GetGPUInfo("19e5", "d806", 128, 1)
	if ascend950pr == nil || ascend950pr.Name != "Ascend 950PR" || ascend950pr.MemorySizeGB != 128 || ascend950pr.Fp4Tflops != 1784 {
		t.Errorf("Ascend 950PR 128GB = %+v", ascend950pr)
	}
	ascend950dt := GetGPUInfo("19e5", "d806", 144, 1)
	if ascend950dt == nil || ascend950dt.Name != "Ascend 950DT" || ascend950dt.MemorySizeGB != 144 || ascend950dt.Fp4Tflops != 2007 {
		t.Errorf("Ascend 950DT 144GB = %+v", ascend950dt)
	}
	z100l := GetGPUInfo("1d94", "55b7", 0, 0)
	if z100l == nil || z100l.ComputeBlock != 60 || z100l.MemorySizeGB != 32 {
		t.Errorf("Z100L = %+v, want 60 CU and 32GB", z100l)
	}
	k100eco := GetGPUInfo("1d94", "6211", 0, 0)
	if k100eco == nil || k100eco.ComputeBlock != 120 || k100eco.MemorySizeGB != 64 {
		t.Errorf("K100_LC_E_AI = %+v, want 128 CU and 64GB", k100eco)
	}
	bw200 := GetGPUInfo("1d94", "6310", 0, 0)
	if bw200 == nil || bw200.ComputeBlock != 80 || bw200.MemorySizeGB != 64 {
		t.Errorf("BW200 = %+v, want 80 CU and 64GB", bw200)
	}
	k100 := GetGPUInfo("1d94", "62b7", 0, 0)
	if k100 == nil || k100.ComputeCap != "gfx926" || k100.MemorySizeGB != 64 || k100.Fp16Tflops != 100 || k100.Int8Tops != 200 {
		t.Errorf("K100 = %+v, want gfx926, 64GB, FP16 100, INT8 200", k100)
	}
	bw1000 := GetGPUInfo("1d94", "6320", 0, 0)
	if bw1000 == nil || bw1000.Name != "BW1000" || bw1000.ComputeCap != "gfx936" || bw1000.MemorySizeGB != 64 || bw1000.Fp16Tflops != 480 || bw1000.BandwidthGBs != 1800 || bw1000.TdpW != 800 || bw1000.FormFactor != "OAM" {
		t.Errorf("BW1000 = %+v, want gfx936, 64GB, FP16 480, 1800 GB/s, OAM 800W", bw1000)
	}
	for _, vendor := range []string{"nvidia", "NVIDIA", "ascend", "huawei"} {
		if gpu := GetGPUInfo(vendor, "20b2", 0, 0); gpu != nil {
			t.Errorf("GetGPUInfo(%q) = %s, want nil", vendor, gpu.Name)
		}
	}
	gpu, err := GetGPUInfo2("10de:20b2", 0, 0)
	if err != nil || gpu == nil || gpu.Name != "A100-SXM4-80GB" {
		t.Fatalf("GetGPUInfo2(10de:20b2) = %v, %v", gpu, err)
	}
	gpu, err = GetGPUInfo2("nvidia:20b2", 0, 0)
	if err != nil || gpu != nil {
		t.Fatalf("GetGPUInfo2(nvidia:20b2) = %v, %v", gpu, err)
	}
	gpu, err = GetGPUInfo2("19e5:d500", 0, 0)
	if err != nil || gpu == nil || gpu.Name != "Atlas 300I Duo" {
		t.Fatalf("GetGPUInfo2(19e5:d500) = %v, %v", gpu, err)
	}
	gpu, err = GetGPUInfo2("10de:2d04", 16, 0)
	if err != nil || gpu == nil || gpu.Name != "GeForce RTX 5060 Ti" || gpu.MemorySizeGB != 16 {
		t.Fatalf("GetGPUInfo2(10de:2d04) = %v, %v", gpu, err)
	}
	if _, err := GetGPUInfo2("10de", 0, 0); err == nil {
		t.Fatal("GetGPUInfo2(10de) error = nil, want invalid format")
	}
	gpu = GetGPUInfo("10de", "20b2", 1, 9)
	if gpu == nil || gpu.Name != "A100-SXM4-80GB" {
		t.Fatalf("GetGPUInfo(10de, 20b2, 1, 9) = %v", gpu)
	}
	gpu = GetGPUInfo("10de", "2e12", 128, 0)
	if gpu == nil || gpu.Name != "GB10" || gpu.MemorySizeGB != 128 || gpu.Fp4Tflops != 1000 {
		t.Fatalf("GetGPUInfo(10de, 2e12, 128) = %v", gpu)
	}
}

func TestGetGPUInfoReturnsCopy(t *testing.T) {
	gpu := GetGPUInfo("10de", "20b2", 0, 0)
	gpu.Name = "changed"
	again := GetGPUInfo("10de", "20b2", 0, 0)
	if again.Name != "A100-SXM4-80GB" {
		t.Fatalf("catalog name changed to %q", again.Name)
	}
}

func TestGetGPUInfoSelectsMemoryAndChips(t *testing.T) {
	saved := gpuInfosMap
	gpuInfosMap = make(map[string]map[string][]*SGPUInfo)
	t.Cleanup(func() { gpuInfosMap = saved })

	entry := func(name string, memory uint, chips uint) *SGPUInfo {
		return &SGPUInfo{
			SGPUGenInfo: SGPUGenInfo{
				SGPUVendorInfo: SGPUVendorInfo{Vendor: "TestVendor", VendorId: "ffff"},
			},
			DeviceId:      "aaaa",
			Name:          name,
			MemorySizeGB:  memory,
			ChipsOnDevice: chips,
		}
	}
	indexGPUInfo(entry("small", 48, 1))
	indexGPUInfo(entry("mid-more", 64, 4))
	indexGPUInfo(entry("large", 80, 2))
	indexGPUInfo(entry("mid", 64, 2))
	indexGPUInfo(entry("large-single", 80, 1))
	indexGPUInfo(&SGPUInfo{
		SGPUGenInfo: SGPUGenInfo{
			SGPUVendorInfo: SGPUVendorInfo{VendorId: "ffff"},
		},
		DeviceId:      "bbbb",
		Name:          "only",
		MemorySizeGB:  24,
		ChipsOnDevice: 1,
	})
	sortGPUInfosMap()

	list := gpuInfosMap["ffff"]["aaaa"]
	wantOrder := []string{"large-single", "large", "mid", "mid-more", "small"}
	if len(list) != len(wantOrder) {
		t.Fatalf("sorted list length = %d, want %d", len(list), len(wantOrder))
	}
	for i, name := range wantOrder {
		if list[i].Name != name {
			t.Fatalf("sorted[%d] = %q, want %q", i, list[i].Name, name)
		}
	}

	cases := []struct {
		mem   uint
		chips uint
		want  string
	}{
		{0, 0, "large-single"},
		{0, 2, "large-single"},
		{96, 1, "large-single"},
		{80, 0, "large-single"},
		{80, 2, "large-single"},
		{79, 0, "mid"},
		{64, 0, "mid"},
		{64, 4, "mid"},
		{63, 1, "small"},
		{48, 1, "small"},
		{32, 1, "large-single"},
	}
	for _, tc := range cases {
		gpu := GetGPUInfo("ffff", "aaaa", tc.mem, tc.chips)
		got := ""
		if gpu != nil {
			got = gpu.Name
		}
		if got != tc.want {
			t.Errorf("GetGPUInfo(mem=%d, chips=%d) = %q, want %q", tc.mem, tc.chips, got, tc.want)
		}
	}
	if gpu := GetGPUInfo("ffff", "bbbb", 80, 2); gpu == nil || gpu.Name != "only" {
		t.Fatalf("single record = %v, want only", gpu)
	}
	if gpu := GetGPUInfo("testvendor", "aaaa", 0, 0); gpu != nil {
		t.Fatalf("vendor name lookup = %s, want nil", gpu.Name)
	}
}

func TestDuplicateIdentityPanics(t *testing.T) {
	saved := gpuInfosMap
	gpuInfosMap = make(map[string]map[string][]*SGPUInfo)
	t.Cleanup(func() { gpuInfosMap = saved })

	gpu := &SGPUInfo{
		SGPUGenInfo: SGPUGenInfo{
			SGPUVendorInfo: SGPUVendorInfo{VendorId: "ffff"},
		},
		DeviceId:      "aaaa",
		Name:          "first",
		MemorySizeGB:  80,
		ChipsOnDevice: 1,
	}
	indexGPUInfo(gpu)
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate VendorId+DeviceId+ChipsOnDevice+MemorySizeGB did not panic")
		}
	}()
	indexGPUInfo(gpu)
}
