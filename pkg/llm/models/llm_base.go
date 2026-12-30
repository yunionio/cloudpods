package models

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/options"
	cloudutil "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	computeoptions "yunion.io/x/onecloud/pkg/mcclient/options/compute"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

func NewSLLMBaseManager(dt interface{}, tableName string, keyword string, keywordPlural string) SLLMBaseManager {
	return SLLMBaseManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			dt,
			tableName,
			keyword,
			keywordPlural,
		),
	}
}

type SLLMBaseManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager
}

type SLLMBase struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	CmpId string `width:"128" charset:"ascii" nullable:"true" list:"user"`
	LLMIp string `width:"20" charset:"ascii" nullable:"true" list:"user"`
	// Hypervisor     string `width:"128" charset:"ascii" nullable:"true" list:"user"`
	Priority    int `nullable:"false" default:"100" list:"user"`
	BandwidthMb int `nullable:"true" list:"user" create:"admin_optional"`

	LastInstantModelProbe time.Time `nullable:"true" list:"user" create:"admin_optional"`

	// 是否请求同步更新镜像
	SyncImageRequest bool `default:"false" nullable:"false" list:"user" update:"user"`

	VolumeUsedMb int       `nullable:"true" list:"user"`
	VolumeUsedAt time.Time `nullable:"true" list:"user"`

	// 秒装应用配额（可安装的总容量限制）
	// InstantAppQuotaGb int `list:"user" update:"user" create:"optional" default:"0" nullable:"false"`

	DebugMode     bool `default:"false" nullable:"false" list:"user" update:"user"`
	RootfsUnlimit bool `default:"false" nullable:"false" list:"user" update:"user"`

	NetworkType string `charset:"utf8" list:"user" update:"user" create:"optional"`
	NetworkId   string `charset:"utf8" nullable:"true" list:"user" update:"user" create:"optional"`

	// PlacementHostId records the host pin (prefer_host) the instance was
	// created with. It is available before CmpId is assigned and lets container
	// builders resolve node-local resources such as the shared KV cache server.
	PlacementHostId string `width:"128" charset:"ascii" nullable:"true" list:"user"`

	// Devices/HostPaths override the corresponding sku fields when set; sku values are used when nil/empty.
	HostPaths *api.HostPaths `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user" create:"optional"`
	Devices   *api.Devices   `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user" create:"optional"`
}

// GetEffectiveDevices returns the devices to apply: llm's override takes priority over sku when non-empty.
// Drivers should call this when materializing container device specs so that SLLM overrides on the
// instance are honored (not just on server-level IsolatedDevices allocation).
// PD routers are always CPU-only, even when Devices was lost to omitempty and
// would otherwise fall back to the SKU GPU list.
func GetEffectiveDevices(llm *SLLM, sku *SLLMSku) *api.Devices {
	if llm != nil && llm.IsPDRouter() {
		empty := api.Devices{}
		return &empty
	}
	var llmBase *SLLMBase
	var skuBase *SLLMSkuBase
	if llm != nil {
		llmBase = &llm.SLLMBase
	}
	if sku != nil {
		skuBase = &sku.SLLMSkuBase
	}
	return getEffectiveDevices(llmBase, skuBase)
}

func getEffectiveDevices(llmBase *SLLMBase, skuBase *SLLMSkuBase) *api.Devices {
	if llmBase != nil && llmBase.Devices != nil && !llmBase.Devices.IsZero() {
		return llmBase.Devices
	}
	// Explicit empty Devices on the instance means "no GPU" (e.g. PD router);
	// do not fall back to the SKU's accelerator claim.
	if llmBase != nil && llmBase.Devices != nil && llmBase.Devices.IsZero() {
		return llmBase.Devices
	}
	if skuBase != nil {
		return skuBase.Devices
	}
	return nil
}

func devicesCount(devs *api.Devices) int {
	if devs == nil {
		return 0
	}
	return len(*devs)
}

// devicesSpecEqual reports whether two device lists match for sync purposes
// (count + model/sharing_mode/memory_mb/dev_type).
func devicesSpecEqual(a, b *api.Devices) bool {
	if devicesCount(a) != devicesCount(b) {
		return false
	}
	if devicesCount(a) == 0 {
		return true
	}
	for i := range *a {
		da, db := (*a)[i], (*b)[i]
		if da.Model != db.Model || da.SharingMode != db.SharingMode ||
			da.MemoryMb != db.MemoryMb || da.DevType != db.DevType ||
			da.Vendor != db.Vendor {
			return false
		}
	}
	return true
}

// shouldAlignDeploymentDevicesWithSku is true for deployment-owned
// single-node instances whose Devices override may be a stale create-time
// plan snapshot. Distributed members keep their per-rank subset.
func shouldAlignDeploymentDevicesWithSku(llm *SLLM) bool {
	// PD members keep the role's planned device count (and any pinned device
	// ids). Aligning them back to the SKU would give both roles the same
	// cards and would attach GPUs to the CPU-only router.
	return llm != nil && llm.DeploymentId() != "" && !llm.IsDistributedMember() && !llm.IsPDMember()
}

