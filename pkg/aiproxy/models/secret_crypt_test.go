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
	"time"

	"yunion.io/x/pkg/utils"
)

func TestEncryptDecryptAtRest(t *testing.T) {
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	plain := "sk-upstream-secret"
	enc, err := encryptAtRest(id, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, atRestPrefix) {
		t.Fatalf("expected prefix %q, got %q", atRestPrefix, enc)
	}
	if !secretLooksEncrypted(enc) {
		t.Fatal("ciphertext should look encrypted")
	}
	if got := decryptAtRest(id, enc); got != plain {
		t.Fatalf("decrypt got %q want %q", got, plain)
	}
	if got := decryptAtRest(id, plain); got != plain {
		t.Fatalf("plaintext fallback got %q", got)
	}
	if secretLooksEncrypted(plain) {
		t.Fatal("plaintext should not look encrypted")
	}
}

func TestUnprefixedLegacyCiphertextTreatedAsPlaintext(t *testing.T) {
	// Without aescfb64: marker, values are never CFB-decrypted (no MAC).
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	plain := "sk-legacy-secret"
	legacy, err := utils.EncryptAESBase64(id, plain)
	if err != nil {
		t.Fatal(err)
	}
	if secretLooksEncrypted(legacy) {
		t.Fatal("legacy ciphertext has no prefix")
	}
	if got := decryptAtRest(id, legacy); got != legacy {
		t.Fatalf("unprefixed must stay as-is, got %q", got)
	}
	k := &SAiKey{Secret: legacy}
	k.Id = id
	if err := k.sealSecret(); err != nil {
		t.Fatal(err)
	}
	if !secretLooksEncrypted(k.Secret) {
		t.Fatal("seal should wrap unprefixed value as plaintext")
	}
	if got := k.GetSecret(); got != legacy {
		t.Fatalf("GetSecret after seal=%q want original unprefixed bytes", got)
	}
}

func TestHexApiKeySealWithoutDecryptProbe(t *testing.T) {
	// 64-char hex is valid StdEncoding alphabet; CFB decrypt would "succeed" with garbage.
	id := "36f1831c-b0b4-43d2-85fe-8ed61b759361"
	plain := "341810532e6e8e92167beafc37627831122384b5e597cdcb0ef45bfb526e4117"
	if _, err := utils.DescryptAESBase64(id, plain); err != nil {
		t.Fatalf("precondition: DescryptAESBase64 should not error on hex key: %v", err)
	}
	if got := decryptAtRest(id, plain); got != plain {
		t.Fatalf("hex plaintext must stay intact, got len=%d", len(got))
	}
	k := &SAiKey{Secret: plain}
	k.Id = id
	if err := k.sealSecret(); err != nil {
		t.Fatal(err)
	}
	if !secretLooksEncrypted(k.Secret) {
		t.Fatal("sealed secret should use aescfb64 prefix")
	}
	if got := k.GetSecret(); got != plain {
		t.Fatalf("GetSecret after seal=%q want original hex key", got)
	}
}

func TestAiKeySealAndGetSecret(t *testing.T) {
	k := &SAiKey{Secret: "sk-plain-secret"}
	k.Id = "key-id-1"
	if err := k.sealSecret(); err != nil {
		t.Fatal(err)
	}
	if !secretLooksEncrypted(k.Secret) {
		t.Fatal("secret should be encrypted with prefix")
	}
	if got := k.GetSecret(); got != "sk-plain-secret" {
		t.Fatalf("GetSecret=%q", got)
	}
}

func TestAiKeyGetSecretPlaintext(t *testing.T) {
	k := &SAiKey{Secret: "still-plain"}
	k.Id = "key-id-2"
	if got := k.GetSecret(); got != "still-plain" {
		t.Fatalf("unmigrated GetSecret=%q", got)
	}
}

func TestVirtualKeySealHashAndLookup(t *testing.T) {
	plain := "sk-0123456789abcdef0123456789abcdef"
	m := &SAiVirtualKey{VirtualKey: plain}
	m.Id = "vk-id-1"
	if err := m.sealVirtualKey(); err != nil {
		t.Fatal(err)
	}
	if !secretLooksEncrypted(m.VirtualKey) {
		t.Fatal("virtual_key should be encrypted with prefix")
	}
	if m.VirtualKeyHash != virtualKeyDigest(plain) {
		t.Fatalf("hash=%q want %q", m.VirtualKeyHash, virtualKeyDigest(plain))
	}
	if got := m.GetVirtualKey(); got != plain {
		t.Fatalf("GetVirtualKey=%q", got)
	}
	if virtualKeyDigest("sk-other") == m.VirtualKeyHash {
		t.Fatal("different keys should not share hash")
	}
}

func TestMigrateVirtualKeySetsHash(t *testing.T) {
	plain := "sk-legacyplaintext0000000000000000"
	m := &SAiVirtualKey{VirtualKey: plain}
	m.Id = "vk-id-legacy"
	if secretLooksEncrypted(m.VirtualKey) {
		t.Fatal("legacy value should be plaintext")
	}
	if err := m.sealVirtualKey(); err != nil {
		t.Fatal(err)
	}
	if !secretLooksEncrypted(m.VirtualKey) {
		t.Fatal("migrated value should be encrypted")
	}
	if m.VirtualKeyHash == "" || !strings.EqualFold(m.VirtualKeyHash, virtualKeyDigest(plain)) {
		t.Fatalf("migrated hash=%q", m.VirtualKeyHash)
	}
}

func TestVirtualKeySecretForReveal(t *testing.T) {
	plain := "sk-0123456789abcdef0123456789abcdef"
	m := &SAiVirtualKey{VirtualKey: plain}
	m.Id = "vk-reveal-1"
	m.Name = "app-key"
	if err := m.sealVirtualKey(); err != nil {
		t.Fatal(err)
	}
	got, err := virtualKeySecretForReveal(m)
	if err != nil {
		t.Fatalf("reveal active key: %v", err)
	}
	if got != plain {
		t.Fatalf("revealed secret = %q want %q", got, plain)
	}
	note := virtualKeyRevealAuditNote(m)
	if strings.Contains(note, plain) || strings.Contains(note, m.VirtualKey) {
		t.Fatalf("audit note must not include secret/ciphertext: %q", note)
	}

	revoked := *m
	revoked.RevokedAt = revoked.CreatedAt.Add(time.Hour)
	if _, err := virtualKeySecretForReveal(&revoked); err == nil {
		t.Fatal("revoked key must not reveal")
	}

	badHash := *m
	badHash.VirtualKeyHash = virtualKeyDigest("sk-other")
	if _, err := virtualKeySecretForReveal(&badHash); err == nil {
		t.Fatal("hash mismatch must not reveal")
	}
	if err := func() error { _, err := virtualKeySecretForReveal(&badHash); return err }(); strings.Contains(err.Error(), plain) || strings.Contains(err.Error(), m.VirtualKey) {
		t.Fatalf("reveal error leaked secret/ciphertext: %v", err)
	}

	empty := &SAiVirtualKey{}
	empty.Id = "vk-reveal-empty"
	if _, err := virtualKeySecretForReveal(empty); err == nil {
		t.Fatal("empty secret must not reveal")
	}
	if _, err := virtualKeySecretForReveal(nil); err == nil {
		t.Fatal("nil key must not reveal")
	}
}
