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
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"time"

	"yunion.io/x/cloudmux/pkg/cloudprovider"
	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	imageapi "yunion.io/x/onecloud/pkg/apis/image"
	"yunion.io/x/onecloud/pkg/hostman/storageman/remotefile"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
	"yunion.io/x/onecloud/pkg/util/procutils"
	"yunion.io/x/onecloud/pkg/util/qemuimg"
)

const (
	_TMP_SUFFIX_ = ".tmp"
	_INF_SUFFIX_ = ".inf"

	_ACCESS_DIR_SUFFIX_     = "-dir"
	_ACCESS_DIR_TMP_SUFFIX_ = "-tmp"
)

// SImageCacheFiles locates the files belonging to one image cache.
type SImageCacheFiles struct {
	imageId   string
	cachePath string
}

func NewImageCacheFiles(cachePath, imageId string) *SImageCacheFiles {
	return &SImageCacheFiles{
		cachePath: cachePath,
		imageId:   imageId,
	}
}

func (f *SImageCacheFiles) ImageId() string {
	return f.imageId
}

func (f *SImageCacheFiles) FilePath() string {
	return path.Join(f.cachePath, f.imageId)
}

func (f *SImageCacheFiles) TmpPath() string {
	return f.FilePath() + _TMP_SUFFIX_
}

func (f *SImageCacheFiles) InfPath() string {
	return f.FilePath() + _INF_SUFFIX_
}

func (f *SImageCacheFiles) AccessDirPath() string {
	return f.FilePath() + _ACCESS_DIR_SUFFIX_
}

func (f *SImageCacheFiles) AccessDirTmpPath() string {
	return f.AccessDirPath() + _ACCESS_DIR_TMP_SUFFIX_
}

// IImageCacheLayout abstracts how an image cache is laid out on disk.
// Plain images are a single data file, while TGZ images keep an archive plus
// the directory unpacked from it.
type IImageCacheLayout interface {
	// Load restores the cache desc from disk. Directory based layouts can
	// restore the desc even after the downloaded archive has been removed.
	Load(files *SImageCacheFiles) (*remotefile.SImageDesc, error)

	// IsReady reports whether the cache can be used without fetching again.
	IsReady(files *SImageCacheFiles, desc *remotefile.SImageDesc) bool

	// GetAccessDirectory returns the directory exposed to consumers such as
	// container overlay mounts.
	GetAccessDirectory(files *SImageCacheFiles, desc *remotefile.SImageDesc) (string, error)

	// EnsureAccessible makes the cache ready for consumers. Format specific
	// preparation, like unpacking a TGZ archive, happens here.
	EnsureAccessible(files *SImageCacheFiles, desc *remotefile.SImageDesc) error

	// Remove deletes all cache files of this layout.
	Remove(files *SImageCacheFiles) error

	// DiskUsageMb reports how much disk space the cache occupies. It differs
	// from the size of the fetched image for layouts that keep the image
	// unpacked, where the unpacked directory takes the place of the archive.
	DiskUsageMb(files *SImageCacheFiles) int64

	// CanMarkActiveBeforeAccess reports whether the cache can be marked active
	// immediately after fetching, without any format specific preparation.
	CanMarkActiveBeforeAccess() bool
}

func NewImageCacheLayout(format string) IImageCacheLayout {
	if format == imageapi.IMAGE_DISK_FORMAT_TGZ {
		return &STgzImageCacheLayout{}
	}
	return &SFileImageCacheLayout{}
}

// DetectImageCacheLayout detects the layout of an existing cache from disk.
func DetectImageCacheLayout(files *SImageCacheFiles) IImageCacheLayout {
	if fileutils2.Exists(files.AccessDirPath()) {
		return &STgzImageCacheLayout{}
	}
	if desc, err := readImageCacheInf(files.InfPath()); err == nil {
		return NewImageCacheLayout(desc.Format)
	}
	return &SFileImageCacheLayout{}
}

func readImageCacheInf(infPath string) (*remotefile.SImageDesc, error) {
	content, err := fileutils2.FileGetContents(infPath)
	if err != nil {
		return nil, errors.Wrapf(err, "fileutils2.FileGetContents(%s)", infPath)
	}
	desc := &remotefile.SImageDesc{}
	if err := json.Unmarshal([]byte(content), desc); err != nil {
		return nil, errors.Wrapf(err, "json.Unmarshal(%s)", infPath)
	}
	return desc, nil
}

// SFileImageCacheLayout is the layout of a plain image cache, which is a
// single data file plus its metadata file.
type SFileImageCacheLayout struct{}

