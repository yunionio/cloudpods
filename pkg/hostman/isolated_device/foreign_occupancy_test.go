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
	"testing"

	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

func TestReadCgroupPIDs(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "pod1", "ctr")
	if err := os.MkdirAll(nested, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "cgroup.procs"), []byte("10\n11\n\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "cgroup.procs"), []byte("10\n12\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := readCgroupPIDs(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{10, 11, 12} {
		if _, ok := got[pid]; !ok {
			t.Fatalf("missing pid %d in %#v", pid, got)
		}
	}
	if len(got) != 3 {
		t.Fatalf("pids = %#v", got)
	}

	missing, err := readCgroupPIDs(filepath.Join(root, "no-such"))
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 0 {
		t.Fatalf("missing dir = %#v", missing)
	}
}

type fakeForeignDev struct {
	*SBaseDevice
	path     string
	vendor   string
	track    bool
	occupied bool
	procs    []api.IsolatedDeviceForeignProcess
}

func newFakeForeignDev(path, cloudId, vendor string) *fakeForeignDev {
	dev := &fakeForeignDev{
		SBaseDevice: NewBaseDevice(&PCIDevice{}, api.GPU_TYPE, "exclusive"),
		path:        path,
		vendor:      vendor,
		track:       true,
	}
	dev.SetDeviceInfo(CloudDeviceInfo{Id: cloudId})
	return dev
}

func (d *fakeForeignDev) GetDevicePath() string { return d.path }
func (d *fakeForeignDev) GetVGACmd() string     { return "" }
func (d *fakeForeignDev) GetCPUCmd() string     { return "" }
func (d *fakeForeignDev) GetQemuId() string     { return "" }

func (d *fakeForeignDev) TracksForeignOccupancy() bool { return d.track }
func (d *fakeForeignDev) ForeignVendor() string        { return d.vendor }
func (d *fakeForeignDev) GetForeignOccupied() bool     { return d.occupied }
func (d *fakeForeignDev) GetForeignProcesses() []api.IsolatedDeviceForeignProcess {
	return copyForeignProcesses(d.procs)
}
func (d *fakeForeignDev) SetForeignOccupancy(occupied bool, holders []api.IsolatedDeviceForeignProcess) {
	d.occupied = occupied
	d.procs = copyForeignProcesses(holders)
}
func (d *fakeForeignDev) SeedForeignOccupancy(occupied bool, holders []api.IsolatedDeviceForeignProcess) {
	if !d.track {
		return
	}
	d.SetForeignOccupancy(occupied, holders)
}

type stubForeignProbe struct {
	name   string
	vendor string
	procs  []ForeignComputeProcess
	err    error
	calls  int
}

func (p *stubForeignProbe) Name() string { return p.name }

func (p *stubForeignProbe) DeviceKey(dev IDevice) string {
	tracked, ok := dev.(*fakeForeignDev)
	if !ok || !tracked.TracksForeignOccupancy() || tracked.ForeignVendor() != p.vendor {
		return ""
	}
	return tracked.GetDevicePath()
}

func (p *stubForeignProbe) QueryComputeProcesses() ([]ForeignComputeProcess, error) {
	p.calls++
	if p.err != nil {
		return nil, p.err
	}
	return p.procs, nil
}

func TestFailedProbeKeepsSeededOccupancy(t *testing.T) {
	book := &foreignOccupancyBook{}
	gpu := newFakeForeignDev("GPU-a", "cloud-a", api.GPU_RUNTIME_VENDOR_NVIDIA)
	gpu.SeedForeignOccupancy(true, []api.IsolatedDeviceForeignProcess{{Pid: 9, Name: "python", MemoryMb: 4096}})
	probe := &stubForeignProbe{name: api.GPU_RUNTIME_VENDOR_NVIDIA, vendor: api.GPU_RUNTIME_VENDOR_NVIDIA, err: errors.Error("smi down")}
	updates := applyForeignProcessProbes(book, []IDevice{gpu}, []ForeignProcessProbe{probe}, true, nil)
	if len(updates) != 0 {
		t.Fatalf("failed probe should not publish a change: %#v", updates)
	}
	if !gpu.GetForeignOccupied() {
		t.Fatal("failed probe cleared a card region already marked occupied")
	}
	holders := gpu.GetForeignProcesses()
	if len(holders) != 1 || holders[0].Name != "python" {
		t.Fatalf("holders = %#v", holders)
	}
	if probe.calls != 1 {
		t.Fatalf("probe calls = %d", probe.calls)
	}
}

func TestOccupancyBook(t *testing.T) {
	book := &foreignOccupancyBook{}
	gpuA := newFakeForeignDev("GPU-a", "cloud-a", api.GPU_RUNTIME_VENDOR_NVIDIA)
	gpuA2 := newFakeForeignDev("GPU-a", "cloud-a2", api.GPU_RUNTIME_VENDOR_NVIDIA)
	devs := []IDevice{gpuA, gpuA2}
	probe := &stubForeignProbe{
		name:   api.GPU_RUNTIME_VENDOR_NVIDIA,
		vendor: api.GPU_RUNTIME_VENDOR_NVIDIA,
		procs: []ForeignComputeProcess{
			{Pid: 9, Name: "python", DeviceKey: "GPU-a", MemoryMb: 4096},
			{Pid: 2, Name: "vllm", DeviceKey: "GPU-a", MemoryMb: 100},
		},
	}
	own := map[int]struct{}{2: {}}

	updates := applyForeignProcessProbes(book, devs, []ForeignProcessProbe{probe}, true, own)
	if len(updates) != 2 {
		t.Fatalf("first updates = %#v", updates)
	}
	if !gpuA.GetForeignOccupied() || !gpuA2.GetForeignOccupied() {
		t.Fatal("both slices of the card should be occupied")
	}
	holders := gpuA.GetForeignProcesses()
	if len(holders) != 1 || holders[0].Pid != 9 || holders[0].MemoryMb != 4096 {
		t.Fatalf("holders = %#v", holders)
	}

	updates = applyForeignProcessProbes(book, devs, []ForeignProcessProbe{probe}, true, own)
	if len(updates) != 0 {
		t.Fatalf("unchanged probe should not report, got %#v", updates)
	}

	probe.err = errors.Error("smi down")
	updates = applyForeignProcessProbes(book, devs, []ForeignProcessProbe{probe}, true, own)
	if len(updates) != 0 || !gpuA.GetForeignOccupied() {
		t.Fatalf("failed probe cleared the card: updates=%#v occupied=%v", updates, gpuA.GetForeignOccupied())
	}
	probe.err = nil
	probe.procs = nil

	for i := 0; i < foreignOccupancyReleaseRounds-1; i++ {
		updates = applyForeignProcessProbes(book, devs, []ForeignProcessProbe{probe}, true, own)
		if len(updates) != 0 || !gpuA.GetForeignOccupied() {
			t.Fatalf("clear streak %d released early: %#v occupied=%v", i+1, updates, gpuA.GetForeignOccupied())
		}
	}
	updates = applyForeignProcessProbes(book, devs, []ForeignProcessProbe{probe}, true, own)
	if len(updates) != 2 || gpuA.GetForeignOccupied() || gpuA2.GetForeignOccupied() {
		t.Fatalf("third empty probe = updates %#v occupied %v %v", updates, gpuA.GetForeignOccupied(), gpuA2.GetForeignOccupied())
	}
	if len(gpuA.GetForeignProcesses()) != 0 {
		t.Fatalf("processes left after clear: %#v", gpuA.GetForeignProcesses())
	}
}

func TestOneProbeDoesNotClearAnother(t *testing.T) {
	book := &foreignOccupancyBook{}
	nv := newFakeForeignDev("card-1", "nv", api.GPU_RUNTIME_VENDOR_NVIDIA)
	nv.SeedForeignOccupancy(true, []api.IsolatedDeviceForeignProcess{{Pid: 9, Name: "python", MemoryMb: 4096}})
	other := newFakeForeignDev("card-1", "other", "other")
	other.SeedForeignOccupancy(true, []api.IsolatedDeviceForeignProcess{{Pid: 8, Name: "train", MemoryMb: 100}})
	devs := []IDevice{nv, other}

	nvProbe := &stubForeignProbe{name: api.GPU_RUNTIME_VENDOR_NVIDIA, vendor: api.GPU_RUNTIME_VENDOR_NVIDIA, err: errors.Error("smi down")}
	otherProbe := &stubForeignProbe{name: "other", vendor: "other"}
	probes := []ForeignProcessProbe{nvProbe, otherProbe}

	for i := 0; i < foreignOccupancyReleaseRounds-1; i++ {
		updates := applyForeignProcessProbes(book, devs, probes, true, nil)
		if len(updates) != 0 || !nv.GetForeignOccupied() || !other.GetForeignOccupied() {
			t.Fatalf("round %d released early: updates=%#v nv=%v other=%v", i+1, updates, nv.GetForeignOccupied(), other.GetForeignOccupied())
		}
	}
	holders := nv.GetForeignProcesses()
	if len(holders) != 1 || holders[0].Name != "python" {
		t.Fatalf("nvidia holders changed while its probe failed: %#v", holders)
	}

	updates := applyForeignProcessProbes(book, devs, probes, true, nil)
	if other.GetForeignOccupied() || !nv.GetForeignOccupied() {
		t.Fatalf("other=%v nvidia=%v", other.GetForeignOccupied(), nv.GetForeignOccupied())
	}
	if len(updates) != 1 || updates[0].CloudId != "other" || updates[0].Occupied {
		t.Fatalf("updates = %#v", updates)
	}
	holders = nv.GetForeignProcesses()
	if len(holders) != 1 || holders[0].Pid != 9 {
		t.Fatalf("nvidia holders = %#v", holders)
	}

	// A cgroup failure is not an empty sample for either vendor.
	cgroupDown := applyForeignProcessProbes(book, devs, []ForeignProcessProbe{
		&stubForeignProbe{name: api.GPU_RUNTIME_VENDOR_NVIDIA, vendor: api.GPU_RUNTIME_VENDOR_NVIDIA},
		&stubForeignProbe{name: "other", vendor: "other"},
	}, false, nil)
	if len(cgroupDown) != 0 || !nv.GetForeignOccupied() {
		t.Fatalf("cgroup failure published %#v occupied=%v", cgroupDown, nv.GetForeignOccupied())
	}
}
