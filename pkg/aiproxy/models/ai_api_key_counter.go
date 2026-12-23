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
	"fmt"
	"time"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

const (
	CounterMetricRPM    = "rpm"
	CounterMetricTPM    = "tpm"
	CounterMetricTokens = "tokens"
	CounterMetricCost   = "cost"
)

// SAiApiKeyCounter is one fixed-window counter row for an API key.
type SAiApiKeyCounter struct {
	db.SModelBase

	ApiKeyId    string    `width:"64" charset:"ascii" nullable:"false" primary:"true"`
	Metric      string    `width:"16" charset:"ascii" nullable:"false" primary:"true"`
	WindowStart string    `width:"32" charset:"ascii" nullable:"false" primary:"true"`
	WindowEnd   time.Time `nullable:"false"`
	Value       int64     `nullable:"false" default:"0"`
}

type SAiApiKeyCounterManager struct {
	db.SModelBaseManager
}

var AiApiKeyCounterManager *SAiApiKeyCounterManager

func init() {
	AiApiKeyCounterManager = &SAiApiKeyCounterManager{
		SModelBaseManager: db.NewModelBaseManager(
			SAiApiKeyCounter{},
			"ai_api_key_counters_tbl",
			"ai_api_key_counter",
			"ai_api_key_counters",
		),
	}
	AiApiKeyCounterManager.SetVirtualObject(AiApiKeyCounterManager)
}

type sqlExecer interface {
	Exec(query string, args ...interface{}) (sql.Result, error)
}

// IncrementCounter atomically adds delta to one fixed window row.
func IncrementCounter(ctx context.Context, apiKeyId, metric, windowStart string, windowEnd time.Time, delta int64) error {
	if apiKeyId == "" || metric == "" || windowStart == "" {
		return fmt.Errorf("increment counter: missing key")
	}
	return incrementCounterWithExec(sqlchemy.GetDB(), apiKeyId, metric, windowStart, windowEnd, delta)
}

func incrementCounterWithExec(exec sqlExecer, apiKeyId, metric, windowStart string, windowEnd time.Time, delta int64) error {
	table := AiApiKeyCounterManager.TableSpec().Name()
	updateSQL := fmt.Sprintf("UPDATE %s SET value = value + ? WHERE api_key_id = ? AND metric = ? AND window_start = ?", table)
	res, err := exec.Exec(updateSQL, delta, apiKeyId, metric, windowStart)
	if err != nil {
		return errors.Wrap(err, "update ai_api_key_counter")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	insertSQL := fmt.Sprintf("INSERT INTO %s (api_key_id, metric, window_start, window_end, value) VALUES (?, ?, ?, ?, ?)", table)
	if _, err := exec.Exec(insertSQL, apiKeyId, metric, windowStart, windowEnd, delta); err != nil {
		// Another replica may have inserted the same window concurrently.
		res2, err2 := exec.Exec(updateSQL, delta, apiKeyId, metric, windowStart)
		if err2 == nil {
			if n2, _ := res2.RowsAffected(); n2 > 0 {
				return nil
			}
		}
		return errors.Wrap(err, "insert ai_api_key_counter")
	}
	return nil
}

// GetCounterValue returns the current window value (0 when absent).
func GetCounterValue(ctx context.Context, apiKeyId, metric, windowStart string) (int64, error) {
	row := &SAiApiKeyCounter{}
	q := AiApiKeyCounterManager.Query().Equals("api_key_id", apiKeyId).Equals("metric", metric).Equals("window_start", windowStart)
	err := q.First(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, errors.Wrap(err, "get ai_api_key_counter")
	}
	return row.Value, nil
}
