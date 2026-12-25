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
	"fmt"
	"strings"
	"time"

	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

// LatencyBucketBoundsMs are the fixed latency histogram upper bounds in ms.
var LatencyBucketBoundsMs = []int{50, 100, 250, 500, 1000, 2500, 5000, 10000, 30000, 60000}

// LatencyBucketLabel returns the fixed bucket label for latencyMs.
func LatencyBucketLabel(latencyMs int) string {
	for _, bound := range LatencyBucketBoundsMs {
		if latencyMs <= bound {
			return fmt.Sprintf("le_%dms", bound)
		}
	}
	return "gt_60000ms"
}

// SAiUsageLatencyHist stores hourly additive latency histogram buckets.
type SAiUsageLatencyHist struct {
	db.SModelBase

	Hour       string    `width:"32" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	ProjectId  string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	ApiKeyId   string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	RouteId    string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	TargetId   string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	ModelId    string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	ProviderId string    `width:"64" charset:"ascii" nullable:"false" primary:"true" default:"" list:"user"`
	Bucket     string    `width:"32" charset:"ascii" nullable:"false" primary:"true" list:"user"`
	Count      int64     `nullable:"false" default:"0" list:"user"`
	UpdatedAt  time.Time `nullable:"true" list:"user"`
}

type SAiUsageLatencyHistManager struct {
	db.SModelBaseManager
}

var AiUsageLatencyHistManager *SAiUsageLatencyHistManager

func init() {
	AiUsageLatencyHistManager = &SAiUsageLatencyHistManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiUsageLatencyHist{},
			"ai_usage_latency_hists_tbl",
			"ai_usage_latency_hist",
			"ai_usage_latency_hists",
		),
	}
	AiUsageLatencyHistManager.SetVirtualObject(AiUsageLatencyHistManager)
}

func addLatencyHistWithExec(exec sqlExecer, e engine.LedgerEntry, hour string) error {
	table := AiUsageLatencyHistManager.TableSpec().Name()
	bucket := LatencyBucketLabel(e.LatencyMs)
	dims := []string{"hour", "project_id", "api_key_id", "route_id", "target_id", "model_id", "provider_id", "bucket"}
	vals := []interface{}{hour, e.ProjectID, e.APIKeyID, e.RouteID, e.TargetID, e.ModelID, e.ProviderID, bucket}
	where := make([]string, len(dims))
	for i, d := range dims {
		where[i] = d + " = ?"
	}
	updateSQL := fmt.Sprintf("UPDATE %s SET count = count + 1, updated_at = ? WHERE %s", table, strings.Join(where, " AND "))
	args := append([]interface{}{time.Now().UTC()}, vals...)
	res, err := exec.Exec(updateSQL, args...)
	if err != nil {
		return errors.Wrap(err, "update ai_usage_latency_hist")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	insertSQL := fmt.Sprintf("INSERT INTO %s (%s, count, updated_at) VALUES (%s, 1, ?)", table, strings.Join(dims, ","), strings.TrimSuffix(strings.Repeat("?,", len(dims)), ","))
	insArgs := append(vals, time.Now().UTC())
	if _, err := exec.Exec(insertSQL, insArgs...); err != nil {
		res2, err2 := exec.Exec(updateSQL, args...)
		if err2 == nil {
			if n2, _ := res2.RowsAffected(); n2 > 0 {
				return nil
			}
		}
		return errors.Wrap(err, "insert ai_usage_latency_hist")
	}
	return nil
}
