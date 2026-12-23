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

package chatlog

import (
	"context"
	"sync"
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
)

type facadeStore struct {
	mu      sync.Mutex
	records []requestlog.Record
}

func (s *facadeStore) WriteBatch(_ context.Context, records []requestlog.Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, records...)
	return nil
}

func (s *facadeStore) Query(context.Context, requestlog.Query) (*requestlog.QueryResult, error) {
	return &requestlog.QueryResult{Records: []requestlog.Record{}}, nil
}

func (s *facadeStore) Flush(context.Context) error { return nil }
func (s *facadeStore) Close(context.Context) error { return nil }
func (s *facadeStore) Capabilities() requestlog.Capabilities {
	return requestlog.Capabilities{MaxLimit: 100}
}

func TestFacadeWriteFlushAndObserver(t *testing.T) {
	store := &facadeStore{}
	requestlog.Configure(store, requestlog.Config{Enabled: true, MaxBatchRecords: 10})
	observed := make([]string, 0, 1)
	AfterWrite = func(rec *Record) {
		observed = append(observed, rec.RequestID)
	}
	defer func() { AfterWrite = nil }()

	Write(&Record{
		RequestID: "facade-1",
		Timestamp: time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC),
	})
	if err := Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.records) != 1 || store.records[0].RequestID != "facade-1" {
		t.Fatalf("unexpected records: %+v", store.records)
	}
	if len(observed) != 1 || observed[0] != "facade-1" {
		t.Fatalf("observer not called: %+v", observed)
	}
	if store.records[0].SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema version = %d", store.records[0].SchemaVersion)
	}
}
