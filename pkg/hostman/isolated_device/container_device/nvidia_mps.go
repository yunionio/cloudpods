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

package container_device

import (
	"strconv"
	"strings"

	runtimeapi "k8s.io/cri-api/pkg/apis/runtime/v1"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	hostapi "yunion.io/x/onecloud/pkg/apis/host"
	"yunion.io/x/onecloud/pkg/hostman/hostinfo"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
	"yunion.io/x/onecloud/pkg/hostman/options"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

// The MPS /dev/shm is needed to allow MPS daemon health-checking
var shmPath = "/dev/shm"
var configuredByDevPath = false

func init() {
	isolated_device.RegisterContainerDeviceManager(newNvidiaMPSManager())
}

type nvidiaMPSManager struct{}

func newNvidiaMPSManager() *nvidiaMPSManager {
	return &nvidiaMPSManager{}
}

func (m *nvidiaMPSManager) GetRegisterType() isolated_device.ContainerDeviceType {
	return isolated_device.ContainerDeviceTypeNvidiaMps
}

func (m *nvidiaMPSManager) ProbeDevices() ([]isolated_device.IDevice, error) {
	return m.getNvidiaMPSGpus(options.HostOptions.CudaMPSReplicas)
}

func (m *nvidiaMPSManager) NewDevices(dev *isolated_device.ContainerDevice) ([]isolated_device.IDevice, error) {
	if !options.HostOptions.EnableCudaMPS {
		return nil, nil
	}
	if err := CheckVirtualNumber(dev); err != nil {
		return nil, err
	}

	return m.getNvidiaMPSGpusByDevPath(dev.VirtualNumber, dev.Path)
}

func (m *nvidiaMPSManager) NewContainerDevices(input *hostapi.ContainerCreateInput, dev *hostapi.ContainerDevice) ([]*runtimeapi.Device, []*runtimeapi.Device, error) {
	return nil, nil, nil
}

func (m *nvidiaMPSManager) getMPSPipeDirectory() string {
	return options.HostOptions.CudaMPSPipeDirectory
}

func (m *nvidiaMPSManager) getSHMPath() string {
	return shmPath
}

func (m *nvidiaMPSManager) GetContainerExtraConfigures(devs []*hostapi.ContainerDevice, homeDir string) ([]*runtimeapi.KeyValue, []*runtimeapi.Mount) {
	gpuIds := []string{}
	for _, dev := range devs {
		if dev.IsolatedDevice == nil {
			continue
		}
		iDev := hostinfo.Instance().IsolatedDeviceMan.GetDeviceByCloudId(dev.IsolatedDevice.Id)
		devMan := iDev.GetContainerDeviceManager()
		if _, ok := devMan.(*nvidiaMPSManager); !ok {
			continue
		}

		gpuIds = append(gpuIds, dev.IsolatedDevice.Path)
	}
	if len(gpuIds) == 0 {
		return nil, nil
	}

	envs := []*runtimeapi.KeyValue{
		{
			Key:   "CUDA_MPS_PIPE_DIRECTORY",
			Value: m.getMPSPipeDirectory(),
		},
		{
			Key:   "NVIDIA_VISIBLE_DEVICES",
			Value: strings.Join(gpuIds, ","),
		},
		{
			Key:   "NVIDIA_DRIVER_CAPABILITIES",
			Value: "all",
		},
	}
	mounts := []*runtimeapi.Mount{
		{
			ContainerPath: m.getSHMPath(),
			HostPath:      m.getSHMPath(),
		},
		{
			ContainerPath: m.getMPSPipeDirectory(),
			HostPath:      m.getMPSPipeDirectory(),
		},
	}
	return envs, mounts
}

type nvidiaMPS struct {
	manager *nvidiaMPSManager
	*BaseDevice

	MemSizeMB        int
	MemTotalMB       int
	ThreadPercentage int

	gpuIndex string
}

func (dev *nvidiaMPS) GetMemorySize() int {
	return dev.MemSizeMB
}

func (dev *nvidiaMPS) GetNvidiaDevIndex() string {
	return dev.gpuIndex
}

func (c *nvidiaMPS) GetNvidiaMpsMemoryLimit() int {
	return c.MemSizeMB
}

func (c *nvidiaMPS) GetNvidiaMpsMemoryTotal() int {
	return c.MemTotalMB
}

func (c *nvidiaMPS) GetNvidiaMpsThreadPercentage() int {
	return c.ThreadPercentage
}

func (dev *nvidiaMPS) GetContainerDeviceManager() isolated_device.IContainerDeviceManager {
	return dev.manager
}

func parseMemSize(memTotalStr string) (int, error) {
	if !strings.HasSuffix(memTotalStr, " MiB") {
		return -1, errors.Errorf("unknown mem string suffix")
	}
	memStr := strings.TrimSpace(strings.TrimSuffix(memTotalStr, " MiB"))
	return strconv.Atoi(memStr)
}

func (m *nvidiaMPSManager) getNvidiaMPSGpusByDevPath(cudaMPSReplicas int, devPath string) ([]isolated_device.IDevice, error) {
	configuredByDevPath = true
	pDev, err := NewPCIGPURenderBaseDevice(devPath, 0, computeapi.GPU_TYPE, computeapi.DEVICE_SHARING_MODE_MPS)
	if err != nil {
		return nil, errors.Wrap(err, "new PCIGPURenderBaseDevice")
	}

	devs := make([]isolated_device.IDevice, 0)
	// nvidia-smi  --query-gpu=gpu_uuid,gpu_name,gpu_bus_id,memory.total,compute_mode --format=csv
	// GPU-76aef7ff-372d-2432-b4b4-beca4d8d3400, Tesla P40, 00000000:00:08.0, 23040 MiB, Exclusive_Process
	out, err := procutils.NewRemoteCommandAsFarAsPossible("nvidia-smi", "--query-gpu=gpu_uuid,gpu_name,gpu_bus_id,memory.total,compute_mode,index", "--format=csv").Output()
	if err != nil {
		return nil, errors.Wrap(err, "nvidia-smi")
	}
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "uuid") {
			continue
		}
		segs := strings.Split(line, ",")
		if len(segs) != 6 {
			log.Errorf("unknown nvidia-smi out line %s", line)
			continue
		}
		gpuId, gpuName, gpuPciAddr, memTotal, computeMode, index := strings.TrimSpace(segs[0]), strings.TrimSpace(segs[1]), strings.TrimSpace(segs[2]), strings.TrimSpace(segs[3]), strings.TrimSpace(segs[4]), strings.TrimSpace(segs[5])
		if computeMode != "Exclusive_Process" {
			log.Warningf("gpu device %s compute mode %s, skip.", gpuId, computeMode)
			continue
		}
		memSize, err := parseMemSize(memTotal)
		if err != nil {
			return nil, errors.Wrapf(err, "failed parse memSize %s", memTotal)
		}

		pciAddrSegs := strings.SplitN(gpuPciAddr, ":", 2)
		if len(pciAddrSegs) != 2 {
			log.Errorf("failed parse pciaddr %s", gpuPciAddr)
			continue
		}
		gpuPciAddr = strings.ToLower(pciAddrSegs[1])
		if gpuPciAddr != pDev.GetOriginAddr() {
			continue
		}
		pciOutput, err := isolated_device.GetPCIStrByAddr(gpuPciAddr)
		if err != nil {
			return nil, errors.Wrapf(err, "GetPCIStrByAddr %s", gpuPciAddr)
		}
		dev := isolated_device.NewPCIDevice2(pciOutput[0], memSize, 1)
		gpuDev := &nvidiaMPS{
			manager:          m,
			BaseDevice:       NewBaseDevice(dev, computeapi.GPU_TYPE, gpuId, computeapi.DEVICE_SHARING_MODE_MPS, cudaMPSReplicas),
			MemSizeMB:        memSize / cudaMPSReplicas,
			MemTotalMB:       memSize,
			ThreadPercentage: 100 / cudaMPSReplicas,
			gpuIndex:         index,
		}
		gpuDev.EnableForeignTracking(computeapi.GPU_RUNTIME_VENDOR_NVIDIA)
		gpuDev.SetModelName(gpuName)
		devs = append(devs, gpuDev)
	}
	if len(devs) == 0 {
		return nil, nil
	}
	return devs, nil
}

