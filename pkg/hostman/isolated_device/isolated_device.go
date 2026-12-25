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
	"fmt"
	"regexp"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/tristate"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/guestman/desc"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
	"yunion.io/x/onecloud/pkg/util/gpudb"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

const (
	RESOURCE = "isolated_devices"
)

type CloudDeviceInfo struct {
	Id                  string                             `json:"id"`
	GuestId             string                             `json:"guest_id"`
	HostId              string                             `json:"host_id"`
	DevType             string                             `json:"dev_type"`
	VendorDeviceId      string                             `json:"vendor_device_id"`
	Addr                string                             `json:"addr"`
	DetectedOnHost      bool                               `json:"detected_on_host"`
	MdevId              string                             `json:"mdev_id"`
	Model               string                             `json:"model"`
	WireId              string                             `json:"wire_id"`
	OvsOffloadInterface string                             `json:"ovs_offload_interface"`
	IsInfinibandNic     bool                               `json:"is_infiniband_nic"`
	NvmeSizeMB          int                                `json:"nvme_size_mb"`
	MemorySize          int                                `json:"memory_size"`
	ChipsOnDevice       uint                               `json:"chips_on_device"`
	DevicePath          string                             `json:"device_path"`
	CardPath            string                             `json:"card_path"`
	RenderPath          string                             `json:"render_path"`
	Index               int                                `json:"index"`
	DeviceMinor         int                                `json:"device_minor"`
	MpsMemoryLimit      int                                `json:"mps_memory_limit"`
	MpsMemoryTotal      int                                `json:"mps_memory_total"`
	MpsThreadPercentage int                                `json:"mps_thread_percentage"`
	NumaNode            int                                `json:"numa_node"`
	ForeignOccupied     bool                               `json:"foreign_occupied"`
	ForeignProcesses    []api.IsolatedDeviceForeignProcess `json:"foreign_processes"`
	PcieInfo            *api.IsolatedDevicePCIEInfo        `json:"pcie_info"`
	VirtualNum          int                                `json:"virtual_num"`
	HotPluggable        bool                               `json:"hot_pluggable"`
	SharingMode         string                             `json:"sharing_mode"`

	// The frame rate limiter (FRL) configuration in frames per second
	FRL string `json:"frl"`
	// The frame buffer size in Mbytes
	Framebuffer string `json:"framebuffer"`
	// The maximum resolution per display head, eg: 5120x2880
	MaxResolution string `json:"max_resolution"`
	// The maximum number of virtual display heads that the vGPU type supports
	// In computer graphics and display technology, the term "head" is commonly used to
	// describe the physical interface of a display device or display output.
	// It refers to a connection point on the monitor, such as HDMI, DisplayPort, or VGA interface.
	NumHeads string `json:"num_heads"`
	// The maximum number of vGPU instances per physical GPU
	MaxInstance string `json:"max_instance"`
}

type IHost interface {
	GetHostId() string
	GetSession() *mcclient.ClientSession
	IsContainerHost() bool

	AppendHostError(content string)
	AppendError(content, objType, id, name string)

	GetContainerDeviceConfigurationFilePath() string
}

type HotPlugOption struct {
	Device  string
	Options map[string]interface{}
}

type HotUnplugOption struct {
	Id string
}

type IDevice interface {
	String() string
	GetCloudId() string
	GetHostId() string
	SetHostId(hId string)
	GetGuestId() string
	GetWireId() string
	IsInfinibandNic() bool
	GetOvsOffloadInterfaceName() string
	GetVendorDeviceId() string
	GetAddr() string
	GetDeviceType() string
	GetSharingMode() string
	GetModelName() string
	SetModelName(modelName string)
	CustomProbe(idx int) error
	SetDeviceInfo(info CloudDeviceInfo)
	DetectByAddr() error
	GetVirtualNum() int
	GetContainerDeviceManager() IContainerDeviceManager
	HotPluggable() bool

	GetPassthroughOptions() map[string]string
	GetPassthroughCmd(index int) string
	GetIOMMUGroupDeviceCmd() string
	GetIOMMUGroupRestAddrs() []string
	GetVGACmd() string
	GetCPUCmd() string
	GetQemuId() string
	GetNumaNode() (int, error)

	// sriov nic
	GetPfName() string
	GetVirtfn() int

	// NVMe disk
	GetNVMESizeMB() int

	// On-device memory in MiB (e.g. NVIDIA GPU VRAM via `nvidia-smi memory.total`).
	// 0 means unknown / not applicable. Used downstream by the LLM scheduler to
	// check whether a candidate host has enough VRAM for the model claim.
	GetMemorySize() int

	// GetChipsOnDevice 是一块卡上的 GPU 芯片数。单芯片为 1。
	GetChipsOnDevice() uint

	// legacy nvidia vgpu
	GetMdevId() string
	GetNVIDIAVgpuProfile() map[string]string

	GetHotPlugOptions(isolatedDev *desc.SGuestIsolatedDevice, guestDesc *desc.SGuestDesc) ([]*HotPlugOption, error)
	GetHotUnplugOptions(isolatedDev *desc.SGuestIsolatedDevice) ([]*HotUnplugOption, error)

	// Get extra PCIE information
	GetPCIEInfo() *api.IsolatedDevicePCIEInfo
	GetDevicePath() string
	GetCardPath() string
	GetRenderPath() string
	GetIndex() int
	GetDeviceMinor() int

	// mps infos
	GetNvidiaMpsMemoryLimit() int
	GetNvidiaMpsMemoryTotal() int
	GetNvidiaMpsThreadPercentage() int
}

type IsolatedDeviceManager interface {
	GetDevices() []IDevice
	GetDeviceByIdent(vendorDevId, addr, mdevId string) IDevice
	GetDeviceByAddr(addr string) IDevice
	GetDeviceByCloudId(cloudId string) IDevice
	ProbePCIDevices(opts *SIsolatedDeviceProbeOptions)
	// GPURuntimeScannedVendors is the runtime vendors this probe was allowed to
	// see and finished asking. Empty means do not reconcile host runtime rows.
	GPURuntimeScannedVendors() []string
	// PresentGPURuntimeVendors is the scanned vendors that still have a card.
	PresentGPURuntimeVendors(scanned []string) []string
	StartDetachTask()
	BatchCustomProbe()
	AppendDetachedDevice(dev *CloudDeviceInfo)
	//GetQemuParams(devAddrs []string) *QemuParams
	CheckDevIsNeedUpdate(dev IDevice, devInfo *CloudDeviceInfo) bool
	// RefreshForeignOccupancy re-reads external GPU processes. push reports
	// cards whose conclusion changed. A full PCI sync passes push=false and
	// sends the stamped fields with the device update.
	RefreshForeignOccupancy(session *mcclient.ClientSession, push bool)
}