func (s *SFileImageCacheLayout) Load(files *SImageCacheFiles) (*remotefile.SImageDesc, error) {
	imgPath := files.FilePath()
	if !fileutils2.Exists(imgPath) {
		return nil, errors.Wrap(cloudprovider.ErrNotFound, imgPath)
	}

	infPath := files.InfPath()
	desc := &remotefile.SImageDesc{}
	needReload := false
	if fileutils2.Exists(infPath) {
		var err error
		desc, err = readImageCacheInf(infPath)
		if err != nil {
			return nil, err
		}
		if fi := statImageCacheFile(imgPath); fi != nil && fi.Size()/1024/1024 != desc.SizeMb {
			// fix file size
			needReload = true
		}
	} else {
		needReload = true
	}
	if needReload {
		img, err := qemuimg.NewQemuImage(imgPath)
		if err != nil {
			return nil, errors.Wrapf(err, "NewQemuImage(%s)", imgPath)
		}
		if !img.IsValid() {
			return nil, fmt.Errorf("invalid local image %s", img.String())
		}
		chksum, err := fileutils2.MD5(imgPath)
		if err != nil {
			return nil, errors.Wrapf(err, "fileutils2.MD5(%s)", imgPath)
		}

		desc = &remotefile.SImageDesc{
			Format: string(img.Format),
			Id:     files.ImageId(),
			Chksum: chksum,
			Path:   imgPath,
		}

		if fi := statImageCacheFile(imgPath); fi != nil {
			desc.SizeMb = fi.Size() / 1024 / 1024
			if fi.Sys() != nil {
				atime := fi.Sys().(*syscall.Stat_t).Atim
				desc.AccessAt = time.Unix(atime.Sec, atime.Nsec)
			}
		}

		if err := fileutils2.FilePutContents(infPath, jsonutils.Marshal(desc).PrettyString(), false); err != nil {
			return nil, errors.Wrapf(err, "fileutils2.FilePutContents(%s)", infPath)
		}
	}
	if len(desc.Chksum) > 0 && len(desc.Id) > 0 && desc.Id == files.ImageId() {
		return desc, nil
	}
	log.Errorf("image %s desc not correct, desc.Chksum %s desc.Id %s imageId %s", imgPath, desc.Chksum, desc.Id, files.ImageId())
	return nil, errors.Wrap(cloudprovider.ErrNotFound, imgPath)
}

func (s *SFileImageCacheLayout) IsReady(files *SImageCacheFiles, desc *remotefile.SImageDesc) bool {
	return false
}

func (s *SFileImageCacheLayout) GetAccessDirectory(files *SImageCacheFiles, desc *remotefile.SImageDesc) (string, error) {
	return "", errors.Wrapf(errors.ErrNotSupported, "format %s", desc.Format)
}

func (s *SFileImageCacheLayout) EnsureAccessible(files *SImageCacheFiles, desc *remotefile.SImageDesc) error {
	return nil
}

func (s *SFileImageCacheLayout) Remove(files *SImageCacheFiles) error {
	return removeImageCacheFiles(files)
}

func (s *SFileImageCacheLayout) DiskUsageMb(files *SImageCacheFiles) int64 {
	fi, err := os.Stat(files.FilePath())
	if err != nil {
		return 0
	}
	return fi.Size() / 1024 / 1024
}

func (s *SFileImageCacheLayout) CanMarkActiveBeforeAccess() bool {
	return true
}

// STgzImageCacheLayout is the layout of a TGZ image cache. The archive is
// unpacked to <imageId>-dir and removed afterwards, so that the image is not
// kept twice on disk.
type STgzImageCacheLayout struct{}

func (s *STgzImageCacheLayout) Load(files *SImageCacheFiles) (*remotefile.SImageDesc, error) {
	desc, err := readImageCacheInf(files.InfPath())
	if err != nil {
		if !fileutils2.Exists(files.AccessDirPath()) {
			return nil, err
		}
		// The archive has been unpacked but its metadata is gone, e.g. the host
		// crashed between the fetch and the metadata write. Rebuild the desc
		// from the access directory, so that the cache is not fetched again.
		log.Errorf("tgz image %s inf %s is missing, rebuild desc from access directory %s", files.FilePath(), files.InfPath(), files.AccessDirPath())
		return &remotefile.SImageDesc{
			Format:   imageapi.IMAGE_DISK_FORMAT_TGZ,
			Id:       files.ImageId(),
			Path:     files.FilePath(),
			SizeMb:   dirSizeBytes(files.AccessDirPath()) / 1024 / 1024,
			AccessAt: statModTime(files.AccessDirPath()),
		}, nil
	}
	if desc.Format != imageapi.IMAGE_DISK_FORMAT_TGZ || desc.Id != files.ImageId() {
		log.Errorf("tgz image %s desc not correct, desc.Format %s desc.Id %s imageId %s", files.FilePath(), desc.Format, desc.Id, files.ImageId())
		return nil, errors.Wrap(cloudprovider.ErrNotFound, files.FilePath())
	}
	archiveExists := fileutils2.Exists(files.FilePath())
	dirExists := fileutils2.Exists(files.AccessDirPath())
	if !archiveExists && !dirExists {
		return nil, errors.Wrap(cloudprovider.ErrNotFound, files.FilePath())
	}
	if archiveExists && dirExists {
		// The archive has already been unpacked; keeping both would double
		// the disk usage, so drop the archive.
		removeTgzArchive(files)
	}
	return desc, nil
}

