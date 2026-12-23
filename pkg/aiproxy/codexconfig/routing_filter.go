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

package codexconfig

import (
	"strings"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/mcclient"
	apmodules "yunion.io/x/onecloud/pkg/mcclient/modules/aiproxy"
)

func filterModelEntriesForRouting(session *mcclient.ClientSession, routingNameOrID string, entries []ModelListEntry) ([]ModelListEntry, error) {
	routingNameOrID = strings.TrimSpace(routingNameOrID)
	if routingNameOrID == "" {
		return entries, nil
	}
	allowed, err := allowedClientModelIDsForRouting(session, routingNameOrID)
	if err != nil {
		return nil, err
	}
	return intersectModelEntries(entries, allowed), nil
}

// allowedClientModelIDsForRouting returns route.model_key, the only client-facing
// model id exposed by a typed route.
func allowedClientModelIDsForRouting(session *mcclient.ClientSession, routingNameOrID string) (map[string]struct{}, error) {
	routingObj, err := apmodules.AiRoutings.Get(session, routingNameOrID, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "ai-routing-show %s", routingNameOrID)
	}
	modelKey, _ := routingObj.GetString("model_key")
	modelKey = strings.TrimSpace(modelKey)
	allowed := make(map[string]struct{}, 1)
	if modelKey != "" {
		allowed[modelKey] = struct{}{}
	}
	return allowed, nil
}

func intersectModelEntries(entries []ModelListEntry, allowed map[string]struct{}) []ModelListEntry {
	if len(allowed) == 0 {
		return nil
	}
	out := make([]ModelListEntry, 0, len(entries))
	for _, entry := range entries {
		if _, ok := allowed[entry.ID]; ok {
			out = append(out, entry)
		}
	}
	return out
}
