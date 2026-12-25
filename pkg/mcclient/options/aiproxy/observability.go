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

package aiproxy

import (
	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/mcclient/options"
)

type AiHealthEventListOptions struct {
	options.BaseListOptions
	ProjectId   string `help:"filter by project id" json:"project_id"`
	ScopeType   string `help:"scope type (key|route_strategy)" json:"scope_type"`
	ScopeId     string `help:"scope id" json:"scope_id"`
	EventType   string `help:"event type" json:"event_type"`
	ReasonClass string `help:"reason class" json:"reason_class"`
	RequestId   string `help:"trigger request id" json:"request_id"`
}

type AiHealthEventShowOptions struct {
	options.BaseShowOptions
}

type AiRequestRecordListOptions struct {
	options.BaseListOptions
	ProjectId         string `help:"filter by project id" json:"project_id"`
	RequestId         string `help:"filter by server request id" json:"request_id"`
	TraceId           string `help:"filter by trace id" json:"trace_id"`
	UpstreamRequestId string `help:"filter by upstream request id" json:"upstream_request_id"`
	ApiKeyId          string `help:"filter by api key id" json:"api_key_id"`
	RouteId           string `help:"filter by route id" json:"route_id"`
	ModelId           string `help:"filter by model id" json:"model_id"`
	ProviderId        string `help:"filter by provider id" json:"provider_id"`
	Status            string `help:"filter by status" json:"status"`
	ErrorCode         string `help:"filter by error code" json:"error_code"`
	IsTest            *bool  `help:"filter by test requests" json:"is_test"`
	HasFallback       *bool  `help:"filter by fallback requests" json:"has_fallback"`
}

type AiRequestRecordShowOptions struct {
	options.BaseShowOptions
}

type AiUsageRollupListOptions struct {
	options.BaseListOptions
	ProjectId  string `help:"filter by project id" json:"project_id"`
	Hour       string `help:"filter by UTC hour bucket" json:"hour"`
	SinceHour  string `help:"filter hour >= value" json:"since_hour"`
	UntilHour  string `help:"filter hour < value" json:"until_hour"`
	ApiKeyId   string `help:"filter by api key id" json:"api_key_id"`
	RouteId    string `help:"filter by route id" json:"route_id"`
	TargetId   string `help:"filter by target id" json:"target_id"`
	ModelId    string `help:"filter by model id" json:"model_id"`
	ProviderId string `help:"filter by provider id" json:"provider_id"`
}

type AiUsageLedgerListOptions struct {
	options.BaseListOptions
	ProjectId string `help:"filter by project id" json:"project_id"`
	RequestId string `help:"filter by request id" json:"request_id"`
	ApiKeyId  string `help:"filter by api key id" json:"api_key_id"`
	RouteId   string `help:"filter by route id" json:"route_id"`
	Status    string `help:"filter by status" json:"status"`
	IsTest    *bool  `help:"filter by test requests" json:"is_test"`
}

func (o *AiHealthEventListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

func (o *AiRequestRecordListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

func (o *AiUsageRollupListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

func (o *AiUsageLedgerListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}
