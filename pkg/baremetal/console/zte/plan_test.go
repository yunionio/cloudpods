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

package zte

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/baremetal/console/bmchttp"
)

func TestZteJNLPPlan(t *testing.T) {
	const jnlp = `<?xml version="1.0"?><jnlp><application-desc/></jnlp>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" || r.URL.Path == "/index.html":
			w.Write([]byte(`<html></html>`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/session":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"cc":0}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/remote_control/get/kvm/launch":
			w.Header().Set("Content-Type", "application/x-java-jnlp-file")
			w.Write([]byte(jnlp))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "https://")
	got, err := bmchttp.RunPlan(context.Background(), "zte", &api.ConsoleJNLPInput{
		Host: host, Username: "admin", Password: "secret",
	}, ztePlan(), bmchttp.KindJNLP)
	if err != nil {
		t.Fatal(err)
	}
	if got != jnlp {
		t.Fatalf("got %q", got)
	}
}
