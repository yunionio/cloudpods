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
	"time"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

// SAiUsageRollup is the hourly additive aggregation rebuilt from ai_usage_ledger.
type SAiUsageRollup struct {
	db.SModelBase

	Hour       string `width:"32" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ProjectId  string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ApiKeyId   string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	RouteId    string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	TargetId   string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ModelId    string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ProviderId string `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`

	Requests                  int64     `nullable:"false" default:"0" list:"user"`
	Successes                 int64     `nullable:"false" default:"0" list:"user"`
	Failures                  int64     `nullable:"false" default:"0" list:"user"`
	Attempts                  int64     `nullable:"false" default:"0" list:"user"`
	FallbackCount             int64     `nullable:"false" default:"0" list:"user"`
	HealthSkippedCount        int64     `nullable:"false" default:"0" list:"user"`
	DecisionRequests          int64     `nullable:"false" default:"0" list:"user"`
	DecisionFailures          int64     `nullable:"false" default:"0" list:"user"`
	DecisionTimeouts          int64     `nullable:"false" default:"0" list:"user"`
	DecisionPriorityFallbacks int64     `nullable:"false" default:"0" list:"user"`
	DecisionTokens            int64     `nullable:"false" default:"0" list:"user"`
	DecisionCostMicro         int64     `nullable:"false" default:"0" list:"user"`
	UncachedInputTokens       int64     `nullable:"false" default:"0" list:"user"`
	CachedReadTokens          int64     `nullable:"false" default:"0" list:"user"`
	CacheWriteTokens          int64     `nullable:"false" default:"0" list:"user"`
	OutputTokens              int64     `nullable:"false" default:"0" list:"user"`
	ReasoningTokens           int64     `nullable:"false" default:"0" list:"user"`
	CostMicro                 int64     `nullable:"false" default:"0" list:"user"`
	Currency                  string    `width:"8" charset:"ascii" nullable:"true" list:"user"`
	LatencyMsSum              int64     `nullable:"false" default:"0" list:"user"`
	LatencyMsMax              int64     `nullable:"false" default:"0" list:"user"`
	TTFTMsSum                 int64     `nullable:"false" default:"0" list:"user"`
	UpdatedAt                 time.Time `nullable:"true" list:"user"`
}

type SAiUsageRollupManager struct {
	db.SModelBaseManager
}

var AiUsageRollupManager *SAiUsageRollupManager

func init() {
	AiUsageRollupManager = &SAiUsageRollupManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiUsageRollup{},
			"ai_usage_rollups_tbl",
			"ai_usage_rollup",
			"ai_usage_rollups",
		),
	}
	AiUsageRollupManager.SetVirtualObject(AiUsageRollupManager)
}