// alignDeploymentLLMDevicesWithSku refreshes llm.Devices from the current SKU
// for deployment-owned non-distributed replicas so SyncIsolatedDevicesWithSku
// can pick up SKU GPU count changes after restart.
func (llm *SLLM) alignDeploymentLLMDevicesWithSku(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) error {
	if !shouldAlignDeploymentDevicesWithSku(llm) || sku == nil {
		return nil
	}
	want := sku.Devices
	if devicesSpecEqual(llm.Devices, want) {
		return nil
	}
	_, err := db.Update(llm, func() error {
		if want == nil || want.IsZero() {
			llm.Devices = nil
		} else {
			cp := make(api.Devices, len(*want))
			copy(cp, *want)
			llm.Devices = &cp
		}
		return nil
	})
	if err != nil {
		return errors.Wrap(err, "align llm.Devices with sku")
	}
	return nil
}

// shouldOverlaySkuDevicesOnPlannedMember is true for deployment members whose
// Devices is a create-time per-rank placement snapshot. Distributed members and
// PD engines keep that snapshot, so a SKU edit would otherwise be invisible on
// restart; alignDeploymentLLMDevicesWithSku deliberately skips them.
func shouldOverlaySkuDevicesOnPlannedMember(llm *SLLM) bool {
	return llm != nil && llm.DeploymentId() != "" &&
		(llm.IsDistributedMember() || llm.IsPDEngine())
}

// deviceMatchesSkuTemplate guards the overlay against a SKU model/type/vendor
// change that would silently retarget planned devices; such changes need a
// deployment replan, not an isolated-device re-attach.
func deviceMatchesSkuTemplate(planned, tmpl api.Device) bool {
	if tmpl.DevType != "" && !strings.EqualFold(planned.DevType, tmpl.DevType) {
		return false
	}
	if tmpl.Model != "" && planned.Model != tmpl.Model {
		return false
	}
	if tmpl.Vendor != "" && planned.Vendor != "" && !strings.EqualFold(planned.Vendor, tmpl.Vendor) {
		return false
	}
	return true
}

// effectiveDevicesForIsolatedDeviceSync returns the desired devices for the
// restart sync. Distributed/PD members keep their planned count and pinned ids,
// but adopt the current SKU template's HAMi memory and sharing mode so a SKU
// edit reaches them on restart. The second return value reports whether the
// overlay was applied.
func (llm *SLLM) effectiveDevicesForIsolatedDeviceSync(sku *SLLMSku) (*api.Devices, bool) {
	devices := GetEffectiveDevices(llm, sku)
	if !shouldOverlaySkuDevicesOnPlannedMember(llm) || sku == nil || devices == nil || devices.IsZero() {
		return devices, false
	}
	tmpl, ok := skuDeviceTemplate(sku)
	if !ok {
		return devices, false
	}
	out := make(api.Devices, len(*devices))
	copy(out, *devices)
	for i := range out {
		if !deviceMatchesSkuTemplate(out[i], tmpl) {
			log.Warningf("llm %s: planned device %s/%s (dist_rank %d pd_role %s) does not match SKU template %s/%s; keeping planned devices, deployment replan required",
				llm.Id, out[i].Model, out[i].DevType, llm.GetDistRank(), llm.GetPDRole(), tmpl.Model, tmpl.DevType)
			return devices, false
		}
	}
	for i := range out {
		out[i].MemoryMb = tmpl.MemoryMb
		if tmpl.SharingMode != "" {
			out[i].SharingMode = tmpl.SharingMode
		}
	}
	return &out, true
}

// SyncDetachIsolatedDevicesIfEmpty detaches all guest isolated devices when
// effective devices (llm override or sku) are empty. Kept for callers that only
// need the empty-SKU path; full sync (including sharing_mode changes) uses
// SyncIsolatedDevicesWithSku.
func (llm *SLLM) SyncDetachIsolatedDevicesIfEmpty(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) error {
	return llm.SyncIsolatedDevicesWithSku(ctx, userCred, sku)
}

type isolatedDeviceBindKey struct {
	Model       string
	SharingMode string
}

// alignHAMIMemoryRequest mirrors region's SIsolatedDevice.hamiMemoryRequest so
// the comparison uses the value that will be stored in DeviceMemorySize.
func alignHAMIMemoryRequest(vendor string, memoryRequest int) int {
	if computeapi.IsMthreadsHami(vendor, computeapi.DEVICE_SHARING_MODE_HAMI) {
		return computeapi.AlignMthreadsSgpuMemoryMiB(memoryRequest)
	}
	return memoryRequest
}

func desiredHAMIMemoryMb(d *computeapi.IsolatedDeviceConfig) int {
	if d.SharingMode != computeapi.DEVICE_SHARING_MODE_HAMI {
		return 0
	}
	return alignHAMIMemoryRequest(d.Vendor, d.MemoryRequest)
}

