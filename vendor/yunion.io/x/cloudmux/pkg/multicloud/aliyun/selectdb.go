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
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"

	"yunion.io/x/cloudmux/pkg/cloudprovider"
)

// SelectDB实例ID以selectdb-开头,与RDS实例ID(rm-*)区分,用于路由到SelectDB OpenAPI
const SELECTDB_INSTANCE_ID_PREFIX = "selectdb-"

func isSelectDBInstanceId(instanceId string) bool {
	return strings.HasPrefix(instanceId, SELECTDB_INSTANCE_ID_PREFIX)
}

// selectdbCentralEndpointRegions 使用中心接入点的地域,与官方SDK(selectdb-20230522)的EndpointMap保持一致
var selectdbCentralEndpointRegions = []string{
	"ap-southeast-3",
	"ap-southeast-7",
	"ap-northeast-2",
	"cn-heyuan",
	"cn-hangzhou",
}

func selectdbEndpoint(regionId string) string {
	if utils.IsInStringArray(regionId, selectdbCentralEndpointRegions) {
		return "selectdb.aliyuncs.com"
	}
	return fmt.Sprintf("selectdb.%s.aliyuncs.com", regionId)
}

func (region *SRegion) selectdbRequest(apiName string, params map[string]string) (jsonutils.JSONObject, error) {
	client, err := region.getSdkClient()
	if err != nil {
		return nil, err
	}
	if params == nil {
		params = map[string]string{}
	}
	// DescribeDBInstances/DescribeDBInstanceNetInfo 等接口 RegionId 均为必填
	params["RegionId"] = region.RegionId
	params = region.client.SetResourceGropuId(params)
	return jsonRequest(client, selectdbEndpoint(region.RegionId), ALIYUN_SELECTDB_API_VERSION, apiName, params, region.client.debug)
}

// SSelectDBInstance 云数据库SelectDB版 DescribeDBInstances(selectdb/2023-05-22)响应实例项
type SSelectDBInstance struct {
	DBInstanceId       string
	Description        string
	Engine             string
	EngineVersion      string
	EngineMinorVersion string
	InstanceUsedType   string
	RegionId           string
	ZoneId             string
	ChargeType         string
	Category           string
	Status             string
	VpcId              string
	VswitchId          string
	ResourceCpu        int
	ResourceMemory     int
	ScaleMin           int
	ScaleMax           int
	StorageSize        int
	StorageType        string
	ObjectStoreSize    int
	ExpireTime         time.Time
	GmtCreated         time.Time
	ResourceGroupId    string
	DeployScheme       string
	Serverless         bool
	TdeEnabled         bool
	ClusterCount       int
}

// SSelectDBNetInfo DescribeDBInstanceNetInfo(selectdb/2023-05-22)响应网络项
type SSelectDBNetInfo struct {
	NetType          string
	VpcInstanceId    string
	VpcId            string
	VswitchId        string
	UserVisible      bool
	ConnectionString string
	Ip               string
	PortList         []struct {
		Protocol string
		Port     int
	}
	ClusterId string
}

// convertSelectDBInstance 将SelectDB实例转换为复用的SDBInstance(RDS)模型
func convertSelectDBInstance(raw SSelectDBInstance) SDBInstance {
	expireTime := raw.ExpireTime
	// 按量实例官方仍可能返回占位到期时间(如 2126-*),同步侧应清空,避免误判预付费到期
	if strings.EqualFold(raw.ChargeType, string(PostPaidInstanceChargeType)) ||
		strings.EqualFold(raw.ChargeType, string(PostPaidDBInstanceChargeType)) {
		expireTime = time.Time{}
	} else {
		expireTime = convertExpiredAt(raw.ExpireTime)
	}
	return SDBInstance{
		DBInstanceId:          raw.DBInstanceId,
		DBInstanceDescription: raw.Description,
		Engine:                raw.Engine,
		EngineVersion:         raw.EngineVersion,
		RegionId:              raw.RegionId,
		ZoneId:                raw.ZoneId,
		VpcId:                 raw.VpcId,
		VSwitchId:             raw.VswitchId,
		DBInstanceCPU:         raw.ResourceCpu,
		// SelectDB ResourceMemory 单位为 GB(如 selectdb.2xlarge=8核64GB), SDBInstance.GetVmemSizeMB 需要 MB
		DBInstanceMemory:      raw.ResourceMemory * 1024,
		DBInstanceStorage:     raw.StorageSize,
		DBInstanceStorageType: raw.StorageType,
		Category:              raw.Category,
		DBInstanceStatus:      raw.Status,
		PayType:               TChargeType(raw.ChargeType),
		CreateTime:            raw.GmtCreated,
		ExpireTime:            expireTime,
		ResourceGroupId:       raw.ResourceGroupId,
	}
}

