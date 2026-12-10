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
	"context"
	"database/sql"
	"sort"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/compute"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/lockman"
)

// +onecloud:swagger-gen-ignore
type SHostGPURuntimeManager struct {
	db.SResourceBaseManager
}

var HostGPURuntimeManager *SHostGPURuntimeManager

func init() {
	db.InitManager(func() {
		HostGPURuntimeManager = &SHostGPURuntimeManager{
			SResourceBaseManager: db.NewResourceBaseManager(
				SHostGPURuntime{},
				"host_gpu_runtimes_tbl",
				"host_gpu_runtime",
				"host_gpu_runtimes",
			),
		}
		HostGPURuntimeManager.SetVirtualObject(HostGPURuntimeManager)
		HostGPURuntimeManager.TableSpec().AddIndex(true, "host_id", "vendor")
	})
}

// SHostGPURuntime is one vendor's driver and compute runtime on a host.
// One host has one row per vendor. The versions are not stored on each card.
type SHostGPURuntime struct {
	db.SResourceBase

	SHostResourceBase `width:"36" charset:"ascii" nullable:"false" index:"true"`

	RowId int64 `primary:"true" auto_increment:"true"`

	// nvidia, ascend, hygon
	Vendor string `width:"32" charset:"ascii" nullable:"false" list:"domain" index:"true"`
	// Driver version, for example 535.129.03
	DriverVersion string `width:"64" charset:"ascii" nullable:"true" list:"domain"`
	// cuda, cann, dtk, rocm
	RuntimeName string `width:"32" charset:"ascii" nullable:"true" list:"domain" index:"true"`
	// Runtime version, for example 12.2. Not a numeric column: 12.2 and 12.10 do not order as strings.
	RuntimeVersion string `width:"64" charset:"ascii" nullable:"true" list:"domain"`
}

// syncHostGPURuntimes upserts reported versions. present is non-nil only after a
// device probe: vendors in scanned but not in present are soft-deleted.
// A nil present leaves every existing row in place, including when nvidia-smi failed.
func syncHostGPURuntimes(ctx context.Context, hostId string, runtimes []api.HostGPURuntime, present *[]string, scanned []string) {
	if hostId == "" || HostGPURuntimeManager == nil {
		return
	}
	if len(runtimes) == 0 && present == nil {
		return
	}
	lockman.LockRawObject(ctx, HostGPURuntimeManager.Keyword(), hostId)
	defer lockman.ReleaseRawObject(ctx, HostGPURuntimeManager.Keyword(), hostId)
	for _, rt := range runtimes {
		if err := HostGPURuntimeManager.upsert(ctx, hostId, rt); err != nil {
			log.Errorf("sync host %s gpu runtime %s: %s", hostId, rt.Vendor, err)
		}
	}
	if present == nil {
		return
	}
	if err := HostGPURuntimeManager.markAbsent(hostId, *present, scanned); err != nil {
		log.Errorf("reconcile host %s gpu runtimes: %s", hostId, err)
	}
}

func (manager *SHostGPURuntimeManager) upsert(ctx context.Context, hostId string, in api.HostGPURuntime) error {
	in = normalizeHostGPURuntime(in)
	if in.Vendor == "" || (in.DriverVersion == "" && in.RuntimeVersion == "") {
		return nil
	}
	row := SHostGPURuntime{}
	// RawQuery sees a soft-deleted row. The unique (host_id, vendor) index
	// would reject a second insert after the card is plugged back in.
	err := manager.RawQuery().Equals("host_id", hostId).Equals("vendor", in.Vendor).First(&row)
	if err != nil && errors.Cause(err) != sql.ErrNoRows {
		return errors.Wrap(err, "query host gpu runtime")
	}
	if errors.Cause(err) == sql.ErrNoRows {
		row = SHostGPURuntime{}
		row.HostId = hostId
		applyHostGPURuntime(&row, in)
		row.SetModelManager(manager, &row)
		if err := manager.TableSpec().Insert(ctx, &row); err != nil {
			return errors.Wrap(err, "insert host gpu runtime")
		}
		return nil
	}
	row.SetModelManager(manager, &row)
	_, err = db.Update(&row, func() error {
		reviveHostGPURuntime(&row, in)
		return nil
	})
	return errors.Wrap(err, "update host gpu runtime")
}