func (m *nvidiaMPSManager) getNvidiaMPSGpus(cudaMPSReplicas int) ([]isolated_device.IDevice, error) {
	if configuredByDevPath {
		return nil, nil
	}
	devs := make([]isolated_device.IDevice, 0)
	// nvidia-smi  --query-gpu=gpu_uuid,gpu_name,gpu_bus_id,memory.total,compute_mode --format=csv
	// GPU-76aef7ff-372d-2432-b4b4-beca4d8d3400, Tesla P40, 00000000:00:08.0, 23040 MiB, Exclusive_Process
	out, err := procutils.NewRemoteCommandAsFarAsPossible("nvidia-smi", "--query-gpu=gpu_uuid,gpu_name,gpu_bus_id,memory.total,compute_mode,index", "--format=csv").Output()
	if err != nil {
		return nil, errors.Wrap(err, "nvidia-smi")
	}
	lines := strings.Split(string(out), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "uuid") {
			continue
		}
		segs := strings.Split(line, ",")
		if len(segs) != 6 {
			log.Errorf("unknown nvidia-smi out line %s", line)
			continue
		}
		gpuId, gpuName, gpuPciAddr, memTotal, computeMode, index := strings.TrimSpace(segs[0]), strings.TrimSpace(segs[1]), strings.TrimSpace(segs[2]), strings.TrimSpace(segs[3]), strings.TrimSpace(segs[4]), strings.TrimSpace(segs[5])
		if computeMode != "Exclusive_Process" {
			log.Warningf("gpu device %s compute mode %s, skip.", gpuId, computeMode)
			continue
		}
		memSize, err := parseMemSize(memTotal)
		if err != nil {
			return nil, errors.Wrapf(err, "failed parse memSize %s", memTotal)
		}

		pciOutput, err := isolated_device.GetPCIStrByAddr(gpuPciAddr)
		if err != nil {
			return nil, errors.Wrapf(err, "GetPCIStrByAddr %s", gpuPciAddr)
		}
		dev := isolated_device.NewPCIDevice2(pciOutput[0], memSize, 1)
		gpuDev := &nvidiaMPS{
			manager:          m,
			BaseDevice:       NewBaseDevice(dev, computeapi.GPU_TYPE, gpuId, computeapi.DEVICE_SHARING_MODE_MPS, cudaMPSReplicas),
			MemSizeMB:        memSize / cudaMPSReplicas,
			MemTotalMB:       memSize,
			ThreadPercentage: 100 / cudaMPSReplicas,
			gpuIndex:         index,
		}
		gpuDev.EnableForeignTracking(computeapi.GPU_RUNTIME_VENDOR_NVIDIA)
		gpuDev.SetModelName(gpuName)
		devs = append(devs, gpuDev)
	}
	if len(devs) == 0 {
		return nil, nil
	}
	return devs, nil
}