// isolatedDevicesNeedSync reports whether bound guest devices differ from
// desired SKU configs in count, model, sharing_mode, or, for HAMi, the
// per-device VRAM allocation. Whole-card scheduling floors and SmUtilLimit are
// not compared: only HAMi stores a per-container VRAM limit. memoryUnknown is
// true when a bound HAMi device has no allocation entry (e.g. an older region),
// in which case memory is not compared for that group to avoid churn.
func isolatedDevicesNeedSync(
	desired []*computeapi.IsolatedDeviceConfig,
	bound []computeapi.SIsolatedDevice,
	allocs []computeapi.IsolatedDeviceAllocation,
) (needSync bool, memoryUnknown bool) {
	if len(desired) != len(bound) {
		return true, false
	}
	want := map[isolatedDeviceBindKey]int{}
	wantMem := map[isolatedDeviceBindKey][]int{}
	for _, d := range desired {
		if d == nil {
			continue
		}
		k := isolatedDeviceBindKey{Model: d.Model, SharingMode: d.SharingMode}
		want[k]++
		if d.SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI {
			wantMem[k] = append(wantMem[k], desiredHAMIMemoryMb(d))
		}
	}
	allocById := make(map[string]computeapi.IsolatedDeviceAllocation, len(allocs))
	for i := range allocs {
		allocById[allocs[i].IsolatedDeviceId] = allocs[i]
	}
	got := map[isolatedDeviceBindKey]int{}
	gotMem := map[isolatedDeviceBindKey][]int{}
	unknown := map[isolatedDeviceBindKey]bool{}
	for i := range bound {
		b := &bound[i]
		k := isolatedDeviceBindKey{Model: b.Model, SharingMode: b.SharingMode}
		got[k]++
		if b.SharingMode != computeapi.DEVICE_SHARING_MODE_HAMI {
			continue
		}
		alloc, ok := allocById[b.Id]
		if !ok {
			unknown[k] = true
			memoryUnknown = true
			continue
		}
		gotMem[k] = append(gotMem[k], alloc.DeviceMemorySize)
	}
	if len(want) != len(got) {
		return true, memoryUnknown
	}
	for k, n := range want {
		if got[k] != n {
			return true, memoryUnknown
		}
	}
	for k, wm := range wantMem {
		if unknown[k] {
			continue
		}
		gm := gotMem[k]
		if len(wm) != len(gm) {
			return true, memoryUnknown
		}
		sort.Ints(wm)
		sort.Ints(gm)
		for i := range wm {
			if wm[i] != gm[i] {
				return true, memoryUnknown
			}
		}
	}
	return false, memoryUnknown
}

type isolatedDeviceAttachGroup struct {
	Model         string
	SharingMode   string
	MemoryRequest int
	Count         int
}

func groupIsolatedDeviceAttachConfigs(desired []*computeapi.IsolatedDeviceConfig) []isolatedDeviceAttachGroup {
	type key struct {
		Model         string
		SharingMode   string
		MemoryRequest int
	}
	order := make([]key, 0)
	counts := map[key]int{}
	for _, d := range desired {
		if d == nil {
			continue
		}
		k := key{Model: d.Model, SharingMode: d.SharingMode, MemoryRequest: d.MemoryRequest}
		if _, ok := counts[k]; !ok {
			order = append(order, k)
		}
		counts[k]++
	}
	out := make([]isolatedDeviceAttachGroup, 0, len(order))
	for _, k := range order {
		out = append(out, isolatedDeviceAttachGroup{
			Model:         k.Model,
			SharingMode:   k.SharingMode,
			MemoryRequest: k.MemoryRequest,
			Count:         counts[k],
		})
	}
	return out
}

// SyncIsolatedDevicesWithSku reconciles guest isolated devices with SKU/LLM
// effective devices on restart: detach-all when desired differs from bound,
// then attach by model/sharing_mode/memory_request.
func (llm *SLLM) SyncIsolatedDevicesWithSku(ctx context.Context, userCred mcclient.TokenCredential, sku *SLLMSku) error {
	if err := llm.alignDeploymentLLMDevicesWithSku(ctx, userCred, sku); err != nil {
		return errors.Wrap(err, "alignDeploymentLLMDevicesWithSku")
	}
	devices, _ := llm.effectiveDevicesForIsolatedDeviceSync(sku)
	desired, err := buildIsolatedDeviceConfigs(devices, sku.isolatedDeviceVramPlan())
	if err != nil {
		return errors.Wrap(err, "BuildIsolatedDeviceConfigs")
	}
	server, err := llm.GetServer(ctx)
	if err != nil {
		return errors.Wrap(err, "GetServer")
	}
	needSync, memoryUnknown := isolatedDevicesNeedSync(desired, server.IsolatedDevices, server.IsolatedDeviceAllocations)
	if memoryUnknown {
		log.Warningf("server %s: region did not report HAMi device memory allocations; SKU VRAM changes cannot be verified", llm.CmpId)
	}
	if !needSync {
		return nil
	}
	if len(server.IsolatedDevices) > 0 {
		if err := llm.detachAllIsolatedDevices(ctx, userCred); err != nil {
			return errors.Wrap(err, "detachAllIsolatedDevices")
		}
	}
	if len(desired) == 0 {
		return nil
	}
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	for _, group := range groupIsolatedDeviceAttachConfigs(desired) {
		if err := llm.waitServerReadyForIsolatedDeviceAction(ctx, userCred); err != nil {
			return errors.Wrap(err, "wait ready before attach-isolated-device")
		}
		count := group.Count
		input := &computeapi.ServerAttachIsolatedDeviceInput{
			Model: group.Model,
			ServerAttachIsolatedDeviceBase: computeapi.ServerAttachIsolatedDeviceBase{
				SharingMode: group.SharingMode,
				Count:       &count,
				AutoStart:   false,
			},
		}
		if group.SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI {
			if group.MemoryRequest <= 0 {
				return errors.Wrap(httperrors.ErrInputParameter, "HAMI attach requires memory_request > 0")
			}
			memReq := group.MemoryRequest
			input.MemoryRequest = &memReq
		}
		_, err := compute.Servers.PerformAction(s, llm.CmpId, "attach-isolated-device", jsonutils.Marshal(input))
		if err != nil {
			return errors.Wrapf(err, "attach-isolated-device model=%s sharing_mode=%s count=%d",
				group.Model, group.SharingMode, group.Count)
		}
		// Wait through sync_config (if any) back to ready before next attach / final check.
		if _, err := llm.waitAfterIsolatedDeviceAction(ctx, userCred, nil); err != nil {
			return errors.Wrap(err, "waitAfterIsolatedDeviceAction after attach-isolated-device")
		}
	}
	server, err = llm.waitAfterIsolatedDeviceAction(ctx, userCred, func(srv *computeapi.ServerDetails) bool {
		needSync, _ := isolatedDevicesNeedSync(desired, srv.IsolatedDevices, srv.IsolatedDeviceAllocations)
		return !needSync
	})
	if err != nil {
		return errors.Wrap(err, "waitAfterIsolatedDeviceAction for desired devices")
	}
	if needSync, _ := isolatedDevicesNeedSync(desired, server.IsolatedDevices, server.IsolatedDeviceAllocations); needSync {
		return errors.Wrapf(errors.ErrInvalidStatus,
			"isolated devices mismatch after sync: desired=%s bound=%s",
			formatIsolatedDeviceBindKeys(desired),
			formatBoundIsolatedDeviceBindKeys(server.IsolatedDevices, server.IsolatedDeviceAllocations))
	}
	return nil
}

