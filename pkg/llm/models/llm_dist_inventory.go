package models

import (
	"context"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/scheduler"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
)

// isolatedDeviceCapacityRow is the subset of isolated_device details needed to
// compute free shared/exclusive capacity for placement.
type isolatedDeviceCapacityRow struct {
	Id              string `json:"id"`
	HostId          string `json:"host_id"`
	Host            string `json:"host"`
	Model           string `json:"model"`
	SharingMode     string `json:"sharing_mode"`
	MemorySize      int    `json:"memory_size"`
	VirtualNum      int    `json:"virtual_num"`
	AllocatedCount  int    `json:"allocated_count"`
	MemoryAllocated int    `json:"memory_allocated"`
}

// freeSlotsForIsolatedDevice returns how many SKU-device claims the physical
// (or virtual) card can still accept for the given sharing mode.
//
// Exclusive cards are listed only when unused, so each row is one free GPU.
// UNLIMITED/MPS use VirtualNum - AllocatedCount. HAMI uses remaining VRAM
// divided by the per-claim memory request.
func freeSlotsForIsolatedDevice(row isolatedDeviceCapacityRow, sharingMode string, memoryRequestMb int) int {
	mode := strings.TrimSpace(sharingMode)
	if mode == "" {
		mode = computeapi.DEVICE_SHARING_MODE_EXCLUSIVE
	}
	rowMode := strings.TrimSpace(row.SharingMode)
	if rowMode != "" && !strings.EqualFold(rowMode, mode) {
		return 0
	}

	switch mode {
	case computeapi.DEVICE_SHARING_MODE_HAMI:
		remaining := row.MemorySize - row.MemoryAllocated
		if remaining <= 0 {
			return 0
		}
		if memoryRequestMb <= 0 {
			// No claim size yet: treat any residual VRAM as one free slice so
			// hosts with leftover capacity stay visible in inventory.
			return 1
		}
		return remaining / memoryRequestMb
	case computeapi.DEVICE_SHARING_MODE_UNLIMITED, computeapi.DEVICE_SHARING_MODE_MPS:
		virtualNum := row.VirtualNum
		if virtualNum <= 0 {
			virtualNum = 1
		}
		free := virtualNum - row.AllocatedCount
		if free < 0 {
			return 0
		}
		return free
	default:
		// Exclusive / SR-IOV / MDEV: callers list unused devices only.
		return 1
	}
}

// ListFreeGPUInventoryByModel returns free GPUs of the given model (exclusive /
// unused semantics). Prefer ListFreeGPUInventoryForDevice when the SKU sharing
// mode is known.
func ListFreeGPUInventoryByModel(ctx context.Context, userCred mcclient.TokenCredential, model string) ([]scheduler.HostGPUInventory, error) {
	return ListFreeGPUInventoryForDevice(ctx, userCred, api.Device{
		Model:       model,
		SharingMode: computeapi.DEVICE_SHARING_MODE_EXCLUSIVE,
	})
}

