package models

import (
	"context"
	"sort"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	computeoptions "yunion.io/x/onecloud/pkg/mcclient/options/compute"
)

// GetDetailsResources returns the runtime resources used by one deployment.
// Resources are grouped by kind and linked to instances by id so more kinds
// can be added without changing the endpoint.
func (model *SLLMDeployment) GetDetailsResources(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
) (*api.LLMDeploymentResourcesDetails, error) {
	_ = userCred
	_ = query
	rows := make([]SLLM, 0)
	q := GetLLMManager().Query().Equals("llm_deployment_id", model.Id)
	if err := db.FetchModelObjects(GetLLMManager(), q, &rows); err != nil {
		return nil, errors.Wrap(err, "fetch deployment instances")
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Name != rows[j].Name {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Id < rows[j].Id
	})

	serverIds := make([]string, 0, len(rows))
	seenServerIds := map[string]struct{}{}
	for i := range rows {
		cmpId := rows[i].CmpId
		if cmpId == "" {
			continue
		}
		if _, ok := seenServerIds[cmpId]; ok {
			continue
		}
		seenServerIds[cmpId] = struct{}{}
		serverIds = append(serverIds, cmpId)
	}
	serverMap := fetchDeploymentServerMap(ctx, serverIds)
	deviceIds := make([]string, 0)
	seenDeviceIds := map[string]struct{}{}
	for _, server := range serverMap {
		for _, dev := range server.IsolatedDevices {
			if dev.Id == "" {
				continue
			}
			if _, ok := seenDeviceIds[dev.Id]; ok {
				continue
			}
			seenDeviceIds[dev.Id] = struct{}{}
			deviceIds = append(deviceIds, dev.Id)
		}
	}
	deviceMap := fetchResourceIsolatedDeviceMap(ctx, deviceIds)

	res := &api.LLMDeploymentResourcesDetails{
		DeploymentId: model.Id,
		Resources: api.LLMDeploymentResourceSet{
			Instances:  make([]api.LLMDeploymentResourceInstance, 0, len(rows)),
			Gpus:       make([]api.LLMDeploymentResourceGPU, 0),
			Containers: make([]api.LLMDeploymentResourceContainer, 0),
		},
	}
	for i := range rows {
		llm := &rows[i]
		instance := api.LLMDeploymentResourceInstance{
			Id:       llm.Id,
			Name:     llm.Name,
			Status:   llm.Status,
			DistRole: llm.GetDistRole(),
			DistRank: llm.GetDistRank(),
			PdRole:   llm.GetPDRole(),
			ServerId: llm.CmpId,
		}
		if server, ok := serverMap[llm.CmpId]; ok {
			instance.ServerName = server.Name
			instance.HostId = server.HostId
			instance.HostName = server.Host
			appendDeploymentServerResources(res, instance, server, deviceMap)
		}
		res.Resources.Instances = append(res.Resources.Instances, instance)
	}
	res.Summary = api.LLMDeploymentResourcesSummary{
		InstanceCount:  len(res.Resources.Instances),
		GpuCount:       len(res.Resources.Gpus),
		ContainerCount: len(res.Resources.Containers),
	}
	return res, nil
}

func fetchResourceIsolatedDeviceMap(ctx context.Context, ids []string) map[string]computeapi.SIsolatedDevice {
	out := make(map[string]computeapi.SIsolatedDevice)
	if len(ids) == 0 {
		return out
	}
	s := auth.GetAdminSession(ctx, options.Options.Region)
	params := computeoptions.DeviceListOptions{}
	limit := 1000
	params.Limit = &limit
	details := true
	params.Details = &details
	params.Scope = "maxallowed"
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	for offset := 0; offset < len(unique); offset += limit {
		last := offset + limit
		if last > len(unique) {
			last = len(unique)
		}
		params.Id = unique[offset:last]
		results, err := compute.IsolatedDevices.List(s, jsonutils.Marshal(params))
		if err != nil {
			log.Errorf("fetchResourceIsolatedDeviceMap list devices: %s", err)
			break
		}
		for i := range results.Data {
			dev := computeapi.SIsolatedDevice{}
			if err := results.Data[i].Unmarshal(&dev); err == nil {
				out[dev.Id] = dev
			}
		}
	}
	return out
}

func appendDeploymentServerResources(
	res *api.LLMDeploymentResourcesDetails,
	instance api.LLMDeploymentResourceInstance,
	server computeapi.ServerDetails,
	deviceMap map[string]computeapi.SIsolatedDevice,
) {
	for _, container := range server.Containers {
		if container == nil {
			continue
		}
		res.Resources.Containers = append(res.Resources.Containers, api.LLMDeploymentResourceContainer{
			Id:         container.Id,
			InstanceId: instance.Id,
			ServerId:   instance.ServerId,
			Name:       container.Name,
			Status:     container.Status,
		})
	}
	allocations := make(map[string]int, len(server.IsolatedDeviceAllocations))
	for _, alloc := range server.IsolatedDeviceAllocations {
		allocations[alloc.IsolatedDeviceId] = alloc.DeviceMemorySize
	}
	for _, serverDev := range server.IsolatedDevices {
		dev := serverDev
		if detail, ok := deviceMap[serverDev.Id]; ok {
			dev = detail
		}
		allocated := allocations[dev.Id]
		if allocated <= 0 {
			allocated = dev.MemorySize
		}
		vendorId := dev.VendorDeviceId
		if idx := strings.IndexByte(vendorId, ':'); idx >= 0 {
			vendorId = vendorId[:idx]
		}
		vendor := computeapi.ID_VENDOR_MAP[strings.ToLower(vendorId)]
		if vendor == "" {
			vendor = vendorId
		}
		res.Resources.Gpus = append(res.Resources.Gpus, api.LLMDeploymentResourceGPU{
			IsolatedDeviceId:  dev.Id,
			InstanceId:        instance.Id,
			ServerId:          instance.ServerId,
			HostId:            instance.HostId,
			Name:              dev.Name,
			Model:             dev.Model,
			Vendor:            vendor,
			Index:             dev.Index,
			Addr:              dev.Addr,
			DevicePath:        dev.DevicePath,
			SharingMode:       dev.SharingMode,
			MemorySizeMB:      dev.MemorySize,
			AllocatedMemoryMB: allocated,
		})
	}
}
