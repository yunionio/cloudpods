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

package qemuimg

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestGetQemuImgVersion(t *testing.T) {
	verStr := `qemu-img version 1.5.3, Copyright (c) 2004-2008 Fabrice Bellard`
	matches := qemuImgVersionRegexp.FindStringSubmatch(verStr)
	t.Logf("%s", matches[1])
}

// TODO: rewrite TestQcow2
/*
func TestQcow2(t *testing.T) {
	img, err := NewQemuImage("test")
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateQcow2(1000, true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Delete()
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateQcow2(1000, false, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Qcow2(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Qcow2(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Resize(2048)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Qcow2(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Expand()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Delete()
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateQcow2(1000, true, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	img2, err := img.CloneQcow2("test2", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img2, img2.IsSparse())
	err = img2.Delete()
	if err != nil {
		t.Fatal(err)
	}
	err = img.Convert2Qcow2(false)
	if err != nil {
		t.Fatal(err)
	}
	img4, err := NewQemuImage("test_top")
	if err != nil {
		t.Fatal(err)
	}
	err = img4.CreateQcow2(0, true, img.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	t.Logf("%s %v", img4, img4.IsSparse())
	err = img.Convert2Qcow2(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	t.Logf("%s %v", img4, img4.IsSparse())
	img4.Delete()
	img.Delete()
}

func TestVhd(t *testing.T) {
	img, err := NewQemuImage("test")
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateVhd(1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Delete()
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateVhd(1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Vhd()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Vhd()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	img.Delete()
}

func TestVmdk(t *testing.T) {
	img, err := NewQemuImage("test")
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateVmdk(1024, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Delete()
	if err != nil {
		t.Fatal(err)
	}
	err = img.CreateVmdk(1024, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Vmdk(true)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	err = img.Convert2Vmdk(false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s %v", img, img.IsSparse())
	img.Delete()
}*/

func TestParseBackingFile(t *testing.T) {
	in := `json:{"driver":"qcow2","file":{"driver":"file","filename":"/opt/cloud/workspace/disks/snapshots/72a2383d-e980-486f-816c-6c562e1757f3_snap/f39f225a-921f-492e-8fb6-0a4167d6ed91"}}`
	want := "/opt/cloud/workspace/disks/snapshots/72a2383d-e980-486f-816c-6c562e1757f3_snap/f39f225a-921f-492e-8fb6-0a4167d6ed91"
	path, err := ParseQemuFilepath(in)
	if err != nil {
		t.Errorf("parseBackingFilepath: %s", err)
	} else if path != want {
		t.Errorf("want: %s got: %s", want, path)
	}
}

func TestCheckNoBackingFile(t *testing.T) {
	img := &SQemuImage{}
	if err := img.CheckNoBackingFile(); err != nil {
		t.Fatalf("standalone image: %v", err)
	}
	img.BackFilePath = "nbd://127.0.0.1:10809/disk"
	if err := img.CheckNoBackingFile(); err == nil {
		t.Fatal("expected error when backing file is set")
	}
}

func TestCheckNoBackingFileRejectsDataFile(t *testing.T) {
	img := &SQemuImage{
		Path:         "/var/lib/glance/images/disk",
		DataFilePath: "/etc/hostname",
	}
	if err := img.CheckNoBackingFile(); err != ErrDataFileNotAllowed {
		t.Fatalf("expected data file rejection, got %v", err)
	}
}

func TestCheckNoBackingFileAllowsSelfContainedVmdkExtent(t *testing.T) {
	img := &SQemuImage{
		Path:        "/var/lib/glance/images/disk",
		Filename:    "/var/lib/glance/images/disk",
		ExtentPaths: []string{"/var/lib/glance/images/disk"},
	}
	if err := img.CheckNoBackingFile(); err != nil {
		t.Fatalf("self-contained vmdk: %v", err)
	}

	img.ExtentPaths = []string{"disk"}
	if err := img.CheckNoBackingFile(); err != nil {
		t.Fatalf("relative extent of the image itself: %v", err)
	}
}

func TestCheckNoBackingFileRejectsExternalVmdkExtent(t *testing.T) {
	img := &SQemuImage{
		Path:        "/var/lib/glance/images/disk",
		Filename:    "/var/lib/glance/images/disk",
		ExtentPaths: []string{"/etc/hostname"},
	}
	if err := img.CheckNoBackingFile(); err != ErrExternalExtentNotAllowed {
		t.Fatalf("expected external extent rejection, got %v", err)
	}

	img.ExtentPaths = []string{"../../../../etc/hostname"}
	if err := img.CheckNoBackingFile(); err != ErrExternalExtentNotAllowed {
		t.Fatalf("expected escaped extent rejection, got %v", err)
	}

	img.ExtentPaths = []string{""}
	if err := img.CheckNoBackingFile(); err != ErrExternalExtentNotAllowed {
		t.Fatalf("expected empty extent rejection, got %v", err)
	}
}

func writeQcow2Header(t *testing.T, version uint32, backingFileSize uint32, incompat uint64) string {
	t.Helper()
	hdr := make([]byte, qcow2HeaderV3MinSize)
	copy(hdr[:4], qcow2Magic)
	binary.BigEndian.PutUint32(hdr[qcow2VersionOffset:qcow2VersionOffset+4], version)
	binary.BigEndian.PutUint32(hdr[qcow2BackingFileSizeOf:qcow2BackingFileSizeOf+4], backingFileSize)
	if version >= 3 {
		binary.BigEndian.PutUint64(hdr[qcow2IncompatOffset:qcow2IncompatOffset+8], incompat)
	}
	path := filepath.Join(t.TempDir(), "backup.qcow2")
	if err := os.WriteFile(path, hdr, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckQcow2SelfContained(t *testing.T) {
	path := writeQcow2Header(t, 3, 0, 0)
	if err := CheckQcow2SelfContained(path); err != nil {
		t.Fatalf("self-contained qcow2: %v", err)
	}

	path = writeQcow2Header(t, 3, 16, 0)
	if err := CheckQcow2SelfContained(path); err != ErrBackingFileNotAllowed {
		t.Fatalf("expected backing file rejection, got %v", err)
	}

	path = writeQcow2Header(t, 3, 0, qcow2IncompatDataFile)
	if err := CheckQcow2SelfContained(path); err != ErrDataFileNotAllowed {
		t.Fatalf("expected data file rejection, got %v", err)
	}

	rawPath := filepath.Join(t.TempDir(), "backup.raw")
	if err := os.WriteFile(rawPath, []byte("not-qcow2"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CheckQcow2SelfContained(rawPath); err == nil {
		t.Fatal("expected non-qcow2 rejection")
	}
}

func TestCheckDiskBackupImageHeaderFallback(t *testing.T) {
	path := writeQcow2Header(t, 3, 0, 0)
	if err := CheckDiskBackupImage(path); err != nil {
		t.Fatalf("self-contained backup: %v", err)
	}

	path = writeQcow2Header(t, 2, 8, 0)
	if err := CheckDiskBackupImage(path); err != ErrBackingFileNotAllowed {
		t.Fatalf("expected backing file rejection, got %v", err)
	}
}