// ListFreeGPUInventoryForDevice returns free GPU capacity for one SKU device
// template, grouped by host.
//
// Virtual sharing modes (HAMI / UNLIMITED / MPS) keep listing devices that
// already have guest joins and count remaining slots/VRAM. Exclusive modes
// still require unused devices.
func ListFreeGPUInventoryForDevice(ctx context.Context, userCred mcclient.TokenCredential, tmpl api.Device) ([]scheduler.HostGPUInventory, error) {
	normalizeLLMSkuDevice(&tmpl)
	model := strings.TrimSpace(tmpl.Model)
	if model == "" {
		return nil, errors.Error("gpu model is empty")
	}
	sharingMode := strings.TrimSpace(tmpl.SharingMode)
	if sharingMode == "" {
		sharingMode = computeapi.DEVICE_SHARING_MODE_EXCLUSIVE
	}
	memoryRequestMb := tmpl.MemoryMb

	s := auth.GetSession(ctx, userCred, "")
	input := computeapi.IsolatedDeviceListInput{
		Model: []string{model},
	}
	// Exclusive GPUs must be completely free. Virtual sharing modes can still
	// have free VRAM/slots while guest joins exist, so skip unused.
	if !utils.IsInStringArray(sharingMode, computeapi.VIRTUAL_SHARING_MODES) {
		unused := true
		input.Unused = &unused
	}
	params := jsonutils.Marshal(input).(*jsonutils.JSONDict)
	params.Set("limit", jsonutils.NewInt(2048))
	params.Set("details", jsonutils.JSONTrue)
	params.Set("scope", jsonutils.NewString("system"))
	// Narrow the list when the compute API accepts sharing_mode filters; the
	// client-side slot counter still rejects mismatches.
	params.Set("sharing_mode", jsonutils.NewArray(jsonutils.NewString(sharingMode)))

	result, err := compute.IsolatedDevices.List(s, params)
	if err != nil {
		return nil, errors.Wrap(err, "list isolated_devices for GPU inventory")
	}

	byHost := make(map[string]*scheduler.HostGPUInventory)
	order := make([]string, 0)
	for i := range result.Data {
		var row isolatedDeviceCapacityRow
		if err := result.Data[i].Unmarshal(&row); err != nil {
			continue
		}
		if row.HostId == "" {
			continue
		}
		// Details may omit allocated_count while still listing guest_ids; use the
		// join count so partially shared cards are not treated as fully free.
		if row.AllocatedCount <= 0 {
			if guests, err := result.Data[i].GetArray("guest_ids"); err == nil && len(guests) > 0 {
				row.AllocatedCount = len(guests)
			}
		}
		free := freeSlotsForIsolatedDevice(row, sharingMode, memoryRequestMb)
		if free <= 0 {
			continue
		}
		inv, ok := byHost[row.HostId]
		if !ok {
			inv = &scheduler.HostGPUInventory{HostId: row.HostId, HostName: row.Host, Online: true}
			byHost[row.HostId] = inv
			order = append(order, row.HostId)
		}
		inv.FreeGPUs += free
		if row.Model != "" {
			inv.GpuModel = row.Model
		}
		if row.MemorySize > 0 && (inv.MinVRAMMb == 0 || row.MemorySize < inv.MinVRAMMb) {
			inv.MinVRAMMb = row.MemorySize
		}
	}
	out := make([]scheduler.HostGPUInventory, 0, len(order))
	for _, id := range order {
		out = append(out, *byHost[id])
	}
	enrichHostInventory(ctx, userCred, out)
	return out, nil
}

// enrichHostInventory fills online state, access IP and a fallback host name
// from the compute host rows. Hosts missing from the lookup keep Online=true so
// a permission/partial-list failure does not hide otherwise valid GPUs.
func enrichHostInventory(ctx context.Context, userCred mcclient.TokenCredential, hosts []scheduler.HostGPUInventory) {
	if len(hosts) == 0 {
		return
	}
	ids := make([]string, 0, len(hosts))
	for i := range hosts {
		ids = append(ids, hosts[i].HostId)
	}
	s := auth.GetSession(ctx, userCred, "")
	params := jsonutils.NewDict()
	params.Set("id", jsonutils.NewStringArray(ids))
	params.Set("limit", jsonutils.NewInt(int64(len(ids)+1)))
	params.Set("details", jsonutils.JSONTrue)
	params.Set("scope", jsonutils.NewString("system"))
	result, err := compute.Hosts.List(s, params)
	if err != nil {
		return
	}
	type hostRow struct {
		Id         string
		Name       string
		AccessIp   string
		HostStatus string
	}
	byId := make(map[string]hostRow, len(result.Data))
	for i := range result.Data {
		row := hostRow{}
		if err := result.Data[i].Unmarshal(&row); err != nil {
			continue
		}
		byId[row.Id] = row
	}
	for i := range hosts {
		row, ok := byId[hosts[i].HostId]
		if !ok {
			log.Warningf("enrichHostInventory: host %s not found in hosts list; keeping optimistic online state", hosts[i].HostId)
			continue
		}
		if row.Name != "" {
			hosts[i].HostName = row.Name
		}
		hosts[i].HostIp = row.AccessIp
		if row.HostStatus == computeapi.HOST_OFFLINE {
			hosts[i].Online = false
		}
	}
}

func skuDeviceTemplate(sku *SLLMSku) (api.Device, bool) {
	if sku == nil || sku.Devices == nil || len(*sku.Devices) == 0 {
		return api.Device{}, false
	}
	tmpl := (*sku.Devices)[0]
	normalizeLLMSkuDevice(&tmpl)
	return tmpl, true
}

