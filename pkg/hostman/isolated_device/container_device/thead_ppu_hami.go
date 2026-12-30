package container_device

import (
	"path"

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

func init() {
	isolated_device.RegisterContainerDeviceManager(&tHeadPPUHamiManager{})
}

type tHeadPPUHamiManager struct {
	tHeadPPUManager
}

func (m *tHeadPPUHamiManager) GetRegisterType() isolated_device.ContainerDeviceType {
	return isolated_device.ContainerDeviceTypeTHeadPpuHami
}

func (m *tHeadPPUHamiManager) ProbeDevices() ([]isolated_device.IDevice, error) {
	return probeTHeadPPUs(m, computeapi.DEVICE_SHARING_MODE_HAMI)
}

func (m *tHeadPPUHamiManager) NewContainerDevices(input *hostapi.ContainerCreateInput, dev *hostapi.ContainerDevice) ([]*runtimeapi.Device, []*runtimeapi.Device, error) {
	devices, common, err := newTHeadPpuContainerDevices(dev)
	if err != nil {
		return nil, nil, err
	}
	if len(devices) != 1 || !hygonPathExists("/dev/alixpu") || !hygonPathExists("/dev/alixpu_ctl") {
		return nil, nil, errors.Errorf("required t-head ppu device nodes are missing for %s", dev.IsolatedDevice.Id)
	}
	return devices, common, nil
}

func (m *tHeadPPUHamiManager) extraConfigures(devs []*hostapi.ContainerDevice) ([]*runtimeapi.KeyValue, []*runtimeapi.Mount, error) {
	devices := make([]*hostapi.ContainerIsolatedDevice, 0, len(devs))
	for _, dev := range devs {
		if dev == nil || dev.IsolatedDevice == nil {
			return nil, nil, errors.Errorf("t-head ppu isolated device is nil")
		}
		physical := hostinfo.Instance().IsolatedDeviceMan.GetDeviceByCloudId(dev.IsolatedDevice.Id)
		ppu, ok := physical.(*tHeadPPU)
		if !ok || ppu.GetContainerDeviceManager() != m {
			return nil, nil, errors.Errorf("device %s is not a t-head ppu hami device", dev.IsolatedDevice.Id)
		}
		if ppu.GetMemorySize() > 0 && dev.IsolatedDevice.MemoryLimit > ppu.GetMemorySize() {
			return nil, nil, errors.Errorf("t-head ppu %d memory limit %d exceeds physical memory %d MiB", ppu.GetIndex(), dev.IsolatedDevice.MemoryLimit, ppu.GetMemorySize())
		}
		device := *dev.IsolatedDevice
		device.Index = ppu.GetIndex()
		devices = append(devices, &device)
	}
	libDir := options.HostOptions.THeadPpuHamiLibDir
	if libDir == "" {
		libDir = defaultTHeadPpuHamiLibDir
	}
	return buildTHeadPpuHamiExtraConfigures(devices, tHeadPpuSdkHome(), libDir, hygonPathExists)
}

func (m *tHeadPPUHamiManager) GetContainerExtraConfigures(devs []*hostapi.ContainerDevice, homeDir string) ([]*runtimeapi.KeyValue, []*runtimeapi.Mount) {
	envs, mounts, err := m.extraConfigures(devs)
	if err != nil {
		log.Errorf("t-head ppu hami configuration: %v", err)
		return nil, nil
	}
	for _, mount := range mounts {
		if path.Ext(mount.HostPath) == ".so" {
			if err := procutils.NewRemoteCommandAsFarAsPossible("test", "-f", mount.HostPath, "-a", "-r", mount.HostPath).Run(); err != nil {
				log.Errorf("t-head ppu shim must be a readable regular file: %s: %v", mount.HostPath, err)
				return nil, nil
			}
		}
	}
	if err := prepareTHeadPpuHamiLedger(homeDir, ensureTHeadPpuHamiLedgerFile); err != nil {
		log.Errorf("prepare t-head ppu ledger: %v", err)
		return nil, nil
	}
	mounts = append(mounts, &runtimeapi.Mount{
		HostPath:      path.Join(homeDir, "thead-hami", "usage-ledger"),
		ContainerPath: path.Join(tHeadPpuHamiLedgerDir, "usage-ledger"),
	})
	return envs, mounts
}

func ensureTHeadPpuHamiLedgerFile(ledgerPath string) error {
	if err := hygonMkdirAll(path.Dir(ledgerPath), 0755); err != nil {
		return err
	}
	if err := procutils.NewRemoteCommandAsFarAsPossible("touch", ledgerPath).Run(); err != nil {
		return err
	}
	return procutils.NewRemoteCommandAsFarAsPossible("chmod", "0666", ledgerPath).Run()
}
