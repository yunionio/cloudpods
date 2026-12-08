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

package aliyun

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	api "yunion.io/x/cloudmux/pkg/apis/compute"
	"yunion.io/x/cloudmux/pkg/cloudprovider"
	"yunion.io/x/cloudmux/pkg/multicloud"
)

type SNlbServerGroup struct {
	multicloud.SLoadbalancerBackendGroupBase
	AliyunTags
	nlb *SNlb

	ServerGroupId           string                 `json:"ServerGroupId"`
	ServerGroupName         string                 `json:"ServerGroupName"`
	ServerGroupType         string                 `json:"ServerGroupType"`
	Protocol                string                 `json:"Protocol"`
	Scheduler               string                 `json:"Scheduler"`
	VpcId                   string                 `json:"VpcId"`
	ServerGroupStatus       string                 `json:"ServerGroupStatus"`
	AddressIPVersion        string                 `json:"AddressIPVersion"`
	AnyPortEnabled          bool                   `json:"AnyPortEnabled"`
	ConnectionDrainEnabled  bool                   `json:"ConnectionDrainEnabled"`
	ConnectionDrainTimeout  int                    `json:"ConnectionDrainTimeout"`
	PreserveClientIpEnabled bool                   `json:"PreserveClientIpEnabled"`
	PersistenceEnabled      bool                   `json:"PersistenceEnabled"`
	PersistenceTimeout      int                    `json:"PersistenceTimeout"`
	HealthCheckConfig       map[string]interface{} `json:"HealthCheckConfig"`
	RelatedLoadBalancerIds  []string               `json:"RelatedLoadBalancerIds"`
	CreateTime              string                 `json:"CreateTime"`
	RegionId                string                 `json:"RegionId"`
	ResourceGroupId         string                 `json:"ResourceGroupId"`
}

type NlbServer struct {
	ServerId    string `json:"ServerId"`
	ServerType  string `json:"ServerType"`
	ServerIp    string `json:"ServerIp"`
	Port        int    `json:"Port"`
	Weight      int    `json:"Weight"`
	Description string `json:"Description"`
	Status      string `json:"Status"`
	ZoneId      string `json:"ZoneId"`
}

func (group *SNlbServerGroup) GetILoadbalancer() cloudprovider.ICloudLoadbalancer {
	return group.nlb
}

func (group *SNlbServerGroup) GetLoadbalancerId() string {
	return group.nlb.GetId()
}

func (group *SNlbServerGroup) GetProtocolType() string {
	return group.Protocol
}

func (group *SNlbServerGroup) GetScheduler() string {
	return group.Scheduler
}

func (group *SNlbServerGroup) GetHealthCheck() (*cloudprovider.SLoadbalancerHealthCheck, error) {
	return nil, nil
}

func (group *SNlbServerGroup) GetStickySession() (*cloudprovider.SLoadbalancerStickySession, error) {
	return nil, nil
}

func (group *SNlbServerGroup) GetName() string {
	return group.ServerGroupName
}

func (group *SNlbServerGroup) GetId() string {
	return group.ServerGroupId
}

func (group *SNlbServerGroup) GetGlobalId() string {
	return group.ServerGroupId
}

func (group *SNlbServerGroup) GetStatus() string {
	switch group.ServerGroupStatus {
	case "Available":
		return api.LB_STATUS_ENABLED
	case "Configuring":
		return api.LB_STATUS_UNKNOWN
	default:
		return api.LB_STATUS_UNKNOWN
	}
}

func (group *SNlbServerGroup) IsDefault() bool {
	return false
}

func (group *SNlbServerGroup) GetType() string {
	return api.LB_BACKENDGROUP_TYPE_NORMAL
}

func (group *SNlbServerGroup) IsEmulated() bool {
	return false
}

func (group *SNlbServerGroup) GetILoadbalancerBackends() ([]cloudprovider.ICloudLoadbalancerBackend, error) {
	backends := []cloudprovider.ICloudLoadbalancerBackend{}
	servers, err := group.nlb.region.ListNlbServerGroupServers(group.ServerGroupId)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(servers); i++ {
		server := &SNlbServerGroupServer{
			nlbServerGroup: group,
			NlbServer:      servers[i],
		}
		backends = append(backends, server)
	}
	return backends, nil
}

func (group *SNlbServerGroup) GetILoadbalancerBackendById(backendId string) (cloudprovider.ICloudLoadbalancerBackend, error) {
	backends, err := group.GetILoadbalancerBackends()
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(backends); i++ {
		if backends[i].GetGlobalId() == backendId {
			return backends[i], nil
		}
	}
	return nil, cloudprovider.ErrNotFound
}

func (group *SNlbServerGroup) Sync(ctx context.Context, group2 *cloudprovider.SLoadbalancerBackendGroup) error {
	return nil
}