func formatIsolatedDeviceBindKeys(desired []*computeapi.IsolatedDeviceConfig) string {
	parts := make([]string, 0, len(desired))
	for _, d := range desired {
		if d == nil {
			continue
		}
		if d.SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI {
			parts = append(parts, fmt.Sprintf("%s/%s/%dMiB", d.Model, d.SharingMode, desiredHAMIMemoryMb(d)))
			continue
		}
		parts = append(parts, fmt.Sprintf("%s/%s", d.Model, d.SharingMode))
	}
	return fmt.Sprintf("%v", parts)
}

func formatBoundIsolatedDeviceBindKeys(bound []computeapi.SIsolatedDevice, allocs []computeapi.IsolatedDeviceAllocation) string {
	allocById := make(map[string]computeapi.IsolatedDeviceAllocation, len(allocs))
	for i := range allocs {
		allocById[allocs[i].IsolatedDeviceId] = allocs[i]
	}
	parts := make([]string, 0, len(bound))
	for i := range bound {
		if bound[i].SharingMode == computeapi.DEVICE_SHARING_MODE_HAMI {
			if alloc, ok := allocById[bound[i].Id]; ok {
				parts = append(parts, fmt.Sprintf("%s/%s/%dMiB", bound[i].Model, bound[i].SharingMode, alloc.DeviceMemorySize))
			} else {
				parts = append(parts, fmt.Sprintf("%s/%s/?", bound[i].Model, bound[i].SharingMode))
			}
			continue
		}
		parts = append(parts, fmt.Sprintf("%s/%s", bound[i].Model, bound[i].SharingMode))
	}
	return fmt.Sprintf("%v", parts)
}

func (llm *SLLM) detachAllIsolatedDevices(ctx context.Context, userCred mcclient.TokenCredential) error {
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	params := jsonutils.NewDict()
	params.Set("detach_all", jsonutils.JSONTrue)
	_, err := compute.Servers.PerformAction(s, llm.CmpId, "detach-isolated-device", params)
	if err != nil {
		return errors.Wrap(err, "detach-isolated-device")
	}
	server, err := llm.waitAfterIsolatedDeviceAction(ctx, userCred, func(srv *computeapi.ServerDetails) bool {
		return len(srv.IsolatedDevices) == 0
	})
	if err != nil {
		return errors.Wrap(err, "waitAfterIsolatedDeviceAction after detach-isolated-device")
	}
	if len(server.IsolatedDevices) > 0 {
		return errors.Wrapf(errors.ErrInvalidStatus, "isolated devices still present after detach: %d", len(server.IsolatedDevices))
	}
	return nil
}

const (
	// isolatedDeviceLeaveReadyProbeSecs: KVM sync briefly leaves ready; POD often
	// never does. Keep the probe short so POD restart is not stuck for minutes.
	isolatedDeviceLeaveReadyProbeSecs = 5
	// isolatedDeviceSettleTimeoutSecs: max wait for bound devices to match after
	// status is back to ready.
	isolatedDeviceSettleTimeoutSecs = 60
)

func (llm *SLLM) waitServerReadyForIsolatedDeviceAction(ctx context.Context, userCred mcclient.TokenCredential) error {
	server, err := llm.GetServer(ctx)
	if err != nil {
		return errors.Wrap(err, "GetServer")
	}
	if server.Status == computeapi.VM_READY {
		return nil
	}
	if strings.Contains(server.Status, "fail") {
		return errors.Wrapf(errors.ErrInvalidStatus, "server status %s", server.Status)
	}
	if _, err := llm.WaitServerStatus(ctx, userCred, []string{computeapi.VM_READY}, 1800); err != nil {
		return errors.Wrap(err, "WaitServerStatus ready")
	}
	return nil
}

