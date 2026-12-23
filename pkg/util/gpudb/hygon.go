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

// Device IDs follow HYGON-AI/hcu-dcgm type2name.
// CU and memory are filled from that repo where it gives a value, and from public card specs otherwise.
// Z100 is in those maps but has no PCI ID there; 54b7 is the ID paired with Z100L 55b7 and K100 62b7.
// 6320 is BW1000.
// Series bases follow the public ISA targets: Z100 gfx906, K100 gfx926, K100_AI gfx928, BW100/BW1000 gfx936.
// Cards whose ISA is unpublished, or published as a different target, keep Arch DCU only.

var hygonVendorInfo = SGPUVendorInfo{
	Vendor:           VendorHYGON,
	VendorId:         "1d94",
	Country:          "CN",
	ManageTool:       "hy-smi",
	ComputeBlockName: "CU",
}

var (
	hygonDCU = SGPUGenInfo{
		SGPUVendorInfo: hygonVendorInfo,
		Arch:           "DCU",
	}
	hygonZ = SGPUGenInfo{
		SGPUVendorInfo:      hygonVendorInfo,
		Arch:                "DCU",
		ComputeCap:          "gfx906",
		MatrixPeakPrecision: "fp16",
	}
	hygonK100 = SGPUGenInfo{
		SGPUVendorInfo:      hygonVendorInfo,
		Arch:                "DCU",
		ComputeCap:          "gfx926",
		MatrixPeakPrecision: "fp16",
	}
	hygonK100AI = SGPUGenInfo{
		SGPUVendorInfo:      hygonVendorInfo,
		Arch:                "DCU",
		ComputeCap:          "gfx928",
		MatrixPeakPrecision: "int8",
	}
	hygonBW = SGPUGenInfo{
		SGPUVendorInfo:      hygonVendorInfo,
		Arch:                "DCU",
		ComputeCap:          "gfx936",
		MatrixPeakPrecision: "fp16",
	}
)