func (manager *SHostGPURuntimeManager) markAbsent(hostId string, present []string, scanned []string) error {
	rows := make([]SHostGPURuntime, 0)
	if err := manager.Query().Equals("host_id", hostId).All(&rows); err != nil {
		return errors.Wrap(err, "query host gpu runtimes")
	}
	have := make([]string, len(rows))
	for i := range rows {
		have[i] = rows[i].Vendor
	}
	drop := map[string]struct{}{}
	for _, vendor := range absentGPURuntimeVendors(have, present, scanned) {
		drop[vendor] = struct{}{}
	}
	if len(drop) == 0 {
		return nil
	}
	for i := range rows {
		if _, ok := drop[rows[i].Vendor]; !ok {
			continue
		}
		row := rows[i]
		row.SetModelManager(manager, &row)
		if _, err := db.Update(&row, func() error {
			return row.MarkDelete()
		}); err != nil {
			return errors.Wrapf(err, "delete host gpu runtime %s", row.Vendor)
		}
	}
	return nil
}

// absentGPURuntimeVendors returns stored vendors that this probe scanned and
// did not see. A vendor that was not scanned is left alone.
func absentGPURuntimeVendors(have, present, scanned []string) []string {
	keep := map[string]struct{}{}
	for _, vendor := range present {
		vendor = strings.ToLower(strings.TrimSpace(vendor))
		if vendor != "" {
			keep[vendor] = struct{}{}
		}
	}
	scannedSet := map[string]struct{}{}
	for _, vendor := range scanned {
		vendor = strings.ToLower(strings.TrimSpace(vendor))
		if vendor != "" {
			scannedSet[vendor] = struct{}{}
		}
	}
	drop := make([]string, 0)
	seen := map[string]struct{}{}
	for _, vendor := range have {
		vendor = strings.ToLower(strings.TrimSpace(vendor))
		if vendor == "" {
			continue
		}
		if _, ok := seen[vendor]; ok {
			continue
		}
		seen[vendor] = struct{}{}
		if _, ok := scannedSet[vendor]; !ok {
			continue
		}
		if _, ok := keep[vendor]; ok {
			continue
		}
		drop = append(drop, vendor)
	}
	return drop
}

func normalizeHostGPURuntime(in api.HostGPURuntime) api.HostGPURuntime {
	in.Vendor = strings.ToLower(strings.TrimSpace(in.Vendor))
	in.DriverVersion = strings.TrimSpace(in.DriverVersion)
	in.RuntimeName = strings.ToLower(strings.TrimSpace(in.RuntimeName))
	in.RuntimeVersion = strings.TrimSpace(in.RuntimeVersion)
	return in
}

// reviveHostGPURuntime writes the new versions and clears a previous soft delete.
func reviveHostGPURuntime(row *SHostGPURuntime, in api.HostGPURuntime) {
	applyHostGPURuntime(row, in)
	if row.Deleted {
		_ = row.MarkUnDelete()
	}
}

// applyHostGPURuntime copies non-empty fields. An empty probe result must not
// wipe a version the host reported earlier.
func applyHostGPURuntime(row *SHostGPURuntime, in api.HostGPURuntime) {
	if row.Vendor == "" {
		row.Vendor = in.Vendor
	}
	if in.DriverVersion != "" {
		row.DriverVersion = in.DriverVersion
	}
	if in.RuntimeName != "" {
		row.RuntimeName = in.RuntimeName
	}
	if in.RuntimeVersion != "" {
		row.RuntimeVersion = in.RuntimeVersion
	}
}

