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
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/mcclient"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
)

const (
	// PodCgroupName is the directory under the cgroup mount that holds Cloudpods
	// pod processes. It matches guestman.PodCgroupParent without the leading
	// slash. This package cannot import guestman: guestman imports isolated_device.
	PodCgroupName = "cloudpods"

	foreignOccupancyReleaseRounds = 3
)

// ForeignOccupancyUpdate is one GPU whose external-process conclusion changed.
type ForeignOccupancyUpdate struct {
	CloudId   string
	Occupied  bool
	Processes []api.IsolatedDeviceForeignProcess
}

// ForeignComputeProcess is one compute process a vendor tool reported on a card.
// DeviceKey is the physical card id, shared by slices of that card.
type ForeignComputeProcess struct {
	Pid       int
	Name      string
	DeviceKey string
	MemoryMb  int
}

// ForeignProcessProbe is implemented by one GPU vendor.
// DeviceKey returns the physical card id, or "" when this probe does not own the device.
// QueryComputeProcesses lists compute processes. The probe drops its own daemon
// processes (NVIDIA drops nvidia-cuda-mps). A query error keeps the last conclusion
// for the devices this probe owns, and does not affect other probes.
type ForeignProcessProbe interface {
	Name() string
	DeviceKey(dev IDevice) string
	QueryComputeProcesses() ([]ForeignComputeProcess, error)
}

// ForeignOccupancyReporter is implemented by devices that track processes
// outside Cloudpods pods.
type ForeignOccupancyReporter interface {
	TracksForeignOccupancy() bool
	GetForeignOccupied() bool
	GetForeignProcesses() []api.IsolatedDeviceForeignProcess
}

// ForeignOccupancySeeder loads the conclusion already stored in region so a
// failed probe does not report the card as free.
type ForeignOccupancySeeder interface {
	SeedForeignOccupancy(occupied bool, holders []api.IsolatedDeviceForeignProcess)
}

type foreignTracker interface {
	TracksForeignOccupancy() bool
	GetForeignOccupied() bool
	GetForeignProcesses() []api.IsolatedDeviceForeignProcess
	SetForeignOccupancy(occupied bool, holders []api.IsolatedDeviceForeignProcess)
}

var (
	foreignProbeMu       sync.Mutex
	foreignProcessProbes []ForeignProcessProbe
	defaultForeignBook   = &foreignOccupancyBook{cards: map[string]*foreignCardState{}}
)

func RegisterForeignProcessProbe(probe ForeignProcessProbe) {
	if probe == nil {
		return
	}
	foreignProbeMu.Lock()
	foreignProcessProbes = append(foreignProcessProbes, probe)
	foreignProbeMu.Unlock()
}

func snapshotForeignProbes() []ForeignProcessProbe {
	foreignProbeMu.Lock()
	defer foreignProbeMu.Unlock()
	out := make([]ForeignProcessProbe, len(foreignProcessProbes))
	copy(out, foreignProcessProbes)
	return out
}

func (man *isolatedDeviceManager) RefreshForeignOccupancy(session *mcclient.ClientSession, push bool) {
	if man == nil {
		return
	}
	probes := snapshotForeignProbes()
	if len(probes) == 0 {
		return
	}
	ownOK, own := readPodCgroupPIDs()
	updates := applyForeignProcessProbes(defaultForeignBook, man.devices, probes, ownOK, own)
	if !push || session == nil {
		return
	}
	for _, update := range updates {
		if update.CloudId == "" {
			continue
		}
		if err := pushForeignOccupancy(session, update); err != nil {
			log.Errorf("update isolated device %s foreign occupancy: %s", update.CloudId, err)
		}
	}
}

func pushForeignOccupancy(session *mcclient.ClientSession, update ForeignOccupancyUpdate) error {
	procs := update.Processes
	if procs == nil {
		procs = []api.IsolatedDeviceForeignProcess{}
	}
	data := jsonutils.NewDict()
	data.Set("foreign_occupied", jsonutils.NewBool(update.Occupied))
	data.Set("foreign_processes", jsonutils.Marshal(procs))
	_, err := modules.IsolatedDevices.Update(session, update.CloudId, data)
	return err
}

func sameForeignProcesses(a, b []api.IsolatedDeviceForeignProcess) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func copyForeignProcesses(in []api.IsolatedDeviceForeignProcess) []api.IsolatedDeviceForeignProcess {
	if len(in) == 0 {
		return nil
	}
	out := make([]api.IsolatedDeviceForeignProcess, len(in))
	copy(out, in)
	return out
}

// podCgroupRoot is <cgroup mount>/[cpuset/]cloudpods. cgroup v1 keeps pods
// under the cpuset controller; cgroup v2 uses the unified mount.
func podCgroupRoot() (string, error) {
	base := "/sys/fs/cgroup"
	if !fileutils2.Exists(base) {
		base = "/cgroup"
		if !fileutils2.Exists(base) {
			return "", errors.Error("cgroup mount not found")
		}
	}
	cpuset := filepath.Join(base, "cpuset")
	if fileutils2.Exists(cpuset) {
		base = cpuset
	}
	return filepath.Join(base, PodCgroupName), nil
}

// readPodCgroupPIDs lists PIDs that belong to Cloudpods pods.
// A missing pod directory is an empty own-set. A missing mount or a read
// error is a failed probe: every claimed card keeps its last conclusion.
func readPodCgroupPIDs() (bool, map[int]struct{}) {
	root, err := podCgroupRoot()
	if err != nil {
		log.Warningf("pod cgroup root unavailable, keep last occupancy: %s", err)
		return false, nil
	}
	own, err := readCgroupPIDs(root)
	if err != nil {
		log.Warningf("read pod cgroup pids failed, keep last occupancy: %s", err)
		return false, nil
	}
	return true, own
}

