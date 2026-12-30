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

package compute

import (
	"strings"

	"yunion.io/x/onecloud/pkg/util/gpudb"
)

const (
	DIRECT_PCI_TYPE = "PCI"
	GPU_TYPE        = "GPU"
	USB_TYPE        = "USB"
	NIC_TYPE        = "NIC"     // nic sriov
	NVME_PT_TYPE    = "NVME-PT" // nvme passthrough
	NETINT_TYPE     = "NETINT"
	NPU_TYPE        = "NPU"
	BINDER_TYPE     = "BINDER"
)

var VALID_TYPES = []string{DIRECT_PCI_TYPE, GPU_TYPE, USB_TYPE, NIC_TYPE, NVME_PT_TYPE, NETINT_TYPE, NPU_TYPE, BINDER_TYPE}

const (
	DEVICE_SHARING_MODE_EXCLUSIVE = "EXCLUSIVE"
	DEVICE_SHARING_MODE_SRIOV     = "SRIOV"
	DEVICE_SHARING_MODE_MPS       = "MPS"
	DEVICE_SHARING_MODE_HAMI      = "HAMI"
	DEVICE_SHARING_MODE_UNLIMITED = "UNLIMITED"
	DEVICE_SHARING_MODE_MDEV      = "MDEV"
)

var VIRTUAL_SHARING_MODES = []string{DEVICE_SHARING_MODE_HAMI, DEVICE_SHARING_MODE_UNLIMITED, DEVICE_SHARING_MODE_MPS}
var VAILD_SHARING_MODES = []string{DEVICE_SHARING_MODE_EXCLUSIVE, DEVICE_SHARING_MODE_SRIOV, DEVICE_SHARING_MODE_MDEV, DEVICE_SHARING_MODE_HAMI, DEVICE_SHARING_MODE_UNLIMITED, DEVICE_SHARING_MODE_MPS}

const (
	GPU_HPC = "HPC"
	GPU_VGA = "VGA"
)

const (
	NVIDIA_VENDOR_ID     = "10de"
	AMD_VENDOR_ID        = "1002"
	VASTAITECH_VENDOR_ID = "1ec6"
	HYGON_VENDOR_ID      = "1d94"
	ASCEND_VENDOR_ID     = "19e5"
	ILUVATAR_VENDOR_ID   = "1e3e"
	THEAD_VENDOR_ID      = "1ded"
	KUNLUNXIN_VENDOR_ID  = "1d22"
	MTHREADS_VENDOR_ID   = "1ed5"
)

const (
	// Catalog names. Same spelling as gpudb vendor identity and ID_VENDOR_MAP.
	GPU_VENDOR_NVIDIA    = gpudb.VendorNVIDIA
	GPU_VENDOR_HYGON     = gpudb.VendorHYGON
	GPU_VENDOR_ASCEND    = gpudb.VendorAscend
	GPU_VENDOR_ILUVATAR  = gpudb.VendorIluvatar
	GPU_VENDOR_THEAD     = gpudb.VendorTHead
	GPU_VENDOR_KUNLUNXIN = gpudb.VendorKunlunxin
	GPU_VENDOR_MTHREADS  = gpudb.VendorMthreads
	// GPU_VENDOR_HUAWEI is accepted when matching a card to the Ascend runtime row.
	// gpudb stores the catalog name as ASCEND.
	GPU_VENDOR_HUAWEI = "HUAWEI"
	// GPU_VENDOR_AMD is the PCI vendor name used when a card has no gpudb catalog entry.
	GPU_VENDOR_AMD = "AMD"

	// host_gpu_runtimes.vendor. One row per vendor on a host.
	GPU_RUNTIME_VENDOR_NVIDIA    = "nvidia"
	GPU_RUNTIME_VENDOR_ASCEND    = "ascend"
	GPU_RUNTIME_VENDOR_HYGON     = "hygon"
	GPU_RUNTIME_VENDOR_KUNLUNXIN = "kunlunxin"
	GPU_RUNTIME_VENDOR_ILUVATAR  = "iluvatar"
	GPU_RUNTIME_VENDOR_MTHREADS  = "mthreads"
	GPU_RUNTIME_VENDOR_THEAD     = "thead"
	GPU_RUNTIME_VENDOR_AMD       = "amd"

	// host_gpu_runtimes.runtime_name.
	GPU_RUNTIME_CUDA = "cuda"
	GPU_RUNTIME_CANN = "cann"
	GPU_RUNTIME_DTK  = "dtk"
	GPU_RUNTIME_ROCM = "rocm"
	GPU_RUNTIME_XRE  = "xre"
	GPU_RUNTIME_HGGC = "hggc"
	GPU_RUNTIME_MUSA = "musa"
)