// waitAfterIsolatedDeviceAction waits for GuestIsolatedDeviceSyncTask to finish.
// It first probes for a leave-ready transition (sync_config) without treating
// "devices already match" as done — DB updates can land before status flips,
// and attaching while still sync_config fails. After back to ready, optionally
// wait until settled().
func (llm *SLLM) waitAfterIsolatedDeviceAction(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	settled func(*computeapi.ServerDetails) bool,
) (*computeapi.ServerDetails, error) {
	// Do not pass settled into the leave-ready probe: empty/desired bindings may
	// appear while status is still about to become sync_config.
	leftReady, server, err := llm.probeServerLeaveReadyStatus(ctx, isolatedDeviceLeaveReadyProbeSecs)
	if err != nil {
		return nil, err
	}
	if leftReady || (server != nil && server.Status != computeapi.VM_READY) {
		server, err = llm.WaitServerStatus(ctx, userCred, []string{computeapi.VM_READY}, 1800)
		if err != nil {
			return nil, errors.Wrap(err, "WaitServerStatus after isolated-device action")
		}
	}
	if settled == nil {
		return server, nil
	}
	if settled(server) {
		return server, nil
	}
	expire := time.Now().Add(time.Second * time.Duration(isolatedDeviceSettleTimeoutSecs))
	for time.Now().Before(expire) {
		server, err = llm.GetServer(ctx)
		if err != nil {
			return nil, errors.Wrap(err, "GetServer")
		}
		if server.Status != computeapi.VM_READY {
			if strings.Contains(server.Status, "fail") {
				return nil, errors.Wrapf(errors.ErrInvalidStatus, "server status %s", server.Status)
			}
			server, err = llm.WaitServerStatus(ctx, userCred, []string{computeapi.VM_READY}, 1800)
			if err != nil {
				return nil, errors.Wrap(err, "WaitServerStatus after late leave-ready")
			}
			continue
		}
		if settled(server) {
			return server, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return server, nil
}

// probeServerLeaveReadyStatus polls until status leaves ready or timeout.
// Returns leftReady=true when status left ready.
func (llm *SLLM) probeServerLeaveReadyStatus(
	ctx context.Context,
	timeoutSecs int,
) (leftReady bool, server *computeapi.ServerDetails, err error) {
	expire := time.Now().Add(time.Second * time.Duration(timeoutSecs))
	for {
		server, err = llm.GetServer(ctx)
		if err != nil {
			return false, nil, errors.Wrap(err, "GetServer")
		}
		if server.Status != computeapi.VM_READY {
			if strings.Contains(server.Status, "fail") {
				return false, nil, errors.Wrapf(errors.ErrInvalidStatus, "server status %s", server.Status)
			}
			return true, server, nil
		}
		if !time.Now().Before(expire) {
			return false, server, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// HasHygonDevices reports whether effective devices include Hygon DCU (exclusive or HAMI).
func HasHygonDevices(llm *SLLM, sku *SLLMSku) bool {
	devs := GetEffectiveDevices(llm, sku)
	if devs == nil {
		return false
	}
	for _, d := range *devs {
		if strings.EqualFold(d.Vendor, computeapi.GPU_VENDOR_HYGON) {
			return true
		}
		switch d.DevType {
		case computeapi.CONTAINER_DEV_HYGON_DCU, computeapi.CONTAINER_DEV_HYGON_DCU_HAMI:
			return true
		}
	}
	return false
}

// HasIluvatarDevices reports whether effective devices include Iluvatar GPU.
func HasIluvatarDevices(llm *SLLM, sku *SLLMSku) bool {
	devs := GetEffectiveDevices(llm, sku)
	if devs == nil {
		return false
	}
	for _, d := range *devs {
		if strings.EqualFold(d.Vendor, computeapi.GPU_VENDOR_ILUVATAR) {
			return true
		}
		if d.DevType == computeapi.CONTAINER_DEV_ILUVATAR_GPU {
			return true
		}
	}
	return false
}

// HasTHeadDevices reports whether effective devices include T-Head PPU.
func HasTHeadDevices(llm *SLLM, sku *SLLMSku) bool {
	devs := GetEffectiveDevices(llm, sku)
	if devs == nil {
		return false
	}
	for _, d := range *devs {
		if strings.EqualFold(d.Vendor, computeapi.GPU_VENDOR_THEAD) {
			return true
		}
		if d.DevType == computeapi.CONTAINER_DEV_THEAD_PPU || d.DevType == computeapi.CONTAINER_DEV_THEAD_PPU_HAMI {
			return true
		}
	}
	return false
}

// HasMthreadsDevices reports whether effective devices include Moore Threads GPU.
func HasMthreadsDevices(llm *SLLM, sku *SLLMSku) bool {
	devs := GetEffectiveDevices(llm, sku)
	if devs == nil {
		return false
	}
	for _, d := range *devs {
		if strings.EqualFold(d.Vendor, computeapi.GPU_VENDOR_MTHREADS) {
			return true
		}
		if d.DevType == computeapi.CONTAINER_DEV_MTHREADS_GPU || d.DevType == computeapi.CONTAINER_DEV_MTHREADS_GPU_HAMI {
			return true
		}
	}
	return false
}

// HasKunlunxinDevices reports whether effective devices include Kunlunxin XPU.
func HasKunlunxinDevices(llm *SLLM, sku *SLLMSku) bool {
	devs := GetEffectiveDevices(llm, sku)
	if devs == nil {
		return false
	}
	for _, d := range *devs {
		if strings.EqualFold(d.Vendor, computeapi.GPU_VENDOR_KUNLUNXIN) {
			return true
		}
		if d.DevType == computeapi.CONTAINER_DEV_KUNLUNXIN_XPU {
			return true
		}
	}
	return false
}

// GetEffectiveHostPaths returns the host_paths to apply with llm's override taking priority over sku.
func GetEffectiveHostPaths(llm *SLLM, sku *SLLMSku) *api.HostPaths {
	var llmBase *SLLMBase
	var skuBase *SLLMSkuBase
	if llm != nil {
		llmBase = &llm.SLLMBase
	}
	if sku != nil {
		skuBase = &sku.SLLMSkuBase
	}
	return getEffectiveHostPaths(llmBase, skuBase)
}

func getEffectiveHostPaths(llmBase *SLLMBase, skuBase *SLLMSkuBase) *api.HostPaths {
	if llmBase != nil && llmBase.HostPaths != nil && !llmBase.HostPaths.IsZero() {
		return llmBase.HostPaths
	}
	if skuBase != nil {
		return skuBase.HostPaths
	}
	return nil
}

func (man *SLLMBaseManager) ValidateCreateData(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, input api.LLMBaseCreateInput) (api.LLMBaseCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = man.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate VirtualResourceCreateInput")
	}

	if len(input.PreferHost) > 0 {
		resolved, err := resolvePreferHost(ctx, userCred, input.PreferHost)
		if err != nil {
			return input, errors.Wrap(err, "resolve prefer_host")
		}
		input.PreferHost = resolved
	}

	// 处理网络配置
	var firstNet *computeapi.NetworkConfig
	if len(input.Nets) > 0 {
		firstNet = input.Nets[0]
		firstNet.Index = 0
		if len(string(firstNet.NetType)) > 0 && !api.IsLLMSkuBaseNetworkType(string(firstNet.NetType)) {
			return input, errors.Wrapf(httperrors.ErrInputParameter, "invalid network type %s", firstNet.NetType)
		}
		if len(firstNet.Network) > 0 {
			s := auth.GetSession(ctx, userCred, "")
			netObj, err := compute.Networks.Get(s, firstNet.Network, nil)
			if err != nil {
				return input, errors.Wrapf(httperrors.ErrInputParameter, "invalid network_id %s", firstNet.Network)
			}
			netId, _ := netObj.GetString("id")
			netType, _ := netObj.GetString("server_type")
			firstNet.Network = netId
			if len(string(firstNet.NetType)) == 0 {
				firstNet.NetType = computeapi.TNetworkType(netType)
			}
		}
	} else {
		return input, errors.Wrap(httperrors.ErrInputParameter, "nets cannot be empty")
	}

	return input, nil
}

func (llmBase *SLLMBase) CustomizeCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) error {
	err := llmBase.SVirtualResourceBase.CustomizeCreate(ctx, userCred, ownerId, query, data)
	if err != nil {
		return errors.Wrap(err, "SVirtualResourceBase.CustomizeCreate")
	}

	var input api.LLMBaseCreateInput
	if err := data.Unmarshal(&input); err != nil {
		return errors.Wrap(err, "unmarshal LLMBaseCreateInput")
	}

	if len(input.Nets) > 0 {
		firstNet := input.Nets[0]
		if len(string(firstNet.NetType)) > 0 {
			llmBase.NetworkType = string(firstNet.NetType)
		}
		if len(firstNet.Network) > 0 {
			llmBase.NetworkId = firstNet.Network
		}
	}
	if host := strings.TrimSpace(input.PreferHost); host != "" {
		llmBase.PlacementHostId = host
	}

	return nil
}

func GetServerIdsByHost(ctx context.Context, userCred mcclient.TokenCredential, hostId string) ([]string, error) {
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	params := computeoptions.ServerListOptions{}
	params.Scope = "maxallowed"
	params.Host = hostId
	params.Field = []string{"id"}
	limit := 1024
	params.Limit = &limit
	offset := 0
	total := -1
	idList := stringutils2.NewSortedStrings(nil)
	for total < 0 || offset < total {
		params.Offset = &offset
		results, err := compute.Servers.List(s, jsonutils.Marshal(params))
		if err != nil {
			return nil, errors.Wrap(err, "Servers.List")
		}
		total = results.Total
		for i := range results.Data {
			idStr, _ := results.Data[i].GetString("id")
			if len(idStr) > 0 {
				idList = idList.Append(idStr)
			}
		}
		offset += len(results.Data)
	}
	return idList, nil
}

func (man *SLLMBaseManager) ListItemFilter(ctx context.Context, q *sqlchemy.SQuery, userCred mcclient.TokenCredential, input api.LLMBaseListInput) (*sqlchemy.SQuery, error) {
	q, err := man.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, input.VirtualResourceListInput)
	if err != nil {
		return q, errors.Wrap(err, "VirtualResourceBaseManager.ListItemFilter")
	}
	q, err = man.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, input.EnabledResourceBaseListInput)
	if err != nil {
		return q, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}

	if len(input.NetworkType) > 0 {
		q = q.Equals("network_type", input.NetworkType)
	}
	if len(input.NetworkId) > 0 {
		s := auth.GetSession(ctx, userCred, "")
		netObj, err := compute.Networks.Get(s, input.NetworkId, nil)
		if err != nil {
			if errors.Cause(err) == sql.ErrNoRows {
				return nil, errors.Wrapf(httperrors.ErrResourceNotFound, "network %s not found", input.NetworkId)
			}
			return nil, errors.Wrap(err, "Networks.Get")
		}
		netId, _ := netObj.GetString("id")
		q = q.Equals("network_id", netId)
	}

	if len(input.Host) > 0 {
		serverIds, err := GetServerIdsByHost(ctx, userCred, input.Host)
		if err != nil {
			return nil, errors.Wrap(err, "GetServerIdsByHost")
		}
		q = q.In("svr_id", serverIds)
	}
	if len(input.Status) > 0 {
		s := auth.GetSession(ctx, userCred, options.Options.Region)
		params := computeoptions.ServerListOptions{}
		params.Scope = "maxallowed"
		params.Status = input.Status
		params.Field = []string{"guest_id"}
		limit := 1024
		params.Limit = &limit
		offset := 0
		total := -1
		idList := stringutils2.NewSortedStrings(nil)
		for total < 0 || offset < total {
			params.Offset = &offset
			results, err := compute.Containers.List(s, jsonutils.Marshal(params))
			if err != nil {
				return nil, errors.Wrap(err, "Containers.List")
			}
			total = results.Total
			for i := range results.Data {
				idStr, _ := results.Data[i].GetString("guest_id")
				if len(idStr) > 0 {
					idList = idList.Append(idStr)
				}
			}
			offset += len(results.Data)
		}
		q = q.In("svr_id", idList)
	}

	if input.NoVolume != nil {
		volumeQ := GetVolumeManager().Query("llm_id").SubQuery()
		q = q.LeftJoin(volumeQ, sqlchemy.Equals(q.Field("id"), volumeQ.Field("llm_id")))
		if *input.NoVolume {
			q = q.Filter(sqlchemy.IsNull(volumeQ.Field("llm_id")))
		} else {
			q = q.Filter(sqlchemy.IsNotNull(volumeQ.Field("llm_id")))
		}
	}
	if len(input.VolumeId) > 0 {
		volumeObj, err := GetVolumeManager().FetchByIdOrName(ctx, userCred, input.VolumeId)
		if err != nil {
			return nil, errors.Wrap(err, "VolumeManager.FetchByIdOrName")
		}
		vq := GetVolumeManager().Query().SubQuery()
		q = q.Join(vq, sqlchemy.Equals(q.Field("id"), vq.Field("llm_id")))
		q = q.Filter(sqlchemy.Equals(vq.Field("id"), volumeObj.GetId()))
	}

	accessQ := GetAccessInfoManager().Query().SubQuery()
	if input.ListenPort > 0 {
		q = q.Join(accessQ, sqlchemy.Equals(q.Field("id"), accessQ.Field("llm_id")))
		q = q.Filter(sqlchemy.Equals(accessQ.Field("listen_port"), input.ListenPort))
	}

	if len(input.PublicIp) > 0 {
		s := auth.GetSession(ctx, userCred, "")
		hostInput := computeapi.HostListInput{
			PublicIp: []string{input.PublicIp},
		}
		hostInput.Field = []string{"id"}
		hosts, err := compute.Hosts.List(s, jsonutils.Marshal(hostInput))
		if err != nil {
			return nil, errors.Wrap(err, "Hosts.List")
		}
		if len(hosts.Data) == 0 {
			return nil, httperrors.NewNotFoundError("Not found host by public_ip %s", input.PublicIp)
		}
		hostIds := []string{}
		for i := range hosts.Data {
			idStr, _ := hosts.Data[i].GetString("id")
			if len(idStr) > 0 {
				hostIds = append(hostIds, idStr)
			}
		}
		if len(hostIds) > 0 {
			serverIds, err := GetServerIdsByHost(ctx, userCred, hostIds[0])
			if err != nil {
				return nil, errors.Wrap(err, "GetServerIdsByHost")
			}
			q = q.In("svr_id", serverIds)
		}
	}

	return q, nil
}

func (llm *SLLMBase) GetServer(ctx context.Context) (*computeapi.ServerDetails, error) {
	return cloudutil.GetServer(ctx, llm.CmpId)
}

func (llm *SLLMBase) GetVolume() (*SVolume, error) {
	volume := &SVolume{}
	err := GetVolumeManager().Query().Equals("llm_id", llm.Id).First(volume)
	if err != nil {
		if errors.Cause(err) == sql.ErrNoRows {
			return nil, errors.Wrap(errors.ErrNotFound, "query volume")
		}
		return nil, errors.Wrap(err, "FetchVolume")
	}
	volume.SetModelManager(GetVolumeManager(), volume)
	return volume, nil
}

func GetDiskVolumeMounts(vols *api.Volumes, containerIndex int, postOverlays []*apis.ContainerVolumeMountDiskPostOverlay) []*apis.ContainerVolumeMount {
	if vols == nil {
		return nil
	}
	mounts := make([]*apis.ContainerVolumeMount, 0)
	for idx, vol := range *vols {
		volRelation := vol.GetVolumeByContainer(containerIndex)
		if volRelation == nil {
			continue
		}
		mounts = append(mounts, &apis.ContainerVolumeMount{
			UniqueName:  fmt.Sprintf("volume-%d-%d-%s", idx, containerIndex, volRelation.MountPath),
			Type:        apis.CONTAINER_VOLUME_MOUNT_TYPE_DISK,
			MountPath:   volRelation.MountPath,
			Propagation: apis.MOUNTPROPAGATION_PROPAGATION_HOST_TO_CONTAINER,
			Disk: &apis.ContainerVolumeMountDisk{
				Index:        &idx,
				SubDirectory: volRelation.SubDirectory,
				Overlay:      volRelation.Overlay,
				PostOverlay:  postOverlays,
			},
			FsUser:  volRelation.FsUser,
			FsGroup: volRelation.FsGroup,
		})
	}

	return mounts
}

func GetHostPathVolumeMounts(hostPaths *api.HostPaths, containerIndex int) []*apis.ContainerVolumeMount {
	if hostPaths == nil {
		return nil
	}
	mounts := make([]*apis.ContainerVolumeMount, 0)
	for idx, hostPath := range *hostPaths {
		hostPathRelation := hostPath.GetHostPathByContainer(containerIndex)
		if hostPathRelation == nil {
			continue
		}
		mounts = append(mounts, &apis.ContainerVolumeMount{
			UniqueName:  fmt.Sprintf("host-path-%d-%d-%s", idx, containerIndex, hostPathRelation.MountPath),
			Type:        apis.CONTAINER_VOLUME_MOUNT_TYPE_HOST_PATH,
			MountPath:   hostPathRelation.MountPath,
			ReadOnly:    hostPathRelation.ReadOnly,
			Propagation: hostPathRelation.Propagation,
			HostPath: &apis.ContainerVolumeMountHostPath{
				Type:             hostPath.Type,
				Path:             hostPath.Path,
				AutoCreate:       hostPath.AutoCreate,
				AutoCreateConfig: hostPath.AutoCreateConfig,
			},
			FsUser:  hostPathRelation.FsUser,
			FsGroup: hostPathRelation.FsGroup,
		})
	}
	return mounts
}

func AppendLLMSkuVolumeMounts(containers []*computeapi.PodContainerCreateInput, llmBase *SLLMBase, skuBase *SLLMSkuBase, postOverlays []*apis.ContainerVolumeMountDiskPostOverlay) {
	if skuBase == nil {
		return
	}
	effectiveHostPaths := getEffectiveHostPaths(llmBase, skuBase)
	for idx := range containers {
		if containers[idx] == nil {
			continue
		}
		containers[idx].VolumeMounts = append(containers[idx].VolumeMounts, GetDiskVolumeMounts(skuBase.Volumes, idx, postOverlays)...)
		containers[idx].VolumeMounts = append(containers[idx].VolumeMounts, GetHostPathVolumeMounts(effectiveHostPaths, idx)...)
	}
}

// AppendLLMSkuEnvs merges SKU envs into the primary container (index 0).
// Same-key SKU values override driver defaults. Empty keys are ignored.
func AppendLLMSkuEnvs(containers []*computeapi.PodContainerCreateInput, skuBase *SLLMSkuBase) {
	if skuBase == nil || skuBase.Envs == nil || skuBase.Envs.IsZero() {
		return
	}
	if len(containers) == 0 || containers[0] == nil {
		return
	}
	containers[0].Envs = mergeContainerEnvs(containers[0].Envs, *skuBase.Envs)
}

// AppendDeploymentBackendEnvs merges deployment-level env overrides into the
// primary container (index 0) after SKU envs so they win on the same key.
func AppendDeploymentBackendEnvs(containers []*computeapi.PodContainerCreateInput, envs *api.Envs) {
	if envs == nil || envs.IsZero() {
		return
	}
	if len(containers) == 0 || containers[0] == nil {
		return
	}
	containers[0].Envs = mergeContainerEnvs(containers[0].Envs, *envs)
}

func mergeContainerEnvs(existing []*apis.ContainerKeyValue, skuEnvs api.Envs) []*apis.ContainerKeyValue {
	indexByKey := make(map[string]int, len(existing))
	out := make([]*apis.ContainerKeyValue, 0, len(existing)+len(skuEnvs))
	for _, e := range existing {
		if e == nil {
			continue
		}
		key := strings.TrimSpace(e.Key)
		if key == "" {
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, e)
	}
	for _, e := range skuEnvs {
		key := strings.TrimSpace(e.Key)
		if key == "" {
			continue
		}
		kv := &apis.ContainerKeyValue{Key: key, Value: e.Value}
		if idx, ok := indexByKey[key]; ok {
			out[idx] = kv
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, kv)
	}
	return out
}

// 取消自动删除
func (llm *SLLMBase) Delete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return nil
}

