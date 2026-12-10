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
	"errors"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/compute"
)

func TestParseNvidiaDriverVersion(t *testing.T) {
	got := parseNvidiaDriverVersion("driver_version\n535.129.03\n535.129.03\n")
	if got != "535.129.03" {
		t.Fatalf("driver = %q", got)
	}
	got = parseNvidiaDriverVersion("[N/A]\n550.54.15, extra\n")
	if got != "550.54.15" {
		t.Fatalf("driver = %q", got)
	}
}

func TestParseNvidiaCudaVersion(t *testing.T) {
	banner := "NVIDIA-SMI 535.129.03   Driver Version: 535.129.03   CUDA Version: 12.2"
	if got := parseNvidiaCudaVersion(banner); got != "12.2" {
		t.Fatalf("cuda = %q", got)
	}
	umd := "| NVIDIA-SMI 610.57.04              KMD Version: 610.57.04     CUDA UMD Version: 13.3     |"
	if got := parseNvidiaCudaVersion(umd); got != "13.3" {
		t.Fatalf("cuda umd = %q", got)
	}
	if got := parseNvidiaCudaVersion("no cuda here"); got != "" {
		t.Fatalf("cuda = %q", got)
	}
}

func TestNvidiaRuntimeModuleFallback(t *testing.T) {
	driver := nvidiaDriverVersion("", errors.New("nvidia-smi: exec failed"), "535.129.03\n")
	rt, err := nvidiaRuntime(driver, errors.New("nvidia-smi: exec failed"), "12.2")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_NVIDIA || rt.DriverVersion != "535.129.03" || rt.RuntimeName != api.GPU_RUNTIME_CUDA || rt.RuntimeVersion != "12.2" {
		t.Fatalf("runtime = %#v", rt)
	}
}

func TestNvidiaRuntimeFailureIsNotEmpty(t *testing.T) {
	rt, err := nvidiaRuntime("", errors.New("nvidia-smi: not found"), "")
	if err == nil {
		t.Fatal("expected error")
	}
	if rt.DriverVersion != "" || rt.RuntimeVersion != "" || rt.Vendor != "" {
		t.Fatalf("failed probe returned %#v", rt)
	}
}
