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

package huawei

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

func TestRunRedfishConsoleJNLP(t *testing.T) {
	const jnlp = `<?xml version="1.0"?><jnlp><application-desc/></jnlp>`
	var posts []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/redfish/v1/SessionService/Sessions":
			posts = append(posts, r.URL.Path)
			w.Header().Set("X-Auth-Token", "tok")
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == ibmcKvmService:
			w.Write([]byte(`{}`))
		case r.Method == http.MethodGet && r.URL.Path == ibmcKvmExportInfo:
			w.Write([]byte(`{"Parameters":[{"Name":"Mode","AllowableValues":["Shared"]}]}`))
		case r.Method == http.MethodPost && r.URL.Path == ibmcKvmExport:
			posts = append(posts, r.URL.Path)
			w.Header().Set("Content-Type", "application/x-java-jnlp-file")
			w.Write([]byte(jnlp))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "https://")
	got, err := RunRedfishConsole(context.Background(), "huawei", &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "secret",
	}, bmchttp.KindJNLP)
	if err != nil {
		t.Fatal(err)
	}
	if got != jnlp {
		t.Fatalf("got %q", got)
	}
	if strings.Join(posts, ",") != "/redfish/v1/SessionService/Sessions,"+ibmcKvmExport {
		t.Fatalf("posts=%v", posts)
	}
	_ = io.Discard
}