func readCgroupPIDs(root string) (map[int]struct{}, error) {
	if root == "" {
		return nil, errors.Error("empty cgroup root")
	}
	info, err := os.Stat(root)
	if os.IsNotExist(err) {
		return map[int]struct{}{}, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "stat cgroup root")
	}
	if !info.IsDir() {
		return nil, errors.Errorf("%s is not a directory", root)
	}
	pids := map[int]struct{}{}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || d.Name() != "cgroup.procs" {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return errors.Wrapf(err, "read %s", path)
		}
		for _, line := range strings.Split(string(body), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			pid, err := strconv.Atoi(line)
			if err != nil || pid <= 0 {
				continue
			}
			pids[pid] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return pids, nil
}

type trackedForeignDev struct {
	dev IDevice
	tr  foreignTracker
}

type foreignCardState struct {
	occupied bool
	holders  []api.IsolatedDeviceForeignProcess
	idle     int
}

type foreignOccupancyBook struct {
	mu    sync.Mutex
	cards map[string]*foreignCardState
}

func applyForeignProcessProbes(book *foreignOccupancyBook, devs []IDevice, probes []ForeignProcessProbe, ownOK bool, own map[int]struct{}) []ForeignOccupancyUpdate {
	if book == nil {
		return nil
	}
	updates := make([]ForeignOccupancyUpdate, 0)
	for _, probe := range probes {
		if probe == nil {
			continue
		}
		groups := map[string][]trackedForeignDev{}
		for _, dev := range devs {
			if dev == nil {
				continue
			}
			key := probe.DeviceKey(dev)
			if key == "" {
				continue
			}
			tr, ok := dev.(foreignTracker)
			if !ok {
				continue
			}
			groups[key] = append(groups[key], trackedForeignDev{dev: dev, tr: tr})
		}
		if len(groups) == 0 {
			continue
		}
		probeOK := ownOK
		var procs []ForeignComputeProcess
		if probeOK {
			queried, err := probe.QueryComputeProcesses()
			if err != nil {
				log.Warningf("%s compute process probe failed, keep last occupancy: %s", probe.Name(), err)
				probeOK = false
			} else {
				procs = queried
			}
		}
		updates = append(updates, book.apply(probe.Name(), groups, probeOK, procs, own)...)
	}
	return updates
}

func (b *foreignOccupancyBook) apply(probeName string, groups map[string][]trackedForeignDev, probeOK bool, procs []ForeignComputeProcess, own map[int]struct{}) []ForeignOccupancyUpdate {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cards == nil {
		b.cards = map[string]*foreignCardState{}
	}
	updates := make([]ForeignOccupancyUpdate, 0)
	for deviceKey, group := range groups {
		if len(group) == 0 {
			continue
		}
		cardKey := probeName + "\x00" + deviceKey
		st := b.cards[cardKey]
		if st == nil {
			// Start from the value seeded out of region. A failed probe then
			// keeps that conclusion instead of publishing "not occupied".
			st = &foreignCardState{
				occupied: group[0].tr.GetForeignOccupied(),
				holders:  copyForeignProcesses(group[0].tr.GetForeignProcesses()),
			}
			b.cards[cardKey] = st
		}
		holders := foreignHolders(procs, deviceKey, own)
		changed := st.observe(probeOK, holders)
		for _, g := range group {
			g.tr.SetForeignOccupancy(st.occupied, st.holders)
			if !changed || g.dev.GetCloudId() == "" {
				continue
			}
			updates = append(updates, ForeignOccupancyUpdate{
				CloudId:   g.dev.GetCloudId(),
				Occupied:  st.occupied,
				Processes: copyForeignProcesses(st.holders),
			})
		}
		if changed {
			log.Infof("gpu %s/%s foreign_occupied=%v holders=%s", probeName, deviceKey, st.occupied, api.FormatForeignHolders(st.holders))
		}
	}
	return updates
}

func foreignHolders(procs []ForeignComputeProcess, deviceKey string, own map[int]struct{}) []api.IsolatedDeviceForeignProcess {
	out := make([]api.IsolatedDeviceForeignProcess, 0)
	for _, proc := range procs {
		if proc.DeviceKey != deviceKey {
			continue
		}
		if _, ok := own[proc.Pid]; ok {
			continue
		}
		out = append(out, api.IsolatedDeviceForeignProcess{
			Pid:      proc.Pid,
			Name:     proc.Name,
			MemoryMb: proc.MemoryMb,
		})
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pid != out[j].Pid {
			return out[i].Pid < out[j].Pid
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// observe updates the card. A failed probe keeps the previous conclusion.
// Foreign processes mark the card immediately. Clearing waits for
// foreignOccupancyReleaseRounds consecutive successful empty probes.
func (st *foreignCardState) observe(probeOK bool, holders []api.IsolatedDeviceForeignProcess) bool {
	if !probeOK {
		// A failed probe is not a successful empty sample, so it cannot
		// advance or complete the clear streak.
		st.idle = 0
		return false
	}
	if len(holders) > 0 {
		changed := !st.occupied || !sameForeignProcesses(st.holders, holders)
		st.idle = 0
		st.occupied = true
		st.holders = copyForeignProcesses(holders)
		return changed
	}
	if !st.occupied {
		st.idle = 0
		return false
	}
	st.idle++
	if st.idle < foreignOccupancyReleaseRounds {
		return false
	}
	st.occupied = false
	st.holders = nil
	st.idle = 0
	return true
}
