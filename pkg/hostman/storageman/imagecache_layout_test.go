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

package storageman

import (
	"archive/tar"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	imageapi "yunion.io/x/onecloud/pkg/apis/image"
	"yunion.io/x/onecloud/pkg/hostman/storageman/remotefile"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
)

const (
	testCacheImageId = "025b7942-7d3e-4e45-8b70-6352df9c1ff6"

	// testFileSize is a bit more than 2MB, so that the size in MB of a cache
	// holding it is 2 instead of a rounded 0.
	testFileSize   = int64(2*1024*1024 + 100)
	testFileSizeMb = int64(2)
)

func writeTestFile(path string, size int64) error {
	return os.WriteFile(path, make([]byte, size), 0644)
}

func TestImageCacheIdFromName(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{name: testCacheImageId, want: testCacheImageId},
		{name: testCacheImageId + _INF_SUFFIX_, want: testCacheImageId},
		{name: testCacheImageId + _ACCESS_DIR_SUFFIX_, want: testCacheImageId},
		{name: testCacheImageId + _TMP_SUFFIX_, want: ""},
		{name: testCacheImageId + _ACCESS_DIR_SUFFIX_ + _ACCESS_DIR_TMP_SUFFIX_, want: ""},
		{name: "not-a-uuid", want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := imageCacheIdFromName(c.name); got != c.want {
				t.Fatalf("imageCacheIdFromName(%q) = %q, want %q", c.name, got, c.want)
			}
		})
	}
}

func TestNewImageCacheLayout(t *testing.T) {
	if _, ok := NewImageCacheLayout(imageapi.IMAGE_DISK_FORMAT_TGZ).(*STgzImageCacheLayout); !ok {
		t.Fatalf("tgz format should use STgzImageCacheLayout")
	}
	if _, ok := NewImageCacheLayout("qcow2").(*SFileImageCacheLayout); !ok {
		t.Fatalf("qcow2 format should use SFileImageCacheLayout")
	}
}

func TestDetectImageCacheLayout(t *testing.T) {
	files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
	if _, ok := DetectImageCacheLayout(files).(*SFileImageCacheLayout); !ok {
		t.Fatalf("empty cache should be detected as file layout")
	}

	if err := writeTestTgzInf(files); err != nil {
		t.Fatal(err)
	}
	if _, ok := DetectImageCacheLayout(files).(*STgzImageCacheLayout); !ok {
		t.Fatalf("tgz inf should be detected as tgz layout")
	}

	if err := os.MkdirAll(files.AccessDirPath(), 0755); err != nil {
		t.Fatal(err)
	}
	if _, ok := DetectImageCacheLayout(files).(*STgzImageCacheLayout); !ok {
		t.Fatalf("access directory should be detected as tgz layout")
	}
}

func TestTgzImageCacheLayoutLoad(t *testing.T) {
	t.Run("archive and access dir", func(t *testing.T) {
		files := newTestTgzCacheFiles(t)
		if err := os.WriteFile(files.FilePath(), []byte("archive"), 0644); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		desc, err := layout.Load(files)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if desc.Id != testCacheImageId {
			t.Fatalf("unexpected desc id %s", desc.Id)
		}
		if fileutils2.Exists(files.FilePath()) {
			t.Fatalf("unpacked tgz archive should be removed")
		}
	})

	t.Run("access dir only", func(t *testing.T) {
		files := newTestTgzCacheFiles(t)
		layout := &STgzImageCacheLayout{}
		if _, err := layout.Load(files); err != nil {
			t.Fatalf("Load: %v", err)
		}
	})

	t.Run("archive only", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := writeTestTgzInf(files); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(files.FilePath(), []byte("archive"), 0644); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		if _, err := layout.Load(files); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !fileutils2.Exists(files.FilePath()) {
			t.Fatalf("archive should be kept until it is unpacked")
		}
	})

	t.Run("inf only", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := writeTestTgzInf(files); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		if _, err := layout.Load(files); err == nil {
			t.Fatalf("Load should fail without archive and access directory")
		}
	})

	t.Run("access dir without inf", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := os.MkdirAll(files.AccessDirPath(), 0755); err != nil {
			t.Fatal(err)
		}
		helloPath := filepath.Join(files.AccessDirPath(), "hello.txt")
		if err := writeTestFile(helloPath, testFileSize); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		desc, err := layout.Load(files)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if desc.Format != imageapi.IMAGE_DISK_FORMAT_TGZ || desc.Id != testCacheImageId {
			t.Fatalf("unexpected desc %v", desc)
		}
		if desc.SizeMb != testFileSizeMb {
			t.Fatalf("unexpected desc size %d, want %d", desc.SizeMb, testFileSizeMb)
		}
		if desc.AccessAt.IsZero() {
			t.Fatalf("access time of the rebuilt desc should not be zero")
		}
		if !fileutils2.Exists(files.AccessDirPath()) {
			t.Fatalf("access directory should be kept")
		}
	})
}

