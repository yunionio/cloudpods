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
	"time"

	"yunion.io/x/onecloud/pkg/apis"
)

type AiHealthEventListInput struct {
	apis.ModelBaseListInput

	ProjectId    string    `json:"project_id"`
	ProviderId   string    `json:"provider_id"`
	ModelId      string    `json:"model_id"`
	CredentialId string    `json:"credential_id"`
	ScopeType    string    `json:"scope_type"`
	ScopeId      string    `json:"scope_id"`
	EventType    string    `json:"event_type"`
	ReasonClass  string    `json:"reason_class"`
	RequestId    string    `json:"request_id"`
	RouteId      string    `json:"route_id"`
	Since        time.Time `json:"since"`
	Until        time.Time `json:"until"`
}

type AiHealthEventDetails struct {
	Id          string    `json:"id"`
	ProjectId   string    `json:"project_id"`
	ProjectName string    `json:"project_name"`
	ScopeType   string    `json:"scope_type"`
	ScopeId     string    `json:"scope_id"`
	ScopeName   string    `json:"scope_name"`
	EventType   string    `json:"event_type"`
	ReasonClass string    `json:"reason_class"`
	Reason      string    `json:"reason"`
	Until       time.Time `json:"until"`
	RequestId   string    `json:"request_id"`
	DedupeKey   string    `json:"dedupe_key,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type AiUsageRollupListInput struct {
	apis.ModelBaseListInput

	ProjectId  string `json:"project_id"`
	Hour       string `json:"hour"`
	SinceHour  string `json:"since_hour"`
	UntilHour  string `json:"until_hour"`
	ApiKeyId   string `json:"api_key_id"`
	RouteId    string `json:"route_id"`
	TargetId   string `json:"target_id"`
	ModelId    string `json:"model_id"`
	ProviderId string `json:"provider_id"`
}

type AiUsageLedgerListInput struct {
	apis.ModelBaseListInput

	ProjectId  string    `json:"project_id"`
	RequestId  string    `json:"request_id"`
	ApiKeyId   string    `json:"api_key_id"`
	RouteId    string    `json:"route_id"`
	Status     string    `json:"status"`
	IsTest     *bool     `json:"is_test"`
	SinceStart time.Time `json:"since_start"`
	UntilStart time.Time `json:"until_start"`
}

type AiUsageLatencyHistListInput struct {
	apis.ModelBaseListInput

	ProjectId  string `json:"project_id"`
	Hour       string `json:"hour"`
	SinceHour  string `json:"since_hour"`
	UntilHour  string `json:"until_hour"`
	ApiKeyId   string `json:"api_key_id"`
	RouteId    string `json:"route_id"`
	TargetId   string `json:"target_id"`
	ModelId    string `json:"model_id"`
	ProviderId string `json:"provider_id"`
	Bucket     string `json:"bucket"`
}
