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

// SAiRequestInflight is the lease/heartbeat row for an in-flight request.
type SAiRequestInflight struct {
	db.SModelBase

	RequestId     string    `width:"64" charset:"ascii" nullable:"false" primary:"true"`
	OwnerInstance string    `width:"128" charset:"utf8" nullable:"true"`
	LeaseUntil    time.Time `nullable:"false"`
	HeartbeatAt   time.Time `nullable:"false"`
}

type SAiRequestInflightManager struct {
	db.SModelBaseManager
}

var AiRequestInflightManager *SAiRequestInflightManager

func init() {
	AiRequestInflightManager = &SAiRequestInflightManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiRequestInflight{},
			"ai_request_inflights_tbl",
			"ai_request_inflight",
			"ai_request_inflights",
		),
	}
	AiRequestInflightManager.SetVirtualObject(AiRequestInflightManager)
}
