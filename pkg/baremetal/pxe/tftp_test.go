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

package pxe

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"yunion.io/x/onecloud/pkg/baremetal/options"
)

func TestSanitizeTFTPRelPath(t *testing.T) {
	ok := map[string]string{
		"pxelinux.0":           "pxelinux.0",
		"/pxelinux.0":          "pxelinux.0",
		"pxelinux.cfg/default": filepath.FromSlash("pxelinux.cfg/default"),
		"/grub/grub.cfg-01-aa": filepath.FromSlash("grub/grub.cfg-01-aa"),
		"foo/./bar":            filepath.FromSlash("foo/bar"),
		"..hidden":             "..hidden",
		"dir/..file":           filepath.FromSlash("dir/..file"),
	}
	for in, want := range ok {
		got, err := sanitizeTFTPRelPath(in)
		if err != nil {
			t.Fatalf("sanitize %q: %v", in, err)
		}
		if got != want {
			t.Fatalf("sanitize %q = %q, want %q", in, got, want)
		}
	}

	for _, in := range []string{
		"",
		"/",
		"..",
		"../etc/passwd",
		"/../etc/passwd",
		"foo/../../etc/passwd",
		"foo/bar/../../../etc/passwd",
	} {
		if _, err := sanitizeTFTPRelPath(in); err == nil {
			t.Fatalf("expected reject for %q", in)
		}
	}
}

func TestTFTPHandlerSendFileContainment(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "pxelinux.cfg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pxelinux.0"), []byte("bootloader"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "pxelinux.cfg", "default"), []byte("config"), 0o644); err != nil {
		t.Fatal(err)
	}

	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("pxelinux.0", filepath.Join(root, "inside-link")); err != nil {
		t.Fatal(err)
	}

	h, err := NewTFTPHandler(root, nil)
	if err != nil {
		t.Fatal(err)
	}

	assertRead := func(name, want string) {
		t.Helper()
		rc, size, err := h.sendFile(name, nil)
		if err != nil {
			t.Fatalf("sendFile %q: %v", name, err)
		}
		defer rc.Close()
		body, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %q: %v", name, err)
		}
		if string(body) != want {
			t.Fatalf("sendFile %q = %q, want %q", name, body, want)
		}
		if size != int64(len(want)) {
			t.Fatalf("sendFile %q size = %d, want %d", name, size, len(want))
		}
	}
	assertReject := func(name string) {
		t.Helper()
		rc, _, err := h.sendFile(name, nil)
		if err == nil {
			rc.Close()
			t.Fatalf("sendFile %q should fail", name)
		}
	}

	assertRead("pxelinux.0", "bootloader")
	assertRead("/pxelinux.0", "bootloader")
	assertRead("pxelinux.cfg/default", "config")
	assertRead("inside-link", "bootloader")

	assertReject("../" + filepath.Base(outside))
	assertReject("../../etc/passwd")
	assertReject("/../../etc/passwd")
	assertReject("pxelinux.cfg/../../" + filepath.Base(root) + "/../" + filepath.Base(outside))
	assertReject("escape")
	assertReject("pxelinux.cfg")
	assertReject("missing.bin")
}

func TestTFTPHandlerFileMap(t *testing.T) {
	root := t.TempDir()
	mapped := filepath.Join(t.TempDir(), "mapped.bin")
	if err := os.WriteFile(mapped, []byte("mapped-content"), 0o644); err != nil {
		t.Fatal(err)
	}

	old := options.Options.TftpFileMap
	options.Options.TftpFileMap = map[string]string{
		"custom-loader": mapped,
	}
	defer func() { options.Options.TftpFileMap = old }()

	h, err := NewTFTPHandler(root, nil)
	if err != nil {
		t.Fatal(err)
	}

	rc, size, err := h.sendFile("custom-loader", nil)
	if err != nil {
		t.Fatalf("mapped sendFile: %v", err)
	}
	defer rc.Close()
	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "mapped-content" {
		t.Fatalf("mapped body = %q", body)
	}
	if size != int64(len("mapped-content")) {
		t.Fatalf("mapped size = %d", size)
	}

	if rc, _, err := h.sendFile("../custom-loader", nil); err == nil {
		rc.Close()
		t.Fatal("traversal name must not hit file map")
	}
}

func TestPathInsideRoot(t *testing.T) {
	root := "/opt/cloud/yunion/baremetal"
	if !pathInsideRoot(root, root) {
		t.Fatal("root itself should be inside")
	}
	if !pathInsideRoot(root, root+"/pxelinux.0") {
		t.Fatal("child should be inside")
	}
	if pathInsideRoot(root, "/opt/cloud/yunion/baremetal-evil/pxelinux.0") {
		t.Fatal("sibling prefix must not match")
	}
	if pathInsideRoot(root, "/etc/passwd") {
		t.Fatal("outside path must not match")
	}
}
