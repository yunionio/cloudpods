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

func TestAiKeySecretForReveal(t *testing.T) {
	plain := "sk-upstream-plaintext-secret"
	k := &SAiKey{
		Secret:       plain,
		AiProviderId: "prov-1",
	}
	k.Id = "key-reveal-1"
	k.Name = "deepseek-prod-key"
	if err := k.sealSecret(); err != nil {
		t.Fatalf("seal secret: %v", err)
	}
	got, err := aiKeySecretForReveal(k)
	if err != nil {
		t.Fatalf("reveal encrypted key: %v", err)
	}
	if got != plain {
		t.Fatalf("revealed secret = %q want %q", got, plain)
	}
	note := aiKeyRevealAuditNote(k)
	if strings.Contains(note, plain) || strings.Contains(note, k.Secret) {
		t.Fatalf("audit note must not include secret/ciphertext: %q", note)
	}
	if !strings.Contains(note, "deepseek-prod-key") || !strings.Contains(note, "prov-1") {
		t.Fatalf("audit note missing key metadata: %q", note)
	}

	legacy := &SAiKey{Secret: "legacy-plain-secret"}
	legacy.Id = "key-reveal-legacy"
	legacyGot, err := aiKeySecretForReveal(legacy)
	if err != nil || legacyGot != "legacy-plain-secret" {
		t.Fatalf("reveal legacy plaintext = %q err=%v", legacyGot, err)
	}

	empty := &SAiKey{Secret: "   "}
	empty.Id = "key-reveal-empty"
	if _, err := aiKeySecretForReveal(empty); err == nil {
		t.Fatal("empty secret must not reveal")
	}
	if _, err := aiKeySecretForReveal(nil); err == nil {
		t.Fatal("nil key must not reveal")
	}
}
