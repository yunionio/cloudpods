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

package service

import (
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/appsrv/dispatcher"
	app_common "yunion.io/x/onecloud/pkg/cloudcommon/app"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/logger/models"
	"yunion.io/x/onecloud/pkg/logger/options"
)

func InitHandlers(app *appsrv.Application, isSlave bool) {
	db.InitAllManagers()
	if !isSlave {
		db.AddHistoryDataCleanHandler("", app)
	}

	models.InitActionLog()
	models.InitBaremetalEvent()

	app_common.ExportOptionsHandlerWithPrefix(app, "", &options.Options)

	for _, manager := range []db.IModelManager{
		db.UserCacheManager,
		db.TenantCacheManager,
		db.DistinctFieldManager,
	} {
		db.RegisterModelManager(manager)
	}

	if options.Options.EnableSeparateAdminLog {
		db.RegisterModelManagerWithKeyword(models.AdminActionLog, "admin-action")
	}

	for _, manager := range []db.IModelManager{
		db.Metadata,

		models.ActionLog,
		models.BaremetalEventManager,
	} {
		db.RegisterModelManager(manager)
		handler := db.NewModelHandler(manager)
		dispatcher.AddModelDispatcher("", app, handler, isSlave)
	}
}
