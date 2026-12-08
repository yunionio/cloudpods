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

const kunlunxinSmiXML = `<?xml version="1.0" ?>
<!DOCTYPE xpu_smi_log SYSTEM "xpusmi_device_v11.dtd">
<xpu_smi_log>
        <driver_version>5.19.0.0</driver_version>
        <cuda_version>10.2</cuda_version>
        <attached_xpus>8</attached_xpus>
</xpu_smi_log>
`

const iluvatarSmiXML = `<?xml version="1.0" ?>
<!DOCTYPE ixsmi_log SYSTEM "ixsmi_device.dtd">
<ixsmi_log>
        <driver_version>4.4.0</driver_version>
        <cuda_version>10.2</cuda_version>
        <attached_gpus>2</attached_gpus>
</ixsmi_log>
`

func TestKunlunxinRuntimeIgnoresCudaFacade(t *testing.T) {
	rt, err := kunlunxinRuntime(kunlunxinSmiXML, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_KUNLUNXIN || rt.DriverVersion != "5.19.0.0" || rt.RuntimeName != api.GPU_RUNTIME_XRE || rt.RuntimeVersion != "" {
		t.Fatalf("runtime = %#v", rt)
	}
	if _, err := kunlunxinRuntime("", errors.New("xpu-smi: not found")); err == nil {
		t.Fatal("expected error")
	}
}

func TestIluvatarRuntimeFromXML(t *testing.T) {
	rt, err := iluvatarRuntime(iluvatarSmiXML, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_ILUVATAR || rt.DriverVersion != "4.4.0" || rt.RuntimeName != api.GPU_RUNTIME_CUDA || rt.RuntimeVersion != "10.2" {
		t.Fatalf("runtime = %#v", rt)
	}
}

func TestTheadRuntimeHGGC(t *testing.T) {
	rt, err := theadRuntime("1.6.0\n", nil, "HGGC Runtime Version : v13.0.1\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_THEAD || rt.DriverVersion != "1.6.0" || rt.RuntimeName != api.GPU_RUNTIME_HGGC || rt.RuntimeVersion != "13.0.1" {
		t.Fatalf("runtime = %#v", rt)
	}
	rt, err = theadRuntime("1.6.0\n", nil, "HGGC Version : N/A\nHGGC Runtime Version : N/A\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.RuntimeName != "" || rt.RuntimeVersion != "" || rt.DriverVersion != "1.6.0" {
		t.Fatalf("empty hggc = %#v", rt)
	}
	if _, err := theadRuntime("", errors.New("ppu-smi"), "", errors.New("ppu-smi")); err == nil {
		t.Fatal("expected error")
	}
}

func TestHygonRuntimeVersions(t *testing.T) {
	driver := parseHygonLabeledVersion("| Driver Version: 6.3.15 |\n", []string{"driver version"})
	if driver != "6.3.15" {
		t.Fatalf("driver = %q", driver)
	}
	dtk := parseHygonLabeledVersion("DTK Version: 26.04.1\n", []string{"dtk version", "rocm runtime version", "rocm version"})
	if dtk != "26.04.1" {
		t.Fatalf("dtk = %q", dtk)
	}
	rt, err := hygonRuntime("6.3.15-V1.0.1", nil, dtk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_HYGON || rt.DriverVersion != "6.3.15-V1.0.1" || rt.RuntimeName != api.GPU_RUNTIME_DTK || rt.RuntimeVersion != "26.04.1" {
		t.Fatalf("runtime = %#v", rt)
	}
	rt, err = hygonRuntime("6.3.15-V1.0.1", nil, "", errors.New("hy-smi --showversion"))
	if err != nil || rt.RuntimeName != "" || rt.DriverVersion != "6.3.15-V1.0.1" {
		t.Fatalf("driver only = %#v %v", rt, err)
	}
	if _, err := hygonRuntime("", errors.New("missing"), "", errors.New("missing")); err == nil {
		t.Fatal("expected error")
	}
}

func TestAscendRuntimeBannerAndCANN(t *testing.T) {
	banner := "| npu-smi 26.1.1                              Version: 26.1.1                                                      |"
	if got := parseAscendDriverVersion(banner); got != "26.1.1" {
		t.Fatalf("driver = %q", got)
	}
	if got := parseAscendDriverVersion("npu-smi 26.0.rc1"); got != "26.0.RC1" {
		t.Fatalf("rc driver = %q", got)
	}
	if got := parseCANNFrameworkVersion("CANN Version: 8.0.0\n"); got != "8.0.0" {
		t.Fatalf("cann = %q", got)
	}
	if got := parseCANNFrameworkVersion("version=8.0.0\n"); got != "8.0.0" {
		t.Fatalf("version= = %q", got)
	}
	rt, err := ascendRuntime(banner, nil, "8.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_ASCEND || rt.DriverVersion != "26.1.1" || rt.RuntimeName != api.GPU_RUNTIME_CANN || rt.RuntimeVersion != "8.0.0" {
		t.Fatalf("runtime = %#v", rt)
	}
	rt, err = ascendRuntime(banner, nil, "")
	if err != nil || rt.RuntimeName != "" || rt.RuntimeVersion != "" {
		t.Fatalf("driver only = %#v %v", rt, err)
	}
	if got := ascendCANNVersion([]string{"firmware: 1", "CANN Version = 7.0.1"}); got != "7.0.1" {
		t.Fatalf("cann texts = %q", got)
	}
}

func TestAmdRuntime(t *testing.T) {
	rt, err := amdRuntime("6.10.5\n", "6.4.0\n")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_AMD || rt.DriverVersion != "6.10.5" || rt.RuntimeName != api.GPU_RUNTIME_ROCM || rt.RuntimeVersion != "6.4.0" {
		t.Fatalf("runtime = %#v", rt)
	}
	rt, err = amdRuntime("6.10.5", "")
	if err != nil || rt.RuntimeName != "" || rt.DriverVersion != "6.10.5" {
		t.Fatalf("driver only = %#v %v", rt, err)
	}
	if _, err := amdRuntime("", ""); err == nil {
		t.Fatal("expected error")
	}
}

func TestMthreadsRuntimeHeader(t *testing.T) {
	header := "    mthreads-gmi:2.3.3           Driver Version:3.3.8-server\n"
	rt, err := mthreadsRuntime(header, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Vendor != api.GPU_RUNTIME_VENDOR_MTHREADS || rt.DriverVersion != "3.3.8-server" || rt.RuntimeName != "" || rt.RuntimeVersion != "" {
		t.Fatalf("runtime = %#v", rt)
	}
	if _, err := mthreadsRuntime("no version\n", nil); err == nil {
		t.Fatal("expected error")
	}
}