func skuForceSingleGPUPerNode(sku *SLLMSku) bool {
	if sku == nil || sku.Devices == nil {
		return false
	}
	for i := range *sku.Devices {
		dev := (*sku.Devices)[i]
		normalizeLLMSkuDevice(&dev)
		if computeapi.IsMthreadsHami(dev.Vendor, dev.SharingMode) {
			return true
		}
	}
	return false
}

// PlanDeploymentReplica builds a single- or multi-host placement for one logical replica.
func PlanDeploymentReplica(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	deploy *SLLMDeployment,
	sku *SLLMSku,
) (*scheduler.ReplicaPlan, error) {
	return PlanDeploymentReplicaWithReserved(ctx, userCred, deploy, sku, nil)
}

// PlanDeploymentReplicaWithReserved is PlanDeploymentReplica minus GPUs already
// promised to earlier replicas in the same reconcile pass. Without the
// reservation, concurrent scale-up plans can pick the same free GPUs again
// because the pods do not exist yet.
func PlanDeploymentReplicaWithReserved(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	deploy *SLLMDeployment,
	sku *SLLMSku,
	reserved map[string]int,
) (*scheduler.ReplicaPlan, error) {
	if sku == nil || sku.Devices == nil || len(*sku.Devices) == 0 {
		return nil, errors.Error("sku has no GPU devices")
	}
	tmpl, ok := skuDeviceTemplate(sku)
	if !ok || strings.TrimSpace(tmpl.Model) == "" {
		return nil, errors.Error("sku GPU model is empty")
	}
	hosts, err := ListFreeGPUInventoryForDevice(ctx, userCred, tmpl)
	if err != nil {
		return nil, err
	}
	for i := range hosts {
		if n, ok := reserved[hosts[i].HostId]; ok {
			hosts[i].FreeGPUs -= n
			if hosts[i].FreeGPUs < 0 {
				hosts[i].FreeGPUs = 0
			}
		}
	}
	distributed := deploy != nil && deploy.DistributedInference != nil && *deploy.DistributedInference
	placement := ""
	preferHosts := []string(nil)
	nnodes := 0
	if deploy != nil {
		placement = deploy.PlacementStrategy
		preferHosts = GetDeploymentPreferHosts(deploy, sku)
		// A stale nnodes on a deployment with distributed inference disabled
		// must not force a multi-host layout.
		if distributed {
			nnodes = deploy.Nnodes
		}
	}
	return scheduler.PlanReplica(scheduler.PlanOptions{
		TotalGPUs:             len(*sku.Devices),
		DeviceTemplate:        tmpl,
		PreferHosts:           preferHosts,
		PlacementStrategy:     placement,
		DistributedInference:  distributed,
		ForceSingleGPUPerNode: skuForceSingleGPUPerNode(sku),
		ForceNNodes:           nnodes,
		Backend:               sku.LLMType,
		BackendParameters:     sku.BackendParameters,
		PipelineParallelSize:  deploymentPipelineParallelSize(deploy),
		ParallelMode:          deploymentParallelMode(deploy),
		Hosts:                 hosts,
	})
}

// deploymentPipelineParallelSize returns the deployment-level pipeline pin
// (0 = unset). Nil-safe for callers that plan without a deployment row.
func deploymentPipelineParallelSize(deploy *SLLMDeployment) int {
	if deploy == nil {
		return 0
	}
	return deploy.PipelineParallelSize
}

// deploymentParallelMode returns the deployment-level parallel mode (default
// "pp"). Nil-safe for callers that plan without a deployment row.
func deploymentParallelMode(deploy *SLLMDeployment) string {
	if deploy == nil {
		return api.LLM_DEPLOYMENT_PARALLEL_MODE_PP
	}
	return api.NormalizeLLMDeploymentParallelMode(deploy.ParallelMode)
}

// ReservePlanGPUs records the GPUs promised to one replica plan.
func ReservePlanGPUs(reserved map[string]int, plan *scheduler.ReplicaPlan) {
	if plan == nil {
		return
	}
	for _, m := range plan.Members {
		reserved[m.HostId] += len(m.Devices)
	}
}