var hygonGPUInfos = []SGPUInfo{
	{
		SGPUGenInfo: hygonZ,
		DeviceId:    "54b7",
		Name:        "Z100", Chip: "ZIFANG",
		ChipsOnDevice: 1,
		ComputeBlock:  60,
		MemorySizeGB:  32, MemoryType: "HBM2",
		Fp64Tflops: 10.8,
	},
	{
		SGPUGenInfo: hygonZ,
		DeviceId:    "55b7",
		Name:        "Z100L", Chip: "ZIFANG",
		ChipsOnDevice: 1,
		ComputeBlock:  60,
		MemorySizeGB:  32, MemoryType: "HBM2",
		BandwidthGBs: 1024,
		Fp64Tflops:   10.1,
		FormFactor:   "PCIe", PcieGen: "4.0", PcieLanes: 16,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "55c7",
		Name:        "Z200SM_71", Chip: "ZIFANG",
		ChipsOnDevice: 1,
		TdpW:          450,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "55d7",
		Name:          "Z200SM_71_S",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61a7",
		Name:          "K500SM_B",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61b7",
		Name:          "K500SM",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61c7",
		Name:          "K500SM_B",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61d7",
		Name:          "K500SM",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61e7",
		Name:          "K500SM",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "61f7",
		Name:          "HG Design HCU K500",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonK100AI,
		DeviceId:    "6210",
		Name:        "K100_AI", Chip: "KONGMING",
		ChipsOnDevice: 1,
		ComputeBlock:  120,
		MemorySizeGB:  64, MemoryType: "GDDR6", MemoryBusBit: 512,
		BandwidthGBs: 896,
		Fp32Tflops:   24.5, PeakVectorTflops: 24.5,
		Tf32Tflops: 98,
		Fp16Tflops: 196, Bf16Tflops: 196,
		Int8Tops: 392, PeakMatrixTops: 392,
		TdpW: 400, FormFactor: "PCIe", PcieGen: "4.0", PcieLanes: 16,
	},
	{
		SGPUGenInfo: hygonK100AI,
		DeviceId:    "6211",
		Name:        "K100_AI", Chip: "KONGMING",
		ChipsOnDevice: 1,
		ComputeBlock:  120,
		MemorySizeGB:  64, MemoryType: "GDDR6", MemoryBusBit: 512,
		BandwidthGBs: 896,
		Fp32Tflops:   24.5, PeakVectorTflops: 24.5,
		Tf32Tflops: 98,
		Fp16Tflops: 196, Bf16Tflops: 196,
		Int8Tops: 392, PeakMatrixTops: 392,
		TdpW: 400, FormFactor: "PCIe", PcieGen: "4.0", PcieLanes: 16,
	},
	{
		SGPUGenInfo: hygonK100AI,
		DeviceId:    "6212",
		Name:        "K100_LC_AI", Chip: "KONGMING",
		ChipsOnDevice: 1,
		ComputeBlock:  120,
		MemorySizeGB:  64,
	},
	{
		SGPUGenInfo: hygonK100AI,
		DeviceId:    "6213",
		Name:        "K100_AI_i", Chip: "KONGMING",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonDCU,
		DeviceId:      "6214",
		Name:          "HG Design HCU K500",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo:   hygonK100AI,
		DeviceId:      "62a0",
		Name:          "K500SM_AI",
		ChipsOnDevice: 1,
		MemorySizeGB:  64,
	},
	{
		SGPUGenInfo:   hygonK100AI,
		DeviceId:      "62b0",
		Name:          "K500SM_AI",
		ChipsOnDevice: 1,
		MemorySizeGB:  64,
	},
	{
		SGPUGenInfo: hygonK100,
		DeviceId:    "62b7",
		Name:        "K100", Chip: "KONGMING",
		ChipsOnDevice: 1,
		ComputeBlock:  120,
		MemorySizeGB:  64, MemoryType: "HBM2e",
		BandwidthGBs: 896,
		Fp32Tflops:   24.5, PeakVectorTflops: 24.5,
		Fp64Tflops: 24.5,
		Fp16Tflops: 100, Bf16Tflops: 100,
		Int8Tops: 200, PeakMatrixTops: 100,
		TdpW: 300, FormFactor: "PCIe", PcieGen: "4.0", PcieLanes: 16,
	},
	{
		SGPUGenInfo: hygonK100,
		DeviceId:    "62c7",
		Name:        "K100-LC", Chip: "KONGMING",
		ChipsOnDevice: 1,
		ComputeBlock:  120,
		MemorySizeGB:  64,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6310",
		Name:        "BW200", Chip: "BW",
		ChipsOnDevice: 1,
		ComputeBlock:  80,
		MemorySizeGB:  64,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6311",
		Name:        "BW200_LC", Chip: "BW",
		ChipsOnDevice: 1,
		ComputeBlock:  80,
	},
	{
		SGPUGenInfo: hygonBW,
		DeviceId:    "6320",
		Name:        "BW1000", Chip: "BW",
		ChipsOnDevice: 1,
		ComputeBlock:  80,
		MemorySizeGB:  64, MemoryType: "HBM2e",
		BandwidthGBs: 1800,
		Fp32Tflops:   60, PeakVectorTflops: 60,
		Fp64Tflops: 60,
		Tf32Tflops: 240,
		Fp16Tflops: 480, Bf16Tflops: 480,
		Int8Tops: 960, PeakMatrixTops: 480,
		TdpW: 800, FormFactor: "OAM", PcieGen: "5.0", PcieLanes: 16,
		Interconnect: "HSL", InterconnectBandwidthGBs: 448,
	},
	{
		SGPUGenInfo: hygonBW,
		DeviceId:    "6321",
		Name:        "BW100_LC", Chip: "BW",
		ChipsOnDevice: 1,
		ComputeBlock:  80,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "632a",
		Name:        "BW151", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6330",
		Name:        "BW500SM", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6360",
		Name:        "BW10", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "636a",
		Name:        "BW11", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonBW,
		DeviceId:    "6370",
		Name:        "BW100", Chip: "BW",
		ChipsOnDevice: 1,
		ComputeBlock:  80,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "637a",
		Name:        "BW101", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6423",
		Name:        "BW1500B", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6430",
		Name:        "BW1100", Chip: "BW",
		ChipsOnDevice: 1,
		MemorySizeGB:  144,
		BandwidthGBs:  2400,
		Fp16Tflops:    354, Bf16Tflops: 354,
		Fp8Tflops: 708,
	},
	{
		SGPUGenInfo: hygonBW,
		DeviceId:    "6431",
		Name:        "BW1000_LC", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6436",
		Name:        "BW3000B", Chip: "BW",
		ChipsOnDevice: 1,
	},
	{
		SGPUGenInfo: hygonDCU,
		DeviceId:    "6437",
		Name:        "BW3000B_LC", Chip: "BW",
		ChipsOnDevice: 1,
	},
}
