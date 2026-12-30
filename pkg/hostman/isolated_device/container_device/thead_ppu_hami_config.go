package container_device

import (
	"path"
	"sort"
	"strconv"
	"strings"

	runtimeapi "k8s.io/cri-api/pkg/apis/runtime/v1"

	"yunion.io/x/pkg/errors"

	hostapi "yunion.io/x/onecloud/pkg/apis/host"
)

const (
	defaultTHeadPpuHamiLibDir = "/opt/cloud/hami/thead"
	tHeadPpuHamiLedgerDir     = "/var/run/cloudpods/thead-hami"
)

func buildTHeadPpuHamiExtraConfigures(devs []*hostapi.ContainerIsolatedDevice, sdkHome, libDir string, pathExists func(string) bool) ([]*runtimeapi.KeyValue, []*runtimeapi.Mount, error) {
	if len(devs) == 0 {
		return nil, nil, nil
	}
	if len(devs) > 64 {
		return nil, nil, errors.Errorf("t-head ppu shim supports at most 64 devices per container")
	}
	if !path.IsAbs(libDir) {
		return nil, nil, errors.Errorf("t-head ppu shim library directory must be absolute: %s", libDir)
	}
	devices := append([]*hostapi.ContainerIsolatedDevice(nil), devs...)
	for _, device := range devices {
		if device == nil || device.Index < 0 || device.MemoryLimit <= 0 || device.SmUtilLimit < 0 || device.SmUtilLimit > 100 {
			return nil, nil, errors.Errorf("invalid t-head ppu hami device or quota: %+v", device)
		}
	}
	sort.Slice(devices, func(left, right int) bool {
		return devices[left].Index < devices[right].Index
	})
	indices := make([]string, len(devices))
	quotaEnvs := make([]*runtimeapi.KeyValue, 0, len(devices)*2)
	for ordinal, device := range devices {
		if ordinal > 0 && device.Index == devices[ordinal-1].Index {
			return nil, nil, errors.Errorf("duplicate t-head ppu physical index %d", device.Index)
		}
		indices[ordinal] = strconv.Itoa(ordinal)
		smLimit := device.SmUtilLimit
		if smLimit == 0 {
			smLimit = 100
		}
		quotaEnvs = append(quotaEnvs,
			&runtimeapi.KeyValue{Key: "HGGC_DEVICE_MEMORY_LIMIT_" + indices[ordinal], Value: strconv.Itoa(device.MemoryLimit)},
			&runtimeapi.KeyValue{Key: "HGGC_DEVICE_SM_LIMIT_" + indices[ordinal], Value: strconv.Itoa(smLimit)},
		)
	}
	envs, mounts := buildTHeadPpuExtraConfigures(indices, sdkHome, pathExists)
	envs[1].Value = "void"
	preload := make([]string, 0, 2)
	for _, name := range []string{"hgml_dlsym_hook.so", "hggc_quota.so"} {
		hostPath := path.Join(libDir, name)
		if pathExists == nil || !pathExists(hostPath) {
			return nil, nil, errors.Errorf("t-head ppu shim library %s not found", hostPath)
		}
		containerPath := path.Join(defaultTHeadPpuHamiLibDir, name)
		mounts = append(mounts, &runtimeapi.Mount{HostPath: hostPath, ContainerPath: containerPath, Readonly: true})
		preload = append(preload, containerPath)
	}
	envs = append(envs,
		&runtimeapi.KeyValue{Key: "LD_PRELOAD", Value: strings.Join(preload, ":")},
		&runtimeapi.KeyValue{Key: "HGGC_LEDGER_PATH", Value: path.Join(tHeadPpuHamiLedgerDir, "usage-ledger")},
	)
	envs = append(envs, quotaEnvs...)
	return envs, mounts, nil
}

func prepareTHeadPpuHamiLedger(homeDir string, prepare func(string) error) error {
	if !path.IsAbs(homeDir) {
		return errors.Errorf("invalid t-head ppu hami container home")
	}
	ledgerPath := path.Join(homeDir, "thead-hami", "usage-ledger")
	if err := prepare(ledgerPath); err != nil {
		return errors.Wrapf(err, "prepare t-head ppu ledger %s", ledgerPath)
	}
	return nil
}
