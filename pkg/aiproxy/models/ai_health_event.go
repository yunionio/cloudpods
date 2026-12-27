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
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

// SAiHealthEvent records credential/strategy health transitions.
type SAiHealthEvent struct {
	db.SModelBase

	Id          string    `width:"64" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ProjectId   string    `width:"64" charset:"ascii" nullable:"false" default:"" list:"user"`
	ScopeType   string    `width:"32" charset:"ascii" nullable:"false" list:"user"`
	ScopeId     string    `width:"64" charset:"ascii" nullable:"false" index:"true" list:"user"`
	EventType   string    `width:"32" charset:"ascii" nullable:"false" list:"user"`
	ReasonClass string    `width:"32" charset:"ascii" nullable:"true" list:"user"`
	Reason      string    `width:"512" charset:"utf8" nullable:"true" list:"user"`
	Until       time.Time `nullable:"true" list:"user"`
	RequestId   string    `width:"64" charset:"ascii" nullable:"true" list:"user"`
	DedupeKey   string    `width:"192" charset:"ascii" nullable:"false" unique:"true" list:"user"`
	CreatedAt   time.Time `nullable:"false" list:"user"`
}

type SAiHealthEventManager struct {
	db.SModelBaseManager
}

var AiHealthEventManager *SAiHealthEventManager

func init() {
	AiHealthEventManager = &SAiHealthEventManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiHealthEvent{},
			"ai_health_events_tbl",
			"ai_health_event",
			"ai_health_events",
		),
	}
	AiHealthEventManager.SetVirtualObject(AiHealthEventManager)
}

// FetchCustomizeColumns enriches health events with project and scope display
// names so the UI does not have to show raw UUIDs.
func (manager *SAiHealthEventManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiHealthEventDetails {
	_ = ctx
	_ = userCred
	_ = query
	_ = fields
	_ = isList
	rows := make([]api.AiHealthEventDetails, len(objs))
	projectIDs := make([]string, 0, len(objs))
	keyIDs := make([]string, 0, len(objs))
	providerIDs := make([]string, 0, len(objs))
	modelIDs := make([]string, 0, len(objs))
	routeIDs := make([]string, 0, len(objs))
	targetIDs := make([]string, 0, len(objs))
	for i := range objs {
		event := objs[i].(*SAiHealthEvent)
		rows[i] = api.AiHealthEventDetails{
			Id:          event.Id,
			ProjectId:   event.ProjectId,
			ScopeType:   event.ScopeType,
			ScopeId:     event.ScopeId,
			EventType:   event.EventType,
			ReasonClass: event.ReasonClass,
			Reason:      event.Reason,
			Until:       event.Until,
			RequestId:   event.RequestId,
			DedupeKey:   event.DedupeKey,
			CreatedAt:   event.CreatedAt,
		}
		if id := strings.TrimSpace(event.ProjectId); id != "" {
			projectIDs = append(projectIDs, id)
		}
		scopeID := strings.TrimSpace(event.ScopeId)
		if scopeID == "" {
			continue
		}
		switch strings.TrimSpace(event.ScopeType) {
		case HealthScopeKey:
			keyIDs = append(keyIDs, scopeID)
		case HealthScopeProvider:
			providerIDs = append(providerIDs, scopeID)
		case HealthScopeModel:
			modelIDs = append(modelIDs, scopeID)
		case HealthScopeRoute, HealthScopeRouteStrategy:
			routeIDs = append(routeIDs, scopeID)
		case HealthScopeRouteTarget:
			targetIDs = append(targetIDs, scopeID)
		}
	}
	projectNames := fetchHealthNameMapIncludingDeleted(db.TenantCacheManager, projectIDs)
	keyNames := fetchHealthNameMapIncludingDeleted(AiKeyManager, keyIDs)
	providerNames := fetchHealthNameMapIncludingDeleted(AiProviderManager, providerIDs)
	modelNames := fetchHealthNameMapIncludingDeleted(AiModelManager, modelIDs)
	routeNames := fetchHealthNameMapIncludingDeleted(AiRoutingManager, routeIDs)
	targetNames := fetchHealthNameMapIncludingDeleted(AiRoutingModelManager, targetIDs)
	for i := range rows {
		if name := strings.TrimSpace(projectNames[rows[i].ProjectId]); name != "" {
			rows[i].ProjectName = name
		}
		scopeID := strings.TrimSpace(rows[i].ScopeId)
		switch strings.TrimSpace(rows[i].ScopeType) {
		case HealthScopeKey:
			rows[i].ScopeName = strings.TrimSpace(keyNames[scopeID])
		case HealthScopeProvider:
			rows[i].ScopeName = strings.TrimSpace(providerNames[scopeID])
		case HealthScopeModel:
			rows[i].ScopeName = strings.TrimSpace(modelNames[scopeID])
		case HealthScopeRoute, HealthScopeRouteStrategy:
			rows[i].ScopeName = strings.TrimSpace(routeNames[scopeID])
		case HealthScopeRouteTarget:
			rows[i].ScopeName = strings.TrimSpace(targetNames[scopeID])
		}
	}
	return rows
}

func fetchHealthNameMapIncludingDeleted(manager db.IStandaloneModelManager, ids []string) map[string]string {
	ret := map[string]string{}
	if manager == nil {
		return ret
	}
	uniq := uniqueNonEmptyStrings(ids)
	if len(uniq) == 0 {
		return ret
	}
	rows, err := manager.RawQuery("id", "name").In("id", uniq).Rows()
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			log.Errorf("health event name query %s: %v", manager.KeywordPlural(), err)
		}
		return ret
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			log.Errorf("health event name scan %s: %v", manager.KeywordPlural(), err)
			return ret
		}
		ret[strings.TrimSpace(id)] = strings.TrimSpace(name)
	}
	if err := rows.Err(); err != nil {
		log.Errorf("health event name rows %s: %v", manager.KeywordPlural(), err)
	}
	return ret
}