func (group *SNlbServerGroup) Delete(ctx context.Context) error {
	return group.nlb.region.DeleteNlbServerGroup(group.ServerGroupId)
}

func (group *SNlbServerGroup) AddBackendServer(opts *cloudprovider.SLoadbalancerBackend) (cloudprovider.ICloudLoadbalancerBackend, error) {
	server := group.resolveNlbServer(opts)
	err := group.nlb.region.AddServersToNlbServerGroup(group.ServerGroupId, []NlbServer{server})
	if err != nil {
		return nil, err
	}

	servers, err := group.nlb.region.ListNlbServerGroupServers(group.ServerGroupId)
	if err == nil {
		for i := range servers {
			if servers[i].ServerId == server.ServerId && servers[i].Port == server.Port {
				return &SNlbServerGroupServer{
					nlbServerGroup: group,
					NlbServer:      servers[i],
				}, nil
			}
		}
	}

	return &SNlbServerGroupServer{
		nlbServerGroup: group,
		NlbServer:      server,
	}, nil
}

func (group *SNlbServerGroup) RemoveBackendServer(opts *cloudprovider.SLoadbalancerBackend) error {
	return group.nlb.region.RemoveServersFromNlbServerGroup(group.ServerGroupId, []NlbServer{group.resolveNlbServer(opts)})
}

func (group *SNlbServerGroup) resolveNlbServer(opts *cloudprovider.SLoadbalancerBackend) NlbServer {
	serverId, serverIp, port := parseNlbBackendIdentity(opts)
	serverType := resolveNlbServerType(opts, group.ServerGroupType, serverId)
	if serverType == "Ip" {
		if len(serverIp) == 0 {
			serverIp = serverId
		}
		if len(serverId) == 0 {
			serverId = serverIp
		}
	}
	return NlbServer{
		ServerId:   serverId,
		ServerType: serverType,
		ServerIp:   serverIp,
		Port:       port,
		Weight:     opts.Weight,
	}
}

func resolveNlbServerType(opts *cloudprovider.SLoadbalancerBackend, groupType, serverId string) string {
	if strings.EqualFold(groupType, "Ip") {
		return "Ip"
	}
	switch opts.BackendType {
	case api.LB_BACKEND_IP, api.LB_BACKEND_ADDRESS:
		return "Ip"
	}
	switch {
	case strings.HasPrefix(serverId, "eni-"):
		return "Eni"
	case strings.HasPrefix(serverId, "eci-"):
		return "Eci"
	case net.ParseIP(serverId) != nil:
		return "Ip"
	default:
		return "Ecs"
	}
}

// parseNlbBackendIdentity extracts ServerId/ServerIp/Port from create/delete opts.
// ExternalId may be a raw cloud id or the sync GlobalId: groupId/serverId/serverIp/port.
func parseNlbBackendIdentity(opts *cloudprovider.SLoadbalancerBackend) (serverId, serverIp string, port int) {
	port = opts.Port
	serverIp = opts.Address
	serverId = opts.ExternalId

	parts := strings.Split(opts.ExternalId, "/")
	if len(parts) >= 4 && strings.HasPrefix(parts[0], "sgp-") {
		serverId = parts[1]
		if len(serverIp) == 0 {
			serverIp = parts[2]
		}
		if port == 0 {
			if p, err := strconv.Atoi(parts[3]); err == nil {
				port = p
			}
		}
	}

	if len(serverId) == 0 && len(serverIp) > 0 {
		serverId = serverIp
	}
	return
}

func (group *SNlbServerGroup) GetProjectId() string {
	return group.ResourceGroupId
}

// region methods
func (region *SRegion) GetNlbServerGroups() ([]SNlbServerGroup, error) {
	params := map[string]string{
		"RegionId":   region.RegionId,
		"MaxResults": "100",
	}

	groups := []SNlbServerGroup{}

	for {
		body, err := region.nlbRequest("ListServerGroups", params)
		if err != nil {
			return nil, err
		}

		part := struct {
			TotalCount   int               `json:"TotalCount"`
			NextToken    string            `json:"NextToken"`
			ServerGroups []SNlbServerGroup `json:"ServerGroups"`
		}{}
		err = body.Unmarshal(&part)
		if err != nil {
			return nil, err
		}

		groups = append(groups, part.ServerGroups...)
		if len(part.ServerGroups) == 0 || len(part.NextToken) == 0 {
			break
		}
		params["NextToken"] = part.NextToken
	}

	return groups, nil
}