type isolatedDeviceManager struct {
	host              IHost
	devices           []IDevice
	DetachedDevices   []*CloudDeviceInfo
	gpuRuntimeScanned []string
}

func NewManager(host IHost) IsolatedDeviceManager {
	man := &isolatedDeviceManager{
		host:            host,
		devices:         make([]IDevice, 0),
		DetachedDevices: make([]*CloudDeviceInfo, 0),
	}
	// Do probe later - Qiu Jian
	return man
}

func (man *isolatedDeviceManager) GetDevices() []IDevice {
	return man.devices
}

func (man *isolatedDeviceManager) GPURuntimeScannedVendors() []string {
	if man == nil {
		return nil
	}
	return man.gpuRuntimeScanned
}

func (man *isolatedDeviceManager) PresentGPURuntimeVendors(scanned []string) []string {
	if man == nil {
		return []string{}
	}
	allow := map[string]struct{}{}
	for _, vendor := range scanned {
		if vendor != "" {
			allow[vendor] = struct{}{}
		}
	}
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, dev := range man.devices {
		if dev == nil || !api.IsAcceleratorDevType(dev.GetDeviceType()) {
			continue
		}
		vendor := api.GPURuntimeVendor(dev.GetVendorDeviceId(), "")
		if _, ok := allow[vendor]; !ok || vendor == "" {
			continue
		}
		if _, ok := seen[vendor]; ok {
			continue
		}
		seen[vendor] = struct{}{}
		out = append(out, vendor)
	}
	return out
}

func (man *isolatedDeviceManager) getContainerDeviceConfiguration() (*ContainerDeviceConfiguration, error) {
	fp := man.host.GetContainerDeviceConfigurationFilePath()
	if fp == "" {
		return nil, nil
	}
	content, err := procutils.NewRemoteCommandAsFarAsPossible("cat", fp).Output()
	if err != nil {
		return nil, errors.Wrapf(err, "Read container device configuration file %s", fp)
	}
	obj, err := jsonutils.ParseYAML(string(content))
	if err != nil {
		return nil, errors.Wrapf(err, "parse YAML content: %s", content)
	}
	cfg := new(ContainerDeviceConfiguration)
	if err := obj.Unmarshal(cfg); err != nil {
		return nil, errors.Wrapf(err, "unmarshal object to ContainerDeviceConfiguration")
	}
	return cfg, nil
}

func (man *isolatedDeviceManager) probeContainerDevices() {
	cfg, err := man.getContainerDeviceConfiguration()
	panicFatal := func(err error) {
		panic(err.Error())
	}
	if err != nil {
		panicFatal(errors.Wrap(err, "get container device configuration"))
	}
	if cfg == nil {
		return
	}
	for _, dev := range cfg.Devices {
		devMan, err := GetContainerDeviceManager(dev.Type)
		if err != nil {
			panicFatal(errors.Wrapf(err, "GetContainerDeviceManager by type %q", dev.Type))
		}
		iDevs, err := devMan.NewDevices(dev)
		if err != nil {
			panicFatal(errors.Wrapf(err, "NewDevices %#v", dev))
		}
		man.devices = append(man.devices, iDevs...)
	}
}

