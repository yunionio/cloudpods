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

package webconsole

import (
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules/historydataclean"
)

var HistoryDataClean historydataclean.HistoryDataCleanManager

func init() {
	HistoryDataClean = historydataclean.NewHistoryDataCleanManagers(newHistoryDataCleanManager)
}

// newHistoryDataCleanManager builds a history-data-clean module for the
// webconsole service. webconsole has no shared manager factory, so construct
// the resource manager here with the fixed history-data-clean keyword.
func newHistoryDataCleanManager(keyword, keywordPlural string, columns, adminColumns []string) modulebase.ResourceManager {
	return modulebase.ResourceManager{
		BaseManager:   *modulebase.NewBaseManager("webconsole", "", "", columns, adminColumns),
		Keyword:       keyword,
		KeywordPlural: keywordPlural,
	}
}