func (s *STgzImageCacheLayout) IsReady(files *SImageCacheFiles, desc *remotefile.SImageDesc) bool {
	return fileutils2.Exists(files.AccessDirPath())
}

func (s *STgzImageCacheLayout) GetAccessDirectory(files *SImageCacheFiles, desc *remotefile.SImageDesc) (string, error) {
	dir := files.AccessDirPath()
	if fileutils2.Exists(dir) {
		removeTgzArchive(files)
		return dir, nil
	}

	tmpDir := files.AccessDirTmpPath()
	// untar cached image
	out, err := procutils.NewRemoteCommandAsFarAsPossible("mkdir", "-p", tmpDir).Output()
	if err != nil {
		return "", errors.Wrapf(err, "mkdir %s: %s", tmpDir, out)
	}
	out, err = procutils.NewRemoteCommandAsFarAsPossible("tar", "xf", files.FilePath(), "-C", tmpDir).Output()
	if err != nil {
		return "", errors.Wrapf(err, "untar to %s: %s", tmpDir, out)
	}
	out, err = procutils.NewRemoteCommandAsFarAsPossible("mv", tmpDir, dir).Output()
	if err != nil {
		return "", errors.Wrapf(err, "mv %s %s: %s", tmpDir, dir, out)
	}

	removeTgzArchive(files)
	return dir, nil
}

func (s *STgzImageCacheLayout) EnsureAccessible(files *SImageCacheFiles, desc *remotefile.SImageDesc) error {
	_, err := s.GetAccessDirectory(files, desc)
	return err
}

func (s *STgzImageCacheLayout) Remove(files *SImageCacheFiles) error {
	return removeImageCacheFiles(files)
}

func (s *STgzImageCacheLayout) DiskUsageMb(files *SImageCacheFiles) int64 {
	// Once the archive has been unpacked it is removed, so the directory is
	// what occupies the disk.
	if fileutils2.Exists(files.AccessDirPath()) {
		return dirSizeBytes(files.AccessDirPath()) / 1024 / 1024
	}
	fi, err := os.Stat(files.FilePath())
	if err != nil {
		return 0
	}
	return fi.Size() / 1024 / 1024
}

func (s *STgzImageCacheLayout) CanMarkActiveBeforeAccess() bool {
	return false
}

func removeImageCacheFiles(files *SImageCacheFiles) error {
	for _, file := range []string{files.FilePath(), files.InfPath(), files.TmpPath()} {
		if !fileutils2.Exists(file) {
			continue
		}
		if err := syscall.Unlink(file); err != nil {
			return errors.Wrapf(err, "remove %s", file)
		}
	}
	for _, dir := range []string{files.AccessDirPath(), files.AccessDirTmpPath()} {
		if !fileutils2.Exists(dir) {
			continue
		}
		out, err := procutils.NewCommand("/bin/rm", "-fr", dir).Output()
		if err != nil {
			return errors.Wrapf(err, "remove directory %s: %s", dir, out)
		}
	}
	return nil
}

func removeTgzArchive(files *SImageCacheFiles) {
	archive := files.FilePath()
	if !fileutils2.Exists(archive) {
		return
	}
	if err := syscall.Unlink(archive); err != nil {
		log.Errorf("remove unpacked tgz archive %s: %v", archive, err)
		return
	}
	log.Infof("removed unpacked tgz archive %s, access directory %s is kept", archive, files.AccessDirPath())
}

func statImageCacheFile(filePath string) os.FileInfo {
	fi, err := os.Stat(filePath)
	if err != nil {
		log.Errorln(err)
		return nil
	}
	return fi
}

func statModTime(filePath string) time.Time {
	fi, err := os.Stat(filePath)
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// dirSizeBytes returns the size of the regular files held by dir. Symbolic
// links are not followed, so files linked into the tree, like the snapshots of
// a model directory, are not counted twice.
func dirSizeBytes(dir string) int64 {
	var size int64
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if info, ierr := entry.Info(); ierr == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}
