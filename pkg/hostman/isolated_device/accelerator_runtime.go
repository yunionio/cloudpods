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
	"strings"
	"sync"

	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

// AcceleratorRuntime is one vendor's driver and compute runtime on a host.
// A probe returns one record for the whole host, not one per card.
type AcceleratorRuntime struct {
	Vendor         string
	DriverVersion  string
	RuntimeName    string
	RuntimeVersion string
}

// AcceleratorRuntimeProbe is implemented by one GPU vendor.
// QueryRuntime fails when the vendor tool cannot be asked. Callers must not
// turn that failure into an empty record: an empty record would clear the
// versions already stored for the host.
type AcceleratorRuntimeProbe interface {
	Name() string
	QueryRuntime() (AcceleratorRuntime, error)
}

var (
	acceleratorRuntimeMu     sync.Mutex
	acceleratorRuntimeProbes []AcceleratorRuntimeProbe
)

func RegisterAcceleratorRuntimeProbe(probe AcceleratorRuntimeProbe) {
	if probe == nil {
		return
	}
	acceleratorRuntimeMu.Lock()
	acceleratorRuntimeProbes = append(acceleratorRuntimeProbes, probe)
	acceleratorRuntimeMu.Unlock()
}

func snapshotAcceleratorRuntimeProbes() []AcceleratorRuntimeProbe {
	acceleratorRuntimeMu.Lock()
	defer acceleratorRuntimeMu.Unlock()
	out := make([]AcceleratorRuntimeProbe, len(acceleratorRuntimeProbes))
	copy(out, acceleratorRuntimeProbes)
	return out
}

// CollectAcceleratorRuntimes asks every registered probe. A failed probe, or a
// probe that learned neither version, is left out so the host row stays as it was.
func CollectAcceleratorRuntimes() []api.HostGPURuntime {
	return collectAcceleratorRuntimes(snapshotAcceleratorRuntimeProbes())
}

func collectAcceleratorRuntimes(probes []AcceleratorRuntimeProbe) []api.HostGPURuntime {
	out := make([]api.HostGPURuntime, 0, len(probes))
	for _, probe := range probes {
		if probe == nil {
			continue
		}
		rt, err := probe.QueryRuntime()
		if err != nil {
			log.Warningf("accelerator runtime probe %s: %s", probe.Name(), err)
			continue
		}
		item, ok := hostGPURuntime(rt)
		if !ok {
			continue
		}
		out = append(out, item)
	}
	return out
}

func hostGPURuntime(rt AcceleratorRuntime) (api.HostGPURuntime, bool) {
	item := api.HostGPURuntime{
		Vendor:         strings.ToLower(strings.TrimSpace(rt.Vendor)),
		DriverVersion:  strings.TrimSpace(rt.DriverVersion),
		RuntimeName:    strings.ToLower(strings.TrimSpace(rt.RuntimeName)),
		RuntimeVersion: strings.TrimSpace(rt.RuntimeVersion),
	}
	if item.Vendor == "" || (item.DriverVersion == "" && item.RuntimeVersion == "") {
		return api.HostGPURuntime{}, false
	}
	return item, true
}