func (region *SRegion) ListNlbServerGroupServers(serverGroupId string) ([]NlbServer, error) {
	params := map[string]string{
		"RegionId":      region.RegionId,
		"ServerGroupId": serverGroupId,
		"MaxResults":    "100",
	}

	ret := []NlbServer{}
	for {
		body, err := region.nlbRequest("ListServerGroupServers", params)
		if err != nil {
			return nil, err
		}
		part := struct {
			TotalCount int         `json:"TotalCount"`
			NextToken  string      `json:"NextToken"`
			Servers    []NlbServer `json:"Servers"`
		}{}
		err = body.Unmarshal(&part)
		if err != nil {
			return nil, err
		}
		ret = append(ret, part.Servers...)
		if len(part.Servers) == 0 || len(part.NextToken) == 0 {
			break
		}
		params["NextToken"] = part.NextToken
	}

	return ret, nil
}

func (region *SRegion) GetNlbServerGroup(serverGroupId string) (*SNlbServerGroup, error) {
	groups, err := region.GetNlbServerGroups()
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(groups); i++ {
		if groups[i].ServerGroupId == serverGroupId {
			return &groups[i], nil
		}
	}
	return nil, cloudprovider.ErrNotFound
}

func (region *SRegion) CreateNlbServerGroup(group *cloudprovider.SLoadbalancerBackendGroup, vpcId string) (*SNlbServerGroup, error) {
	serverGroupType := "Instance"
	for i := range group.Backends {
		tmp := resolveNlbServerType(&group.Backends[i], "", group.Backends[i].ExternalId)
		if tmp == "Ip" || group.Backends[i].BackendType == api.LB_BACKEND_IP || group.Backends[i].BackendType == api.LB_BACKEND_ADDRESS {
			serverGroupType = "Ip"
			break
		}
	}
	if len(group.Scheduler) == 0 {
		group.Scheduler = "Wrr"
	}
	if len(group.Protocol) == 0 {
		group.Protocol = "TCP"
	}

	params := map[string]string{
		"RegionId":        region.RegionId,
		"ServerGroupName": group.Name,
		"ServerGroupType": serverGroupType,
		"VpcId":           vpcId,
		"Protocol":        group.Protocol,
		"Scheduler":       group.Scheduler,
	}

	body, err := region.nlbRequest("CreateServerGroup", params)
	if err != nil {
		return nil, err
	}

	serverGroupId, err := body.GetString("ServerGroupId")
	if err != nil {
		return nil, err
	}

	sg, err := region.GetNlbServerGroup(serverGroupId)
	if err != nil {
		return nil, err
	}
	// CreateServerGroup returns before the group is Available; adding servers then fails with ResourceIsConfiguring.
	err = cloudprovider.Wait(2*time.Second, 3*time.Minute, func() (bool, error) {
		latest, gerr := region.GetNlbServerGroup(serverGroupId)
		if gerr != nil || latest == nil {
			return false, nil
		}
		sg = latest
		return strings.EqualFold(latest.ServerGroupStatus, "Available"), nil
	})
	if err != nil {
		return nil, err
	}

	if len(group.Backends) > 0 {
		servers := make([]NlbServer, 0, len(group.Backends))
		for i := range group.Backends {
			servers = append(servers, sg.resolveNlbServer(&group.Backends[i]))
		}
		if err := region.AddServersToNlbServerGroup(serverGroupId, servers); err != nil {
			return nil, err
		}
	}

	return sg, nil
}

func (region *SRegion) DeleteNlbServerGroup(serverGroupId string) error {
	params := map[string]string{
		"RegionId":      region.RegionId,
		"ServerGroupId": serverGroupId,
	}

	_, err := region.nlbRequest("DeleteServerGroup", params)
	return err
}

func nlbServersToFlatParams(params map[string]string, backends []NlbServer, withWeight bool) {
	for i, backend := range backends {
		idx := i + 1
		prefix := fmt.Sprintf("Servers.%d.", idx)
		params[prefix+"ServerId"] = backend.ServerId
		serverType := backend.ServerType
		if len(serverType) == 0 {
			serverType = "Ecs"
		}
		params[prefix+"ServerType"] = serverType
		params[prefix+"Port"] = fmt.Sprintf("%d", backend.Port)
		if withWeight {
			params[prefix+"Weight"] = fmt.Sprintf("%d", backend.Weight)
		}
		if len(backend.ServerIp) > 0 {
			params[prefix+"ServerIp"] = backend.ServerIp
		}
	}
}

func (region *SRegion) AddServersToNlbServerGroup(serverGroupId string, backends []NlbServer) error {
	params := map[string]string{
		"RegionId":      region.RegionId,
		"ServerGroupId": serverGroupId,
	}
	nlbServersToFlatParams(params, backends, true)
	_, err := region.nlbRequest("AddServersToServerGroup", params)
	return err
}

func (region *SRegion) RemoveServersFromNlbServerGroup(serverGroupId string, backends []NlbServer) error {
	params := map[string]string{
		"RegionId":      region.RegionId,
		"ServerGroupId": serverGroupId,
	}
	nlbServersToFlatParams(params, backends, false)
	_, err := region.nlbRequest("RemoveServersFromServerGroup", params)
	return err
}
