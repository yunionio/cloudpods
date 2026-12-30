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

package guestman

import (
	"context"
	"fmt"
	"io/ioutil"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/appctx"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/regutils"
	"yunion.io/x/pkg/util/seclib"
	"yunion.io/x/pkg/util/version"
	"yunion.io/x/pkg/utils"

	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/compute"
	hostapi "yunion.io/x/onecloud/pkg/apis/host"
	noapi "yunion.io/x/onecloud/pkg/apis/notify"
	"yunion.io/x/onecloud/pkg/cloudcommon/consts"
	"yunion.io/x/onecloud/pkg/cloudcommon/notifyclient"
	"yunion.io/x/onecloud/pkg/hostman/guestman/arch"
	"yunion.io/x/onecloud/pkg/hostman/guestman/desc"
	"yunion.io/x/onecloud/pkg/hostman/guestman/qemu"
	deployapi "yunion.io/x/onecloud/pkg/hostman/hostdeployer/apis"
	"yunion.io/x/onecloud/pkg/hostman/hostdeployer/deployclient"
	"yunion.io/x/onecloud/pkg/hostman/hostinfo"
	"yunion.io/x/onecloud/pkg/hostman/hostinfo/hostconsts"
	"yunion.io/x/onecloud/pkg/hostman/hostutils"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
	"yunion.io/x/onecloud/pkg/hostman/monitor"
	"yunion.io/x/onecloud/pkg/hostman/monitor/qga"
	"yunion.io/x/onecloud/pkg/hostman/options"
	"yunion.io/x/onecloud/pkg/hostman/storageman"
	"yunion.io/x/onecloud/pkg/hostman/storageman/lvmutils"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/image/drivers/s3"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	identity_modules "yunion.io/x/onecloud/pkg/mcclient/modules/identity"
	"yunion.io/x/onecloud/pkg/util/cgrouputils"
	"yunion.io/x/onecloud/pkg/util/cgrouputils/cpuset"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
	"yunion.io/x/onecloud/pkg/util/fuseutils"
	"yunion.io/x/onecloud/pkg/util/procutils"
	"yunion.io/x/onecloud/pkg/util/qemuimg"
	"yunion.io/x/onecloud/pkg/util/regutils2"
	"yunion.io/x/onecloud/pkg/util/seclib2"
	"yunion.io/x/onecloud/pkg/util/timeutils2"
)

const (
	STATE_FILE_PREFIX             = "STATEFILE"
	MONITOR_PORT_BASE             = 55900
	QMP_MONITOR_PORT_BASE         = 56100
	LIVE_MIGRATE_PORT_BASE        = 4396
	BUILT_IN_NBD_SERVER_PORT_BASE = 7777
	MAX_TRY                       = 3
)

type SKVMInstanceRuntime struct {
	QemuVersion string
	VncPassword string

	LiveMigrateDestPort *int64
	LiveMigrateUseTls   bool

	syncMeta *jsonutils.JSONDict

	cgroupPid  int
	cgroupName string

	stopping            bool
	needSyncStreamDisks bool
	blockJobTigger      map[string]chan struct{}
	quorumFailed        int32

	StartupTask *SGuestResumeTask
	MigrateTask *SGuestLiveMigrateTask

	stopLock sync.Mutex
	StopTask *SGuestStopTask

	startLock sync.Mutex
	startTask *guestStartTask

	pciUninitialized bool
	pciAddrs         *desc.SGuestPCIAddresses
}

type SKVMGuestInstance struct {
	SKVMInstanceRuntime
	*sBaseGuestInstance

	Monitor          monitor.Monitor
	guestAgent       *qga.QemuGuestAgent
	kickstartMonitor *SKickstartSerialMonitor

	archMan arch.Arch
}

func NewKVMGuestInstance(id string, manager *SGuestManager) *SKVMGuestInstance {
	qemuArch := arch.Arch_x86_64
	if manager.host.IsAarch64() {
		qemuArch = arch.Arch_aarch64
	} else if manager.host.IsRiscv64() {
		qemuArch = arch.Arch_riscv64
	}
	return &SKVMGuestInstance{
		SKVMInstanceRuntime: SKVMInstanceRuntime{
			blockJobTigger: make(map[string]chan struct{}),
		},
		sBaseGuestInstance: newBaseGuestInstance(id, manager, api.HYPERVISOR_KVM),
		archMan:            arch.NewArch(qemuArch),
	}
}

func (s *SKVMGuestInstance) SetStopTask(task *SGuestStopTask) {
	s.stopLock.Lock()
	defer s.stopLock.Unlock()

	s.StopTask = task
}

func (s *SKVMGuestInstance) GetStopTask() *SGuestStopTask {
	s.stopLock.Lock()
	defer s.stopLock.Unlock()
	return s.StopTask
}

// update guest runtime desc from source desc
// and check is need regenerate runtime desc
// these property can't be upate in running guest
func (s *SKVMGuestInstance) updateGuestDesc(data *jsonutils.JSONDict) error {
	s.Desc = new(desc.SGuestDesc)
	err := jsonutils.Marshal(s.SourceDesc).Unmarshal(s.Desc)
	if err != nil {
		return errors.Wrap(err, "unmarshal source desc")
	}

	if s.isPcie() {
		s.setPcieExtendBus()
	}

	qemuVersion := options.HostOptions.DefaultQemuVersion
	if data.Contains("qemu_version") {
		qemuVersion, _ = data.GetString("qemu_version")
	}
	if qemuVersion == "latest" {
		qemuVersion = ""
	}
	qemuArch := qemu.Arch_x86_64
	if s.manager.host.IsAarch64() {
		qemuArch = qemu.Arch_aarch64
	} else if s.manager.host.IsRiscv64() {
		qemuArch = qemu.Arch_riscv64
	}
	// TOOD
	qemuDrv, ok := qemu.GetCommand(qemu.Version(qemuVersion), qemuArch)
	if !ok {
		return errors.Errorf("qemu version %s is not supported", qemuVersion)
	}

	err = s.initGuestDesc(qemuDrv)
	if err != nil {
		return err
	}

	return SaveLiveDesc(s, s.Desc)
}

func (s *SKVMGuestInstance) releaseCpuNumaPin() {
	s.manager.cpuSet.Lock.Lock()
	defer s.manager.cpuSet.Lock.Unlock()

	ReleaseCpuNumaPin(s.manager, s.Desc.CpuNumaPin)
	s.Desc.CpuNumaPin = nil
}

// release allocated numa mems and realloc numa mems
func (s *SKVMGuestInstance) reallocateNumaNodes(isMigrate bool) error {
	s.releaseCpuNumaPin()
	if isMigrate {
		if err := s.reallocateMigrateNumaNodes(); err != nil {
			return errors.Wrap(err, "reallocateMigrateNumaNodes")
		}
	} else {
		if err := s.allocGuestNumaCpuset(); err != nil {
			return errors.Wrap(err, "allocGuestNumaCpuset")
		}
		if err := s.initMemDesc(s.Desc.Mem); err != nil {
			return errors.Wrap(err, "fixNumaAllocate")
		}
	}

	return SaveLiveDesc(s, s.Desc)
}

func (s *SKVMGuestInstance) reallocateMigrateNumaNodes() error {
	nodeNumaCpus, err := s.manager.cpuSet.AllocCpusetWithNodeCount(int(s.Desc.Cpu), s.Desc.Mem*1024, s.Desc.MemDesc.GuestNumaNodeCount(), s.GetId())
	if err != nil {
		return errors.Wrap(err, "AllocCpusetWithNodeCount")
	}
	var cpuNumaPin = make([]*desc.SCpuNumaPin, 0)
	if len(nodeNumaCpus) > 0 {
		for nodeId, numaCpus := range nodeNumaCpus {
			unodeId := uint16(nodeId)
			vcpuPin := make([]desc.SVCpuPin, len(numaCpus.Cpuset))
			for i := range numaCpus.Cpuset {
				vcpuPin[i].Pcpu = numaCpus.Cpuset[i]
			}
			memPin := &desc.SCpuNumaPin{
				SizeMB:    numaCpus.MemSizeKB / 1024, // MB
				NodeId:    &unodeId,
				VcpuPin:   vcpuPin,
				Unregular: numaCpus.Unregular,
			}
			cpuNumaPin = append(cpuNumaPin, memPin)
		}
	}

	if len(cpuNumaPin) > 0 {
		s.Desc.CpuNumaPin = cpuNumaPin
		if s.Desc.MemDesc.Mem != nil {
			s.Desc.MemDesc.Mem.SMemDesc.SetHostNodes(int(*cpuNumaPin[0].NodeId))
			for i := range s.Desc.MemDesc.Mem.Mems {
				s.Desc.MemDesc.Mem.Mems[i].SetHostNodes(int(*cpuNumaPin[i+1].NodeId))
			}
		}
	} else {
		if s.Desc.MemDesc.Mem != nil {
			s.Desc.MemDesc.Mem.SMemDesc.SetHostNodes(-1)
			for i := range s.Desc.MemDesc.Mem.Mems {
				s.Desc.MemDesc.Mem.Mems[i].SetHostNodes(-1)
			}
		}
	}
	return nil
}

func (s *SKVMGuestInstance) validateNumaAllocated(keywords string, isMigrate, isHotPlug bool, vcpuOrder [][]int) error {
	if len(s.Desc.CpuNumaPin) > 0 {
		if isMigrate {
			for i := range s.Desc.CpuNumaPin {
				for j := range s.Desc.CpuNumaPin[i].VcpuPin {
					s.Desc.CpuNumaPin[i].VcpuPin[j].Vcpu = vcpuOrder[i][j]
				}
			}
			return SaveLiveDesc(s, s.Desc)
		}
		if !isHotPlug {
			return SaveLiveDesc(s, s.Desc)
		}
	}

	guestPid := s.GetPid()
	if guestPid <= 0 {
		return errors.Errorf("guest not running? pid %d", guestPid)
	}
	numaMapPath := fmt.Sprintf("/proc/%d/numa_maps", guestPid)
	for {
		if !fileutils2.Exists(numaMapPath) {
			return errors.Errorf("guest not running? pid %d", guestPid)
		}
		// wait hugepage mem allocate
		if s.Monitor != nil && s.Monitor.IsConnected() {
			break
		}
		time.Sleep(time.Millisecond * 300)
	}

	content, err := fileutils2.FileGetContents(numaMapPath)
	if err != nil {
		return errors.Wrap(err, "read numa_maps")
	}

	readNodeAllocateMap := map[int]int{}
	numaNodeRegex := regexp.MustCompile(`^N[0-9]+=[0-9]+$`)
	for _, line := range strings.Split(content, "\n") {
		if idx := strings.Index(line, "hugepages"); idx < 0 {
			continue
		}
		if idx := strings.Index(line, keywords); idx < 0 {
			continue
		}

		// ... huge dirty=15 N0=3 N1=5 N2=5 N3=2 kernelpagesize_kB=1048576
		segs := strings.Split(line, " ")
		for _, seg := range segs {
			if !numaNodeRegex.MatchString(seg) {
				continue
			}
			log.Infof("hugepages segs %v", seg)
			nodeAllocate := strings.Split(seg[1:], "=")
			if len(nodeAllocate) != 2 {
				continue
			}
			node, _ := strconv.Atoi(nodeAllocate[0])
			size, _ := strconv.Atoi(nodeAllocate[1])
			if _, ok := readNodeAllocateMap[node]; !ok {
				readNodeAllocateMap[node] = 0
			}
			readNodeAllocateMap[node] += size * 1024
		}
	}
	log.Infof("read node allocate map %v", readNodeAllocateMap)

	s.manager.cpuSet.Lock.Lock()
	defer s.manager.cpuSet.Lock.Unlock()
	nodeNumaCpus := s.manager.cpuSet.setNumaNodes(readNodeAllocateMap, s.Desc.Cpu)

	var cpuNumaPin = make([]*desc.SCpuNumaPin, 0)
	for nodeId, numaCpus := range nodeNumaCpus {
		unodeId := uint16(nodeId)
		vcpuPin := make([]desc.SVCpuPin, len(numaCpus.Cpuset))
		for i := range numaCpus.Cpuset {
			vcpuPin[i].Pcpu = numaCpus.Cpuset[i]
		}

		memPin := &desc.SCpuNumaPin{
			SizeMB:    numaCpus.MemSizeKB / 1024, // MB
			NodeId:    &unodeId,
			VcpuPin:   vcpuPin,
			Unregular: numaCpus.Unregular,
		}
		cpuNumaPin = append(cpuNumaPin, memPin)
	}

	if len(s.Desc.CpuNumaPin) > 0 { // hotplug mems
		s.Desc.CpuNumaPin = append(s.Desc.CpuNumaPin, cpuNumaPin...)
		return SaveLiveDesc(s, s.Desc)
	}

	if len(vcpuOrder) > 0 {
		for i := range cpuNumaPin {
			for j := range cpuNumaPin[i].VcpuPin {
				cpuNumaPin[i].VcpuPin[j].Vcpu = vcpuOrder[i][j]
			}
		}
	}

	s.Desc.CpuNumaPin = cpuNumaPin
	return SaveLiveDesc(s, s.Desc)
}

func (s *SKVMGuestInstance) initLiveDescFromSourceGuest(srcDesc *desc.SGuestDesc) error {
	srcDesc.SGuestProjectDesc = s.SourceDesc.SGuestProjectDesc
	srcDesc.SGuestRegionDesc = s.SourceDesc.SGuestRegionDesc
	srcDesc.SGuestControlDesc = s.SourceDesc.SGuestControlDesc
	srcDesc.SGuestMetaDesc = s.SourceDesc.SGuestMetaDesc
	for i := 0; i < len(srcDesc.Cdroms); i++ {
		if i == len(s.SourceDesc.Cdroms) {
			break
		}
		srcDesc.Cdroms[i].Path = s.SourceDesc.Cdroms[i].Path
	}
	for i := 0; i < len(srcDesc.Disks); i++ {
		for j := 0; j < len(s.SourceDesc.Disks); j++ {
			if srcDesc.Disks[i].Index == s.SourceDesc.Disks[j].Index {
				numQueues := srcDesc.Disks[i].NumQueues
				var targetStorage string
				if srcDesc.Disks[i].TargetStorageId != "" && storageman.GetManager().GetStorage(srcDesc.Disks[i].TargetStorageId) != nil {
					targetStorage = srcDesc.Disks[i].TargetStorageId
				}

				srcDesc.Disks[i].GuestdiskJsonDesc = s.SourceDesc.Disks[j].GuestdiskJsonDesc
				srcDesc.Disks[i].NumQueues = numQueues
				if targetStorage != "" {
					srcDesc.Disks[i].StorageId = targetStorage
					srcDesc.Disks[i].TargetStorageId = ""
				}

			}
		}
	}
	for i := 0; i < len(srcDesc.Nics); i++ {
		var numQueues, vectors int
		for j := 0; j < len(s.SourceDesc.Nics); j++ {
			if srcDesc.Nics[i].Index == s.SourceDesc.Nics[j].Index {
				numQueues = srcDesc.Nics[i].NumQueues
				if srcDesc.Nics[i].Vectors != nil {
					vectors = *srcDesc.Nics[i].Vectors
				}

				srcDesc.Nics[i].GuestnetworkJsonDesc = s.SourceDesc.Nics[j].GuestnetworkJsonDesc
				break
			}
		}

		if err := s.generateNicScripts(srcDesc.Nics[i]); err != nil {
			return errors.Wrapf(err, "generateNicScripts for nic: %v", srcDesc.Nics[i])
		}
		srcDesc.Nics[i].NumQueues = numQueues
		if vectors > 0 {
			srcDesc.Nics[i].Vectors = &vectors
		}
		srcDesc.Nics[i].UpscriptPath = s.getNicUpScriptPath(srcDesc.Nics[i])
		srcDesc.Nics[i].DownscriptPath = s.getNicDownScriptPath(srcDesc.Nics[i])
	}

	var cpuNumaPin []*desc.SCpuNumaPin
	if len(s.Desc.CpuNumaPin) > 0 {
		// cpu numa pin allocated by controller
		cpuNumaPin = s.Desc.CpuNumaPin
	} else {
		// allocate cpu numa pin local
		nodeNumaCpus, err := s.manager.cpuSet.AllocCpusetWithNodeCount(int(srcDesc.Cpu), srcDesc.Mem*1024, srcDesc.MemDesc.GuestNumaNodeCount(), s.GetId())
		if err != nil {
			return errors.Wrap(err, "AllocCpusetWithNodeCount")
		}

		var cpus = make([]int, 0)
		cpuNumaPin = make([]*desc.SCpuNumaPin, 0)
		for nodeId, numaCpus := range nodeNumaCpus {
			if s.manager.hostagentNumaAllocate {
				unodeId := uint16(nodeId)
				vcpuPin := make([]desc.SVCpuPin, len(numaCpus.Cpuset))
				for i := range numaCpus.Cpuset {
					vcpuPin[i].Pcpu = numaCpus.Cpuset[i]
				}

				memPin := &desc.SCpuNumaPin{
					SizeMB:    numaCpus.MemSizeKB / 1024, // MB
					NodeId:    &unodeId,
					VcpuPin:   vcpuPin,
					Unregular: numaCpus.Unregular,
				}
				cpuNumaPin = append(cpuNumaPin, memPin)
			}
			cpus = append(cpus, numaCpus.Cpuset...)
		}

		if s.manager.hostagentNumaAllocate {
			// reset origin cpu numa pin
			srcDesc.VcpuPin = nil
			srcDesc.CpuNumaPin = nil
		} else {
			// if host not enable cpu numa pin
			if scpuset, ok := srcDesc.Metadata[api.VM_METADATA_CGROUP_CPUSET]; ok {
				s.manager.cpuSet.Lock.Lock()
				s.manager.cpuSet.ReleaseCpus(cpus, int(srcDesc.Cpu))
				s.manager.cpuSet.Lock.Unlock()

				cpusetJson, err := jsonutils.ParseString(scpuset)
				if err != nil {
					log.Errorf("failed parse server %s cpuset %s: %s", s.Id, scpuset, err)
					return errors.Errorf("failed parse server %s cpuset %s: %s", s.Id, scpuset, err)
				}
				input := new(api.ServerCPUSetInput)
				err = cpusetJson.Unmarshal(input)
				if err != nil {
					log.Errorf("failed unmarshal server %s cpuset %s", s.Id, err)
					return errors.Errorf("failed unmarshal server %s cpuset %s", s.Id, err)
				}
				cpus = input.CPUS
			}

			srcDesc.VcpuPin = []desc.SCpuPin{
				{
					Vcpus: fmt.Sprintf("0-%d", srcDesc.Cpu-1),
					Pcpus: cpuset.NewCPUSet(cpus...).String(),
				},
			}
			for i := range srcDesc.CpuNumaPin {
				srcDesc.CpuNumaPin[i].Unregular = true
			}
		}
	}

	if len(cpuNumaPin) > 0 {
		if srcDesc.MemDesc.Mem != nil {
			srcDesc.MemDesc.Mem.SMemDesc.SetHostNodes(int(*cpuNumaPin[0].NodeId))
			for i := range srcDesc.MemDesc.Mem.Mems {
				srcDesc.MemDesc.Mem.Mems[i].SetHostNodes(int(*cpuNumaPin[i+1].NodeId))
			}
		}
		srcDesc.CpuNumaPin = cpuNumaPin
	} else {
		if srcDesc.MemDesc.Mem != nil {
			srcDesc.MemDesc.Mem.SMemDesc.SetHostNodes(-1)
			for i := range srcDesc.MemDesc.Mem.Mems {
				srcDesc.MemDesc.Mem.Mems[i].SetHostNodes(-1)
			}
		}
	}

	s.Desc = srcDesc
	err := s.loadGuestPciAddresses()
	if err != nil {
		return errors.Wrap(err, "initLiveDescFromSourceGuest")
	}
	return SaveLiveDesc(s, srcDesc)
}

