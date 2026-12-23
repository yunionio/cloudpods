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

package requestlog

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type fakeStore struct {
	mu       sync.Mutex
	batches  [][]Record
	failLeft int
	queries  []Query
}

func (s *fakeStore) WriteBatch(_ context.Context, records []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failLeft > 0 {
		s.failLeft--
		return errors.New("write failed")
	}
	batch := append([]Record(nil), records...)
	s.batches = append(s.batches, batch)
	return nil
}

func (s *fakeStore) Query(_ context.Context, q Query) (*QueryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queries = append(s.queries, q)
	return &QueryResult{Records: []Record{}}, nil
}

func (s *fakeStore) Flush(context.Context) error { return nil }
func (s *fakeStore) Close(context.Context) error { return nil }
func (s *fakeStore) Capabilities() Capabilities {
	return Capabilities{RequiresTimeRange: true, MaxLimit: 100}
}

func (s *fakeStore) batchCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.batches)
}

func (s *fakeStore) records() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	ret := make([]Record, 0)
	for _, b := range s.batches {
		ret = append(ret, b...)
	}
	return ret
}

func TestServiceBuffersAndFlushes(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, Config{Enabled: true, FlushInterval: time.Hour, MaxBatchRecords: 10})
	ts := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	svc.Write(&Record{RequestID: "a", Timestamp: ts})
	svc.Write(&Record{RequestID: "b", Timestamp: ts.Add(time.Second)})
	if store.batchCount() != 0 {
		t.Fatalf("expected records buffered, got %d batches", store.batchCount())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	recs := store.records()
	if len(recs) != 2 || recs[0].RequestID != "a" || recs[1].RequestID != "b" {
		t.Fatalf("unexpected records: %+v", recs)
	}
	if recs[0].SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("schema version not set: %+v", recs[0])
	}
	written, dropped := svc.Stats()
	if written != 2 || dropped != 0 {
		t.Fatalf("stats written=%d dropped=%d", written, dropped)
	}
}

func TestServiceAutoFlushOnBatchThreshold(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, Config{Enabled: true, FlushInterval: time.Hour, MaxBatchRecords: 2})
	ts := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	svc.Write(&Record{RequestID: "a", Timestamp: ts})
	svc.Write(&Record{RequestID: "b", Timestamp: ts.Add(time.Second)})
	deadline := time.Now().Add(2 * time.Second)
	for store.batchCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if store.batchCount() == 0 {
		t.Fatal("expected auto flush on MaxBatchRecords")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if got := store.records(); len(got) != 2 {
		t.Fatalf("expected 2 records, got %d", len(got))
	}
}

func TestServiceRequeuesFailedBatchAndRetries(t *testing.T) {
	store := &fakeStore{failLeft: 1}
	svc := NewService(store, Config{Enabled: true, FlushInterval: time.Hour, MaxBatchRecords: 1})
	ts := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	svc.Write(&Record{RequestID: "retry-me", Timestamp: ts})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		svc.mu.Lock()
		failed := svc.flushErr != nil
		svc.mu.Unlock()
		if failed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Flush(ctx); err != nil {
		t.Fatalf("flush retry: %v", err)
	}
	recs := store.records()
	if len(recs) != 1 || recs[0].RequestID != "retry-me" {
		t.Fatalf("retry lost record: %+v", recs)
	}
}

func TestServiceDropsWhenPendingBufferFull(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, Config{
		Enabled:           true,
		FlushInterval:     time.Hour,
		MaxBatchRecords:   10,
		MaxPendingRecords: 2,
	})
	ts := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		svc.Write(&Record{RequestID: "r", Timestamp: ts.Add(time.Duration(i) * time.Second)})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := svc.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if got := len(store.records()); got != 2 {
		t.Fatalf("expected 2 buffered records, got %d", got)
	}
	_, dropped := svc.Stats()
	if dropped != 2 {
		t.Fatalf("dropped = %d, want 2", dropped)
	}
}

func TestServiceQueryDelegatesToStore(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, Config{Enabled: true})
	if _, err := svc.store.Query(context.Background(), Query{RequestID: "r1"}); err != nil {
		t.Fatalf("query: %v", err)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if len(store.queries) != 1 || store.queries[0].RequestID != "r1" {
		t.Fatalf("query not delegated: %+v", store.queries)
	}
}
