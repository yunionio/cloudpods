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

package modulebase

import (
	"io/ioutil"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/util/printutils"

	"yunion.io/x/onecloud/pkg/mcclient"
)

func GetScopeResources(s *mcclient.ClientSession, serviceType string) (jsonutils.JSONObject, error) {
	man := &BaseManager{serviceType: serviceType}
	resp, err := man.rawRequest(s, "GET", "/scope-resources", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	return jsonutils.Parse(body)
}

// ListScopeResources fetches /scope-resources from a service and flattens the
// map[resource][]count response into a list result for apigateway dispatch
// (e.g. GET /api/v1/compute-scope-resources).
func ListScopeResources(s *mcclient.ClientSession, serviceType, version string) (*printutils.ListResult, error) {
	man := NewBaseManager(serviceType, "", version, nil, nil)
	resp, err := man.rawRequest(s, "GET", "/scope-resources", nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	parsed, err := jsonutils.Parse(body)
	if err != nil {
		return nil, err
	}
	return flattenScopeResources(parsed), nil
}

func flattenScopeResources(body jsonutils.JSONObject) *printutils.ListResult {
	ret := &printutils.ListResult{Data: make([]jsonutils.JSONObject, 0)}
	if body == nil {
		return ret
	}
	dict, ok := body.(*jsonutils.JSONDict)
	if !ok {
		return ret
	}
	objMap, err := dict.GetMap()
	if err != nil {
		return ret
	}
	for _, key := range dict.SortedKeys() {
		val := objMap[key]
		arr, err := val.GetArray()
		if err != nil {
			item := jsonutils.NewDict()
			item.Update(val)
			item.Set("resource", jsonutils.NewString(key))
			ret.Data = append(ret.Data, item)
			continue
		}
		for i := range arr {
			item := jsonutils.NewDict()
			item.Update(arr[i])
			item.Set("resource", jsonutils.NewString(key))
			ret.Data = append(ret.Data, item)
		}
	}
	ret.Total = len(ret.Data)
	return ret
}