// GPURuntimeVendor maps a card to the host_gpu_runtimes vendor key.
// vendorId may be "10de" or "10de:20b2". An unknown card returns "".
func GPURuntimeVendor(vendorId, vendorName string) string {
	vendorId = strings.ToLower(strings.TrimSpace(vendorId))
	if i := strings.IndexByte(vendorId, ':'); i >= 0 {
		vendorId = vendorId[:i]
	}
	switch vendorId {
	case NVIDIA_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_NVIDIA
	case ASCEND_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_ASCEND
	case HYGON_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_HYGON
	case KUNLUNXIN_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_KUNLUNXIN
	case ILUVATAR_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_ILUVATAR
	case MTHREADS_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_MTHREADS
	case THEAD_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_THEAD
	case AMD_VENDOR_ID:
		return GPU_RUNTIME_VENDOR_AMD
	}
	switch strings.ToUpper(strings.TrimSpace(vendorName)) {
	case GPU_VENDOR_NVIDIA:
		return GPU_RUNTIME_VENDOR_NVIDIA
	case GPU_VENDOR_ASCEND, GPU_VENDOR_HUAWEI:
		return GPU_RUNTIME_VENDOR_ASCEND
	case GPU_VENDOR_HYGON:
		return GPU_RUNTIME_VENDOR_HYGON
	case GPU_VENDOR_KUNLUNXIN:
		return GPU_RUNTIME_VENDOR_KUNLUNXIN
	case GPU_VENDOR_ILUVATAR:
		return GPU_RUNTIME_VENDOR_ILUVATAR
	case GPU_VENDOR_MTHREADS:
		return GPU_RUNTIME_VENDOR_MTHREADS
	case GPU_VENDOR_THEAD:
		return GPU_RUNTIME_VENDOR_THEAD
	case GPU_VENDOR_AMD:
		return GPU_RUNTIME_VENDOR_AMD
	}
	return ""
}

// IsAcceleratorDevType reports whether a passthrough device is a GPU or NPU.
func IsAcceleratorDevType(devType string) bool {
	switch devType {
	case GPU_TYPE, NPU_TYPE, GPU_HPC_TYPE, GPU_VGA_TYPE, SRIOV_VGPU_TYPE, LEGACY_VGPU_TYPE:
		return true
	default:
		return false
	}
}

var HeterogeneousVendors = []string{
	VASTAITECH_VENDOR_ID, HYGON_VENDOR_ID, ASCEND_VENDOR_ID, ILUVATAR_VENDOR_ID, THEAD_VENDOR_ID, KUNLUNXIN_VENDOR_ID, MTHREADS_VENDOR_ID,
}

// ID_VENDOR_MAP 由 gpudb 的 VendorId 映射到大写厂商名。
// VENDOR_ID_MAP 是反向映射。同一厂商名只保留一个 VendorId。
var ID_VENDOR_MAP = map[string]string{}
var VENDOR_ID_MAP = map[string]string{}

const (
	ISOLATED_DEVICE_MODEL_METADATA_BANDWIDTH = "bandwidth"
	ISOLATED_DEVICE_MODEL_METADATA_MEMORY_MB = "memory_mb"
	ISOLATED_DEVICE_MODEL_METADATA_TFLOPS    = "tflops"
)

////////////// deprecated

const (
	GPU_HPC_TYPE     = "GPU-HPC"     // # for compute
	GPU_VGA_TYPE     = "GPU-VGA"     // # for display
	SRIOV_VGPU_TYPE  = "SRIOV-VGPU"  //done
	LEGACY_VGPU_TYPE = "LEGACY-VGPU" //done
)

var VALID_GPU_TYPES = []string{GPU_HPC_TYPE, GPU_VGA_TYPE}                                                 //done
var VALID_ATTACH_TYPES = []string{GPU_HPC_TYPE, GPU_VGA_TYPE, USB_TYPE, SRIOV_VGPU_TYPE, LEGACY_VGPU_TYPE} //done