func convertSelectDBNetInfos(raws []SSelectDBNetInfo) []SDBInstanceNetwork {
	ret := []SDBInstanceNetwork{}
	for i := range raws {
		netInfo := raws[i]
		ipType := "Private"
		if strings.EqualFold(netInfo.NetType, "PUBLIC") {
			ipType = "Public"
		}
		network := SDBInstanceNetwork{
			ConnectionString:     netInfo.ConnectionString,
			ConnectionStringType: ipType,
			IPAddress:            netInfo.Ip,
			IPType:               ipType,
			VPCId:                netInfo.VpcId,
			VSwitchId:            netInfo.VswitchId,
		}
		network.Port = selectSelectDBPort(netInfo.PortList)
		ret = append(ret, network)
	}
	return ret
}

// selectSelectDBPort 优先取 MySQL 协议端口(常见 9030),避免 PortList 中 HttpPort 排在前面时取错
func selectSelectDBPort(portList []struct {
	Protocol string
	Port     int
}) int {
	if len(portList) == 0 {
		return 0
	}
	for _, p := range portList {
		proto := strings.ToLower(p.Protocol)
		if proto == "mysqlport" || proto == "mysql" {
			return p.Port
		}
	}
	return portList[0].Port
}

// GetSelectDBInstances 查询阿里云SelectDB实例(独立OpenAPI产品selectdb/2023-05-22),复用DBInstance资源模型
func (region *SRegion) GetSelectDBInstances(ids []string) ([]SDBInstance, error) {
	params := map[string]string{}
	if len(ids) > 0 {
		params["DBInstanceIds"] = strings.Join(ids, ",")
	}
	ret := []SDBInstance{}
	pageNumber := 1
	for {
		params["PageSize"] = "100"
		params["PageNumber"] = fmt.Sprintf("%d", pageNumber)
		resp, err := region.selectdbRequest("DescribeDBInstances", params)
		if err != nil {
			return nil, errors.Wrapf(err, "DescribeDBInstances")
		}
		part := struct {
			TotalRecordCount int
			Items            []SSelectDBInstance
		}{}
		err = resp.Unmarshal(&part)
		if err != nil {
			return nil, errors.Wrapf(err, "resp.Unmarshal")
		}
		for i := range part.Items {
			instance := convertSelectDBInstance(part.Items[i])
			instance.region = region
			ret = append(ret, instance)
		}
		if len(ret) >= part.TotalRecordCount || len(part.Items) == 0 {
			break
		}
		pageNumber++
	}
	return ret, nil
}

func (region *SRegion) GetSelectDBInstance(instanceId string) (*SDBInstance, error) {
	instances, err := region.GetSelectDBInstances([]string{instanceId})
	if err != nil {
		return nil, errors.Wrapf(err, "GetSelectDBInstances(%s)", instanceId)
	}
	for i := range instances {
		if instances[i].DBInstanceId == instanceId {
			return &instances[i], nil
		}
	}
	return nil, errors.Wrapf(cloudprovider.ErrNotFound, "%s", instanceId)
}

func (region *SRegion) GetSelectDBInstanceNetInfo(instanceId string) ([]SDBInstanceNetwork, error) {
	params := map[string]string{
		"DBInstanceId": instanceId,
	}
	resp, err := region.selectdbRequest("DescribeDBInstanceNetInfo", params)
	if err != nil {
		return nil, errors.Wrapf(err, "DescribeDBInstanceNetInfo(%s)", instanceId)
	}
	raw := struct {
		DBInstanceNetInfos []SSelectDBNetInfo
	}{}
	err = resp.Unmarshal(&raw)
	if err != nil {
		return nil, errors.Wrapf(err, "resp.Unmarshal")
	}
	return convertSelectDBNetInfos(raw.DBInstanceNetInfos), nil
}

// DeleteSelectDBInstance 删除SelectDB实例(selectdb/2023-05-22 DeleteDBInstance); 官方说明不支持删除包年包月实例
func (region *SRegion) DeleteSelectDBInstance(instanceId string) error {
	params := map[string]string{
		"DBInstanceId": instanceId,
	}
	_, err := region.selectdbRequest("DeleteDBInstance", params)
	if err != nil {
		return errors.Wrapf(err, "DeleteDBInstance(%s)", instanceId)
	}
	return nil
}
