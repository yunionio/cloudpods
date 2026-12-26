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

package volume_mount

import (
	"fmt"
	"strings"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/apis"
	hostapi "yunion.io/x/onecloud/pkg/apis/host"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/util/fileutils2"
)

func init() {
	RegisterDriver(newText())
}

type text struct {
}

func newText() IVolumeMount {
	return &text{}
}

func (t text) GetType() apis.ContainerVolumeMountType {
	return apis.CONTAINER_VOLUME_MOUNT_TYPE_TEXT
}

func textHostFileName(ctrId, mountPath string) (string, error) {
	clean, err := fileutils2.CleanContainerMountPath(mountPath)
	if err != nil {
		return "", httperrors.NewInputParameterError("invalid mount_path: %v", err)
	}
	name := fmt.Sprintf("%s-%s", ctrId, strings.ReplaceAll(clean, "/", "_"))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return "", httperrors.NewInputParameterError("invalid text volume file name")
	}
	return name, nil
}

func (t text) GetRuntimeMountHostPath(pod IPodInfo, ctrId string, vm *hostapi.ContainerVolumeMount) (string, error) {
	ti := vm.Text
	if ti == nil {
		return "", httperrors.NewNotEmptyError("text is nil")
	}
	fileName, err := textHostFileName(ctrId, vm.MountPath)
	if err != nil {
		return "", err
	}
	if err := EnsureDir(pod.GetVolumesDir()); err != nil {
		return "", errors.Wrapf(err, "mkdir %s", pod.GetVolumesDir())
	}
	dirPath := pod.GetVolumesDir()
	rootFsPath, _ := pod.GetRootFsMountPath(ctrId)
	if rootFsPath != "" {
		dirPath = rootFsPath
	}
	mntPath, err := fileutils2.JoinInside(dirPath, fileName)
	if err != nil {
		return "", errors.Wrapf(err, "text volume path %s", fileName)
	}
	if err := EnsureDir(dirPath); err != nil {
		return "", errors.Wrapf(err, "mkdir %s", dirPath)
	}
	if err := t.writeContent(ti, mntPath); err != nil {
		return "", errors.Wrapf(err, "write content %s to %s", ti, mntPath)
	}
	return mntPath, nil
}

func (t text) writeContent(ti *apis.ContainerVolumeMountText, path string) error {
	if err := WriteFile(path, ti.Content); err != nil {
		return errors.Wrapf(err, "write content to %s", path)
	}
	return nil
}

func (t text) Mount(pod IPodInfo, ctrId string, vm *hostapi.ContainerVolumeMount) error {
	return nil
}

func (t text) Unmount(pod IPodInfo, ctrId string, vm *hostapi.ContainerVolumeMount) error {
	return nil
}
