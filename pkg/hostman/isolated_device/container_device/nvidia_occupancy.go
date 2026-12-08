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

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/hostman/isolated_device"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

const nvidiaCudaMPSProcess = "nvidia-cuda-mps"

// nvidiaComputeProc is one row of `nvidia-smi --query-compute-apps`.
type nvidiaComputeProc struct {
	PID      int
	Name     string
	GPUUUID  string
	MemoryMb int
}

type nvidiaTrackedDevice interface {
	TracksForeignOccupancy() bool
	ForeignVendor() string
}

// nvidiaForeignProbe reports NVIDIA compute processes. Pod ownership and the
// sticky occupied/free decision live in isolated_device.
type nvidiaForeignProbe struct{}

func (nvidiaForeignProbe) Name() string {
	return api.GPU_RUNTIME_VENDOR_NVIDIA
}

func (nvidiaForeignProbe) DeviceKey(dev isolated_device.IDevice) string {
	tracked, ok := dev.(nvidiaTrackedDevice)
	if !ok || !tracked.TracksForeignOccupancy() || tracked.ForeignVendor() != api.GPU_RUNTIME_VENDOR_NVIDIA {
		return ""
	}
	return dev.GetDevicePath()
}

func (nvidiaForeignProbe) QueryComputeProcesses() ([]isolated_device.ForeignComputeProcess, error) {
	procs, err := queryNvidiaComputeApps()
	if err != nil {
		return nil, err
	}
	return nvidiaForeignProcesses(procs), nil
}

func queryNvidiaComputeApps() ([]nvidiaComputeProc, error) {
	out, err := procutils.NewRemoteCommandAsFarAsPossible(
		"nvidia-smi",
		"--query-compute-apps=pid,process_name,gpu_uuid,used_gpu_memory",
		"--format=csv,noheader,nounits",
	).Output()
	if err != nil {
		out, err = procutils.NewRemoteCommandAsFarAsPossible(
			"nvidia-smi",
			"--query-compute-apps=pid,process_name,gpu_uuid",
			"--format=csv,noheader,nounits",
		).Output()
		if err != nil {
			return nil, errors.Wrap(err, "nvidia-smi --query-compute-apps")
		}
		return parseNvidiaComputeApps(string(out))
	}
	return parseNvidiaComputeApps(string(out))
}

func parseNvidiaComputeApps(output string) ([]nvidiaComputeProc, error) {
	procs := make([]nvidiaComputeProc, 0)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "pid") {
			continue
		}
		fields := splitCSV(line)
		proc, ok := parseNvidiaComputeAppFields(fields)
		if !ok {
			log.Debugf("skip nvidia compute app line %q", line)
			continue
		}
		procs = append(procs, proc)
	}
	return procs, nil
}

func nvidiaForeignProcesses(procs []nvidiaComputeProc) []isolated_device.ForeignComputeProcess {
	out := make([]isolated_device.ForeignComputeProcess, 0, len(procs))
	for _, proc := range procs {
		if proc.Name == nvidiaCudaMPSProcess || proc.GPUUUID == "" {
			continue
		}
		out = append(out, isolated_device.ForeignComputeProcess{
			Pid:       proc.PID,
			Name:      proc.Name,
			DeviceKey: proc.GPUUUID,
			MemoryMb:  proc.MemoryMb,
		})
	}
	return out
}

func splitCSV(line string) []string {
	raw := strings.Split(line, ",")
	fields := make([]string, 0, len(raw))
	for _, f := range raw {
		fields = append(fields, strings.TrimSpace(f))
	}
	return fields
}

func parseNvidiaComputeAppFields(fields []string) (nvidiaComputeProc, bool) {
	if len(fields) < 3 {
		return nvidiaComputeProc{}, false
	}
	pid, err := strconv.Atoi(fields[0])
	if err != nil || pid <= 0 {
		return nvidiaComputeProc{}, false
	}
	uuidIdx := -1
	for i := 1; i < len(fields); i++ {
		if strings.HasPrefix(fields[i], "GPU-") {
			uuidIdx = i
			break
		}
	}
	if uuidIdx < 1 {
		return nvidiaComputeProc{}, false
	}
	mem := 0
	if uuidIdx+1 < len(fields) {
		mem = parseMemoryMb(fields[uuidIdx+1])
	}
	return nvidiaComputeProc{
		PID:      pid,
		Name:     strings.Join(fields[1:uuidIdx], ","),
		GPUUUID:  fields[uuidIdx],
		MemoryMb: mem,
	}, true
}

func parseMemoryMb(s string) int {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" || strings.EqualFold(s, "[N/A]") || strings.EqualFold(s, "N/A") {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