func (man *isolatedDeviceManager) probeContainerNvidiaGPUs(enableCudaHAMI, enableCudaMps bool) bool {
	devType := ContainerDeviceTypeNvidiaGpu
	if enableCudaMps {
		devType = ContainerDeviceTypeNvidiaMps
	} else if enableCudaHAMI {
		devType = ContainerDeviceTypeNvidiaHAMI
	}

	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("no container device manager %s found", devType)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container nvidia gpu devices: %v", err)
		return false
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container nvidia GPU device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContanerAmdGpus() bool {
	devType := ContainerDeviceTypeAmdGpu

	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("no container device manager %s found", devType)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container amd gpu devices: %v", err)
		return false
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container amd gpu device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContainerAscendNPUs(enable, enableHami bool) bool {
	devType := ContainerDeviceTypeAscendNpu
	if enableHami {
		devType = ContainerDeviceTypeAscendNpuHami
	} else if !enable {
		return false
	}

	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("no container device manager %s found", devType)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container Ascend npu devices: %v", err)
		return false
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container Ascend npu device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContainerHygonDCUs(enable, enableHami bool) bool {
	log.Infof("==== hygon dcu probe start: enable=%v enableHami=%v", enable, enableHami)
	devType := ContainerDeviceTypeHygonDcu
	if enableHami {
		devType = ContainerDeviceTypeHygonDcuHami
	} else if !enable {
		log.Infof("==== hygon dcu probe skipped: enable_container_hygon_dcu=false and enable_container_hygon_dcu_hami=false")
		return false
	}
	log.Infof("==== hygon dcu probe using manager type: %s", devType)

	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("==== hygon dcu probe failed: no container device manager %s found: %v", devType, err)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("==== hygon dcu probe failed: ProbeDevices error: %v", err)
		return false
	}
	if len(devs) == 0 {
		log.Infof("==== hygon dcu probe finished: no devices found")
		return true
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("==== hygon dcu probe add device: idx=%d dev=%#v", idx, dev)
	}
	log.Infof("==== hygon dcu probe finished: total %d devices", len(devs))
	return true
}

func (man *isolatedDeviceManager) probeContainerIluvatarGPUs(enable bool) bool {
	if !enable {
		log.Infof("iluvatar gpu probe skipped: enable_container_iluvatar_gpu=false")
		return false
	}
	devman, err := GetContainerDeviceManager(ContainerDeviceTypeIluvatarGpu)
	if err != nil {
		log.Errorf("no container device manager %s found: %v", ContainerDeviceTypeIluvatarGpu, err)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container iluvatar gpu devices: %v", err)
		return false
	}
	if len(devs) == 0 {
		log.Infof("iluvatar gpu probe finished: no devices found")
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container iluvatar GPU device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContainerTHeadPPUs(enable, enableHami bool) bool {
	devType := ContainerDeviceTypeTHeadPpu
	if enableHami {
		devType = ContainerDeviceTypeTHeadPpuHami
	} else if !enable {
		log.Infof("t-head ppu probe skipped: enable_container_t_head_ppu=false and enable_container_t_head_ppu_hami=false")
		return false
	}
	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("no container device manager %s found: %v", devType, err)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container t-head ppu devices: %v", err)
		return false
	}
	if len(devs) == 0 {
		log.Infof("t-head ppu probe finished: no devices found")
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container t-head PPU device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContainerKunlunxinXPUs(enable bool) bool {
	if !enable {
		log.Infof("kunlunxin xpu probe skipped: enable_container_kunlunxin_xpu=false")
		return false
	}
	devman, err := GetContainerDeviceManager(ContainerDeviceTypeKunlunxinXpu)
	if err != nil {
		log.Errorf("no container device manager %s found: %v", ContainerDeviceTypeKunlunxinXpu, err)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container kunlunxin xpu devices: %v", err)
		return false
	}
	if len(devs) == 0 {
		log.Infof("kunlunxin xpu probe finished: no devices found")
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container kunlunxin XPU device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeContainerMthreadsGPUs(enable, enableHami bool) bool {
	devType := ContainerDeviceTypeMthreadsGpu
	if enableHami {
		devType = ContainerDeviceTypeMthreadsGpuHami
	} else if !enable {
		log.Infof("mthreads gpu probe skipped: enable_container_mthreads_gpu=false and enable_container_mthreads_gpu_hami=false")
		return false
	}
	devman, err := GetContainerDeviceManager(devType)
	if err != nil {
		log.Errorf("no container device manager %s found: %v", devType, err)
		return false
	}
	devs, err := devman.ProbeDevices()
	if err != nil {
		log.Warningf("Probe container mthreads gpu devices: %v", err)
		return false
	}
	if len(devs) == 0 {
		log.Infof("mthreads gpu probe finished: no devices found")
	}
	for idx, dev := range devs {
		man.devices = append(man.devices, dev)
		log.Infof("Add Container mthreads GPU device: %d => %#v", idx, dev)
	}
	return true
}

func (man *isolatedDeviceManager) probeGPUS(skipGPUs bool, amdVgpuPFs, nvidiaVgpuPFs []string, enableWhitelist bool, whitelistModels []IsolatedDeviceModel) bool {
	if skipGPUs {
		return false
	}
	filteredAddrs := []string{}
	filteredAddrs = append(filteredAddrs, amdVgpuPFs...)
	filteredAddrs = append(filteredAddrs, nvidiaVgpuPFs...)
	for i := 0; i < len(man.devices); i++ {
		filteredAddrs = append(filteredAddrs, man.devices[i].GetAddr())
	}

	gpus, err, warns := getPassthroughGPUs(filteredAddrs, enableWhitelist, whitelistModels)
	if err != nil {
		// ignore getPassthroughGPUS error on old machines without VGA devices
		log.Errorf("getPassthroughGPUS error: %v", err)
		man.host.AppendError(fmt.Sprintf("get passhtrough gpus %s", err.Error()), "isolated_devices", "", " ")
		return false
	}
	if len(warns) > 0 {
		for i := 0; i < len(warns); i++ {
			man.host.AppendError(warns[i].Error(), "isolated_devices", "", " ")
		}
	}
	for idx, gpu := range gpus {
		man.devices = append(man.devices, NewGPUHPCDevice(gpu, api.DEVICE_SHARING_MODE_EXCLUSIVE))
		log.Infof("Add GPU device: %d => %#v", idx, gpu)
	}
	return true
}

func (man *isolatedDeviceManager) probeCustomPCIDevs(skipCustomDevs bool, devModels []IsolatedDeviceModel, filterClassCodes []string) {
	if skipCustomDevs {
		return
	}
	for _, devModel := range devModels {
		devs, err := getPassthroughPCIDevs(devModel, filterClassCodes)
		if err != nil {
			log.Errorf("getPassthroughPCIDevs %v: %s", devModel, err)
			man.host.AppendError(fmt.Sprintf("get custom passthrough pci devices %s", err.Error()), "isolated_devices", "", "")
			continue
		}
		for i, dev := range devs {
			man.devices = append(man.devices, dev)
			log.Infof("Add general pci device: %d => %#v", i, dev)
		}
	}
}

func (man *isolatedDeviceManager) probeUSBs(skipUSBs bool) {
	if skipUSBs {
		return
	}

	usbs, err := getPassthroughUSBs()
	if err != nil {
		log.Errorf("getPassthroughUSBs: %v", err)
		man.host.AppendError(fmt.Sprintf("get passthrough usb devices %s", err.Error()), "isolated_devices", "", "")
	} else {
		for idx, usb := range usbs {
			man.devices = append(man.devices, usb)
			log.Infof("Add USB device: %d => %#v", idx, usb)
		}
	}
}

type HostNic struct {
	Bridge    string
	Interface string
	Wire      string
}

func (man *isolatedDeviceManager) probeSRIOVNics(sriovNics []HostNic) {
	if len(sriovNics) > 0 {
		nics, err := getSRIOVNics(sriovNics)
		if err != nil {
			log.Errorf("getSRIOVNics: %v", err)
			man.host.AppendError(fmt.Sprintf("get sriov nic devices %s", err.Error()), "isolated_devices", "", "")
		} else {
			for idx, nic := range nics {
				man.devices = append(man.devices, nic)
				log.Infof("Add sriov nic: %d => %#v", idx, nic)
			}
		}
	}
}

func (man *isolatedDeviceManager) probeOffloadNICS(ovsOffloadNics []HostNic) {
	if len(ovsOffloadNics) > 0 {
		nics, err := getOvsOffloadNics(ovsOffloadNics)
		if err != nil {
			log.Errorf("getOvsOffloadNics: %v", err)
			man.host.AppendError(fmt.Sprintf("get ovs offload nic devices %s", err.Error()), "isolated_devices", "", "")
		} else {
			for idx, nic := range nics {
				man.devices = append(man.devices, nic)
				log.Infof("Add sriov nic: %d => %#v", idx, nic)
			}
		}
	}
}

func (man *isolatedDeviceManager) probeNVMEDisks(nvmePciDisks []string) {
	if len(nvmePciDisks) > 0 {
		nvmeDisks, err := getPassthroughNVMEDisks(nvmePciDisks)
		if err != nil {
			log.Errorf("getPassthroughNVMEDisks: %v", err)
			man.host.AppendError(fmt.Sprintf("get nvme passthrough disks %s", err.Error()), "isolated_devices", "", "")
		} else {
			for i := range nvmeDisks {
				man.devices = append(man.devices, nvmeDisks[i])
			}
		}
	}
}

func (man *isolatedDeviceManager) probeAMDVgpus(amdVgpuPFs []string) {
	if len(amdVgpuPFs) > 0 {
		pattern := `^([0-9a-f]{2}):([0-9a-f]{2})\.([0-9a-f])$`
		for idx := range amdVgpuPFs {
			matched, _ := regexp.MatchString(pattern, amdVgpuPFs[idx])
			if !matched {
				err := errors.Errorf("probeAMDVgpus invaild input pci address %s", amdVgpuPFs[idx])
				log.Errorln(err)
				man.host.AppendError(err.Error(), "isolated_devices", "", "")
				continue
			}

			vgpus, err := getSRIOVGpus(amdVgpuPFs[idx])
			if err != nil {
				log.Errorf("getSRIOVGpus: %s", err)
				man.host.AppendError(fmt.Sprintf("get amd sriov vgpus %s", err.Error()), "isolated_devices", "", "")
			} else {
				for i := range vgpus {
					man.devices = append(man.devices, vgpus[i])
				}
			}
		}
	}
}

func (man *isolatedDeviceManager) probeNVIDIAVgpus(nvidiaVgpuPFs []string) {
	if len(nvidiaVgpuPFs) > 0 {
		pattern := `^([0-9a-f]{2}):([0-9a-f]{2})\.([0-9a-f])$`
		for idx := range nvidiaVgpuPFs {
			matched, _ := regexp.MatchString(pattern, nvidiaVgpuPFs[idx])
			if !matched {
				err := errors.Errorf("probeNVIDIAVgpus invaild input pci address %s", nvidiaVgpuPFs[idx])
				log.Errorln(err)
				man.host.AppendError(err.Error(), "isolated_devices", "", "")
				continue
			}
			vgpus, err := getNvidiaVGpus(nvidiaVgpuPFs[idx])
			if err != nil {
				log.Errorf("getNvidiaVGpus: %s", err)
				man.host.AppendError(fmt.Sprintf("get nvidia vgpus %s", err.Error()), "isolated_devices", "", "")
			} else {
				for i := range vgpus {
					man.devices = append(man.devices, vgpus[i])
				}
			}
		}
	}
}

type SIsolatedDeviceProbeOptions struct {
	SkipGPUs       bool
	SkipUSBs       bool
	SkipCustomDevs bool

	EnableCudaHAMI                 bool
	EnableCudaMps                  bool
	EnableContainerAscendNpu       bool
	EnableContainerAscendNpuHAMI   bool
	EnableContainerHygonDCU        bool
	EnableContainerHygonDCUHAMI    bool
	EnableContainerIluvatarGPU     bool
	EnableContainerTHeadPPU        bool
	EnableContainerTHeadPPUHami    bool
	EnableContainerKunlunxinXPU    bool
	EnableContainerMthreadsGPU     bool
	EnableContainerMthreadsGPUHami bool
	EnableWhitelist                bool

	SriovNics, OvsOffloadNics []HostNic

	NvmePciDisks, AmdVgpuPFs, NvidiaVgpuPFs []string
}

func (man *isolatedDeviceManager) ProbePCIDevices(opts *SIsolatedDeviceProbeOptions) {
	man.devices = make([]IDevice, 0)
	man.gpuRuntimeScanned = nil
	isContainerHost := man.host.IsContainerHost()
	log.Infof("==== ProbePCIDevices start: isContainerHost=%v hygonEnable=%v hygonHami=%v skipGPUs=%v",
		isContainerHost, opts.EnableContainerHygonDCU, opts.EnableContainerHygonDCUHAMI, opts.SkipGPUs)
	scanned := make([]string, 0)
	if isContainerHost {
		man.probeContainerDevices()
		if man.probeContainerNvidiaGPUs(opts.EnableCudaHAMI, opts.EnableCudaMps) {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_NVIDIA)
		}
		if man.probeContanerAmdGpus() {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_AMD)
		}
		if opts.EnableContainerAscendNpu || opts.EnableContainerAscendNpuHAMI {
			if man.probeContainerAscendNPUs(opts.EnableContainerAscendNpu, opts.EnableContainerAscendNpuHAMI) {
				scanned = append(scanned, api.GPU_RUNTIME_VENDOR_ASCEND)
			}
		}
		if opts.EnableContainerHygonDCU || opts.EnableContainerHygonDCUHAMI {
			if man.probeContainerHygonDCUs(opts.EnableContainerHygonDCU, opts.EnableContainerHygonDCUHAMI) {
				scanned = append(scanned, api.GPU_RUNTIME_VENDOR_HYGON)
			}
		}
		if man.probeContainerIluvatarGPUs(opts.EnableContainerIluvatarGPU) {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_ILUVATAR)
		}
		if man.probeContainerTHeadPPUs(opts.EnableContainerTHeadPPU, opts.EnableContainerTHeadPPUHami) {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_THEAD)
		}
		if man.probeContainerKunlunxinXPUs(opts.EnableContainerKunlunxinXPU) {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_KUNLUNXIN)
		}
		if man.probeContainerMthreadsGPUs(opts.EnableContainerMthreadsGPU, opts.EnableContainerMthreadsGPUHami) {
			scanned = append(scanned, api.GPU_RUNTIME_VENDOR_MTHREADS)
		}
	} else {
		log.Infof("==== ProbePCIDevices: not container host, hygon container probe will NOT run (use host_type=container for hygon dcu)")
		devModels, err := man.getCustomIsolatedDeviceModels()
		if err != nil {
			log.Errorf("get isolated device devModels %s", err.Error())
			man.host.AppendError(fmt.Sprintf("get custom isolated device devModels %s", err.Error()), "isolated_devices", "", "")
			return
		}
		man.probeUSBs(opts.SkipUSBs)
		man.probeCustomPCIDevs(opts.SkipCustomDevs, devModels, GpuClassCodes)
		man.probeSRIOVNics(opts.SriovNics)
		man.probeOffloadNICS(opts.OvsOffloadNics)
		man.probeAMDVgpus(opts.AmdVgpuPFs)
		man.probeNVIDIAVgpus(opts.NvidiaVgpuPFs)
		if man.probeGPUS(opts.SkipGPUs, opts.AmdVgpuPFs, opts.NvidiaVgpuPFs, opts.EnableWhitelist, devModels) {
			scanned = append(scanned,
				api.GPU_RUNTIME_VENDOR_NVIDIA,
				api.GPU_RUNTIME_VENDOR_ASCEND,
				api.GPU_RUNTIME_VENDOR_HYGON,
				api.GPU_RUNTIME_VENDOR_KUNLUNXIN,
				api.GPU_RUNTIME_VENDOR_ILUVATAR,
				api.GPU_RUNTIME_VENDOR_MTHREADS,
				api.GPU_RUNTIME_VENDOR_THEAD,
				api.GPU_RUNTIME_VENDOR_AMD,
			)
		}
	}
	man.gpuRuntimeScanned = scanned
	man.applyGPUModelNames()
	log.Infof("==== ProbePCIDevices finished: total isolated devices=%d", len(man.devices))
}

func (man *isolatedDeviceManager) applyGPUModelNames() {
	for _, dev := range man.devices {
		if dev.GetModelName() != "Device" {
			continue
		}
		vendorId, deviceId, ok := strings.Cut(dev.GetVendorDeviceId(), ":")
		if !ok {
			continue
		}
		memSizeGB := uint(0)
		if mem := dev.GetMemorySize(); mem > 0 {
			memSizeGB = uint(mem / 1000)
		}
		gpuInfo := gpudb.GetGPUInfo(vendorId, deviceId, memSizeGB, dev.GetChipsOnDevice())
		if gpuInfo == nil || gpuInfo.Name == "" {
			continue
		}
		dev.SetModelName(gpuInfo.Name)
	}
}

type IsolatedDeviceModel struct {
	DevType      string            `json:"dev_type"`
	VendorId     string            `json:"vendor_id"`
	DeviceId     string            `json:"device_id"`
	Model        string            `json:"model"`
	HotPluggable tristate.TriState `json:"hot_pluggable"`
}

func (man *isolatedDeviceManager) getCustomIsolatedDeviceModels() ([]IsolatedDeviceModel, error) {
	//man.getSession().
	params := jsonutils.NewDict()
	params.Set("limit", jsonutils.NewInt(0))
	params.Set("scope", jsonutils.NewString("system"))
	params.Set("host_id", jsonutils.NewString(man.host.GetHostId()))
	res, err := modules.IsolatedDeviceModels.List(man.getSession(), jsonutils.NewDict())
	if err != nil {
		return nil, errors.Wrap(err, "list isolated_device_models from compute service")
	}
	devModels := make([]IsolatedDeviceModel, len(res.Data))
	for i, obj := range res.Data {
		if err := obj.Unmarshal(&devModels[i]); err != nil {
			return nil, errors.Wrap(err, "unmarshal isolated device model failed")
		}
	}
	return devModels, nil
}

func (man *isolatedDeviceManager) getSession() *mcclient.ClientSession {
	return man.host.GetSession()
}

func (man *isolatedDeviceManager) CheckDevIsNeedUpdate(dev IDevice, devInfo *CloudDeviceInfo) bool {
	if dev.GetDeviceType() != devInfo.DevType {
		return true
	}
	if dev.GetDevicePath() != devInfo.DevicePath {
		return true
	}
	if dev.GetCardPath() != devInfo.CardPath {
		return true
	}
	if dev.GetRenderPath() != devInfo.RenderPath {
		return true
	}
	if dev.GetIndex() != devInfo.Index {
		return true
	}
	if dev.GetDeviceMinor() != devInfo.DeviceMinor {
		return true
	}
	if dev.GetModelName() != devInfo.Model {
		return true
	}
	if dev.GetWireId() != devInfo.WireId {
		return true
	}
	if dev.IsInfinibandNic() != devInfo.IsInfinibandNic {
		return true
	}
	if dev.GetOvsOffloadInterfaceName() != devInfo.OvsOffloadInterface {
		return true
	}
	if dev.GetNVMESizeMB() > 0 && devInfo.NvmeSizeMB > 0 && dev.GetNVMESizeMB() != devInfo.NvmeSizeMB {
		return true
	}
	if numaNode, _ := dev.GetNumaNode(); numaNode != devInfo.NumaNode {
		return true
	}
	if dev.GetMdevId() != devInfo.MdevId {
		return true
	}
	if info := dev.GetPCIEInfo(); info != nil && devInfo.PcieInfo == nil {
		return true
	}
	// Asymmetric on purpose: trigger update whenever the host has a positive
	// value that differs from what region has (including 0). This lets us
	// backfill the column for rows created before this field existed. A
	// transient `nvidia-smi` failure returning 0 is ignored so we don't
	// overwrite a previously-known good value.
	if dev.GetMemorySize() > 0 && dev.GetMemorySize() != devInfo.MemorySize {
		return true
	}
	if dev.GetChipsOnDevice() > 0 && dev.GetChipsOnDevice() != devInfo.ChipsOnDevice {
		return true
	}
	if dev.GetNvidiaMpsMemoryLimit() != devInfo.MpsMemoryLimit {
		return true
	}
	if dev.GetNvidiaMpsMemoryTotal() != devInfo.MpsMemoryTotal {
		return true
	}
	if dev.GetNvidiaMpsThreadPercentage() != devInfo.MpsThreadPercentage {
		return true
	}
	if rep, ok := dev.(ForeignOccupancyReporter); ok && rep.TracksForeignOccupancy() {
		if rep.GetForeignOccupied() != devInfo.ForeignOccupied {
			return true
		}
		if !sameForeignProcesses(rep.GetForeignProcesses(), devInfo.ForeignProcesses) {
			return true
		}
	}
	if profile := dev.GetNVIDIAVgpuProfile(); profile != nil {
		if val, _ := profile["frl"]; val != devInfo.FRL {
			return true
		}
		if val, _ := profile["framebuffer"]; val != devInfo.Framebuffer {
			return true
		}
		if val, _ := profile["max_resolution"]; val != devInfo.MaxResolution {
			return true
		}
		if val, _ := profile["num_heads"]; val != devInfo.NumHeads {
			return true
		}
		if val, _ := profile["max_instance"]; val != devInfo.MaxInstance {
			return true
		}
	}
	if dev.GetVirtualNum() != devInfo.VirtualNum {
		return true
	}
	if dev.HotPluggable() != devInfo.HotPluggable {
		return true
	}
	if dev.GetSharingMode() != devInfo.SharingMode {
		return true
	}
	return false
}

func (man *isolatedDeviceManager) GetDeviceByIdent(vendorDevId, addr, mdevId string) IDevice {
	for _, dev := range man.devices {
		if dev.GetDeviceType() == api.USB_TYPE && dev.GetVendorDeviceId() == vendorDevId {
			raddrSplit := strings.Split(addr, ":")
			saddrSplit := strings.Split(dev.GetAddr(), ":")

			// first update, same bus and dev
			if len(raddrSplit) == 2 && raddrSplit[0] == saddrSplit[0] && raddrSplit[1] == saddrSplit[1] {
				return dev
			}

			// same bus and port
			if len(raddrSplit) == 3 && raddrSplit[0] == saddrSplit[0] && raddrSplit[2] == saddrSplit[2] {
				return dev
			}
		}

		if dev.GetVendorDeviceId() == vendorDevId && dev.GetAddr() == addr && dev.GetMdevId() == mdevId {
			return dev
		}
	}
	return nil
}

func (man *isolatedDeviceManager) GetDeviceByVendorDevId(vendorDevId string) IDevice {
	for _, dev := range man.devices {
		if dev.GetVendorDeviceId() == vendorDevId {
			return dev
		}
	}
	return nil
}

func (man *isolatedDeviceManager) GetDeviceByAddr(addr string) IDevice {
	for _, dev := range man.devices {
		if dev.GetAddr() == addr {
			return dev
		}
	}
	return nil
}

func (man *isolatedDeviceManager) GetDeviceByCloudId(cloudId string) IDevice {
	for _, dev := range man.devices {
		if dev.GetCloudId() == cloudId {
			return dev
		}
	}
	return nil
}

func (man *isolatedDeviceManager) BatchCustomProbe() {
	for i, dev := range man.devices {
		if err := dev.CustomProbe(i); err != nil {
			man.host.AppendError(
				fmt.Sprintf("CustomProbe failed %s", err.Error()),
				"isolated_devices", dev.GetAddr(), dev.GetModelName())
		}
	}
}

func (man *isolatedDeviceManager) AppendDetachedDevice(dev *CloudDeviceInfo) {
	dev.DetectedOnHost = false
	man.DetachedDevices = append(man.DetachedDevices, dev)
}

func (man *isolatedDeviceManager) StartDetachTask() {
	if len(man.DetachedDevices) == 0 {
		return
	}
	go func() {
		for _, dev := range man.DetachedDevices {
			for {
				log.Infof("Start delete cloud device %s", jsonutils.Marshal(dev))
				if _, err := modules.IsolatedDevices.PerformAction(man.getSession(), dev.Id, "purge",
					jsonutils.Marshal(map[string]interface{}{
						//"purge": true,
					})); err != nil {
					if errors.Cause(err) == httperrors.ErrResourceNotFound {
						break
					}
					if strings.Contains(err.Error(), api.ErrMsgIsolatedDeviceUsedByServer) {
						log.Warningf("Purge isolated device %s failed: %v", jsonutils.Marshal(dev), err)
						break
					}
					log.Errorf("Detach device %s failed: %v, try again later", dev.Id, err)
					time.Sleep(30 * time.Second)
					continue
				}
				break
			}
		}
		man.DetachedDevices = nil
	}()
}

type SBaseDevice struct {
	dev            *PCIDevice
	originAddr     string
	cloudId        string
	hostId         string
	guestId        string
	devType        string
	sharingMode    string
	detectedOnHost bool
}

func NewBaseDevice(dev *PCIDevice, devType, sharingMode string) *SBaseDevice {
	return &SBaseDevice{
		dev:         dev,
		devType:     devType,
		sharingMode: sharingMode,
	}
}

func (dev *SBaseDevice) GetDevicePath() string {
	return ""
}

func (dev *SBaseDevice) GetHostId() string {
	return dev.hostId
}

func (dev *SBaseDevice) SetHostId(hId string) {
	dev.hostId = hId
}

func (dev *SBaseDevice) String() string {
	return dev.dev.String()
}

func (dev *SBaseDevice) GetWireId() string {
	return ""
}

func (dev *SBaseDevice) SetDeviceInfo(info CloudDeviceInfo) {
	if len(info.Id) != 0 {
		dev.cloudId = info.Id
	}
	if len(info.GuestId) != 0 {
		dev.guestId = info.GuestId
	}
	if len(info.HostId) != 0 {
		dev.hostId = info.HostId
	}
	if len(info.DevType) != 0 {
		dev.devType = info.DevType
	}
}

func SyncDeviceInfo(session *mcclient.ClientSession, hostId string, dev IDevice, needUpdate bool) (jsonutils.JSONObject, error) {
	if len(dev.GetHostId()) == 0 {
		dev.SetHostId(hostId)
	}
	data := GetApiResourceData(dev)
	if len(dev.GetCloudId()) != 0 {
		if !needUpdate {
			log.Infof("Update %s isolated_device: do nothing", dev.GetCloudId())
			return nil, nil
		}

		log.Infof("Update %s isolated_device: %s", dev.GetCloudId(), data.String())
		return modules.IsolatedDevices.Update(session, dev.GetCloudId(), data)
	}
	log.Infof("Create new isolated_device: %s", data.String())
	return modules.IsolatedDevices.Create(session, data)
}

func (dev *SBaseDevice) GetCloudId() string {
	return dev.cloudId
}

func (dev *SBaseDevice) GetVendorDeviceId() string {
	return dev.dev.GetVendorDeviceId()
}

func (dev *SBaseDevice) GetAddr() string {
	return dev.dev.Addr
}

func (dev *SBaseDevice) GetOriginAddr() string {
	if dev.originAddr != "" {
		return dev.originAddr
	}
	return dev.dev.Addr
}

func (dev *SBaseDevice) SetAddr(addr, originAddr string) {
	dev.originAddr = originAddr
	dev.dev.Addr = addr
}

func (dev *SBaseDevice) GetDeviceType() string {
	return dev.devType
}

func (dev *SBaseDevice) GetSharingMode() string {
	return dev.sharingMode
}

func (dev *SBaseDevice) SetSharingMode(mode string) {
	dev.sharingMode = mode
}

func (dev *SBaseDevice) GetPfName() string {
	return ""
}

func (dev *SBaseDevice) GetVirtfn() int {
	return -1
}

func (dev *SBaseDevice) GetNumaNode() (int, error) {
	numaNodePath := fmt.Sprintf("/sys/bus/pci/devices/0000:%s/numa_node", dev.GetAddr())
	numaNode, err := fileutils2.FileGetIntContent(numaNodePath)
	if err != nil {
		return -1, errors.Wrap(err, "get device numa node")
	}
	return numaNode, nil
}

func (dev *SBaseDevice) GetOvsOffloadInterfaceName() string {
	return ""
}

func (dev *SBaseDevice) IsInfinibandNic() bool {
	return false
}

func (dev *SBaseDevice) GetNVMESizeMB() int {
	return -1
}

func (dev *SBaseDevice) GetMemorySize() int {
	return 0
}

func (dev *SBaseDevice) GetChipsOnDevice() uint {
	return 1
}

func (dev *SBaseDevice) GetNVIDIAVgpuProfile() map[string]string {
	return nil
}

func (dev *SBaseDevice) GetMdevId() string {
	return ""
}

func (dev *SBaseDevice) GetModelName() string {
	if dev.dev.ModelName != "" {
		return dev.dev.ModelName
	} else {
		return dev.dev.DeviceName
	}
}

func (dev *SBaseDevice) SetModelName(modelName string) {
	if dev.dev.ModelName == "" {
		dev.dev.ModelName = modelName
	}
}

func (dev *SBaseDevice) GetGuestId() string {
	return dev.guestId
}

func (dev *SBaseDevice) GetVirtualNum() int {
	return 1
}

func (dev *SBaseDevice) HotPluggable() bool {
	return true
}

func (dev *SBaseDevice) GetContainerDeviceManager() IContainerDeviceManager {
	return nil
}

func (dev *SBaseDevice) GetNvidiaMpsMemoryLimit() int {
	return -1
}

func (dev *SBaseDevice) GetNvidiaMpsMemoryTotal() int {
	return -1
}

func (dev *SBaseDevice) GetNvidiaMpsThreadPercentage() int {
	return -1
}

func (dev *SBaseDevice) GetCardPath() string {
	return ""
}

func (dev *SBaseDevice) GetRenderPath() string {
	return ""
}

func (dev *SBaseDevice) GetIndex() int {
	return -1
}

func (dev *SBaseDevice) GetDeviceMinor() int {
	return -1
}

func GetApiResourceData(dev IDevice) *jsonutils.JSONDict {
	data := map[string]interface{}{
		"dev_type":         dev.GetDeviceType(),
		"addr":             dev.GetAddr(),
		"model":            dev.GetModelName(),
		"vendor_device_id": dev.GetVendorDeviceId(),
		"virtual_num":      dev.GetVirtualNum(),
		"hot_pluggable":    dev.HotPluggable(),
		"sharing_mode":     dev.GetSharingMode(),
	}
	detected := false
	if err := dev.DetectByAddr(); err == nil {
		detected = true
	}
	data["detected_on_host"] = detected
	if len(dev.GetCloudId()) != 0 {
		data["id"] = dev.GetCloudId()
	}
	if len(dev.GetHostId()) != 0 {
		data["host_id"] = dev.GetHostId()
	}
	//if len(dev.GetGuestId()) != 0 {
	//	data["guest_id"] = dev.GetGuestId()
	//}
	if len(dev.GetWireId()) != 0 {
		data["wire_id"] = dev.GetWireId()
	}
	if dev.IsInfinibandNic() {
		data["is_infiniband_nic"] = true
	}
	if len(dev.GetOvsOffloadInterfaceName()) != 0 {
		data["ovs_offload_interface"] = dev.GetOvsOffloadInterfaceName()
	}
	if dev.GetNVMESizeMB() > 0 {
		data["nvme_size_mb"] = dev.GetNVMESizeMB()
	}
	if memSize := dev.GetMemorySize(); memSize > 0 {
		data["memory_size"] = memSize
	}
	if rep, ok := dev.(ForeignOccupancyReporter); ok && rep.TracksForeignOccupancy() {
		procs := rep.GetForeignProcesses()
		if procs == nil {
			procs = []api.IsolatedDeviceForeignProcess{}
		}
		// Always send both, including false and an empty list, so a cleared
		// card does not keep the previous processes in region.
		data["foreign_occupied"] = rep.GetForeignOccupied()
		data["foreign_processes"] = procs
	}
	if chipsOnDevice := dev.GetChipsOnDevice(); chipsOnDevice > 0 {
		data["chips_on_device"] = chipsOnDevice
	}
	if numaNode, err := dev.GetNumaNode(); err == nil {
		data["numa_node"] = numaNode
	} else {
		log.Debugf("failed get dev %s numa node %s", dev.GetAddr(), err)
	}
	if dev.GetMdevId() != "" {
		data["mdev_id"] = dev.GetMdevId()
	}
	if profile := dev.GetNVIDIAVgpuProfile(); profile != nil {
		for k, v := range profile {
			data[k] = v
		}
	}
	if info := dev.GetPCIEInfo(); info != nil {
		data["pcie_info"] = info
	}
	devPath := dev.GetDevicePath()
	if devPath != "" {
		data["device_path"] = devPath
	}
	cardPath := dev.GetCardPath()
	if cardPath != "" {
		data["card_path"] = cardPath
	}
	renderPath := dev.GetRenderPath()
	if renderPath != "" {
		data["render_path"] = renderPath
	}
	if index := dev.GetIndex(); index != -1 {
		data["index"] = index
	}
	if deviceMinor := dev.GetDeviceMinor(); deviceMinor != -1 {
		data["device_minor"] = deviceMinor
	}

	if mpsMemTotal := dev.GetNvidiaMpsMemoryTotal(); mpsMemTotal > 0 {
		data["mps_memory_total"] = mpsMemTotal
	}
	if mpsMemLimit := dev.GetNvidiaMpsMemoryLimit(); mpsMemLimit > 0 {
		data["mps_memory_limit"] = mpsMemLimit
	}
	if mpsThreadPercentage := dev.GetNvidiaMpsThreadPercentage(); mpsThreadPercentage > 0 {
		data["mps_thread_percentage"] = mpsThreadPercentage
	}
	return jsonutils.Marshal(data).(*jsonutils.JSONDict)
}

func (dev *SBaseDevice) GetKernelDriver() (string, error) {
	return dev.dev.getKernelDriver()
}

func (dev *SBaseDevice) getVFIODeviceCmd(addr string) string {
	return fmt.Sprintf(" -device vfio-pci,host=%s", addr)
}

func (dev *SBaseDevice) GetPassthroughOptions() map[string]string {
	return nil
}

func (dev *SBaseDevice) GetPassthroughCmd(_ int) string {
	return dev.getVFIODeviceCmd(dev.GetAddr())
}

func (dev *SBaseDevice) GetIOMMUGroupRestAddrs() []string {
	addrs := []string{}
	for _, d := range dev.dev.RestIOMMUGroupDevs {
		addrs = append(addrs, d.Addr)
	}
	return addrs
}

func (dev *SBaseDevice) GetIOMMUGroupDeviceCmd() string {
	restAddrs := dev.GetIOMMUGroupRestAddrs()
	cmds := []string{}
	for _, addr := range restAddrs {
		cmds = append(cmds, dev.getVFIODeviceCmd(addr))
	}
	return strings.Join(cmds, "")
}

func (dev *SBaseDevice) DetectByAddr() error {
	return nil
}

func (dev *SBaseDevice) CustomProbe(idx int) error {
	// check environments on first probe
	if idx == 0 {
		for _, driver := range []string{"vfio", "vfio_iommu_type1", "vfio-pci"} {
			if err := procutils.NewRemoteCommandAsFarAsPossible("modprobe", driver).Run(); err != nil {
				return fmt.Errorf("modprobe %s: %v", driver, err)
			}
		}
	}

	driver, err := dev.GetKernelDriver()
	if err != nil {
		return fmt.Errorf("Nic %s is occupied by another driver: %s", dev.GetAddr(), driver)
	}
	if driver != VFIO_PCI_KERNEL_DRIVER {
		if driver != "" {
			if err = dev.dev.unbindDriver(); err != nil {
				return errors.Wrap(err, "unbind driver")
			}
		}
		if err = dev.dev.bindDriver(); err != nil {
			return errors.Wrap(err, "bind driver")
		}
	}
	return nil
}

func (dev *SBaseDevice) GetHotPlugOptions(isolatedDev *desc.SGuestIsolatedDevice, guestDesc *desc.SGuestDesc) ([]*HotPlugOption, error) {
	ret := make([]*HotPlugOption, 0)

	var masterDevOpt *HotPlugOption
	for i := 0; i < len(isolatedDev.VfioDevs); i++ {
		opts := map[string]interface{}{
			"host": isolatedDev.VfioDevs[i].HostAddr,
			"bus":  isolatedDev.VfioDevs[i].BusStr(),
			"addr": isolatedDev.VfioDevs[i].SlotFunc(),
			"id":   isolatedDev.VfioDevs[i].Id,
		}
		if isolatedDev.VfioDevs[i].Multi != nil {
			if *isolatedDev.VfioDevs[i].Multi {
				opts["multifunction"] = true
			} else {
				opts["multifunction"] = false
			}
		}
		if isolatedDev.VfioDevs[i].XVga {
			opts["x-vga"] = true
		}
		devOpt := &HotPlugOption{
			Device:  isolatedDev.VfioDevs[i].DevType,
			Options: opts,
		}
		if isolatedDev.VfioDevs[i].Function == 0 {
			masterDevOpt = devOpt
		} else {
			ret = append(ret, devOpt)
		}
	}
	// if PCI slot function 0 already assigned, qemu will reject hotplug function
	// so put function 0 at the enda
	if masterDevOpt == nil {
		return nil, errors.Errorf("GPU Device no function 0 found")
	}
	ret = append(ret, masterDevOpt)
	return ret, nil
}

func (dev *SBaseDevice) GetHotUnplugOptions(isolatedDev *desc.SGuestIsolatedDevice) ([]*HotUnplugOption, error) {
	if len(isolatedDev.VfioDevs) == 0 {
		return nil, errors.Errorf("device %s no pci ids", isolatedDev.Id)
	}

	return []*HotUnplugOption{
		{
			Id: isolatedDev.VfioDevs[0].Id,
		},
	}, nil
}

func (dev *SBaseDevice) GetPCIEInfo() *api.IsolatedDevicePCIEInfo {
	return dev.dev.PCIEInfo
}

func ParseOutput(output []byte, doTrim bool) []string {
	lines := make([]string, 0)
	for _, line := range strings.Split(string(output), "\n") {
		if doTrim {
			lines = append(lines, strings.TrimSpace(line))
		} else {
			lines = append(lines, line)
		}
	}
	return lines
}

func bashCmdOutput(cmd string, doTrim bool) ([]string, error) {
	args := []string{"-c", cmd}
	output, err := procutils.NewRemoteCommandAsFarAsPossible("bash", args...).Output()
	if err != nil {
		return nil, err
	} else {
		return ParseOutput(output, doTrim), nil
	}
}

func bashOutput(cmd string) ([]string, error) {
	return bashCmdOutput(cmd, true)
}

func bashRawOutput(cmd string) ([]string, error) {
	return bashCmdOutput(cmd, false)
}