func TestImageCacheLayoutDiskUsageMb(t *testing.T) {
	t.Run("file layout", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := writeTestFile(files.FilePath(), testFileSize); err != nil {
			t.Fatal(err)
		}
		layout := &SFileImageCacheLayout{}
		if got := layout.DiskUsageMb(files); got != testFileSizeMb {
			t.Fatalf("DiskUsageMb = %d, want %d", got, testFileSizeMb)
		}
	})

	t.Run("tgz layout with access dir", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := os.MkdirAll(files.AccessDirPath(), 0755); err != nil {
			t.Fatal(err)
		}
		if err := writeTestFile(filepath.Join(files.AccessDirPath(), "image.raw"), testFileSize); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		if got := layout.DiskUsageMb(files); got != testFileSizeMb {
			t.Fatalf("DiskUsageMb = %d, want %d", got, testFileSizeMb)
		}
	})

	t.Run("tgz layout with archive", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if err := writeTestFile(files.FilePath(), testFileSize); err != nil {
			t.Fatal(err)
		}
		layout := &STgzImageCacheLayout{}
		if got := layout.DiskUsageMb(files); got != testFileSizeMb {
			t.Fatalf("DiskUsageMb = %d, want %d", got, testFileSizeMb)
		}
	})

	t.Run("nothing on disk", func(t *testing.T) {
		files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
		if got := (&STgzImageCacheLayout{}).DiskUsageMb(files); got != 0 {
			t.Fatalf("DiskUsageMb = %d, want 0", got)
		}
		if got := (&SFileImageCacheLayout{}).DiskUsageMb(files); got != 0 {
			t.Fatalf("DiskUsageMb = %d, want 0", got)
		}
	})
}

func TestDirSizeBytes(t *testing.T) {
	dir := t.TempDir()
	if err := writeTestFile(filepath.Join(dir, "a"), 100); err != nil {
		t.Fatal(err)
	}
	if err := writeTestFile(filepath.Join(dir, "b"), 200); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestFile(filepath.Join(dir, "sub", "c"), 300); err != nil {
		t.Fatal(err)
	}
	// symlinks are not followed, the linked file is counted once
	if err := os.Symlink("a", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	want := int64(600)
	if got := dirSizeBytes(dir); got != want {
		t.Fatalf("dirSizeBytes = %d, want %d", got, want)
	}
}

func TestTgzImageCacheLayoutGetAccessDirectory(t *testing.T) {
	files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
	if err := writeTestTgzInf(files); err != nil {
		t.Fatal(err)
	}

	archive, err := os.Create(files.FilePath())
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(archive)
	content := []byte("hello")
	if err := tw.WriteHeader(&tar.Header{Name: "hello.txt", Mode: 0644, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}

	layout := &STgzImageCacheLayout{}
	desc := &remotefile.SImageDesc{
		Format: imageapi.IMAGE_DISK_FORMAT_TGZ,
		Id:     testCacheImageId,
	}
	dir, err := layout.GetAccessDirectory(files, desc)
	if err != nil {
		t.Fatalf("GetAccessDirectory: %v", err)
	}
	if dir != files.AccessDirPath() {
		t.Fatalf("unexpected access directory %s", dir)
	}
	if _, err := os.Stat(filepath.Join(dir, "hello.txt")); err != nil {
		t.Fatalf("unpacked file not found: %v", err)
	}
	if fileutils2.Exists(files.FilePath()) {
		t.Fatalf("unpacked tgz archive should be removed")
	}
}

func newTestTgzCacheFiles(t *testing.T) *SImageCacheFiles {
	t.Helper()
	files := NewImageCacheFiles(t.TempDir(), testCacheImageId)
	if err := writeTestTgzInf(files); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(files.AccessDirPath(), 0755); err != nil {
		t.Fatal(err)
	}
	return files
}

func writeTestTgzInf(files *SImageCacheFiles) error {
	desc := &remotefile.SImageDesc{
		Format: imageapi.IMAGE_DISK_FORMAT_TGZ,
		Id:     testCacheImageId,
		Chksum: "test-checksum",
		Path:   files.FilePath(),
	}
	content, err := json.Marshal(desc)
	if err != nil {
		return err
	}
	return os.WriteFile(files.InfPath(), content, 0644)
}
