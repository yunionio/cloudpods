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

package xfusion

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/h5proxy"
)

func TestDetectAndHTML5UseIBMC(t *testing.T) {
	prev := h5proxy.Current()
	defer h5proxy.SetPublic(prev.Host, prev.CertFile, prev.KeyFile, prev.PortStart, prev.PortEnd)

	var exports atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			io.WriteString(w, `<html></html>`)
		case r.URL.Path == "/UI/Rest/Login" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"Token":"web-token-0123456789abcdef","SessionId":"sess-0123456789"}`)
		case r.URL.Path == "/kvm_h5":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><body>kvm_h5</body></html>`)
		case r.Method == http.MethodPost && r.URL.Path == "/redfish/v1/SessionService/Sessions":
			w.Header().Set("X-Auth-Token", "redfish-token-0123456789")
			w.Header().Set("Location", "/redfish/v1/SessionService/Sessions/1")
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{}`)
		case r.URL.Path == "/redfish/v1/Managers/1/KvmService/ExportKvmStartupFileActionInfo":
			io.WriteString(w, `{"Parameters":[{"Name":"Mode"}]}`)
		case r.URL.Path == "/redfish/v1/Managers/1/KvmService":
			io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "ExportKvmStartupFile") && r.Method == http.MethodPost:
			exports.Add(1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h5proxy.SetPublic("127.0.0.1", "", "", 21300, 21399)
	defer CloseHTML5Proxies()

	input := &api.ConsoleJNLPInput{
		Host: strings.TrimPrefix(srv.URL, "https://"), Username: "Administrator", Password: "secret",
	}
	support, err := (&sDriver{}).DetectBMCConsoles(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if !support.Jnlp || !support.H5 {
		t.Fatalf("support=%+v", support)
	}
	entry, err := (&sDriver{}).GetHTML5Console(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(entry, "/kvm_h5?ticket=") && !strings.Contains(entry, "/kvm_h5?") {
		t.Fatalf("entry=%s", entry)
	}
	if exports.Load() != 0 {
		t.Fatalf("export called: %d", exports.Load())
	}
}