func (manager *SHostGPURuntimeManager) hostIdQuery(driverVersions, runtimeNames, runtimeVersions []string) *sqlchemy.SQuery {
	q := manager.Query("host_id")
	if len(driverVersions) > 0 {
		q = q.In("driver_version", driverVersions)
	}
	if len(runtimeNames) > 0 {
		q = q.In("runtime_name", runtimeNames)
	}
	if len(runtimeVersions) > 0 {
		q = q.In("runtime_version", runtimeVersions)
	}
	return q
}

func gpuRuntimeFilterSet(driverVersions, runtimeNames, runtimeVersions []string) bool {
	return len(driverVersions) > 0 || len(runtimeNames) > 0 || len(runtimeVersions) > 0
}

func (manager *SHostGPURuntimeManager) fetchByHostIds(hostIds []string) map[string]map[string]SHostGPURuntime {
	out := map[string]map[string]SHostGPURuntime{}
	if manager == nil || len(hostIds) == 0 {
		return out
	}
	rows := make([]SHostGPURuntime, 0)
	if err := manager.Query().In("host_id", hostIds).All(&rows); err != nil {
		log.Errorf("fetch host gpu runtimes: %s", err)
		return out
	}
	for i := range rows {
		hostId := rows[i].HostId
		if out[hostId] == nil {
			out[hostId] = map[string]SHostGPURuntime{}
		}
		out[hostId][rows[i].Vendor] = rows[i]
	}
	return out
}

func hostGPURuntimesFromMap(byVendor map[string]SHostGPURuntime) []api.HostGPURuntime {
	if len(byVendor) == 0 {
		return nil
	}
	vendors := make([]string, 0, len(byVendor))
	for vendor := range byVendor {
		vendors = append(vendors, vendor)
	}
	sort.Strings(vendors)
	out := make([]api.HostGPURuntime, 0, len(vendors))
	for _, vendor := range vendors {
		rt := byVendor[vendor]
		out = append(out, api.HostGPURuntime{
			Vendor:         rt.Vendor,
			DriverVersion:  rt.DriverVersion,
			RuntimeName:    rt.RuntimeName,
			RuntimeVersion: rt.RuntimeVersion,
		})
	}
	return out
}

func hostGPUModelsFromDevices(devs []SIsolatedDevice) []api.HostGPUModelStat {
	counts := map[string]int{}
	order := make([]string, 0)
	for i := range devs {
		if !isAcceleratorDevType(devs[i].DevType) {
			continue
		}
		model := strings.TrimSpace(devs[i].Model)
		if model == "" {
			continue
		}
		if _, ok := counts[model]; !ok {
			order = append(order, model)
		}
		counts[model]++
	}
	if len(order) == 0 {
		return nil
	}
	out := make([]api.HostGPUModelStat, 0, len(order))
	for _, model := range order {
		out = append(out, api.HostGPUModelStat{Model: model, Count: counts[model]})
	}
	return out
}

func isAcceleratorDevType(devType string) bool {
	return api.IsAcceleratorDevType(devType)
}

// gpuRuntimeVendor maps a card to the host runtime row.
func gpuRuntimeVendor(vendorId, vendorName string) string {
	return api.GPURuntimeVendor(vendorId, vendorName)
}

func fillIsolatedDeviceGPURuntime(row *api.IsolateDeviceDetails, dev *SIsolatedDevice, byHost map[string]map[string]SHostGPURuntime) {
	if dev == nil || !isAcceleratorDevType(dev.DevType) {
		return
	}
	vendor := gpuRuntimeVendor(dev.getVendorId(), row.Vendor)
	if vendor == "" {
		return
	}
	rt, ok := byHost[dev.HostId][vendor]
	if !ok {
		return
	}
	row.DriverVersion = rt.DriverVersion
	row.RuntimeName = rt.RuntimeName
	row.RuntimeVersion = rt.RuntimeVersion
}
