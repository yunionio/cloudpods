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

package models

import (
	"strings"
	"testing"
)

func TestValidateOutboundHTTPURL(t *testing.T) {
	good := []string{
		"https://api.openai.com/v1",
		"http://10.0.0.5:8000/v1",
	}
	for _, u := range good {
		if err := ValidateOutboundHTTPURL("config.base_url", u); err != nil {
			t.Fatalf("%s should be allowed: %v", u, err)
		}
	}
	bad := []string{
		"ftp://api.openai.com",
		"https://user:pass@api.openai.com",
		"http://localhost:8000",
		"http://127.0.0.1:8000",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]:8000",
		"http://0.0.0.0:8000",
	}
	for _, u := range bad {
		err := ValidateOutboundHTTPURL("config.base_url", u)
		if err == nil {
			t.Fatalf("%s should be rejected", u)
		}
		if !strings.Contains(err.Error(), "config.base_url") {
			t.Fatalf("error should name field: %v", err)
		}
	}
}
