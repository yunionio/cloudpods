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

package guestman

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/sets"

	"yunion.io/x/onecloud/pkg/util/fileutils2"
	"yunion.io/x/onecloud/pkg/util/mountutils"
	"yunion.io/x/onecloud/pkg/util/procutils"
)

// unmountAllContainerShm unmounts every tmpfs under {homeDir}/shm before the
// guest home directory is moved to recycle_bin. Failures are logged and
// aggregated but do not block callers that choose to continue deletion.
func unmountAllContainerShm(homeDir string) error {
	shmDir := filepath.Join(homeDir, "shm")
	if !fileutils2.Exists(shmDir) {
		return nil
	}
	mountPoints := collectShmMountPoints(shmDir)
	if len(mountPoints) == 0 {
		return nil
	}
	errs := []error{}
	for _, mp := range mountPoints {
		if err := mountutils.Unmount(mp, true); err != nil {
			errs = append(errs, errors.Wrapf(err, "unmount shm %s", mp))
			log.Warningf("unmount container shm %s: %v", mp, err)
			continue
		}
		log.Infof("unmounted container shm %s", mp)
	}
	return errors.NewAggregate(errs)
}

func collectShmMountPoints(shmDir string) []string {
	found := sets.NewString()
	// Subdirs created by mountDevShm, e.g. {shmDir}/{containerName}-shm
	entries, err := os.ReadDir(shmDir)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Warningf("read shm dir %s: %v", shmDir, err)
		}
	} else {
		for _, ent := range entries {
			p := filepath.Join(shmDir, ent.Name())
			if isMountPoint(p) {
				found.Insert(p)
			}
		}
	}
	// Also catch mounts whose path is under shmDir (in case of nested mounts).
	out, err := procutils.NewRemoteCommandAsFarAsPossible("sh", "-c",
		fmt.Sprintf("mount | grep ' %s/' | awk '{print $3}' | tac", shmDir)).Output()
	if err == nil && len(out) != 0 {
		for _, line := range strings.Split(string(out), "\n") {
			mp := strings.TrimSpace(line)
			if mp != "" {
				found.Insert(mp)
			}
		}
	}
	return found.List()
}

func isMountPoint(path string) bool {
	return procutils.NewRemoteCommandAsFarAsPossible("mountpoint", path).Run() == nil
}