func (s *SKVMGuestInstance) IsStopping() bool {
	return s.stopping
}

func (s *SKVMGuestInstance) getStateFilePathRootPrefix() string {
	return path.Join(s.HomeDir(), STATE_FILE_PREFIX)
}

func (s *SKVMGuestInstance) GetStateFilePath(version string) string {
	p := s.getStateFilePathRootPrefix()
	if version != "" {
		p = fmt.Sprintf("%s_%s", p, version)
	}
	return p
}

func (s *SKVMGuestInstance) getKickstartTmpDir() string {
	return path.Join(s.HomeDir(), "kickstart")
}

func (s *SKVMGuestInstance) getQemuLogPath() string {
	return path.Join(s.HomeDir(), "qemu.log")
}

func (s *SKVMGuestInstance) generateScreenDumpPath() string {
	return path.Join(s.HomeDir(), fmt.Sprintf("%s.%d", s.GetId(), time.Now().Unix()))
}

func (s *SKVMGuestInstance) RecycleDir() string {
	return path.Join(s.manager.ServersPath, "recycle")
}

func (s *SKVMGuestInstance) GetPidFilePath() string {
	return path.Join(s.HomeDir(), "pid")
}

func (s *SKVMGuestInstance) GetVncFilePath() string {
	return path.Join(s.HomeDir(), "vnc")
}

func (s *SKVMGuestInstance) getEncryptKeyPath() string {
	return path.Join(s.HomeDir(), "key")
}

func (s *SKVMGuestInstance) getEncryptKeyId() string {
	return s.Desc.EncryptKeyId
}

func (s *SKVMGuestInstance) isEncrypted() bool {
	return len(s.getEncryptKeyId()) > 0
}

func (s *SKVMGuestInstance) getEncryptKey(ctx context.Context, userCred mcclient.TokenCredential) (apis.SEncryptInfo, error) {
	ret := apis.SEncryptInfo{}
	encKeyId := s.getEncryptKeyId()
	if len(encKeyId) > 0 {
		if userCred == nil {
			return ret, errors.Wrap(httperrors.ErrUnauthorized, "no credential to fetch encrypt key")
		}
		session := auth.GetSession(ctx, userCred, consts.GetRegion())
		secKey, err := identity_modules.Credentials.GetEncryptKey(session, encKeyId)
		if err != nil {
			return ret, errors.Wrap(err, "GetEncryptKey")
		}
		ret.Id = secKey.KeyId
		ret.Name = secKey.KeyName
		ret.Key = secKey.Key
		ret.Alg = secKey.Alg
		return ret, nil
	}
	return ret, nil
}

func (s *SKVMGuestInstance) saveEncryptKeyFile(key string) error {
	return fileutils2.FilePutContents(s.getEncryptKeyPath(), key, false)
}

func (s *SKVMGuestInstance) getOriginId() string {
	if s.Desc == nil {
		return ""
	}
	return s.Desc.Metadata["__origin_id"]
}

func (s *SKVMGuestInstance) isImportFromLibvirt() bool {
	return s.getOriginId() != ""
}

func (s *SKVMGuestInstance) GetPid() int {
	return s.getPid(s.GetPidFilePath(), s.getOriginId())
}

/*
pid -> running qemu's pid
-1 -> pid file does not exists
-2 -> pid file ok but content does not match any qemu process
*/
func (s *SKVMGuestInstance) getPid(pidFile, uuid string) int {
	if !fileutils2.Exists(pidFile) {
		return -1
	}
	pidStr, err := fileutils2.FileGetContents(pidFile)
	if err != nil {
		log.Errorf("Get pid file %s error %s: %s", pidFile, s.GetName(), err)
		return -2
	}
	pidStr = strings.TrimSpace(pidStr)
	pid := s.findPid(strings.Split(pidStr, "\n"), uuid)
	if len(pid) > 0 && regutils.MatchInteger(pid) {
		v, _ := strconv.ParseInt(pid, 10, 0)
		return int(v)
	}
	return -2
}

func (s *SKVMGuestInstance) findPid(pids []string, uuid string) string {
	if len(pids) == 0 {
		return ""
	}
	for _, pid := range pids {
		pid := strings.TrimSpace(pid)
		if s.isSelfQemuPid(pid, uuid) {
			return pid
		}
	}
	return ""
}

func (s *SKVMGuestInstance) isSelfQemuPid(pid, uuid string) bool {
	if len(pid) == 0 {
		return false
	}
	cmdlineFile := fmt.Sprintf("/proc/%s/cmdline", pid)
	fi, err := os.Stat(cmdlineFile)
	if err != nil {
		return false
	}
	if !fi.Mode().IsRegular() {
		return false
	}
	cmdline, err := ioutil.ReadFile(cmdlineFile)
	if err != nil {
		log.Warningf("IsSelfQemuPid Read File %s error %s", cmdlineFile, err)
		return false
	}
	return s.isSelfCmdline(string(cmdline), uuid)
}

func (s *SKVMGuestInstance) isSelfCmdline(cmdline, uuid string) bool {
	return (strings.Index(cmdline, "qemu-system") >= 0 ||
		strings.Index(cmdline, "qemu-kvm") >= 0) &&
		strings.Index(cmdline, uuid) >= 0
}

func (s *SKVMGuestInstance) GetRescueDirPath() string {
	if s.manager.host.IsAarch64() {
		return path.Join("/opt/cloud/host-deployer/yunionos/aarch64")
	} else if s.manager.host.IsRiscv64() {
		return path.Join("/opt/cloud/host-deployer/yunionos/riscv64")
	} else {
		return path.Join("/opt/cloud/host-deployer/yunionos/x86_64")
	}
}

func (s *SKVMGuestInstance) LoadDesc() error {
	if err := LoadDesc(s); err != nil {
		return errors.Wrap(err, "LoadDesc")
	}

	if s.IsRunning() {
		if len(s.Desc.PCIControllers) > 0 {
			if err := s.loadGuestPciAddresses(); err != nil {
				log.Errorf("failed load guest %s pci addresses %s", s.GetName(), err)
				if len(s.Desc.AnonymousPCIDevs) > 0 {
					s.Desc = s.SourceDesc
					s.pciUninitialized = true
				} else {
					return err
				}
			}
		} else {
			s.pciUninitialized = true
		}
	}

	return nil
}

func (s *SKVMGuestInstance) PostLoad(m *SGuestManager) error {
	if s.needSyncStreamDisks {
		go s.sendStreamDisksComplete(context.Background())
	}
	return LoadGuestCpuset(m, s)
}

func (s *SKVMGuestInstance) IsDirtyShotdown() bool {
	return s.GetPid() == -2
}

func (s *SKVMGuestInstance) DirtyServerRequestStart() {
	var body = jsonutils.NewDict()
	body.Set("guest_id", jsonutils.NewString(s.Id))
	body.Set("host_id", jsonutils.NewString(s.Desc.HostId))
	_, err := modules.Servers.PerformClassAction(
		hostutils.GetComputeSession(context.Background()), "dirty-server-start", body)
	if err != nil {
		log.Errorf("Dirty server request start error %s: %s", s.GetName(), err)
	}
}

