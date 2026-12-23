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
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
)

type AiHealthEventManager struct {
	modulebase.ResourceManager
}

type AiRequestRecordManager struct {
	modulebase.ResourceManager
}

type AiUsageRollupManager struct {
	modulebase.ResourceManager
}

type AiUsageLedgerManager struct {
	modulebase.ResourceManager
}

var (
	AiHealthEvents   AiHealthEventManager
	AiRequestRecords AiRequestRecordManager
	AiUsageRollups   AiUsageRollupManager
	AiUsageLedgers   AiUsageLedgerManager
)

func init() {
	AiHealthEvents = AiHealthEventManager{
		modules.NewAIProxyManager("ai_health_event", "ai_health_events", []string{}, []string{}),
	}
	AiRequestRecords = AiRequestRecordManager{
		modules.NewAIProxyManager("ai_request_record", "ai_request_records", []string{}, []string{}),
	}
	AiUsageRollups = AiUsageRollupManager{
		modules.NewAIProxyManager("ai_usage_rollup", "ai_usage_rollups", []string{}, []string{}),
	}
	AiUsageLedgers = AiUsageLedgerManager{
		modules.NewAIProxyManager("ai_usage_ledger", "ai_usage_ledgers", []string{}, []string{}),
	}
	modules.Register(&AiHealthEvents)
	modules.Register(&AiRequestRecords)
	modules.Register(&AiUsageRollups)
	modules.Register(&AiUsageLedgers)
}