var GPU_TYPES = []string{
	GPU_HPC_TYPE, GPU_VGA_TYPE, SRIOV_VGPU_TYPE, LEGACY_VGPU_TYPE,
	CONTAINER_DEV_CPH_AMD_GPU, CONTAINER_DEV_NVIDIA_GPU, CONTAINER_DEV_NVIDIA_MPS, CONTAINER_DEV_NVIDIA_GPU_SHARE,
	CONTAINER_DEV_NVIDIA_HAMI, CONTAINER_DEV_VASTAITECH_GPU,
	CONTAINER_DEV_HYGON_DCU, CONTAINER_DEV_HYGON_DCU_HAMI,
	CONTAINER_DEV_ILUVATAR_GPU,
	CONTAINER_DEV_THEAD_PPU,
	CONTAINER_DEV_THEAD_PPU_HAMI,
	CONTAINER_DEV_KUNLUNXIN_XPU,
	CONTAINER_DEV_MTHREADS_GPU,
	CONTAINER_DEV_MTHREADS_GPU_HAMI,
}

var NETINT_TYPES = []string{
	CONTAINER_DEV_NETINT_CA_QUADRA, CONTAINER_DEV_NETINT_CA_ASIC,
}

var VALID_CONTAINER_DEVICE_TYPES = []string{
	CONTAINER_DEV_CPH_AMD_GPU, CONTAINER_DEV_CPH_AOSP_BINDER, CONTAINER_DEV_NETINT_CA_QUADRA,
	CONTAINER_DEV_NETINT_CA_ASIC, CONTAINER_DEV_NVIDIA_GPU, CONTAINER_DEV_NVIDIA_MPS, CONTAINER_DEV_NVIDIA_GPU_SHARE, CONTAINER_DEV_NVIDIA_HAMI,
	CONTAINER_DEV_ASCEND_NPU, CONTAINER_DEV_VASTAITECH_GPU,
	CONTAINER_DEV_HYGON_DCU, CONTAINER_DEV_HYGON_DCU_HAMI,
	CONTAINER_DEV_ILUVATAR_GPU,
	CONTAINER_DEV_THEAD_PPU,
	CONTAINER_DEV_THEAD_PPU_HAMI,
	CONTAINER_DEV_KUNLUNXIN_XPU,
	CONTAINER_DEV_MTHREADS_GPU,
	CONTAINER_DEV_MTHREADS_GPU_HAMI,
}

var VALID_PASSTHROUGH_TYPES = []string{
	DIRECT_PCI_TYPE, USB_TYPE, NIC_TYPE, GPU_HPC_TYPE,
	GPU_VGA_TYPE, NVME_PT_TYPE, SRIOV_VGPU_TYPE, LEGACY_VGPU_TYPE,
}

var VITRUAL_DEVICE_TYPES = []string{
	LEGACY_VGPU_TYPE,
	CONTAINER_DEV_CPH_AMD_GPU,
	CONTAINER_DEV_CPH_AOSP_BINDER,
	CONTAINER_DEV_NETINT_CA_QUADRA,
	CONTAINER_DEV_NETINT_CA_ASIC,
	CONTAINER_DEV_NVIDIA_MPS,
	CONTAINER_DEV_NVIDIA_HAMI,
	CONTAINER_DEV_ASCEND_NPU,
	CONTAINER_DEV_NVIDIA_GPU_SHARE,
	CONTAINER_DEV_VASTAITECH_GPU,
	CONTAINER_DEV_HYGON_DCU,
	CONTAINER_DEV_HYGON_DCU_HAMI,
	CONTAINER_DEV_ILUVATAR_GPU,
	CONTAINER_DEV_THEAD_PPU,
	CONTAINER_DEV_THEAD_PPU_HAMI,
	CONTAINER_DEV_KUNLUNXIN_XPU,
	CONTAINER_DEV_MTHREADS_GPU,
	CONTAINER_DEV_MTHREADS_GPU_HAMI,
}

func init() {
	for _, gpu := range gpudb.GPUInfos {
		vendorId := strings.ToLower(strings.TrimSpace(gpu.VendorId))
		vendor := strings.ToUpper(strings.TrimSpace(gpu.Vendor))
		if vendorId == "" || vendor == "" {
			continue
		}
		if name, ok := ID_VENDOR_MAP[vendorId]; ok && name != vendor {
			panic("gpudb vendor id " + vendorId + " maps to both " + name + " and " + vendor)
		}
		if id, ok := VENDOR_ID_MAP[vendor]; ok && id != vendorId {
			panic("gpudb vendor " + vendor + " maps to both " + id + " and " + vendorId)
		}
		ID_VENDOR_MAP[vendorId] = vendor
		VENDOR_ID_MAP[vendor] = vendorId
	}
	VALID_PASSTHROUGH_TYPES = append(VALID_PASSTHROUGH_TYPES, VALID_CONTAINER_DEVICE_TYPES...)
	VALID_ATTACH_TYPES = append(VALID_ATTACH_TYPES, VALID_CONTAINER_DEVICE_TYPES...)
}