func (s *SKVMGuestInstance) fuseMount(encryptInfo *apis.SEncryptInfo) error {
	disks := s.Desc.Disks
	for i := 0; i < len(disks); i++ {
		if disks[i].MergeSnapshot && len(disks[i].Url) > 0 {
			disk, err := storageman.GetManager().GetDiskByPath(disks[i].Path)
			if err != nil {
				return errors.Wrapf(err, "GetDiskByPath(%s)", disks[i].Path)
			}
			storage := disk.GetStorage()
			mntPath := path.Join(storage.GetFuseMountPath(), disk.GetId())
			if err := procutils.NewCommand("mountpoint", mntPath).Run(); err == nil {
				// fetcherfs is mounted
				continue
			}
			tmpdir := storage.GetFuseTmpPath()
			err = fuseutils.MountFusefs(
				options.HostOptions.FetcherfsPath, disks[i].Url, tmpdir,
				auth.GetTokenString(), mntPath,
				options.HostOptions.FetcherfsBlockSize,
				encryptInfo,
			)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *SKVMGuestInstance) asyncScriptStart(ctx context.Context, params interface{}) (jsonutils.JSONObject, error) {
	data, ok := params.(*jsonutils.JSONDict)
	if !ok {
		return nil, hostutils.ParamsError
	}

	var err error
	var encryptInfo *apis.SEncryptInfo
	if data.Contains("encrypt_info") {
		encryptInfo = new(apis.SEncryptInfo)
		data.Unmarshal(encryptInfo, "encrypt_info")
	}
	//err = s.fuseMount(encryptInfo)
	//if err != nil {
	//	return nil, errors.Wrap(err, "fuse mount")
	//}

	var vcpuOrder = make([][]int, 0)
	isMigrate := jsonutils.QueryBoolean(data, "need_migrate", false)
	if isMigrate {
		var sourceDesc = new(desc.SGuestDesc)
		err = data.Unmarshal(sourceDesc, "src_desc")
		if err != nil {
			return nil, errors.Wrap(err, "unmarshal src desc")
		}
		for i := range sourceDesc.CpuNumaPin {
			vcpus := make([]int, 0)
			for j := range sourceDesc.CpuNumaPin[i].VcpuPin {
				vcpus = append(vcpus, sourceDesc.CpuNumaPin[i].VcpuPin[j].Vcpu)
			}
			vcpuOrder = append(vcpuOrder, vcpus)
		}
		err = s.initLiveDescFromSourceGuest(sourceDesc)
	} else {
		err = s.updateGuestDesc(data)
	}

	// init live migrate listen port
	if isMigrate || s.Desc.IsSlave {
		migratePort := s.manager.GetLiveMigrateFreePort()
		defer s.manager.unsetPort(migratePort)
		migratePortInt64 := int64(migratePort)
		s.LiveMigrateDestPort = &migratePortInt64
		log.Infof("backup guest alloc dest port %v", s.LiveMigrateDestPort)
	}

	if err != nil {
		if ctx != nil && len(appctx.AppContextTaskId(ctx)) >= 0 {
			hostutils.TaskFailed(ctx, fmt.Sprintf("Async start server failed: %s", err))
		}
		return nil, errors.Wrap(err, "asyncScriptStart init desc")
	}

	//hostbridge.CleanDeletedPorts(options.HostOptions.BridgeDriver)
	time.Sleep(100 * time.Millisecond)

	var isStarted, tried = false, 0
	for !isStarted && tried < MAX_TRY {
		tried += 1

		vncPort := s.manager.GetFreeVncPort()
		defer s.manager.unsetPort(vncPort)
		log.Infof("Use vnc port %d", vncPort)
		if err = s.saveVncPort(vncPort); err != nil {
			goto finally
		} else {
			data.Set("vnc_port", jsonutils.NewInt(int64(vncPort)))
		}

		if tried > 1 && s.manager.hostagentNumaAllocate {
			if err = s.reallocateNumaNodes(isMigrate); err != nil {
				log.Errorf("failed fix numa allocated mems %s", err)
				goto finally
			}
		}

		err = s.saveScripts(data)
		if err != nil {
			goto finally
		} else {
			err = s.scriptStart(ctx)
			if err == nil {
				isStarted = true
			} else {
				// call script stop if guest start failed
				s.scriptStop()
			}
		}

	finally:
		if !isStarted {
			log.Errorf("Start VM failed %s: %s", s.GetName(), err)
			time.Sleep(time.Duration(1<<uint(tried-1)) * time.Second)
		} else {
			if s.manager.hostagentNumaAllocate {
				if err = s.validateNumaAllocated(s.Desc.Uuid, isMigrate, false, vcpuOrder); err != nil {
					log.Errorf("VM %s validateNumaAllocated: %s", s.GetName(), err)
					isStarted = false
					s.scriptStop()
					continue
				}
			}
			log.Infof("VM started %s ...", s.GetName())
		}
	}

	// is on_async_script_start
	if isStarted {
		log.Infof("Async start server %s success!", s.GetName())
		s.syncMeta = s.CleanImportMetadata()
		return nil, nil
	}
	// release guest acquired cpu mems on guest start failed
	ReleaseGuestCpuset(s.manager, s)
	log.Errorf("Async start server %s failed: %s!!!", s.GetName(), err)
	if ctx != nil && len(appctx.AppContextTaskId(ctx)) >= 0 {
		hostutils.TaskFailed(ctx, fmt.Sprintf("Async start server failed: %s", err))
	}
	//needMigrate := jsonutils.QueryBoolean(data, "need_migrate", false)
	//// do not syncstatus if need_migrate
	//if !needMigrate {
	//	s.SyncStatus("")
	//}
	return nil, err
}

func (s *SKVMGuestInstance) saveScripts(data *jsonutils.JSONDict) error {
	startScript, err := s.generateStartScript(data)
	if err != nil {
		return err
	}

	if err = fileutils2.FilePutContents(s.GetStartScriptPath(), startScript, false); err != nil {
		return err
	}

	if jsonutils.QueryBoolean(data, "sync_qemu_cmdline", false) {
		cmdline, err := s.getQemuCmdlineFromContent(startScript)
		if err != nil {
			log.Errorf("failed parse cmdline from start script: %s", err)
		} else {
			s.SyncQemuCmdline(cmdline)
		}
	}

	launcher := fmt.Sprintf(guestLauncher, s.GetStartScriptPath(), s.GetStateFilePath(""), s.LogFilePath())
	if err := fileutils2.FilePutContents(s.pyLauncherPath(), launcher, false); err != nil {
		return errors.Wrap(err, "generate guest launcher")
	}

	stopScript := s.generateStopScript(data)
	return fileutils2.FilePutContents(s.GetStopScriptPath(), stopScript, false)
}

func (s *SKVMGuestInstance) GetStartScriptPath() string {
	return path.Join(s.HomeDir(), "startvm")
}

func (s *SKVMGuestInstance) GetStopScriptPath() string {
	return path.Join(s.HomeDir(), "stopvm")
}

func (s *SKVMGuestInstance) ImportServer(pendingDelete bool) {
	// verify host_id consistency
	if s.Desc.HostId != hostinfo.Instance().HostId {
		// fix host_id
		s.Desc.HostId = hostinfo.Instance().HostId
		SaveLiveDesc(s, s.Desc)
	}

	s.manager.SaveServer(s.Id, s)
	s.manager.RemoveCandidateServer(s)

	if s.IsDirtyShotdown() && !pendingDelete {
		log.Infof("Server dirty shutdown or a daemon %s", s.GetName())

		if len(s.GetNeedMergeBackingFileDiskIndexs()) > 0 {
			go s.DirtyServerRequestStart()
		} else if s.Desc.IsMaster {
			go s.SyncStatus("Server dirty shutdown")
		} else if s.Desc.IsSlave {
			go s.DirtyServerRequestStart()
		} else {
			s.StartGuest(context.Background(), auth.AdminCredential(), jsonutils.NewDict())
		}
		return
	}
	if s.IsRunning() {
		log.Infof("%s is running, pending_delete=%t", s.GetName(), pendingDelete)
		if !pendingDelete {
			s.StartMonitor(context.Background(), nil, false)
		}
	} else if s.IsDaemon() {
		s.StartGuest(context.Background(), nil, jsonutils.NewDict())
	} else {
		var action = "stopped"
		if s.IsSuspend() {
			action = "suspend"
		}
		log.Infof("%s is %s, pending_delete=%t", s.GetName(), action, pendingDelete)
		s.SyncStatus("")
	}
}

func (s *SKVMGuestInstance) IsRunning() bool {
	return s.GetPid() > 0
}

func (s *SKVMGuestInstance) IsStopped() bool {
	return !s.IsRunning()
}

func (s *SKVMGuestInstance) IsSuspend() bool {
	if !s.IsRunning() && len(s.ListStateFilePaths()) > 0 {
		return true
	}
	return false
}

func (s *SKVMGuestInstance) IsMonitorAlive() bool {
	return s.Monitor != nil && s.Monitor.IsConnected()
}

// func (s *SKVMGuestInstance) ListStateFilePaths() []string {
// 	files, err := ioutil.ReadDir(s.HomeDir())
// 	if err == nil {
// 		var ret = make([]string, 0)
// 		for i := 0; i < len(files); i++ {
// 			if strings.HasPrefix(files[i].Name(), STATE_FILE_PREFIX) {
// 				ret = append(ret, files[i].Name())
// 			}
// 		}
// 		return ret
// 	}
// 	return nil
// }

func (s *SKVMGuestInstance) onImportGuestMonitorDisConnect(err error) {
	log.Infof("Import Guest %s monitor disconnect reason: %v", s.Id, err)
	s.SyncStatus(fmt.Sprintf("import guest monitor disconnect %v", err))

	// clean import pid file
	if s.GetPid() == -2 {
		spath := s.GetPidFilePath()
		if fileutils2.Exists(spath) {
			os.Remove(spath)
		}
	}
}

func (s *SKVMGuestInstance) onImportGuestMonitorTimeout(ctx context.Context, err error) {
	log.Errorf("Import guest %s monitor connect timeout: %s", s.Id, err)
	// clean import pid file
	if s.GetPid() == -2 {
		spath := s.GetPidFilePath()
		if fileutils2.Exists(spath) {
			os.Remove(spath)
		}
	}
}

func (s *SKVMGuestInstance) onImportGuestMonitorConnected(ctx context.Context) {
	log.Infof("Guest %s Monitor connect success", s.Id)
	s.Monitor.GetVersion(func(version string) {
		log.Infof("Guest %s qemu version %s", s.Id, version)
		s.QemuVersion = version
		meta := jsonutils.NewDict()
		meta.Set(api.VM_METADATA_HOTPLUG_CPU_MEM, jsonutils.NewString("disable"))
		meta.Set(api.VM_METADATA_HOT_REMOVE_NIC, jsonutils.NewString("disable"))
		meta.Set("__qemu_version", jsonutils.NewString(s.GetQemuVersionStr()))
		s.SyncMetadata(meta)
		s.SyncStatus("")
	})
}

func (s *SKVMGuestInstance) GetMonitorPath() string {
	return s.Desc.Metadata["__monitor_path"]
}

func (s *SKVMGuestInstance) StartMonitorWithImportGuestSocketFile(ctx context.Context, socketFile string, cb func()) error {
	var mon monitor.Monitor
	mon = monitor.NewQmpMonitor(
		s.GetName(),
		s.Id,
		s.onImportGuestMonitorDisConnect, // on monitor disconnect
		func(err error) { s.onImportGuestMonitorTimeout(ctx, err) }, // on monitor timeout
		func() {
			s.Monitor = mon
			s.onImportGuestMonitorConnected(ctx)
			if cb != nil {
				cb()
			}
		}, // on monitor connected
		s.onReceiveQMPEvent, // on reveive qmp event
	)
	return mon.ConnectWithSocket(socketFile, 0)
}

func (s *SKVMGuestInstance) StartMonitor(ctx context.Context, cb func(), isScriptStart bool) error {
	if s.GetQmpMonitorPort(-1) > 0 {
		var mon monitor.Monitor
		var onMonitorTimeout = func(err error) {
			if isScriptStart {
				if ctx != nil && len(appctx.AppContextTaskId(ctx)) >= 0 {
					hostutils.TaskFailed(ctx, fmt.Sprintf("Async start server failed: %s", err))
				}
				s.forceScriptStop()
			} else {
				s.onMonitorTimeout(ctx, err)
			}
		}
		var onMonitorConnected = func() {
			s.Monitor = mon
			s.onMonitorConnected(ctx)
			if cb != nil {
				cb()
			}
		}
		mon = monitor.NewQmpMonitor(
			s.GetName(), s.Id,
			s.onMonitorDisConnect, // on monitor disconnect
			onMonitorTimeout,      // on monitor timeout
			onMonitorConnected,    // on monitor connected
			s.onReceiveQMPEvent,   // on receive qmp event
		)
		err := mon.Connect("127.0.0.1", s.GetQmpMonitorPort(-1))
		if err != nil {
			mon = nil
			log.Errorf("Guest %s qmp monitor connect failed %s, something wrong", s.GetName(), err)
			return errors.Errorf("connect qmp monitor: %s", err)
		}
		return nil
	} else if monitorPath := s.GetMonitorPath(); len(monitorPath) > 0 {
		return s.StartMonitorWithImportGuestSocketFile(ctx, monitorPath, cb)
	} else {
		log.Warningf("Guest %s start monitor failed, can't get qmp monitor port or monitor path", s.Id)
		return errors.Errorf("Guest %s start monitor failed, can't get qmp monitor port or monitor path", s.Id)
	}
}

func (s *SKVMGuestInstance) onReceiveQMPEvent(event *monitor.Event) {
	switch event.Event {
	case `"BLOCK_JOB_READY"`, `"BLOCK_JOB_COMPLETED"`:
		s.eventBlockJobReady(event)
	case `"BLOCK_JOB_ERROR"`:
		s.eventBlockJobError(event)
	case `"GUEST_PANICKED"`:
		s.eventGuestPaniced(event)
	case `"STOP"`:
		s.eventGuestStop()
	case `"QUORUM_REPORT_BAD"`:
		s.eventQuorumReportBad(event)
	case `"MIGRATION"`:
		s.eventMigration(event)
	}
}

func (s *SKVMGuestInstance) eventMigration(event *monitor.Event) {
	if s.MigrateTask == nil {
		return
	}

	status, ok := event.Data["status"]
	if !ok {
		return
	}
	if status == "pre-switchover" {
		// migrating complete
		s.MigrateTask.onMigrateReceivedPreSwitchoverEvent()
		hostutils.UpdateServerProgress(context.Background(), s.Id, 0.0, 0)
	} else if status == "completed" {
		s.MigrateTask.migrateComplete(nil)
	}
}

func (s *SKVMGuestInstance) eventBlockJobError(event *monitor.Event) {
	if s.MigrateTask != nil {
		s.MigrateTask.onMigrateReceivedBlockJobError(event.String())
	} else {
		s.SyncMirrorJobFailed(event.String())
	}
}

func (s *SKVMGuestInstance) eventGuestStop() {
	// do nothing
}

func (s *SKVMGuestInstance) eventQuorumReportBad(event *monitor.Event) {
	if !atomic.CompareAndSwapInt32(&s.quorumFailed, 0, 1) {
		return
	}

	disks := s.Desc.Disks
	for i := 0; i < len(disks); i++ {
		diskIndex := disks[i].Index
		drive := fmt.Sprintf("drive_%d", diskIndex)
		node := fmt.Sprintf("node_%d", diskIndex)
		child := fmt.Sprintf("children.%d", s.getQuorumChildIndex())
		s.Monitor.XBlockdevChange(drive, "", child, func(res string) {
			if len(res) > 0 {
				log.Errorf("On QUORUM_REPORT_BAD failed remove child %s for parent %s: %s", drive, node, res)
				return
			}
			s.Monitor.DriveDel(node, func(res string) {
				if len(res) > 0 {
					log.Errorf("On QUORUM_REPORT_BAD failed remove drive %s: %s", node, res)
					return
				}
			})
		})
	}

	s.SyncMirrorJobFailed(event.String())
}

func (s *SKVMGuestInstance) eventGuestPaniced(event *monitor.Event) {
	// qemu runc state event source qemu/src/qapi/run-state.json
	params := jsonutils.NewDict()
	if action, ok := event.Data["action"]; ok {
		sAction, _ := action.(string)
		params.Set("action", jsonutils.NewString(sAction))
	}
	if info, ok := event.Data["info"]; ok {
		params.Set("info", jsonutils.Marshal(info))
	}

	screenDumpPath := s.generateScreenDumpPath()
	screenDumpName := filepath.Base(screenDumpPath)

	c := make(chan struct{})
	s.Monitor.ScreenDump(screenDumpPath, func(res string) {
		log.Infof("qmp screendump res %s", res)
		if fileutils2.Exists(screenDumpPath) {
			log.Infof("screendump success at %s", screenDumpPath)
			_, err := s3.Put(context.Background(), screenDumpPath, screenDumpName, 50, 4, nil)
			if err != nil {
				log.Errorf("faild put screenDumpPath %s to s3 %s", screenDumpPath, err)
			} else {
				screenDumpInfo := api.SGuestScreenDumpInfo{
					S3AccessKey:  options.HostOptions.S3AccessKey,
					S3SecretKey:  options.HostOptions.S3SecretKey,
					S3Endpoint:   options.HostOptions.S3Endpoint,
					S3BucketName: options.HostOptions.S3BucketName,
					S3ObjectName: screenDumpName,
					S3UseSSL:     options.HostOptions.S3UseSSL,
				}
				params.Set("screen_dump_info", jsonutils.Marshal(screenDumpInfo))
				log.Infof("put screendump %s success", screenDumpName)
				os.Remove(screenDumpPath)
			}
		}
		c <- struct{}{}
	})
	// wait screen dump
	select {
	case <-time.After(time.Second * 5):
		log.Errorf("ScreenDump no response after 5 seconds")
	case <-c:
		break
	}

	params.Set("event", jsonutils.NewString(strings.Trim(event.Event, "\"")))
	_, err := modules.Servers.PerformAction(
		hostutils.GetComputeSession(context.Background()),
		s.GetId(), "event", params)
	if err != nil {
		log.Errorf("Server %s send event guest paniced got error %s", s.GetId(), err)
	}
}

func (s *SKVMGuestInstance) eventBlockJobReady(event *monitor.Event) {
	if !s.IsSlave() {
		return
	}

	itype, ok := event.Data["type"]
	if !ok {
		log.Errorf("block job missing event type")
		return
	}
	stype, _ := itype.(string)
	if stype != "mirror" && stype != "stream" {
		return
	}
	iDevice, ok := event.Data["device"]
	if !ok {
		return
	}
	device := iDevice.(string)
	if !strings.HasPrefix(device, "drive_") {
		return
	}
	disks := s.Desc.Disks
	diskIndex, err := strconv.Atoi(device[len("drive_"):])
	if err != nil || diskIndex < 0 || diskIndex >= len(disks) {
		log.Errorf("failed get disk from index %d", diskIndex)
		return
	}
	var diskId, diskPath, diskUrl string
	var mergeSnapshotId string
	var mergeSnapshots bool
	for i := 0; i < len(disks); i++ {
		index := disks[i].Index
		if index == int8(diskIndex) {
			diskId = disks[i].DiskId
			diskPath = disks[i].Path
			diskUrl = disks[i].Url
			mergeSnapshots = disks[i].MergeSnapshot
			mergeSnapshotId = disks[i].SnapshotId
		}
	}
	if len(diskId) == 0 {
		log.Errorf("failed find disk %s", device)
		return
	}

	disk, err := storageman.GetManager().GetDiskByPath(diskPath)
	if err != nil {
		log.Errorf("eventBlockJobReady failed get disk %s", diskPath)
		return
	}
	if mergeSnapshots {
		disk.PostCreateFromRemoteHostImage(diskUrl, mergeSnapshotId)
	}
	blockJobCount := s.BlockJobsCount()
	if blockJobCount == 0 {
		for {
			_, err := modules.Servers.PerformAction(
				hostutils.GetComputeSession(context.Background()), s.GetId(), "slave-block-stream-ready", nil,
			)
			if err != nil {
				log.Errorf("onReceiveQMPEvent sync slave block stream ready error: %s", err)
				time.Sleep(3 * time.Second)
			} else {
				break
			}
		}
	}
}

func (s *SKVMGuestInstance) QgaPath() string {
	return path.Join(s.HomeDir(), "qga.sock")
}

func (s *SKVMGuestInstance) InitQga() error {
	guestAgent, err := qga.NewQemuGuestAgent(s.Id, s.QgaPath())
	if err != nil {
		return err
	}
	s.guestAgent = guestAgent
	return nil
}

func (s *SKVMGuestInstance) SyncMirrorJobFailed(reason string) {
	params := jsonutils.NewDict()
	params.Set("reason", jsonutils.NewString(reason))
	_, err := modules.Servers.PerformAction(
		hostutils.GetComputeSession(context.Background()),
		s.GetId(), "block-stream-failed", params,
	)
	if err != nil {
		log.Errorf("Server %s perform block-stream-failed got error %s", s.GetId(), err)
	}
}

func (s *SKVMGuestInstance) onMonitorConnected(ctx context.Context) {
	log.Infof("Monitor connected ...")
	s.Monitor.GetVersion(func(v string) {
		s.onGetQemuVersion(ctx, v)
	})

	s.startKickstartMonitorIfNeeded()
}

func (s *SKVMGuestInstance) setDestMigrateTLS(ctx context.Context, data *jsonutils.JSONDict) {
	s.Monitor.ObjectAdd("tls-creds-x509", map[string]string{
		"dir":         s.getPKIDirPath(),
		"endpoint":    "server",
		"id":          "tls0",
		"verify-peer": "no",
	}, func(res string) {
		if strings.Contains(strings.ToLower(res), "error") {
			hostutils.TaskFailed(ctx, fmt.Sprintf("Migrate add tls-creds-x509 object server tls0 error: %s", res))
			return
		}
		s.Monitor.MigrateSetParameter("tls-creds", "tls0", func(res string) {
			if strings.Contains(strings.ToLower(res), "error") {
				hostutils.TaskFailed(ctx, fmt.Sprintf("Migrate set tls-creds tls0 error: %s", res))
				return
			}
			s.startMigrateIncoming(ctx, data)
		})
	})
}

func (s *SKVMGuestInstance) startMigrateIncoming(ctx context.Context, data *jsonutils.JSONDict) {
	port, _ := data.Int("live_migrate_dest_port")
	address := fmt.Sprintf("tcp:0:%d", port)
	s.Monitor.MigrateIncoming(address, func(res string) {
		if strings.Contains(strings.ToLower(res), "error") {
			hostutils.TaskFailed(ctx, fmt.Sprintf("Migrate set incoming %q error: %s", address, res))
			return
		}
		hostutils.TaskComplete(ctx, data)
	})
}

func (s *SKVMGuestInstance) migrateEnableMultifd() error {
	// https://bugzilla.redhat.com/show_bug.cgi?id=1899442
	// Migration fails if both multifd and tls are enabled
	if version.LT(s.QemuVersion, "4.0.0") || s.LiveMigrateUseTls {
		return nil
	}
	var err = make(chan error)
	cb := func(res string) {
		if len(res) > 0 {
			err <- errors.Errorf("failed enable multifd %s", res)
		} else {
			err <- nil
		}
	}
	log.Infof("migrate dest guest enable multifd")
	s.Monitor.MigrateSetCapability("multifd", "on", cb)
	return <-err
}

func (s *SKVMGuestInstance) migrateStartNbdServer(nbdServerPort int) error {
	var err = make(chan error)
	onNbdServerStarted := func(res string) {
		if len(res) > 0 {
			err <- errors.Errorf("failed start nbd server %s", res)
		} else {
			err <- nil
		}
	}
	log.Infof("migrate dest guest start nbd server on %d", nbdServerPort)
	s.Monitor.StartNbdServer(nbdServerPort, true, true, onNbdServerStarted)
	return <-err
}

func (s *SKVMGuestInstance) onGetQemuVersion(ctx context.Context, version string) {
	s.QemuVersion = version
	log.Infof("Guest(%s) qemu version %s", s.Id, s.QemuVersion)
	if s.pciUninitialized {
		if err := s.collectGuestDescription(); err != nil {
			log.Errorf("failed init desc from existing guest: %s", err)
			s.syncStatusUnsync(fmt.Sprintf("failed init desc from existing guest: %s", err))
			return
		}
		s.pciUninitialized = false
	}
	s.guestRun(ctx)
}

func (s *SKVMGuestInstance) syncStatusUnsync(reason string) {
	statusInput := &apis.PerformStatusInput{
		Status:      api.VM_UNSYNC,
		Reason:      reason,
		PowerStates: GetPowerStates(s),
	}
	if _, err := hostutils.UpdateServerStatus(context.Background(), s.Id, statusInput); err != nil {
		log.Errorf("failed update guest status %s", err)
	}
}

func (s *SKVMGuestInstance) collectGuestDescription() error {
	var cpuList []monitor.HotpluggableCPU
	var err error
	if s.manager.host.IsX8664() {
		cpuList, err = s.getHotpluggableCPUList()
		if err != nil {
			return errors.Wrap(err, "get hotpluggable cpus")
		}
	}

	pciInfoList, err := s.getPciDevices()
	if err != nil {
		return errors.Wrap(err, "get pci devices")
	}
	memoryDevicesInfoList, err := s.getMemoryDevices()
	if err != nil {
		return errors.Wrap(err, "get memory devices")
	}
	memDevs, err := s.getMemoryDevs()
	if err != nil {
		return errors.Wrap(err, "query mem devs")
	}

	if s.Desc.Machine == "" {
		s.Desc.Machine = s.getMachine()
	}
	qtree := s.infoQtree()
	scsiNumQueues := s.getScsiNumQueues(qtree)
	for i := range s.Desc.Disks {
		// fix virtio disk driver num-queues
		if s.Desc.Disks[i].Driver == "virtio" {
			diskDriver := fmt.Sprintf("drive_%d", s.Desc.Disks[i].Index)
			numQueues := s.getDiskDriverNumQueues(qtree, diskDriver)
			log.Infof("disk driver %s num queues %d", diskDriver, numQueues)
			if numQueues > 0 {
				s.Desc.Disks[i].NumQueues = uint8(numQueues)
			}
		}
	}

	err = s.initGuestDescFromExistingGuest(
		cpuList, pciInfoList, memoryDevicesInfoList, memDevs, scsiNumQueues, qtree)
	if err != nil {
		return errors.Wrap(err, "failed init guest devices")
	}

	if err := SaveLiveDesc(s, s.Desc); err != nil {
		return errors.Wrap(err, "failed save live desc")
	}
	return nil
}

func (s *SKVMGuestInstance) syncVirtioDiskNumQueues() error {
	qtree := s.infoQtree()
	for i := range s.Desc.Disks {
		// fix virtio disk driver num-queues
		if s.Desc.Disks[i].Driver == "virtio" {
			diskDriver := fmt.Sprintf("drive_%d", s.Desc.Disks[i].Index)
			numQueues := s.getDiskDriverNumQueues(qtree, diskDriver)
			log.Infof("disk driver %s num queues %d", diskDriver, numQueues)
			if numQueues > 0 {
				s.Desc.Disks[i].NumQueues = uint8(numQueues)
			}
		}
	}
	return SaveLiveDesc(s, s.Desc)
}

func (s *SKVMGuestInstance) getHotpluggableCPUList() ([]monitor.HotpluggableCPU, error) {
	var res []monitor.HotpluggableCPU
	var errChan = make(chan error)
	cb := func(cpuList []monitor.HotpluggableCPU, err string) {
		if err != "" {
			errChan <- errors.Errorf("%s", err)
		} else {
			res = cpuList
			errChan <- nil
		}
	}
	s.Monitor.GetHotPluggableCpus(cb)
	err := <-errChan
	return res, err
}

func (s *SKVMGuestInstance) infoQtree() string {
	var qtreeChan = make(chan string)
	cb := func(qtree string) {
		qtreeChan <- qtree
	}
	s.Monitor.InfoQtree(cb)
	return <-qtreeChan
}

func getScsiNumQueuesQmp(output string) int64 {
	// if output is response from hmp, sep should use \r\n
	var lines = strings.Split(strings.TrimSuffix(output, "\r\n"), "\\r\\n")
	for i, line := range lines {
		line := strings.TrimSpace(line)
		if strings.HasPrefix(line, "dev: virtio-scsi-device") {
			if len(lines) <= i+1 {
				log.Errorf("failed parse num queues")
				return -1
			}
			line = strings.TrimSpace(lines[i+1])
			segs := strings.Split(line, " ")
			numQueue, err := strconv.ParseInt(segs[2], 10, 0)
			if err != nil {
				log.Errorf("failed parse num queue %s: %s", line, err)
				return -1
			} else {
				return numQueue
			}
		}
	}
	return -1
}

func (s *SKVMGuestInstance) getScsiNumQueues(qtree string) int64 {
	return getScsiNumQueuesQmp(qtree)
}

func (s *SKVMGuestInstance) getDiskDriverNumQueues(qtree, driver string) int64 {
	var lines = strings.Split(strings.TrimSuffix(qtree, "\r\n"), "\\r\\n")
	var currentIndentLevel = -1
	for _, line := range lines {
		trimmedLine := strings.TrimSpace(line)
		if trimmedLine == "" {
			continue
		}

		if currentIndentLevel > 0 {
			// disk has been found
			newIndentLevel := len(line) - len(trimmedLine)
			if newIndentLevel <= currentIndentLevel { // run out disk driver block
				break
			}
			if strings.HasPrefix(trimmedLine, "num-queues =") {
				segs := strings.Split(trimmedLine, " ")
				numQueue, err := strconv.ParseInt(segs[2], 10, 0)
				if err != nil {
					log.Errorf("failed parse num queue %s: %s", trimmedLine, err)
					return -1
				} else {
					return numQueue
				}
			} else {
				continue
			}
		}

		if strings.HasPrefix(trimmedLine, "dev: virtio-blk-pci") && strings.Contains(line, driver) {
			currentIndentLevel = len(line) - len(trimmedLine)
		} else {
			continue
		}
	}
	return -1
}

func (s *SKVMGuestInstance) hasHpet(qtree string) bool {
	var lines = strings.Split(strings.TrimSuffix(qtree, "\r\n"), "\\r\\n")
	for _, line := range lines {
		line := strings.TrimSpace(line)
		if strings.HasPrefix(line, "dev: hpet") {
			return true
		}
	}
	return false
}

func (s *SKVMGuestInstance) getPciDevices() ([]monitor.PCIInfo, error) {
	var res []monitor.PCIInfo
	var errChan = make(chan error)
	cb := func(pciInfoList []monitor.PCIInfo, err string) {
		if err != "" {
			errChan <- errors.Errorf("%s", err)
		} else {
			res = pciInfoList
			errChan <- nil
		}
	}
	s.Monitor.QueryPci(cb)
	err := <-errChan
	return res, err
}

func (s *SKVMGuestInstance) getMemoryDevs() ([]monitor.Memdev, error) {
	var res []monitor.Memdev
	var errChan = make(chan error)
	cb := func(memDevs []monitor.Memdev, err string) {
		if err != "" {
			errChan <- errors.Errorf("%s", err)
		} else {
			res = memDevs
			errChan <- nil
		}
	}
	s.Monitor.GetMemdevList(cb)
	err := <-errChan
	return res, err
}

func (s *SKVMGuestInstance) getMemoryDevices() ([]monitor.MemoryDeviceInfo, error) {
	var res []monitor.MemoryDeviceInfo
	var errChan = make(chan error)
	cb := func(memoryDevicesInfoList []monitor.MemoryDeviceInfo, err string) {
		if err != "" {
			errChan <- errors.Errorf("%s", err)
		} else {
			res = memoryDevicesInfoList
			errChan <- nil
		}
	}
	s.Monitor.GetMemoryDevicesInfo(cb)
	err := <-errChan
	return res, err
}

func (s *SKVMGuestInstance) hasVirtioBlkDriver() bool {
	for i := range s.Desc.Disks {
		if s.Desc.Disks[i].Driver == "virtio" {
			return true
		}
	}
	return false
}

func (s *SKVMGuestInstance) guestRun(ctx context.Context) {
	if s.LiveMigrateDestPort != nil && ctx != nil && !s.IsSlave() {
		// dest migrate guest
		body := jsonutils.NewDict()
		body.Set("live_migrate_dest_port", jsonutils.NewInt(*s.LiveMigrateDestPort))
		err := s.migrateEnableMultifd()
		if err != nil {
			hostutils.TaskFailed(ctx, err.Error())
			return
		}

		err = s.setupGuest()
		if err != nil {
			hostutils.TaskFailed(ctx, err.Error())
			return
		}

		if version.GT(s.QemuVersion, "4.0.2") || s.hasVirtioBlkDriver() {
			// virtio driver bind iothread, need migrate use driver mirror
			nbdServerPort := s.manager.GetNBDServerFreePort()
			defer s.manager.unsetPort(nbdServerPort)
			err = s.migrateStartNbdServer(nbdServerPort)
			if err != nil {
				hostutils.TaskFailed(ctx, err.Error())
				return
			}
			body.Set("nbd_server_port", jsonutils.NewInt(int64(nbdServerPort)))
		} else {
			body.Set("nbd_server_disabled", jsonutils.JSONTrue)
		}

		if s.LiveMigrateUseTls {
			s.setDestMigrateTLS(ctx, body)
		} else {
			s.startMigrateIncoming(ctx, body)
		}
	} else if s.IsSlave() {
		s.startQemuBuiltInNbdServer(ctx)
	} else {
		if s.IsMaster() {
			s.startDiskBackupMirror(ctx)
		} else {
			s.DoResumeTask(ctx, true, false)
		}
		if err := s.InitQga(); err != nil {
			log.Errorf("Guest %s init qga failed %s", s.Id, err)
		}
	}
}

func (s *SKVMGuestInstance) onMonitorDisConnect(err error) {
	log.Errorf("Guest %s on Monitor Disconnect reason: %v", s.Id, err)
	s.CleanStartupTask()
	s.detachStopTask()
	s.scriptStop()
	s.SyncStatus(fmt.Sprintf("monitor disconnect %v", err))
	if s.guestAgent != nil {
		s.guestAgent.Close()
		s.guestAgent = nil
	}
	s.clearCgroup(0)
	s.Monitor = nil
}

func (s *SKVMGuestInstance) startDiskBackupMirror(ctx context.Context) {
	if ctx == nil || len(appctx.AppContextTaskId(ctx)) == 0 {
		s.DoResumeTask(ctx, true, false)
	} else {
		nbdUri, ok := s.Desc.Metadata["backup_nbd_server_uri"]
		if !ok {
			hostutils.TaskFailed(ctx, "Missing dest nbd location")
			return
		}
		nbdOpts := strings.Split(nbdUri, ":")
		if len(nbdOpts) != 3 {
			hostutils.TaskFailed(ctx, fmt.Sprintf("Nbd uri is not vaild %s", nbdUri))
			return
		}
		s.quorumFailed = 0
		onSucc := func() {
			if err := s.updateChildIndex(); err != nil {
				hostutils.TaskFailed(ctx, err.Error())
				return
			}
			s.DoResumeTask(ctx, true, false)
		}
		onFail := func(res string) {
			s.SyncMirrorJobFailed(res)
			s.DoResumeTask(ctx, true, false)
		}
		NewGuestBlockReplicationTask(ctx, s, nbdOpts[1], nbdOpts[2], "full", onSucc, onFail).Start()
	}
}

func (s *SKVMGuestInstance) startQemuBuiltInNbdServer(ctx context.Context) {
	if ctx != nil && len(appctx.AppContextTaskId(ctx)) > 0 {
		nbdServerPort := s.manager.GetNBDServerFreePort()
		defer s.manager.unsetPort(nbdServerPort)
		var onNbdServerStarted = func(res string) {
			if len(res) > 0 {
				log.Errorf("Start Qemu Builtin nbd server error %s", res)
				hostutils.TaskFailed(ctx, res)
			} else {
				res := jsonutils.NewDict()
				res.Set("nbd_server_port", jsonutils.NewInt(int64(nbdServerPort)))
				hostutils.TaskComplete(ctx, res)
			}
		}
		s.Monitor.StartNbdServer(nbdServerPort, true, true, onNbdServerStarted)
	} else {
		s.SyncStatus("")
	}
}

func (s *SKVMGuestInstance) SlaveDisksBlockStream() error {
	errChan := make(chan string, 1)
	disks := s.Desc.Disks
	for i := 0; i < len(disks); i++ {
		diskIndex := disks[i].Index
		drive := fmt.Sprintf("drive_%d", diskIndex)
		s.Monitor.BlockStream(drive, func(res string) {
			errChan <- res
		})
		if errStr := <-errChan; len(errStr) > 0 {
			return fmt.Errorf("block stream disk %s: %s", drive, errStr)
		}
	}
	return nil
}

func (s *SKVMGuestInstance) clearCgroup(pid int) {
	ReleaseGuestCpuset(s.manager, s)
	if pid == 0 && s.cgroupPid > 0 {
		pid = s.cgroupPid
	}
	cgrupName := s.GetCgroupName()
	log.Infof("cgroup destroy %d %s", pid, cgrupName)
	if pid > 0 && !options.HostOptions.DisableSetCgroup {
		s.CleanupCpuset()
		cgrouputils.CgroupDestroy(strconv.Itoa(pid), cgrupName)
	}
}

func (s *SKVMGuestInstance) IsMaster() bool {
	return s.Desc.IsMaster
}

func (s *SKVMGuestInstance) IsSlave() bool {
	return s.Desc.IsSlave
}

func (s *SKVMGuestInstance) IsMigratingDestGuest() bool {
	return s.LiveMigrateDestPort != nil
}

func (s *SKVMGuestInstance) DiskCount() int {
	return len(s.Desc.Disks)
}

func (s *SKVMGuestInstance) BlockJobsCount() int {
	res := make(chan []monitor.BlockJob)
	log.Debugf("BlockJobsCount start...")
	s.Monitor.GetBlockJobs(func(jobs []monitor.BlockJob) {
		res <- jobs
	})
	select {
	case <-time.After(time.Second * 30):
		log.Debugf("BlockJobsCount timeout")
		return -1
	case v := <-res:
		log.Debugf("BlockJobsCount %d", len(v))
		return len(v)
	}
}

func (s *SKVMGuestInstance) detachStartupTask() {
	log.Infof("[%s] detachStartupTask", s.GetId())
	s.StartupTask = nil
}

func (s *SKVMGuestInstance) CleanStartupTask() {
	if s.StartupTask != nil {
		log.Infof("[%s] Clean startup task ... stop task ...", s.GetId())
		s.StartupTask.Stop()
		s.StartupTask = nil
	} else {
		log.Infof("[%s] Clean startup task ... no task", s.GetId())
	}
}

func (s *SKVMGuestInstance) detachStopTask() {
	log.Infof("[%s] detachStopTask", s.GetId())
	s.SetStopTask(nil)
}

func (s *SKVMGuestInstance) onMonitorTimeout(ctx context.Context, err error) {
	log.Errorf("Monitor connect timeout, VM %s frozen: %s force restart!!!!", s.Id, err)
	s.ForceStop()
	timeutils2.AddTimeout(
		time.Second*3, func() { s.StartGuest(ctx, nil, jsonutils.NewDict()) })
}

func (s *SKVMGuestInstance) GetHmpMonitorPort(vncPort int) int {
	if vncPort <= 0 {
		vncPort = s.GetVncPort()
	}
	if vncPort > 0 {
		return vncPort + MONITOR_PORT_BASE
	} else {
		return -1
	}
}

func (s *SKVMGuestInstance) GetQmpMonitorPort(vncPort int) int {
	if vncPort <= 0 {
		vncPort = s.GetVncPort()
	}
	if vncPort > 0 {
		return vncPort + QMP_MONITOR_PORT_BASE
	} else {
		return -1
	}
}

func (s *SKVMGuestInstance) GetVncPort() int {
	if s.IsRunning() {
		vncPort, err := ioutil.ReadFile(s.GetVncFilePath())
		if err != nil {
			return -1
		}
		strPort := strings.TrimSpace(string(vncPort))
		if len(strPort) > 0 {
			port, err := strconv.Atoi(strPort)
			if err == nil {
				return port
			}
		}
	}
	return -1
}

func (s *SKVMGuestInstance) saveVncPort(port int) error {
	return fileutils2.FilePutContents(s.GetVncFilePath(), fmt.Sprintf("%d", port), false)
}

func (s *SKVMGuestInstance) DoResumeTask(ctx context.Context, isTimeout bool, cleanTls bool) {
	s.StartupTask = NewGuestResumeTask(ctx, s, isTimeout, false)
	s.StartupTask.Start()
}

func (s *SKVMGuestInstance) SyncStatus(reason string) {
	if s.IsRunning() {
		s.Monitor.GetBlockJobCounts(s.CheckBlockOrRunning)
		return
	}
	var status = api.VM_READY
	if s.IsSuspend() {
		status = api.VM_SUSPEND
	}
	statusInput := &apis.PerformStatusInput{
		Status:      status,
		Reason:      reason,
		PowerStates: GetPowerStates(s),
		HostId:      hostinfo.Instance().HostId,
	}

	if _, err := hostutils.UpdateServerStatus(context.Background(), s.Id, statusInput); err != nil {
		log.Errorf("failed update guest status %s", err)
	}
}

func (s *SKVMGuestInstance) CheckBlockOrRunning(jobs int) {
	var status = api.VM_RUNNING

	if jobs > 0 {
		// TODO: check block jobs ready
		status = api.VM_BLOCK_STREAM
	}
	var statusInput = &apis.PerformStatusInput{
		Status:         status,
		BlockJobsCount: jobs,
		PowerStates:    GetPowerStates(s),
		HostId:         hostinfo.Instance().HostId,
	}
	_, err := hostutils.UpdateServerStatus(context.Background(), s.Id, statusInput)
	if err != nil {
		log.Errorln(err)
	}
}

//func (s *SKVMGuestInstance) GetRescueDesc() error {
//	if !s.SourceDesc.LightMode {
//		return errors.Errorf("guest %s not in rescue mode", s.Id)
//	}
//
//	s.SourceDesc.RescueInitrdPath = path.Join(s.GetRescueDirPath(), api.GUEST_RESCUE_INITRAMFS)
//	s.SourceDesc.RescueKernelPath = path.Join(s.GetRescueDirPath(), api.GUEST_RESCUE_KERNEL)
//	s.SourceDesc.RescueDiskPath = path.Join(s.GetRescueDirPath(), api.GUEST_RESCUE_SYS_DISK_NAME)
//	if s.manager.GetHost().IsAarch64() {
//		s.SourceDesc.RescueInitrdPath = path.Join(s.GetRescueDirPath(), api.GUEST_RESCUE_INITRAMFS_ARM64)
//		s.SourceDesc.RescueKernelPath = path.Join(s.GetRescueDirPath(), api.GUEST_RESCUE_KERNEL_ARM64)
//	}
//
//	// Address
//	bus, slot, found := s.findUnusedSlotForController(desc.CONTROLLER_TYPE_PCI_ROOT, 0)
//	if !found {
//		return errors.Errorf("no valid pci address found ?")
//	}
//	s.SourceDesc.RescueDiskDeviceBus = uint(bus)
//	s.SourceDesc.RescueDiskDeviceSlot = uint(slot)
//
//	return nil
//}

type guestStartTask struct {
	s *SKVMGuestInstance

	ctx    context.Context
	params *jsonutils.JSONDict

	canceled bool
	started  bool
	done     chan struct{}
}

func (t *guestStartTask) Run() {
	shouldRun := func() bool {
		t.s.startLock.Lock()
		defer t.s.startLock.Unlock()

		if t.canceled {
			t.finish()
			return false
		}
		t.started = true
		return true
	}()
	if !shouldRun {
		if t.ctx != nil && len(appctx.AppContextTaskId(t.ctx)) >= 0 {
			hostutils.TaskFailed(t.ctx, "Start guest task cancelled")
		}
		return
	}

	defer func() {
		t.s.startLock.Lock()
		defer t.s.startLock.Unlock()
		t.finish()
	}()

	if _, err := t.s.asyncScriptStart(t.ctx, t.params); err != nil {
		log.Errorf("failed asyncScriptStart %s: %s", t.s.GetId(), err)
	}
}

func (t *guestStartTask) finish() {
	if t.s.startTask == t {
		t.s.startTask = nil
	}
	close(t.done)
}

func (t *guestStartTask) Dump() string {
	return fmt.Sprintf("guest %s params: %v", t.s.Id, t.params)
}

func (s *SKVMGuestInstance) prepareEncryptKeyForStart(ctx context.Context, userCred mcclient.TokenCredential, params *jsonutils.JSONDict) (*jsonutils.JSONDict, error) {
	if s.isEncrypted() {
		ekey, err := s.getEncryptKey(ctx, userCred)
		if err != nil {
			log.Errorf("fail to fetch encrypt key: %s", err)
			return nil, errors.Wrap(err, "getEncryptKey")
		}
		if params == nil {
			params = jsonutils.NewDict()
		}
		params.Add(jsonutils.NewString(ekey.Key), "encrypt_key")
		params.Add(jsonutils.Marshal(ekey), "encrypt_info")
	}
	return params, nil
}

func (s *SKVMGuestInstance) HandleGuestStart(ctx context.Context, userCred mcclient.TokenCredential, body jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	if s.IsStopped() {
		data, err := body.Get("params")
		if err != nil {
			data = jsonutils.NewDict()
		}
		err = s.StartGuest(ctx, userCred, data.(*jsonutils.JSONDict))
		if err != nil {
			return nil, errors.Wrap(err, "StartGuest")
		}
		res := jsonutils.NewDict()
		res.Set("vnc_port", jsonutils.NewInt(0))
		if !s.manager.host.IsSchedulerNumaAllocateEnabled() {
			res.Set("cpu_numa_pin", jsonutils.Marshal(s.Desc.CpuNumaPin))
		}
		return res, nil
	} else {
		vncPort := s.GetVncPort()
		if vncPort > 0 {
			res := jsonutils.NewDict()
			res.Set("vnc_port", jsonutils.NewInt(int64(vncPort)))
			res.Set("is_running", jsonutils.JSONTrue)
			return res, nil
		} else {
			return nil, httperrors.NewBadRequestError("Seems started, but no VNC info")
		}
	}
}

func (s *SKVMGuestInstance) StartGuest(ctx context.Context, userCred mcclient.TokenCredential, params *jsonutils.JSONDict) error {
	var err error
	params, err = s.prepareEncryptKeyForStart(ctx, userCred, params)
	if qemuVersion, ok := s.Desc.Metadata["qemu_version"]; ok && !params.Contains("qemu_version") {
		params.Set("qemu_version", jsonutils.NewString(qemuVersion))
	}
	if err != nil {
		return errors.Wrap(err, "prepareEncryptKeyForStart")
	}
	task := &guestStartTask{
		s:      s,
		ctx:    ctx,
		params: params,
		done:   make(chan struct{}),
	}
	s.startLock.Lock()
	defer s.startLock.Unlock()
	if s.startTask != nil {
		return errors.Errorf("guest %s already has a start task", s.GetId())
	}
	s.startTask = task
	queued := s.manager.GuestStartWorker.Run(task, nil, nil)
	if !queued {
		task.finish()
		return errors.Errorf("failed to queue guest start task for %s", s.GetId())
	}
	return nil
}

func (s *SKVMGuestInstance) HandleStop(ctx context.Context, timeout int64, isForce bool) error {
	params := &SGuestStopParams{
		IsForce: isForce,
		Timeout: timeout,
	}
	hostutils.DelayTaskWithoutReqctx(ctx, s.ExecStopTask, params)
	return nil
}

func (s *SKVMGuestInstance) DeployFs(ctx context.Context, userCred mcclient.TokenCredential, deployInfo *deployapi.DeployInfo) (jsonutils.JSONObject, error) {
	if len(s.Desc.Disks) == 0 {
		return nil, fmt.Errorf("Guest dosen't have disk ??")
	}
	diskInfo := deployapi.DiskInfo{}
	if s.isEncrypted() {
		ekey, err := s.getEncryptKey(ctx, userCred)
		if err != nil {
			log.Errorf("fail to fetch encrypt key: %s", err)
			return nil, errors.Wrap(err, "getEncryptKey")
		}
		diskInfo.EncryptPassword = ekey.Key
		diskInfo.EncryptAlg = string(ekey.Alg)
	}
	var sysDisk storageman.IDisk
	disks := s.Desc.Disks
	var diskPaths = make([]string, len(disks))
	for i := range disks {
		diskPath := disks[i].Path
		diskPaths[i] = diskPath
		// GetDiskByPath will probe disks
		disk, err := storageman.GetManager().GetDiskByPath(diskPath)
		if err != nil {
			return nil, errors.Wrapf(err, "GetDiskByPath(%s)", diskPath)
		}
		if i == 0 {
			// sys disk
			diskInfo.Path = disk.GetPath()
			sysDisk = disk
		}
		disks[i].Path = disk.GetPath()
	}

	ret, err := sysDisk.DeployGuestFs(&diskInfo, s.Desc, deployInfo)
	for i := range diskPaths {
		diskPath := diskPaths[i]
		disks[i].Path = diskPath
		disk, e := storageman.GetManager().GetDiskByPath(diskPath)
		if e != nil {
			log.Errorf("failed get disk bypath %s %s", diskPath, e)
			continue
		}
		if utils.IsInStringArray(disk.GetType(), []string{api.STORAGE_SLVM, api.STORAGE_CLVM}) {
			if errDeactive := lvmutils.LVDeactivate(diskPath); errDeactive != nil {
				log.Errorf("failed deactive disk %s: %s", diskPath, errDeactive)
			}
		}
	}

	return ret, err
}

// Delay process
func (s *SKVMGuestInstance) CleanGuest(ctx context.Context, params interface{}) (jsonutils.JSONObject, error) {
	migrated, ok := params.(bool)
	if !ok {
		return nil, hostutils.ParamsError
	}
	if err := s.StartDelete(ctx, migrated); err != nil {
		return nil, err
	}
	return nil, nil
}

func (s *SKVMGuestInstance) CleanDirtyGuest(ctx context.Context) error {
	for s.IsRunning() {
		s.ForceStop()
		time.Sleep(time.Second * 1)
	}
	if err := s.cleanupGuestNics(); err != nil {
		log.Errorf("failed to clean guest nics before deleting dirty guest %s: %v", s.GetName(), err)
	}
	return s.Delete(ctx, false, true)
}

func (s *SKVMGuestInstance) StartDelete(ctx context.Context, migrated bool) error {
	for s.IsRunning() {
		s.ForceStop()
		time.Sleep(time.Second * 1)
	}
	if err := s.cleanupGuestNics(); err != nil {
		log.Errorf("failed to clean guest nics before deleting guest %s: %v", s.GetName(), err)
	}
	return s.Delete(ctx, migrated, false)
}

// Keep the guest directory on failure so cleanup can be retried with its desc.
func (s *SKVMGuestInstance) cleanupGuestNics() error {
	var errs []error
	for _, nic := range s.Desc.Nics {
		dev := s.manager.GetHost().GetBridgeDev(nic.Bridge)
		if dev == nil {
			bridge := nic.Bridge
			if nic.Vpc.Provider == api.VPC_PROVIDER_OVN {
				bridge = options.HostOptions.OvnIntegrationBridge
			}
			out, err := procutils.NewRemoteCommandAsFarAsPossible(
				"ovs-vsctl", "--", "--if-exists", "del-port", bridge, nic.Ifname,
			).Output()
			if err != nil {
				errs = append(errs, errors.Wrapf(err, "remove nic %s from bridge %s: %s", nic.Ifname, bridge, out))
			}
			continue
		}
		scriptPath := s.getNicDownScriptPath(nic)
		out, err := procutils.NewRemoteCommandAsFarAsPossible("bash", scriptPath).Output()
		if err != nil {
			errs = append(errs, errors.Wrapf(err, "run nic down script %s: %s", scriptPath, out))
		}
	}
	return errors.NewAggregate(errs)
}

func (s *SKVMGuestInstance) ForceStop() bool {
	s.ExitCleanup(true)
	if s.IsRunning() {
		output, err := procutils.NewCommand("kill", "-9", fmt.Sprintf("%d", s.GetPid())).Output()
		if err != nil {
			log.Errorf("kill process %d failed: %s, %s", s.GetPid(), err, output)
			return false
		}
		for _, f := range s.GetCleanFiles() {
			output, err := procutils.NewCommand("rm", "-f", f).Output()
			if err != nil {
				log.Errorf("rm %s failed: %s, %s", f, err, output)
				return false
			}
		}
		return true
	}
	return false
}

func (s *SKVMGuestInstance) ExitCleanup(clear bool) {
	s.cleanupKickstartMonitor()
	s.detachStopTask()
	if clear {
		pid := s.GetPid()
		if pid > 0 {
			s.clearCgroup(pid)
		} else {
			s.clearCgroup(0)
		}
	}
	if s.Monitor != nil {
		s.Monitor.Disconnect()
		s.Monitor = nil
	}
	s.LiveMigrateDestPort = nil
}

func (s *SKVMGuestInstance) CleanupCpuset() {
	cgPath := path.Join(cgrouputils.GetSubModulePath("cpuset"), s.GetCgroupName())
	cgName := s.GetCgroupName()
	cgFiles, err := ioutil.ReadDir(cgPath)
	if err != nil {
		log.Warningf("failed read dir %s: %s", cgPath, err)
	}
	for _, fi := range cgFiles {
		if !fi.IsDir() {
			continue
		}
		subCgName := path.Join(cgName, fi.Name())
		task := cgrouputils.NewCGroupCPUSetTask(strconv.Itoa(s.GetPid()), subCgName, "", "")
		if !task.RemoveTask() {
			log.Warningf("remove cpuset cgroup error: %s, pid: %d", s.Id, s.GetPid())
		}
	}

	task := cgrouputils.NewCGroupCPUSetTask(strconv.Itoa(s.GetPid()), s.GetCgroupName(), "", "")
	if !task.RemoveTask() {
		log.Warningf("remove cpuset cgroup error: %s, pid: %d", s.Id, s.GetPid())
	}
}

func (s *SKVMGuestInstance) GetCleanFiles() []string {
	return []string{s.GetPidFilePath(), s.GetVncFilePath(), s.getEncryptKeyPath()}
}

func (s *SKVMGuestInstance) delTmpDisks(ctx context.Context, migrated bool) error {
	disks := s.Desc.Disks
	for _, disk := range disks {
		if disk.Path != "" {
			diskPath := disk.Path
			d, _ := storageman.GetManager().GetDiskByPath(diskPath)
			if d != nil && d.GetType() == api.STORAGE_LOCAL && migrated {
				skipRecycle := true
				if err := d.DeleteAllSnapshot(skipRecycle); err != nil {
					log.Errorln(err)
					return err
				}
				if _, err := d.Delete(ctx, api.DiskDeleteInput{SkipRecycle: &skipRecycle}); err != nil {
					log.Errorln(err)
					return err
				}
			}
			if d != nil && disk.MergeSnapshot {
				d.PostCreateFromRemoteHostImage(disk.Url, disk.SnapshotId)
			}
			if migrated {
				if d != nil && utils.IsInStringArray(d.GetType(), []string{api.STORAGE_SLVM, api.STORAGE_CLVM}) {
					if err := lvmutils.LVDeactivate(d.GetPath()); err != nil {
						log.Errorf("lv %s deactive failed %s", d.GetPath(), err)
						return err
					}
				}

				// remove memory snapshot files
				dir := GetMemorySnapshotPath(s.GetId(), "")
				if err := procutils.NewRemoteCommandAsFarAsPossible("rm", "-rf", dir).Run(); err != nil {
					return errors.Wrapf(err, "remove dir %q", dir)
				}
			}
		}
	}
	return nil
}

func (s *SKVMGuestInstance) delFlatFiles(ctx context.Context) error {
	if eid, ok := s.Desc.Metadata["__server_convert_from_esxi"]; ok && len(eid) > 0 {
		disks := s.Desc.Disks
		connections := new(deployapi.EsxiDisksConnectionInfo)
		connections.Disks = make([]*deployapi.EsxiDiskInfo, len(disks))
		for i := 0; i < len(disks); i++ {
			connections.Disks[i] = &deployapi.EsxiDiskInfo{DiskPath: disks[i].EsxiFlatFilePath}
		}
		_, err := deployclient.GetDeployClient().DisconnectEsxiDisks(ctx, connections)
		if err != nil {
			log.Errorf("Disconnect %s esxi disks failed %s", s.GetName(), err)
			return err
		}
	}
	return nil
}

func (s *SKVMGuestInstance) Delete(ctx context.Context, migrated, recycle bool) error {
	CleanupKickstartFiles(s.Id, s.getKickstartTmpDir())

	if err := s.delTmpDisks(ctx, migrated); err != nil {
		return errors.Wrap(err, "delTmpDisks")
	}

	if recycle {
		if !fileutils2.Exists(s.RecycleDir()) {
			output, err := procutils.NewCommand("mkdir", "-p", s.RecycleDir()).Output()
			if err != nil {
				return errors.Wrapf(err, "mkdir %s failed: %s", s.RecycleDir(), output)
			}
		}
		output, err := procutils.NewCommand("mv", "-f", s.HomeDir(), s.RecycleDir()).Output()
		if err != nil {
			return errors.Wrapf(err, "mv %s to %s failed: %s", s.HomeDir(), s.RecycleDir(), output)
		}
	} else {
		return DeleteHomeDir(s)
	}
	return nil
}

func (s *SKVMGuestInstance) Stop() bool {
	s.ExitCleanup(true)
	if s.scriptStop() {
		return true
	} else {
		return false
	}
}

func (s *SKVMGuestInstance) LogFilePath() string {
	return path.Join(s.manager.QemuLogDir(), s.Id)
}

func (s *SKVMGuestInstance) readQemuLogFileEnd(size int64) string {
	fname := s.LogFilePath()
	file, err := os.Open(fname)
	if err != nil {
		return fmt.Sprintf("failed open log file %s: %s", fname, err)
	}
	defer file.Close()

	buf := make([]byte, size)
	stat, err := os.Stat(fname)
	if err != nil {
		return fmt.Sprintf("failed stat file %s: %s", fname, err)
	}
	start := stat.Size() - size
	_, err = file.ReadAt(buf, start)
	if err != nil {
		return fmt.Sprintf("failed read logfile %s: %s", fname, err)
	}
	return string(buf)
}

func (s *SKVMGuestInstance) pyLauncherPath() string {
	return path.Join(s.HomeDir(), "startvm.py")
}

func (s *SKVMGuestInstance) getTmpDirPath() string {
	hasResetDisk := false
	for i := range s.Desc.Disks {
		if s.Desc.Disks[i].AutoReset {
			hasResetDisk = true
		}
		if s.Desc.Disks[i].AutoReset && utils.IsInStringArray(s.Desc.Disks[i].StorageType, api.FIEL_STORAGE) {
			return filepath.Dir(s.Desc.Disks[i].Path)
		}
	}
	if hasResetDisk {
		return options.HostOptions.ResetDiskTmpDir
	}
	return ""
}

func (s *SKVMGuestInstance) scriptStart(ctx context.Context) error {
	tmpDir := s.getTmpDirPath()
	cmd := procutils.NewRemoteCommandAsFarAsPossible(s.manager.getPythonPath(), s.pyLauncherPath())
	if tmpDir != "" {
		envs := []string{fmt.Sprintf("TMPDIR=%s", tmpDir)}
		cmd.SetEnv(envs)
	}
	output, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("Start VM Failed %s %s", output, err)
	}
	pid, err := strconv.Atoi(string(output))
	if err != nil {
		return errors.Wrapf(err, "failed parse pid %s", output)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return errors.Wrapf(err, "find process pid(%d)", pid)
	}
	for {
		err = proc.Signal(syscall.Signal(0))
		if err != nil { // qemu process exited
			log.Errorf("Guest %s check qemu(%d) process failed: %s", s.Id, pid, err)
			return errors.Errorf("%s", s.readQemuLogFileEnd(64))
		}
		if err = s.StartMonitor(ctx, nil, true); err == nil {
			return nil
		} else {
			log.Warningf("Guest %s waiting monitor connect", s.GetName())
		}
		time.Sleep(time.Millisecond * 100)
	}
}

func (s *SKVMGuestInstance) scriptStop() bool {
	_, err := procutils.NewRemoteCommandAsFarAsPossible("bash", s.GetStopScriptPath()).Output()
	if err != nil {
		log.Errorln(err)
		return false
	}
	return true
}

func (s *SKVMGuestInstance) forceScriptStop() bool {
	_, err := procutils.NewRemoteCommandAsFarAsPossible("bash", s.GetStopScriptPath(), "--force").Output()
	if err != nil {
		log.Errorln(err)
		return false
	}
	return true
}

func (s *SKVMGuestInstance) waitGuestStartTask() {
	var runningStart chan struct{}
	func() {
		s.startLock.Lock()
		defer s.startLock.Unlock()
		if s.startTask != nil && !s.startTask.started {
			s.startTask.canceled = true
		} else if s.startTask != nil && s.startTask.started {
			runningStart = s.startTask.done
		}
	}()
	if runningStart != nil {
		<-runningStart
	}
}

func (s *SKVMGuestInstance) ExecStopTask(ctx context.Context, params interface{}) (jsonutils.JSONObject, error) {
	input, ok := params.(*SGuestStopParams)
	if !ok {
		return nil, hostutils.ParamsError
	}
	s.waitGuestStartTask()

	s.stopLock.Lock()
	defer s.stopLock.Unlock()
	if s.StopTask != nil {
		if !input.IsForce {
			return nil, errors.Errorf("guest %s is stopping", s.GetId())
		}
		s.StopTask.StopNow(ctx)
	} else {
		s.StopTask = NewGuestStopTask(s, ctx, input.Timeout, input.IsForce)
		go s.StopTask.Start()
	}
	return nil, nil
}

func (s *SKVMGuestInstance) ExecSuspendTask(ctx context.Context) {
	NewGuestSuspendTask(s, ctx, nil).Start()
}

func pathEqual(disk, ndisk *desc.SGuestDisk) bool {
	if disk.Path != "" && ndisk.Path != "" {
		return disk.Path == ndisk.Path
	} else if disk.Url != "" && ndisk.Url != "" {
		//path1 := disk.AssumedPath
		//path2 := ndisk.AssumedPath
		//return path1 == path2
		// not assumed path found
		return true
	} else {
		return false
	}
}

func (s *SKVMGuestInstance) compareDescDisks(newDesc *desc.SGuestDesc) ([]*desc.SGuestDisk, []*desc.SGuestDisk) {
	var delDisks, addDisks = make([]*desc.SGuestDisk, 0), make([]*desc.SGuestDisk, 0)
	newDisks := newDesc.Disks
	for _, disk := range newDisks {
		if utils.IsInStringArray(disk.Driver, []string{"virtio", "scsi"}) {
			newDisk := *disk
			addDisks = append(addDisks, &newDisk)
		}
	}
	oldDisks := s.Desc.Disks
	for _, disk := range oldDisks {
		if utils.IsInStringArray(disk.Driver, []string{"virtio", "scsi"}) {
			var find = false
			for idx, ndisk := range addDisks {
				diskIndex := disk.Index
				nDiskIndex := ndisk.Index
				if diskIndex == nDiskIndex && pathEqual(disk, ndisk) {
					addDisks = append(addDisks[:idx], addDisks[idx+1:]...)
					find = true
					break
				}
			}
			if !find {
				delDisks = append(delDisks, disk)
			}
		}
	}
	return delDisks, addDisks
}

func (s *SKVMGuestInstance) compareDescIsolatedDevices(newDesc *desc.SGuestDesc,
) ([]*desc.SGuestIsolatedDevice, []*desc.SGuestIsolatedDevice) {
	var delDevs, addDevs = []*desc.SGuestIsolatedDevice{}, []*desc.SGuestIsolatedDevice{}
	newDevs := newDesc.IsolatedDevices
	for _, dev := range newDevs {
		newDev := *dev
		addDevs = append(addDevs, &newDev)
	}
	oldDevs := s.Desc.IsolatedDevices
	for _, oldDev := range oldDevs {
		var find = false
		oVendorDevId := oldDev.VendorDeviceId
		oAddr := oldDev.Addr
		for idx, addDev := range addDevs {
			nVendorDevId := addDev.VendorDeviceId
			nAddr := addDev.Addr
			if oVendorDevId == nVendorDevId && oAddr == nAddr {
				addDevs = append(addDevs[:idx], addDevs[idx+1:]...)
				find = true
				break
			}
		}
		if !find {
			delDevs = append(delDevs, oldDev)
		}
	}
	return delDevs, addDevs
}

func (s *SKVMGuestInstance) compareDescCdroms(newDesc *desc.SGuestDesc) []*desc.SGuestCdrom {
	var changeCdroms []*desc.SGuestCdrom
	newCdroms := newDesc.Cdroms
	for i := 0; i < options.HostOptions.CdromCount; i++ {
		changeCdrom := new(desc.SGuestCdrom)
		changeCdrom.Ordinal = int64(i)
		changeCdrom.Path = ""
		s.archMan.GenerateCdromDesc(s.GetOsName(), changeCdrom)
		changeCdroms = append(changeCdroms, changeCdrom)
	}

	for _, newCdrom := range newCdroms {
		ordinal := newCdrom.Ordinal
		path := newCdrom.Path
		changeCdrom := new(desc.SGuestCdrom)
		changeCdrom.Ordinal = ordinal
		changeCdrom.Path = path
		s.archMan.GenerateCdromDesc(s.GetOsName(), changeCdrom)
		for i, tmp := range changeCdroms {
			if tmp.Ordinal == ordinal {
				changeCdroms[i] = changeCdrom
			}
		}
	}

	return changeCdroms
}

func (s *SKVMGuestInstance) compareDescFloppys(newDesc *desc.SGuestDesc) []*desc.SGuestFloppy {
	var changeFloppys []*desc.SGuestFloppy
	newFloppys := newDesc.Floppys
	for i := 0; i < options.HostOptions.FloppyCount; i++ {
		changeFloppy := new(desc.SGuestFloppy)
		changeFloppy.Ordinal = int64(i)
		changeFloppy.Path = ""
		s.archMan.GenerateFloppyDesc(s.GetOsName(), changeFloppy)
		changeFloppys = append(changeFloppys, changeFloppy)
	}

	for _, newFloppy := range newFloppys {
		ordinal := newFloppy.Ordinal
		path := newFloppy.Path
		changeFloppy := new(desc.SGuestFloppy)
		changeFloppy.Ordinal = ordinal
		changeFloppy.Path = path
		s.archMan.GenerateFloppyDesc(s.GetOsName(), changeFloppy)
		for i, tmp := range changeFloppys { //如果新增的跟changeCdrom重叠，则以新增为准
			if tmp.Ordinal == ordinal {
				changeFloppys[i] = changeFloppy
			}
		}
	}

	return changeFloppys
}

func (s *SKVMGuestInstance) compareDescNetworks(newDesc *desc.SGuestDesc,
) ([]*desc.SGuestNetwork, []*desc.SGuestNetwork, [][2]*desc.SGuestNetwork) {
	var isValidHotplug = func(net *desc.SGuestNetwork) bool {
		return utils.IsInStringArray(net.Driver, []string{
			api.NETWORK_DRIVER_E1000, api.NETWORK_DRIVER_VIRTIO, api.NETWORK_DRIVER_VFIO,
		})
	}

	var findNet = func(nets []*desc.SGuestNetwork, net *desc.SGuestNetwork) int {
		for i := 0; i < len(nets); i++ {
			if nets[i].Mac == net.Mac {
				return i
			}
		}
		return -1
	}

	var delNics, addNics = []*desc.SGuestNetwork{}, []*desc.SGuestNetwork{}
	var changedNics = [][2]*desc.SGuestNetwork{}
	for _, n := range newDesc.Nics {
		newNic := *n
		// assume all nics in new desc are new
		addNics = append(addNics, &newNic)
	}

	for _, n := range s.Desc.Nics {
		idx := findNet(addNics, n)
		if idx >= 0 {
			// check if bridge changed
			changedNics = append(changedNics, [2]*desc.SGuestNetwork{
				n,            // old
				addNics[idx], // new
			})

			// remove existing nic from new
			addNics = append(addNics[:idx], addNics[idx+1:]...)
		} else {
			if isValidHotplug(n) {
				// not found, remove the nic
				delNics = append(delNics, n)
			}
		}
	}
	return delNics, addNics, changedNics
}

func getNicBridge(nic *desc.SGuestNetwork) string {
	if nic.Bridge == "" && nic.Vpc.Provider == api.VPC_PROVIDER_OVN {
		return options.HostOptions.OvnIntegrationBridge
	} else {
		return options.HostOptions.NicBridgeDevName(nic.Bridge)
	}
}

func (s *SKVMGuestInstance) onNicChange(oldNic, newNic *desc.SGuestNetwork) error {
	log.Infof("nic changed old: %s new: %s", jsonutils.Marshal(oldNic), jsonutils.Marshal(newNic))
	if oldNic.Driver == "vfio-pci" {
		err := s.reconfigureVfioNicsBandwidth(newNic)
		if err != nil {
			log.Errorf("failed configure %s:%s vfio nics bandwidth %s", s.GetId(), oldNic.Mac, err)
		}
		return nil
	} else if oldNic.Driver == "virtio" {
		oldbr := getNicBridge(oldNic)
		oldifname := oldNic.Ifname
		newbr := getNicBridge(newNic)
		newifname := newNic.Ifname
		newvlan := newNic.Vlan

		if oldbr != newbr {
			// bridge changed
			if oldifname == newifname {
				args := []string{
					"--", "del-port", oldbr, oldifname,
					"--", "add-port", newbr, newifname,
				}
				if newvlan > 1 {
					args = append(args, fmt.Sprintf("tag=%d", newvlan))
				}
				output, err := procutils.NewRemoteCommandAsFarAsPossible("ovs-vsctl", args...).Output()
				log.Infof("ovs-vsctl %v: %s", args, output)
				if err != nil {
					return errors.Wrap(err, "NewRemoteCommandAsFarAsPossible")
				}
			} else {
				log.Errorf("cannot change both bridge(%s!=%s) and ifname(%s!=%s)!!!!!", oldbr, newbr, oldifname, newifname)
			}
		} else {
			// bridge not changed
			if oldifname == newifname {
				if newvlan > 1 {
					output, err := procutils.NewRemoteCommandAsFarAsPossible("ovs-vsctl", "set", "port", newifname, fmt.Sprintf("tag=%d", newvlan)).Output()
					if err != nil {
						return errors.Wrapf(err, "NewRemoteCommandAsFarAsPossible change vlan tag to %d: %s", newvlan, output)
					}
				} else {
					// clear vlan
					output, err := procutils.NewRemoteCommandAsFarAsPossible("ovs-vsctl", "get", "port", newifname, "tag").Output()
					if err != nil {
						return errors.Wrapf(err, "NewRemoteCommandAsFarAsPossible get vlan tag: %s", output)
					}
					tagStr := strings.TrimSpace(string(output))
					if tag, err := strconv.Atoi(tagStr); err == nil && tag > 1 {
						if output, err := procutils.NewRemoteCommandAsFarAsPossible("ovs-vsctl", "remove", "port", newifname, "tag", tagStr).Output(); err != nil {
							return errors.Wrapf(err, "NewRemoteCommandAsFarAsPossible remove vlan tag %s: %s", tagStr, output)
						}
					}
				}
			}
		}
	}

	// override network base desc
	oldNic.GuestnetworkBaseDesc = newNic.GuestnetworkBaseDesc
	return nil
}

func (s *SKVMGuestInstance) SyncConfig(ctx context.Context, guestDesc *desc.SGuestDesc, fwOnly, setUefiBootOrder bool) (jsonutils.JSONObject, error) {
	var delDisks, addDisks []*desc.SGuestDisk
	var delNetworks, addNetworks []*desc.SGuestNetwork
	var changedNetworks [][2]*desc.SGuestNetwork
	var delDevs, addDevs []*desc.SGuestIsolatedDevice
	var cdroms []*desc.SGuestCdrom
	var floppys []*desc.SGuestFloppy

	if err := SaveDesc(s, guestDesc); err != nil {
		return nil, err
	}

	if !fwOnly && !s.isImportFromLibvirt() {
		delDisks, addDisks = s.compareDescDisks(guestDesc)
		cdroms = s.compareDescCdroms(guestDesc)
		floppys = s.compareDescFloppys(guestDesc)
		delNetworks, addNetworks, changedNetworks = s.compareDescNetworks(guestDesc)
		delDevs, addDevs = s.compareDescIsolatedDevices(guestDesc)
	}

	if len(changedNetworks) > 0 && s.IsRunning() {
		// process changed networks
		for i := range changedNetworks {
			err := s.onNicChange(changedNetworks[i][0], changedNetworks[i][1])
			if err != nil {
				return nil, errors.Wrap(err, "onNicChange")
			}
		}
	}

	if !s.IsRunning() {
		if setUefiBootOrder && s.getBios() == api.VM_BOOT_MODE_UEFI {
			if err := s.setUefiBootOrder(ctx); err != nil {
				log.Errorf("failed set uefi boot order %s", err)
				return nil, errors.Wrap(err, "setUefiBootOrder")
			}
		}
		return nil, nil
	}

	// update guest live desc, don't be here update cpu and mem
	// cpu and memory should update from SGuestHotplugCpuMemTask
	s.UpdateLiveDesc(guestDesc)

	SaveLiveDesc(s, s.Desc)

	if fwOnly {
		res := jsonutils.NewDict()
		res.Set("task", jsonutils.NewArray(jsonutils.NewString("secgroupsync")))
		return res, nil
	}
	var runTaskNames = []jsonutils.JSONObject{}
	var tasks = []IGuestTasks{}

	if len(delDisks)+len(addDisks) > 0 || cdroms != nil || floppys != nil {
		task := NewGuestDiskSyncTask(s, delDisks, addDisks, cdroms, floppys)
		runTaskNames = append(runTaskNames, jsonutils.NewString("disksync"))
		tasks = append(tasks, task)
	}

	if len(delDevs)+len(addDevs) > 0 {
		task := NewGuestIsolatedDeviceSyncTask(s, delDevs, addDevs)
		runTaskNames = append(runTaskNames, jsonutils.NewString("isolated_device_sync"))
		tasks = append(tasks, task)
	}

	// make sure network sync before isolated device
	if len(delNetworks)+len(addNetworks) > 0 {
		task := NewGuestNetworkSyncTask(s, delNetworks, addNetworks)
		runTaskNames = append(runTaskNames, jsonutils.NewString("networksync"))
		tasks = append(tasks, task)
	}

	lenTasks := len(tasks)
	var callBack = func(errs []error) {
		SaveLiveDesc(s, s.Desc)
		if lenTasks > 0 { // devices updated, regenerate start script
			vncPort := s.GetVncPort()
			data := jsonutils.NewDict()
			data.Set("vnc_port", jsonutils.NewInt(int64(vncPort)))
			data.Set("sync_qemu_cmdline", jsonutils.JSONTrue)
			if err := s.saveScripts(data); err != nil {
				log.Errorf("failed save script: %s", err)
			}
		}

		if setUefiBootOrder && s.getBios() == api.VM_BOOT_MODE_UEFI {
			if err := s.setUefiBootOrder(ctx); err != nil {
				log.Errorf("failed set uefi boot order %s", err)
				errs = append(errs, err)
			}
		}

		if len(errs) == 0 {
			hostutils.TaskComplete(ctx, nil)
		} else {
			var reason string
			for _, err := range errs {
				reason += "; " + err.Error()
			}
			hostutils.TaskFailed(ctx, reason[2:])
		}
	}

	NewGuestSyncConfigTaskExecutor(ctx, s, tasks, callBack).Start(1)
	res := jsonutils.NewDict()
	res.Set("task", jsonutils.NewArray(runTaskNames...))
	return res, nil
}

func (s *SKVMGuestInstance) getApptags() []string {
	if tagsStr, ok := s.Desc.Metadata["app_tags"]; ok {
		if len(tagsStr) > 0 {
			return strings.Split(tagsStr, ",")
		}
	}
	return nil
}

func (s *SKVMGuestInstance) getStorageDeviceId() string {
	disks := s.Desc.Disks
	if len(disks) > 0 {
		if len(disks[0].Path) > 0 {
			return fileutils2.GetDevId(disks[0].Path)
		}
	}
	return ""
}

func (s *SKVMGuestInstance) GetCgroupName() string {
	if s.cgroupPid == 0 {
		return ""
	}

	return fmt.Sprintf("%s/server_%s_%d", hostconsts.HOST_CGROUP, s.Id, s.cgroupPid)
}

func (s *SKVMGuestInstance) GuestPrelaunchSetCgroup() {
	s.cgroupPid = s.GetPid()
	//s.setCgroupIo()
	s.setCgroupCpu()
	if err := s.setCgroupCPUSet(); err != nil {
		log.Errorf("Guest %s failed set cgroup cpuset: %s", s.GetName(), err)
	}
}

func (s *SKVMGuestInstance) setCgroupPid() {
	s.cgroupPid = s.GetPid()
}

func (s *SKVMGuestInstance) setCgroupCpu() {
	var (
		cpu       = s.Desc.Cpu
		cpuWeight = 1024
	)

	cgrouputils.NewCGroupCPUTask(strconv.Itoa(s.cgroupPid), s.GetCgroupName(), int(cpu)*cpuWeight).SetTask()
}

func (s *SKVMGuestInstance) setCgroupCPUSet() error {
	if !s.IsRunning() {
		return nil
	}
	cgName := s.GetCgroupName()
	if cgName == "" {
		return errors.Errorf("failed get cgroup name")
	}

	var cpusetStr string
	if len(s.Desc.CpuNumaPin) == 0 {
		cpus := []string{}
		for _, vcpuPin := range s.Desc.VcpuPin {
			cpus = append(cpus, vcpuPin.Pcpus)
		}
		cpusetStr = strings.Join(cpus, ",")
	} else {
		pcpuSetBuilder := cpuset.NewBuilder()
		for i := range s.Desc.CpuNumaPin {
			for j := range s.Desc.CpuNumaPin[i].VcpuPin {
				pcpuSetBuilder.Add(s.Desc.CpuNumaPin[i].VcpuPin[j].Pcpu)
			}
		}
		cpusetStr = pcpuSetBuilder.Result().String()
	}

	guestPid := strconv.Itoa(s.GetPid())
	// guest root cpuset group
	task := cgrouputils.NewCGroupCPUSetTask(guestPid, cgName, cpusetStr, "")
	if !task.SetTask() {
		return errors.Errorf("Cgroup cpuset task failed")
	}

	vcpuThreads, err := s.getVcpuThreadIdMap(s.GetPid())
	if err != nil {
		return err
	}

	if len(s.Desc.CpuNumaPin) > 0 {
		for i := range s.Desc.CpuNumaPin {
			if s.Desc.CpuNumaPin[i].Unregular || s.Desc.CpuNumaPin[i].VcpuPin == nil {
				continue
			}

			for j := range s.Desc.CpuNumaPin[i].VcpuPin {
				vcpuThreadId, ok := vcpuThreads[s.Desc.CpuNumaPin[i].VcpuPin[j].Vcpu]
				if !ok {
					return errors.Errorf("failed get vcpu %d thread id from %v", s.Desc.CpuNumaPin[i].VcpuPin[j].Vcpu, vcpuThreads)
				}
				pcpu := s.Desc.CpuNumaPin[i].VcpuPin[j].Pcpu
				vcpuCgname := path.Join(cgName, vcpuThreadId)
				taskVcpu := cgrouputils.NewCGroupSubCPUSetTask(guestPid, vcpuCgname, strconv.Itoa(pcpu), []string{vcpuThreadId})
				if !taskVcpu.SetTask() {
					return errors.Errorf("Vcpu set cgroup cpuset task failed")
				}
			}
		}
	} else if len(s.Desc.VcpuPin) > 1 {
		// for guest manual set cpuset
		for i := range s.Desc.VcpuPin {
			vcpu, err := strconv.Atoi(s.Desc.VcpuPin[i].Vcpus)
			if err != nil {
				return errors.Wrapf(err, "failed parse vcpupin %s", s.Desc.VcpuPin[i].Vcpus)
			}
			vcpuThreadId, ok := vcpuThreads[vcpu]
			if !ok {
				return errors.Errorf("failed get vcpu %s thread id from %v", s.Desc.VcpuPin[i].Vcpus, vcpuThreads)
			}
			pcpu := s.Desc.VcpuPin[i].Pcpus
			vcpuCgname := path.Join(cgName, vcpuThreadId)
			taskVcpu := cgrouputils.NewCGroupSubCPUSetTask(guestPid, vcpuCgname, pcpu, []string{vcpuThreadId})
			if !taskVcpu.SetTask() {
				return errors.Errorf("Vcpu set cgroup cpuset task failed")
			}
		}
	}

	return nil
}

func (s *SKVMGuestInstance) allocGuestNumaCpuset() error {
	var cpus = make([]int, 0)
	var cpuNumaPin = make([]*desc.SCpuNumaPin, 0)
	var preferNumaNodes = make([]int8, 0)
	for i := range s.Desc.IsolatedDevices {
		if s.Desc.IsolatedDevices[i].NumaNode >= 0 {
			preferNumaNodes = append(preferNumaNodes, s.Desc.IsolatedDevices[i].NumaNode)
			break
		}
	}

	if scpuset, ok := s.Desc.Metadata[api.VM_METADATA_CGROUP_CPUSET]; ok {
		cpusetJson, err := jsonutils.ParseString(scpuset)
		if err != nil {
			log.Errorf("failed parse server %s cpuset %s: %s", s.Id, scpuset, err)
			return errors.Errorf("failed parse server %s cpuset %s: %s", s.Id, scpuset, err)
		}
		input := new(api.ServerCPUSetInput)
		err = cpusetJson.Unmarshal(input)
		if err != nil {
			log.Errorf("failed unmarshal server %s cpuset %s", s.Id, err)
			return errors.Errorf("failed unmarshal server %s cpuset %s", s.Id, err)
		}
		cpus = input.CPUS
		if len(cpus) == int(s.Desc.Cpu) {
			s.Desc.VcpuPin = make([]desc.SCpuPin, len(cpus))
			for i := 0; i < int(s.Desc.Cpu); i++ {
				s.Desc.VcpuPin[i] = desc.SCpuPin{
					Vcpus: strconv.Itoa(i),
					Pcpus: strconv.Itoa(cpus[i]),
				}
			}
		} else {
			s.Desc.VcpuPin = []desc.SCpuPin{
				{
					Vcpus: fmt.Sprintf("0-%d", s.Desc.Cpu-1),
					Pcpus: cpuset.NewCPUSet(cpus...).String(),
				},
			}
		}
		return nil
	}

	nodeNumaCpus, err := s.manager.cpuSet.AllocCpuset(int(s.Desc.Cpu), s.Desc.Mem*1024, preferNumaNodes, s.GetId())
	if err != nil {
		return err
	}
	log.Infof("alloc numa cpus %v", nodeNumaCpus)
	for nodeId, numaCpus := range nodeNumaCpus {
		if s.manager.hostagentNumaAllocate {
			unodeId := uint16(nodeId)
			vcpuPin := make([]desc.SVCpuPin, len(numaCpus.Cpuset))
			for i := range numaCpus.Cpuset {
				vcpuPin[i].Pcpu = numaCpus.Cpuset[i]
			}

			memPin := &desc.SCpuNumaPin{
				SizeMB:    numaCpus.MemSizeKB / 1024, // MB
				NodeId:    &unodeId,
				VcpuPin:   vcpuPin,
				Unregular: numaCpus.Unregular,
			}
			cpuNumaPin = append(cpuNumaPin, memPin)
		}

		cpus = append(cpus, numaCpus.Cpuset...)
	}
	if len(cpuNumaPin) > 0 {
		s.Desc.CpuNumaPin = cpuNumaPin
	} else if !s.manager.hostagentNumaAllocate {
		s.Desc.VcpuPin = []desc.SCpuPin{
			{
				Vcpus: fmt.Sprintf("0-%d", s.Desc.Cpu-1),
				Pcpus: cpuset.NewCPUSet(cpus...).String(),
			},
		}
	}
	return nil
}

func (s *SKVMGuestInstance) GetNeedMergeBackingFileDiskIndexs() []int {
	if s.isDisableAutoMergeSnapshots() {
		return nil
	}
	res := make([]int, 0)
	for _, disk := range s.Desc.Disks {
		if disk.MergeSnapshot {
			res = append(res, int(disk.Index))
		}
	}
	return res
}

func (s *SKVMGuestInstance) streamDisksComplete(ctx context.Context) {
	disks := s.Desc.Disks
	for i, _ := range disks {
		d, _ := storageman.GetManager().GetDiskByPath(disks[i].Path)
		if disks[i].MergeSnapshot {
			if d != nil {
				log.Infof("Disk %s do post create from fuse", d.GetId())
				d.PostCreateFromRemoteHostImage(disks[i].Url, disks[i].SnapshotId)
			}

			disks[i].MergeSnapshot = false
			s.needSyncStreamDisks = true
		}
	}
	if err := SaveLiveDesc(s, s.Desc); err != nil {
		log.Errorf("save guest desc failed %s", err)
	}
	if err := s.delFlatFiles(ctx); err != nil {
		log.Errorf("del flat files failed %s", err)
	}
	go s.sendStreamDisksComplete(ctx)
}

func (s *SKVMGuestInstance) sendStreamDisksComplete(ctx context.Context) {
	for {
		_, err := modules.Servers.PerformAction(hostutils.GetComputeSession(ctx),
			s.Id, "stream-disks-complete", nil)
		if err != nil {
			log.Errorf("stream disks complete sync error %s", err)
			time.Sleep(30 * time.Second)
			continue
		} else {
			break
		}
	}

	s.needSyncStreamDisks = false
	if err := SaveLiveDesc(s, s.Desc); err != nil {
		log.Errorf("save guest desc failed %s", err)
	}

	s.SyncStatus("")
}

func (s *SKVMGuestInstance) GetQemuVersionStr() string {
	return s.QemuVersion
}

func (s *SKVMGuestInstance) optimizeOom() error {
	pid := s.GetPid()
	if pid > 0 {
		return fileutils2.FilePutContents(fmt.Sprintf("/proc/%d/oom_adj", pid), "-17", false)
	}
	return fmt.Errorf("Guest %s not running?", s.GetId())
}

func (s *SKVMGuestInstance) SyncMetadata(meta *jsonutils.JSONDict) error {
	if s.Desc.Metadata == nil {
		s.Desc.Metadata = make(map[string]string)
	}
	meta.Unmarshal(&s.Desc.Metadata)
	_, err := modules.Servers.SetMetadata(hostutils.GetComputeSession(context.Background()),
		s.Id, meta)
	if err != nil {
		log.Errorf("sync metadata error: %v", err)
		return errors.Wrap(err, "set metadata")
	}
	return nil
}

func (s *SKVMGuestInstance) updateChildIndex() error {
	idx := s.getQuorumChildIndex() + 1
	s.Desc.Metadata[api.QUORUM_CHILD_INDEX] = strconv.Itoa(int(idx))
	SaveLiveDesc(s, s.Desc)
	meta := jsonutils.NewDict()
	meta.Set(api.QUORUM_CHILD_INDEX, jsonutils.NewInt(idx))
	return s.SyncMetadata(meta)
}

func (s *SKVMGuestInstance) SetVncPassword() {
	password := seclib.RandomPassword(8)
	s.VncPassword = password
	var callback = func(res string) {
		if len(res) > 0 {
			log.Errorf("Set vnc password failed: %s", res)
		}
	}
	timeutils2.AddTimeout(time.Second*3,
		func() { s.Monitor.SetVncPassword(s.GetVdiProtocol(), password, callback) })
}

func (s *SKVMGuestInstance) OnResumeSyncMetadataInfo() {
	meta := jsonutils.NewDict()
	meta.Set("__qemu_version", jsonutils.NewString(s.GetQemuVersionStr()))
	meta.Set("__vnc_port", jsonutils.NewInt(int64(s.GetVncPort())))
	meta.Set("__enable_cgroup_cpuset", jsonutils.JSONTrue)
	meta.Set(api.VM_METADATA_HOTPLUG_CPU_MEM, jsonutils.NewString("enable"))
	meta.Set(api.VM_METADATA_HOT_REMOVE_NIC, jsonutils.NewString("enable"))
	if len(s.VncPassword) > 0 {
		meta.Set("__vnc_password", jsonutils.NewString(s.VncPassword))
	}
	if s.manager.host.IsHugepagesEnabled() {
		meta.Set("__hugepage", jsonutils.NewString("native"))
	}
	// not exactly
	if !options.HostOptions.HostCpuPassthrough || s.GetOsName() == OS_NAME_MACOS {
		meta.Set("__cpu_mode", jsonutils.NewString(api.CPU_MODE_QEMU))
	} else {
		meta.Set("__cpu_mode", jsonutils.NewString(api.CPU_MODE_HOST))
	}
	if s.hasPcieExtendBus() {
		meta.Set("__pcie_extend_bus", jsonutils.JSONTrue)
	}
	cmdline, err := s.getQemuCmdline()
	if err != nil {
		log.Errorf("Get qemu process cmdline error: %v", err)
	} else {
		meta.Set("__qemu_cmdline", jsonutils.NewString(cmdline))
	}
	//if !s.manager.host.IsSchedulerNumaAllocateEnabled() {
	//	meta.Set(api.VM_METADATA_CPU_NUMA_PIN, jsonutils.Marshal(s.Desc.CpuNumaPin))
	//}
	if s.syncMeta != nil {
		meta.Update(s.syncMeta)
	}
	s.SyncMetadata(meta)
}

func (s *SKVMGuestInstance) SyncQemuCmdline(cmdline string) {
	meta := jsonutils.NewDict()
	meta.Set("__qemu_cmdline", jsonutils.NewString(cmdline))
	s.SyncMetadata(meta)
}

func (s *SKVMGuestInstance) doBlockIoThrottle() {
	disks := s.Desc.Disks
	if len(disks) > 0 {
		s.BlockIoThrottle(context.Background())
	}
}

func (s *SKVMGuestInstance) AddCpu(cpuList []monitor.HotpluggableCPU, cpu int) error {
	var c = make(chan error)
	cb := func(res string) {
		var e error = nil
		if len(res) > 0 {
			e = errors.Errorf("failed add cpu %d: %s", cpu, res)
		}
		c <- e
	}
	if version.GT(s.QemuVersion, "4.0.2") {
		var found = false
		for i := range cpuList {
			if cpuList[i].Props.SocketID == nil || cpuList[i].Props.CoreID == nil {
				continue
			}
			if cpuList[i].QomPath != nil {
				// cpu present
				continue
			}
			cpusPerSocket := int(s.Desc.CpuDesc.MaxCpus / s.Desc.CpuDesc.Sockets)
			coreId := int(*cpuList[i].Props.CoreID) + cpusPerSocket*int(*cpuList[i].Props.SocketID)
			if coreId == cpu {
				found = true
				params := map[string]interface{}{
					"id":        fmt.Sprintf("cpu-%d", cpu),
					"core-id":   cpu % cpusPerSocket,
					"socket-id": *cpuList[i].Props.SocketID,
				}
				if cpuList[i].Props.ThreadID != nil {
					params["thread-id"] = *cpuList[i].Props.ThreadID
				}
				s.Monitor.DeviceAddCpu(cpuList[i].Type, params, cb)
				break
			}
		}

		if !found {
			return errors.Errorf("hot pluggable cpu %d not found", cpu)
		}
	} else {
		s.Monitor.AddCpu(cpu, cb)
	}
	err, _ := <-c
	return err
}

func (s *SKVMGuestInstance) startHotPlugVcpus(vcpuSet []int) error {
	cpuList, err := s.getHotpluggableCPUList()
	if err != nil {
		return errors.Wrap(err, "getHotpluggableCPUList")
	}

	for i := range vcpuSet {
		if vcpuSet[i] == 0 {
			// skip vcpu 0, added on qemu cmdline -smp 1
			continue
		}

		err = s.AddCpu(cpuList, vcpuSet[i])
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *SKVMGuestInstance) hotPlugCpus() error {
	if !s.IsSupportCpuHotplug() {
		return nil
	}
	var vcpuSet = make([]int, 0)
	if s.Desc.MemDesc.Mem != nil && len(s.Desc.MemDesc.Mem.Mems) > 0 {
		for i := range s.Desc.CpuNumaPin {
			for j := range s.Desc.CpuNumaPin[i].VcpuPin {
				vcpuSet = append(vcpuSet, s.Desc.CpuNumaPin[i].VcpuPin[j].Vcpu)
			}
		}
	}
	if len(vcpuSet) > 0 {
		return s.startHotPlugVcpus(vcpuSet)
	}
	return nil
}

func (s *SKVMGuestInstance) onGuestPrelaunch() error {
	if s.LiveMigrateDestPort == nil && !s.Desc.IsSlave {
		if err := s.setupGuest(); err != nil {
			return err
		}
	}

	if !s.Desc.IsSlave {
		if options.HostOptions.SetVncPassword {
			s.SetVncPassword()
		}
		if s.isMemcleanEnabled() {
			if err := s.startMemCleaner(); err != nil {
				return err
			}
		}
		s.OnResumeSyncMetadataInfo()
		s.doBlockIoThrottle()
	}
	s.LiveMigrateDestPort = nil
	return nil
}

func (s *SKVMGuestInstance) setupGuest() error {
	if err := s.hotPlugCpus(); err != nil {
		return err
	}
	s.GuestPrelaunchSetCgroup()
	s.optimizeOom()
	return nil
}

func (s *SKVMGuestInstance) CleanImportMetadata() *jsonutils.JSONDict {
	meta := jsonutils.NewDict()
	if len(s.Desc.Metadata["__origin_id"]) > 0 {
		meta.Set("__origin_id", jsonutils.NewString(""))
		delete(s.Desc.Metadata, "__origin_id")
	}
	if len(s.Desc.Metadata["__monitor_path"]) > 0 {
		meta.Set("__monitor_path", jsonutils.NewString(""))
		delete(s.Desc.Metadata, "__monitor_path")
	}

	if meta.Length() > 0 {
		// update local metadata record, after monitor started updata region record
		SaveLiveDesc(s, s.Desc)
		return meta
	}
	return nil
}

func (s *SKVMGuestInstance) ListStateFilePaths() []string {
	var ret = []string{}
	if fileutils2.Exists(s.HomeDir()) {
		files, err := ioutil.ReadDir(s.HomeDir())
		if err != nil {
			log.Errorln(err)
			return nil
		}
		for _, f := range files {
			if strings.HasPrefix(f.Name(), STATE_FILE_PREFIX) {
				ret = append(ret, path.Join(s.HomeDir(), f.Name()))
			}
		}
	}
	return ret
}

func (s *SKVMGuestInstance) CleanStatefiles() {
	for _, stateFile := range s.ListStateFilePaths() {
		log.Infof("Server %s remove statefile %q", s.GetName(), stateFile)
		if _, err := procutils.NewCommand("mountpoint", stateFile).Output(); err == nil {
			if output, err := procutils.NewCommand("umount", stateFile).Output(); err != nil {
				log.Errorf("umount %s failed: %s, %s", stateFile, err, output)
			}
		}
		if output, err := procutils.NewCommand("rm", "-rf", stateFile).Output(); err != nil {
			log.Errorf("failed rm %s: %s, %s", stateFile, err, output)
		}
	}
	if output, err := procutils.NewCommand("rm", "-rf", s.GetFuseTmpPath()).Output(); err != nil {
		log.Errorf("failed rm %s: %s, %s", s.GetFuseTmpPath(), err, output)
	}
}

func (s *SKVMGuestInstance) GetFuseTmpPath() string {
	return path.Join(s.HomeDir(), "tmp")
}

func (s *SKVMGuestInstance) StreamDisks(ctx context.Context, callback func(), disksIdx []int, totalCnt, completedCnt int) {
	log.Infof("Start guest block stream task %s ...", s.GetName())
	task := NewGuestStreamDisksTask(ctx, s, callback, disksIdx, totalCnt, completedCnt)
	task.Start()
}

func (s *SKVMGuestInstance) isLiveSnapshotEnabled() bool {
	if version.GE(s.QemuVersion, "2.12.1") {
		return true
	} else {
		return false
	}
}

func (s *SKVMGuestInstance) ExecReloadDiskTask(ctx context.Context, disk storageman.IDisk) (jsonutils.JSONObject, error) {
	if s.IsRunning() {
		if s.isLiveSnapshotEnabled() {
			task := NewGuestReloadDiskTask(ctx, s, disk)
			return nil, task.WaitSnapshotReplaced(task.Start)
		} else {
			return nil, fmt.Errorf("Guest dosen't support reload disk")
		}
	} else {
		res := jsonutils.NewDict()
		res.Set("reopen", jsonutils.JSONTrue)
		return res, nil
	}
}

func (s *SKVMGuestInstance) DoSnapshot(ctx context.Context, snapshotParams *SDiskSnapshot) (jsonutils.JSONObject, error) {
	return s.ExecDiskSnapshotTask(ctx, snapshotParams.UserCred, snapshotParams.Disk, snapshotParams.SnapshotId)
}

func (s *SKVMGuestInstance) ExecDiskSnapshotTask(
	ctx context.Context, userCred mcclient.TokenCredential, disk storageman.IDisk, snapshotId string,
) (jsonutils.JSONObject, error) {
	var (
		encryptKey = ""
		encFormat  qemuimg.TEncryptFormat
		encAlg     seclib2.TSymEncAlg
	)
	if s.isEncrypted() {
		key, err := s.getEncryptKey(ctx, userCred)
		if err != nil {
			return nil, errors.Wrap(err, "getEncryptKey")
		}
		encryptKey = key.Key
		encFormat = qemuimg.EncryptFormatLuks
		encAlg = key.Alg
	}
	if s.IsRunning() {
		if !s.isLiveSnapshotEnabled() {
			return nil, fmt.Errorf("Guest dosen't support live snapshot")
		}
		err := disk.CreateSnapshot(snapshotId, encryptKey, encFormat, encAlg)
		if err != nil {
			return nil, errors.Wrap(err, "disk.CreateSnapshot")
		}
		task := NewGuestDiskSnapshotTask(ctx, s, disk, snapshotId)
		task.Start()
		return nil, nil
	} else {
		return s.StaticSaveSnapshot(ctx, disk, snapshotId, encryptKey, encFormat, encAlg)
	}
}

func (s *SKVMGuestInstance) StaticSaveSnapshot(
	ctx context.Context, disk storageman.IDisk, snapshotId string,
	encryptKey string, encFormat qemuimg.TEncryptFormat, encAlg seclib2.TSymEncAlg,
) (jsonutils.JSONObject, error) {
	err := disk.CreateSnapshot(snapshotId, encryptKey, encFormat, encAlg)
	if err != nil {
		return nil, errors.Wrap(err, "disk.CreateSnapshot")
	}
	location := path.Join(disk.GetSnapshotLocation(), snapshotId)
	res := jsonutils.NewDict()
	res.Set("location", jsonutils.NewString(location))
	return res, nil
}

func (s *SKVMGuestInstance) DeleteSnapshot(ctx context.Context, delParams *SDeleteDiskSnapshot) (jsonutils.JSONObject, error) {
	if !utils.IsInStringArray(delParams.Disk.GetType(), []string{api.STORAGE_LOCAL, api.STORAGE_LVM, api.STORAGE_SLVM}) {
		res := jsonutils.NewDict()
		res.Set("deleted", jsonutils.JSONTrue)
		return res, delParams.Disk.DeleteSnapshot(delParams.DeleteSnapshot, delParams.SnapshotIds, delParams.EncryptInfo)
	}
	return s.ExecDeleteSnapshotTask(ctx, delParams.Disk, delParams.DeleteSnapshot, delParams.SnapshotIds, delParams.EncryptInfo,
		delParams.TotalDeleteSnapshotCount, delParams.DeletedSnapshotCount)
}

func (s *SKVMGuestInstance) ExecDeleteSnapshotTask(
	ctx context.Context, disk storageman.IDisk,
	deleteSnapshot string, snapshotIds []string, encryptInfo apis.SEncryptInfo,
	totalDeleteSnapshotCount, deletedSnapshotCount int,
) (jsonutils.JSONObject, error) {
	if s.IsRunning() {
		if s.isLiveSnapshotEnabled() {
			task := NewGuestSnapshotDeleteTask(ctx, s, disk, deleteSnapshot, snapshotIds, encryptInfo)
			task.Start(totalDeleteSnapshotCount, deletedSnapshotCount)
			return nil, nil
		} else {
			return nil, fmt.Errorf("Guest dosen't support live snapshot delete")
		}
	} else {
		return s.deleteStaticSnapshotFile(ctx, disk, deleteSnapshot, snapshotIds, encryptInfo)
	}
}

func (s *SKVMGuestInstance) deleteStaticSnapshotFile(
	ctx context.Context, disk storageman.IDisk, deleteSnapshot string, snapshotIds []string, encryptInfo apis.SEncryptInfo,
) (jsonutils.JSONObject, error) {
	if err := disk.DeleteSnapshot(deleteSnapshot, snapshotIds, encryptInfo); err != nil {
		log.Errorln(err)
		return nil, err
	}
	res := jsonutils.NewDict()
	res.Set("deleted", jsonutils.JSONTrue)
	return res, nil
}

func GetMemorySnapshotPath(serverId, instanceSnapshotId string) string {
	dir := options.HostOptions.MemorySnapshotsPath
	memSnapPath := filepath.Join(dir, serverId, instanceSnapshotId)
	return memSnapPath
}

func (s *SKVMGuestInstance) ExecMemorySnapshotTask(ctx context.Context, input *hostapi.GuestMemorySnapshotRequest) (jsonutils.JSONObject, error) {
	if !s.IsRunning() {
		return nil, errors.Errorf("Server is not running status")
	}
	if s.IsSuspend() {
		return nil, errors.Errorf("Server is suspend status")
	}
	memSnapPath := GetMemorySnapshotPath(s.GetId(), input.InstanceSnapshotId)
	dir := filepath.Dir(memSnapPath)
	if err := procutils.NewRemoteCommandAsFarAsPossible("mkdir", "-p", dir).Run(); err != nil {
		return nil, errors.Wrapf(err, "mkdir -p %q", dir)
	}
	NewGuestSuspendTask(s, ctx, func(_ *SGuestSuspendTask, memStatPath string) {
		log.Infof("Memory state file %q saved, move it to %q", memStatPath, memSnapPath)
		sizeBytes := fileutils2.FileSize(memStatPath)
		sizeKB := sizeBytes / 1024
		checksum, err := fileutils2.FastCheckSum(memStatPath)
		if err != nil {
			hostutils.TaskFailed(ctx, fmt.Sprintf("calculate statefile %q checksum: %v", memStatPath, err))
			return
		}
		if err := procutils.NewRemoteCommandAsFarAsPossible("mv", memStatPath, memSnapPath).Run(); err != nil {
			hostutils.TaskFailed(ctx, fmt.Sprintf("move statefile %q to memory snapshot %q: %v", memStatPath, memSnapPath, err))
			return
		}
		resumeTask := NewGuestResumeTask(ctx, s, false, false)
		resumeTask.SetGetTaskData(func() (jsonutils.JSONObject, error) {
			resp := &hostapi.GuestMemorySnapshotResponse{
				MemorySnapshotPath: memSnapPath,
				SizeKB:             sizeKB,
				Checksum:           checksum,
			}
			return jsonutils.Marshal(resp), nil
		})
		resumeTask.Start()
	}).Start()
	return nil, nil
}

func (s *SKVMGuestInstance) ExecMemorySnapshotResetTask(ctx context.Context, input *hostapi.GuestMemorySnapshotResetRequest) (jsonutils.JSONObject, error) {
	if !s.IsStopped() {
		return nil, errors.Errorf("Server is not stopped status")
	}
	memStatPath := s.GetStateFilePath("")
	if err := procutils.NewRemoteCommandAsFarAsPossible("ln", "-s", input.Path, memStatPath).Run(); err != nil {
		hostutils.TaskFailed(ctx, fmt.Sprintf("move %q to %q: %v", input.Path, memStatPath, err))
		return nil, err
	}
	if input.Checksum != "" {
		handleErr := func(msg string) error {
			// remove linked snapshot path
			if err := procutils.NewRemoteCommandAsFarAsPossible("unlink", memStatPath).Run(); err != nil {
				msg = errors.Wrapf(err, "unlink statfile cause %s", msg).Error()
			}
			hostutils.TaskFailed(ctx, msg)
			return errors.Error(msg)
		}
		checksum, err := fileutils2.FastCheckSum(memStatPath)
		if err != nil {
			return nil, handleErr(fmt.Sprintf("calculate statefile %s checksum: %v", memStatPath, err))
		}
		if checksum != input.Checksum {
			data := jsonutils.NewDict()
			data.Set("name", jsonutils.NewString(input.InstanceSnapshotId))
			notifyclient.SystemExceptionNotifyWithResult(context.Background(), noapi.ActionChecksumTest, noapi.TOPIC_RESOURCE_SNAPSHOT, noapi.ResultFailed, data)
			return nil, handleErr(fmt.Sprintf("calculate checksum %s != %s", checksum, input.Checksum))
		}
	}
	hostutils.TaskComplete(ctx, nil)
	return nil, nil
}

func (s *SKVMGuestInstance) PrepareDisksMigrate(liveMigrate bool) (*jsonutils.JSONDict, *jsonutils.JSONDict, bool, error) {
	disksBackFile := jsonutils.NewDict()
	diskSnapsChain := jsonutils.NewDict()
	sysDiskHasTemplate := false
	storageIdUpdated := false
	for i := range s.Desc.Disks {
		disk := s.Desc.Disks[i]
		if disk.Path != "" {
			d, err := storageman.GetManager().GetDiskByPath(disk.Path)
			if err != nil {
				return nil, nil, false, errors.Wrapf(err, "GetDiskByPath(%s)", disk.Path)
			}
			if d.GetType() == api.STORAGE_LOCAL || d.GetType() == api.STORAGE_LVM {
				snaps, back, hasTemplate, err := d.PrepareMigrate(liveMigrate)
				if err != nil {
					return nil, nil, false, err
				}
				if len(back) > 0 {
					disksBackFile.Set(disk.DiskId, jsonutils.NewString(back))
				}
				if len(snaps) > 0 {
					diskSnapsChain.Set(disk.DiskId, jsonutils.NewStringArray(snaps))
				}
				if hasTemplate {
					sysDiskHasTemplate = hasTemplate
				}
			} else if d.GetType() == api.STORAGE_SLVM {
				if d.GetStorage().Lvmlockd() {
					if err := lvmutils.LVActive(d.GetPath(), d.GetStorage().Lvmlockd(), false); err != nil {
						return nil, nil, false, errors.Wrap(err, "lvm active with share")
					}
				}
			}
			storage := d.GetStorage()
			if storage != nil && storage.GetId() != disk.StorageId && storage.GetId() == disk.TargetStorageId {
				// fix storage id not correct
				disk.StorageId = disk.TargetStorageId
				disk.TargetStorageId = ""
				storageIdUpdated = true
			}
		}
	}
	if storageIdUpdated {
		err := SaveLiveDesc(s, s.Desc)
		if err != nil {
			return nil, nil, false, err
		}
	}

	return disksBackFile, diskSnapsChain, sysDiskHasTemplate, nil
}

func (s *SKVMGuestInstance) prepareNicsForVolatileGuestResume() error {
	for _, nic := range s.Desc.Nics {
		bridge := nic.Bridge
		dev := s.manager.GetHost().GetBridgeDev(bridge)
		if dev == nil {
			return fmt.Errorf("Can't find bridge %s", bridge)
		}
		if err := dev.OnVolatileGuestResume(nic); err != nil {
			return errors.Wrap(err, "dev.OnVolatileGuestResume")
		}
	}
	return nil
}

func (s *SKVMGuestInstance) OnlineResizeDisk(ctx context.Context, disk storageman.IDisk, sizeMB int64) {
	task := NewGuestOnlineResizeDiskTask(ctx, s, disk, sizeMB)
	task.Start()
}

func (s *SKVMGuestInstance) BlockIoThrottle(ctx context.Context) {
	task := SGuestBlockIoThrottleTask{s, ctx}
	task.Start()
}

func (s *SKVMGuestInstance) IsSharedStorage() bool {
	disks := s.Desc.Disks
	for i := 0; i < len(disks); i++ {
		disk, err := storageman.GetManager().GetDiskByPath(disks[i].Path)
		if err != nil {
			log.Errorf("failed find disk by path %s", disks[i].Path)
			return false
		}
		if !utils.IsInStringArray(disk.GetType(), api.SHARED_STORAGE) {
			return false
		}
	}
	return true
}

func (s *SKVMGuestInstance) generateDiskSetupScripts(disks []*desc.SGuestDisk) (string, error) {
	slvmImages := map[string]string{}
	cmd := " "
	for i := range disks {
		diskPath := disks[i].Path
		d, err := storageman.GetManager().GetDiskByPath(diskPath)
		if err != nil {
			return "", errors.Wrapf(err, "GetDiskByPath(%s)", diskPath)
		}
		if d.GetType() == api.STORAGE_SLVM && disks[i].TemplateId != "" {
			slvmImages[disks[i].StorageId] = disks[i].TemplateId
		}
		if len(disks[i].StorageType) == 0 {
			disks[i].StorageType = d.GetType()
		}
		diskIndex := disks[i].Index
		cmd += d.GetDiskSetupScripts(int(diskIndex))
	}

	for storageId, imageId := range slvmImages {
		storage := storageman.GetManager().GetStorage(storageId)
		imageCacheManager := storageman.GetManager().GetStoragecacheById(storage.GetStoragecacheId())
		imageCacheManager.LoadImageCache(imageId)
	}
	return cmd, nil
}

func (s *SKVMGuestInstance) GetSriovDeviceByNetworkIndex(networkIndex int) (isolated_device.IDevice, error) {
	manager := s.manager.GetHost().GetIsolatedDeviceManager()
	for i := 0; i < len(s.Desc.IsolatedDevices); i++ {
		if s.Desc.IsolatedDevices[i].DevType == api.NIC_TYPE &&
			s.Desc.IsolatedDevices[i].NetworkIndex == networkIndex {
			if dev := manager.GetDeviceByAddr(s.Desc.IsolatedDevices[i].Addr); dev == nil {
				return nil, errors.Errorf("get device by addr failed")
			} else {
				return dev, nil
			}
		}
	}
	return nil, errors.Errorf("network index %d no sriov device found", networkIndex)
}

var sriovInitFunc = `
function sriov_vf_init() {
	ip link set dev $1 vf $2 mac $3 vlan $4
	ip link set dev $1 vf $2 spoofchk $5
	ip link set dev $1 vf $2 max_tx_rate $6
}`

func srcMacCheckFunc(srcMacCheck bool) string {
	if srcMacCheck {
		return "on"
	}
	return "off"
}

func getVfVlan(vlan int) int {
	if vlan == 1 {
		return 0
	}
	return vlan
}

func getIbNodeMac(mac string) string {
	return "00:01:" + mac
}

func getIbPortMac(mac string) string {
	return "00:10:" + mac
}

func (s *SKVMGuestInstance) sriovNicAttachInitScript(networkIndex int, dev isolated_device.IDevice) (string, error) {
	for i := range s.Desc.Nics {
		if s.Desc.Nics[i].Driver == "vfio-pci" && s.Desc.Nics[i].Index == networkIndex {
			cmd := s.generateSriovInitCmd(i, dev)
			return sriovInitFunc + " && " + cmd, nil
		}
	}
	return "", errors.Errorf("no nic found for index %d", networkIndex)
}

func (s *SKVMGuestInstance) generateSRIOVInitScripts() (string, error) {
	var cmd = ""

	for i := range s.Desc.Nics {
		if s.Desc.Nics[i].Driver == "vfio-pci" {
			dev, err := s.GetSriovDeviceByNetworkIndex(s.Desc.Nics[i].Index)
			if err != nil {
				return "", err
			}
			cmd += s.generateSriovInitCmd(i, dev)
		}
	}
	if len(cmd) > 0 {
		cmd = sriovInitFunc + "\n" + cmd
	}
	return cmd, nil
}

func (s *SKVMGuestInstance) generateSriovInitCmd(i int, dev isolated_device.IDevice) string {
	var cmd = ""
	if dev.GetOvsOffloadInterfaceName() != "" {
		cmd += fmt.Sprintf("ip link set dev %s vf %d mac %s max_tx_rate %d\n",
			dev.GetPfName(), dev.GetVirtfn(), s.Desc.Nics[i].Mac, s.Desc.Nics[i].Bw)
		cmd += s.getNicUpScriptPath(s.Desc.Nics[i]) + "\n"
	} else if dev.IsInfinibandNic() {
		sriovPath := path.Join("/sys/class/net", dev.GetPfName(), "device/sriov", strconv.Itoa(dev.GetVirtfn()))
		cmd = fmt.Sprintf("echo Follow > %s/policy\n", sriovPath)
		cmd += fmt.Sprintf("echo %s > %s/node\n", getIbNodeMac(s.Desc.Nics[i].Mac), sriovPath)
		cmd += fmt.Sprintf("echo %s > %s/port\n", getIbPortMac(s.Desc.Nics[i].Mac), sriovPath)
	} else {
		cmd += fmt.Sprintf(
			"sriov_vf_init %s %d %s %d %s %d\n",
			dev.GetPfName(), dev.GetVirtfn(), s.Desc.Nics[i].Mac,
			getVfVlan(s.Desc.Nics[i].Vlan), srcMacCheckFunc(s.Desc.SrcMacCheck), s.Desc.Nics[i].Bw,
		)
	}
	return cmd
}

func (s *SKVMGuestInstance) reconfigureVfioNicsBandwidth(nicDesc *desc.SGuestNetwork) error {
	if nicDesc.Driver == "vfio-pci" {
		dev, err := s.GetSriovDeviceByNetworkIndex(nicDesc.Index)
		if err != nil {
			return errors.Wrap(err, "reconfigureVfioNicsBandwidth")
		}
		out, err := procutils.NewRemoteCommandAsFarAsPossible("ip", "link", "set", "dev", dev.GetPfName(),
			"vf", strconv.Itoa(dev.GetVirtfn()), "max_tx_rate", strconv.Itoa(nicDesc.Bw)).Output()
		if err != nil {
			return errors.Wrapf(err, "reconfigureVfioNicsBandwidth set max_tx_rate %s", out)
		}
	}
	return nil
}

func (s *SKVMGuestInstance) getQemuCmdline() (string, error) {
	content, err := fileutils2.FileGetContents(s.GetStartScriptPath())
	if err != nil {
		return "", errors.Wrap(err, "get startvm content")
	}
	return s.getQemuCmdlineFromContent(content)
}

func (s *SKVMGuestInstance) getQemuCmdlineFromContent(content string) (string, error) {
	cmdReg := regexp.MustCompile(`CMD="(?P<cmd>.*)"`)
	cmdStr := regutils2.GetParams(cmdReg, content)["cmd"]
	if cmdStr == "" {
		return "", errors.Errorf("Not found CMD content")
	}
	return cmdStr, nil
}

func (s *SKVMGuestInstance) CPUSet(ctx context.Context, input []int) (*api.ServerCPUSetResp, error) {
	if !s.IsRunning() {
		return nil, nil
	}

	var cpusetStr string
	if input != nil {
		cpus := []string{}
		for _, id := range input {
			cpus = append(cpus, fmt.Sprintf("%d", id))
		}
		cpusetStr = strings.Join(cpus, ",")
	}

	task := cgrouputils.NewCGroupCPUSetTask(strconv.Itoa(s.GetPid()), s.GetCgroupName(), cpusetStr, "")
	if !task.SetTask() {
		return nil, errors.Errorf("Cgroup cpuset task failed")
	}
	return new(api.ServerCPUSetResp), nil
}

func (s *SKVMGuestInstance) getVcpuThreadIdMap(guestPid int) (map[int]string, error) {
	tasksDir := fmt.Sprintf("/proc/%d/task", guestPid)
	taskFiles, err := ioutil.ReadDir(tasksDir)
	if err != nil {
		return nil, errors.Wrapf(err, "read dir %s", tasksDir)
	}

	var vcpuThreads = map[int]string{}
	for i := range taskFiles {
		if !taskFiles[i].IsDir() {
			log.Warningf("task %s/%s is not dir?", tasksDir, taskFiles[i].Name())
			continue
		}
		_, err := strconv.Atoi(taskFiles[i].Name())
		if err != nil {
			return nil, errors.Wrapf(err, "failed parse thread id %s", taskFiles[i].Name())
		}

		// vcpu thread comm eg: CPU 0/KVM
		taskComm := path.Join(tasksDir, taskFiles[i].Name(), "comm")
		if cmd, err := fileutils2.FileGetContents(taskComm); err != nil {
			return nil, errors.Wrapf(err, "failed get task %s command", taskComm)
		} else {
			cmd = strings.TrimSpace(cmd)
			if strings.HasPrefix(cmd, "CPU ") && strings.HasSuffix(cmd, "/KVM") {
				vcpuId, err := strconv.Atoi(cmd[4 : len(cmd)-4])
				if err != nil {
					return nil, errors.Wrapf(err, "failed parse %s to int", cmd)
				}
				vcpuThreads[vcpuId] = taskFiles[i].Name()
			}
		}
	}
	return vcpuThreads, nil
}

func (s *SKVMGuestInstance) CPUSetRemove(ctx context.Context) error {
	delete(s.Desc.Metadata, api.VM_METADATA_CGROUP_CPUSET)
	if err := SaveLiveDesc(s, s.Desc); err != nil {
		return errors.Wrap(err, "save desc after update metadata")
	}
	if !s.IsRunning() {
		return nil
	}
	task := cgrouputils.NewCGroupCPUSetTask(strconv.Itoa(s.GetPid()), s.GetCgroupName(), "", "")
	if !task.RemoveTask() {
		return errors.Errorf("Remove task error happened, please lookup host log")
	}
	return nil
}

func (s *SKVMGuestInstance) GetUploadStatus(ctx context.Context, reason string) (*api.HostUploadGuestStatusInput, error) {
	var status = api.VM_READY
	if s.IsSuspend() {
		status = api.VM_SUSPEND
	}
	statusInput := &apis.PerformStatusInput{
		Status:      status,
		Reason:      reason,
		PowerStates: GetPowerStates(s),
		HostId:      hostinfo.Instance().HostId,
	}
	if s.IsRunning() {
		blkJobCnt := s.BlockJobsCount()
		statusInput.Status = api.VM_RUNNING
		if blkJobCnt > 0 {
			statusInput.Status = api.VM_BLOCK_STREAM
		}
	}
	return &api.HostUploadGuestStatusInput{
		PerformStatusInput: *statusInput,
	}, nil
}

func (s *SKVMGuestInstance) PostUploadStatus(resp *api.HostUploadGuestStatusInput, reason string) {
}

// except isBatch is false, the call is a sync call
func (s *SKVMGuestInstance) HandleGuestStatus(ctx context.Context, resp *api.HostUploadGuestStatusInput, isBatch bool) *api.HostUploadGuestStatusInput {
	if resp.Status == GUEST_RUNNING && s.pciUninitialized {
		resp.Status = api.VM_UNSYNC
	} else if resp.Status == GUEST_RUNNING {
		var runCb = func() {
			blockJobsCount := s.BlockJobsCount()
			if blockJobsCount > 0 {
				resp.Status = GUEST_BLOCK_STREAM
			}
			resp.BlockJobsCount = blockJobsCount
			hostutils.TaskComplete(ctx, jsonutils.Marshal(resp))
		}
		if s.Monitor == nil && !s.IsStopping() && !isBatch {
			// 处理虚拟机手动启动，这里同步状态恢复monitor的情况，正常探测状态不会走这里，可以忽略
			if err := s.StartMonitor(context.Background(), runCb, false); err != nil {
				// 如果启动Monitor失败，则放弃启动，直接返回
				log.Errorf("guest %s failed start monitor %s", s.GetName(), err)
			} else {
				// start monitor success, the task will be handled there, return nil to inform the caller
				return nil
			}
		} else if s.Monitor != nil && s.IsRunning() {
			blockJobsCount := s.BlockJobsCount()
			if blockJobsCount > 0 {
				resp.Status = GUEST_BLOCK_STREAM
			}
			resp.BlockJobsCount = blockJobsCount
		}
	}
	return resp
}

func (s *SKVMGuestInstance) startKickstartMonitorIfNeeded() {
	if s.kickstartMonitor == nil {
		return
	}

	if !s.shouldUseKickstart() {
		log.Infof("Kickstart not needed for server %s, skip starting monitor", s.Id)
		return
	}

	log.Infof("Starting kickstart monitor for server %s", s.Id)

	if err := s.kickstartMonitor.updateKickstartStatus(api.VM_KICKSTART_INSTALLING); err != nil {
		log.Errorf("Failed to update kickstart status to installing for server %s: %v", s.Id, err)
	} else {
		log.Debugf("Kickstart status updated to installing for server %s", s.Id)
	}

	if err := s.kickstartMonitor.Start(); err != nil {
		log.Errorf("Failed to start kickstart monitor for server %s: %s", s.Id, err)
	}
}

func (s *SKVMGuestInstance) cleanupKickstartMonitor() {
	if s.kickstartMonitor != nil {
		s.kickstartMonitor.Close()
		s.kickstartMonitor = nil
		log.Infof("Kickstart monitor cleaned up for server %s", s.Id)
	}
}