func (llm *SLLMBase) RealDelete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return llm.SVirtualResourceBase.Delete(ctx, userCred)
}

func (llm *SLLMBase) ServerDelete(ctx context.Context, userCred mcclient.TokenCredential, s *mcclient.ClientSession) error {
	if len(llm.CmpId) == 0 {
		return nil
	}
	server, err := llm.GetServer(ctx)
	if err != nil {
		if errors.Cause(err) == errors.ErrNotFound {
			return nil
		} else {
			return errors.Wrap(err, "GetServer")
		}
	}
	if server.DisableDelete != nil && *server.DisableDelete {
		// update to allow delete
		s2 := auth.GetSession(ctx, userCred, "")
		_, err = compute.Servers.Update(s2, llm.CmpId, jsonutils.Marshal(map[string]interface{}{"disable_delete": false}))
		if err != nil {
			return errors.Wrap(err, "update server to delete")
		}
	}
	_, err = compute.Servers.DeleteWithParam(s, llm.CmpId, jsonutils.Marshal(map[string]interface{}{
		"override_pending_delete": true,
	}), nil)
	if err != nil {
		return errors.Wrap(err, "delete server err:")
	}
	return nil
}

func (llm *SLLMBase) WaitDelete(ctx context.Context, userCred mcclient.TokenCredential, timeoutSecs int) error {
	return cloudutil.WaitDelete[computeapi.ServerDetails](ctx, &compute.Servers, llm.CmpId, timeoutSecs)
}

func (llm *SLLMBase) getImage(imageId string) (*SLLMImage, error) {
	image, err := GetLLMImageManager().FetchById(imageId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch LLMImage")
	}
	return image.(*SLLMImage), nil
}

func (llm *SLLMBase) WaitServerStatus(ctx context.Context, userCred mcclient.TokenCredential, targetStatus []string, timeoutSecs int) (*computeapi.ServerDetails, error) {
	return cloudutil.WaitServerStatus(ctx, llm.CmpId, targetStatus, timeoutSecs)
}
