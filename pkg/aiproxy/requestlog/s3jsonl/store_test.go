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

package s3jsonl

import (
	"bytes"
	"context"
	"io"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
)

type memS3 struct {
	mu        sync.Mutex
	data      map[string][]byte
	listCalls int
}

func newMemS3() *memS3 {
	return &memS3{data: map[string][]byte{}}
}

func (m *memS3) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	body, ok := m.data[key]
	if !ok {
		return nil, errObjectNotFound
	}
	return append([]byte(nil), body...), nil
}

func (m *memS3) Put(_ context.Context, key string, body []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = append([]byte(nil), body...)
	return nil
}

func (m *memS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listCalls++
	prefix := aws.ToString(in.Prefix)
	keys := make([]string, 0)
	for key := range m.data {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	out := &s3.ListObjectsV2Output{}
	for _, key := range keys {
		k := key
		out.Contents = append(out.Contents, types.Object{Key: &k})
	}
	return out, nil
}

func (m *memS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	key := aws.ToString(in.Key)
	body, err := m.Get(context.Background(), key)
	if err != nil {
		return nil, err
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func newTestStore(mem *memS3) *Store {
	opts := Options{
		Enabled:        true,
		UploadEnabled:  true,
		Instance:       "node-1",
		SegmentMinutes: 60,
	}
	s := New(opts)
	s.now = func() time.Time { return time.Date(2026, 8, 13, 12, 0, 0, 0, time.UTC) }
	s.store = mem
	s.client = mem
	return s
}

func TestWriteBatchSameHourAppendsJSONL(t *testing.T) {
	mem := newMemS3()
	s := newTestStore(mem)
	ts := time.Date(2026, 8, 13, 10, 15, 0, 0, time.UTC)
	if err := s.WriteBatch(context.Background(), []requestlog.Record{
		{RequestID: "a", Timestamp: ts},
		{RequestID: "b", Timestamp: ts.Add(time.Minute)},
	}); err != nil {
		t.Fatalf("write batch 1: %v", err)
	}
	if err := s.WriteBatch(context.Background(), []requestlog.Record{
		{RequestID: "c", Timestamp: ts.Add(2 * time.Minute)},
	}); err != nil {
		t.Fatalf("write batch 2: %v", err)
	}
	body, err := mem.Get(context.Background(), s.objectKey(ts))
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines: %s", len(lines), body)
	}
	if !strings.Contains(lines[0], `"request_id":"a"`) ||
		!strings.Contains(lines[1], `"request_id":"b"`) ||
		!strings.Contains(lines[2], `"request_id":"c"`) {
		t.Fatalf("unexpected body: %s", body)
	}
	if !strings.Contains(lines[0], `"schema_version":3`) {
		t.Fatalf("expected normalized schema_version in record: %s", lines[0])
	}
}

func TestWriteBatchSplitsObjectByHour(t *testing.T) {
	mem := newMemS3()
	s := newTestStore(mem)
	h1 := time.Date(2026, 8, 13, 10, 50, 0, 0, time.UTC)
	h2 := time.Date(2026, 8, 13, 11, 5, 0, 0, time.UTC)
	if err := s.WriteBatch(context.Background(), []requestlog.Record{
		{RequestID: "h1", Timestamp: h1},
		{RequestID: "h2", Timestamp: h2},
	}); err != nil {
		t.Fatalf("write batch: %v", err)
	}
	if s.objectKey(h1) == s.objectKey(h2) {
		t.Fatal("expected different hour keys")
	}
	b1, err := mem.Get(context.Background(), s.objectKey(h1))
	if err != nil {
		t.Fatalf("get h1: %v", err)
	}
	b2, err := mem.Get(context.Background(), s.objectKey(h2))
	if err != nil {
		t.Fatalf("get h2: %v", err)
	}
	if bytes.Contains(b1, []byte(`"request_id":"h2"`)) || bytes.Contains(b2, []byte(`"request_id":"h1"`)) {
		t.Fatalf("hours mixed: h1=%s h2=%s", b1, b2)
	}
	if !bytes.Contains(b1, []byte(`"request_id":"h1"`)) || !bytes.Contains(b2, []byte(`"request_id":"h2"`)) {
		t.Fatalf("missing records: h1=%s h2=%s", b1, b2)
	}
}

func TestWriteBatchReloadAfterRestart(t *testing.T) {
	mem := newMemS3()
	ts := time.Date(2026, 8, 13, 10, 20, 0, 0, time.UTC)
	ctx := context.Background()

	s1 := newTestStore(mem)
	if err := s1.WriteBatch(ctx, []requestlog.Record{{RequestID: "old", Timestamp: ts}}); err != nil {
		t.Fatalf("write s1: %v", err)
	}

	// New Store instance simulates a process restart: cache is empty, object
	// must be loaded from S3 before append.
	s2 := newTestStore(mem)
	if err := s2.WriteBatch(ctx, []requestlog.Record{{RequestID: "new", Timestamp: ts.Add(time.Minute)}}); err != nil {
		t.Fatalf("write s2: %v", err)
	}
	body, err := mem.Get(ctx, s2.objectKey(ts))
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if !bytes.Contains(body, []byte(`"request_id":"old"`)) || !bytes.Contains(body, []byte(`"request_id":"new"`)) {
		t.Fatalf("restart lost lines: %s", body)
	}
	if bytes.Count(body, []byte("\n")) != 2 {
		t.Fatalf("expected 2 lines, got %q", body)
	}
}

func TestQueryFiltersPaginationAndProjection(t *testing.T) {
	mem := newMemS3()
	s := newTestStore(mem)
	base := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	records := []requestlog.Record{
		{
			RequestID:      "r1",
			Timestamp:      base.Add(1 * time.Minute),
			RouteId:        "route-1",
			TargetId:       "target-a",
			ModelFinal:     "qwen",
			Provider:       "vllm",
			Success:        true,
			IsTest:         false,
			RequestInput:   "sensitive-input",
			ResponseOutput: "sensitive-output",
			Attempts:       []requestlog.AttemptRecord{{Seq: 1, Stage: "business", Outcome: "success", TargetId: "target-a"}},
		},
		{
			RequestID:  "r2",
			Timestamp:  base.Add(2 * time.Minute),
			RouteId:    "route-1",
			TargetId:   "target-b",
			ModelFinal: "moonshot",
			Provider:   "moonshot",
			Success:    false,
			IsTest:     true,
			Attempts:   []requestlog.AttemptRecord{{Seq: 1, Stage: "business", Outcome: "failure", TargetId: "target-b", ErrorCode: "rate_limit"}},
		},
		{
			RequestID:     "r3",
			Timestamp:     base.Add(3 * time.Minute),
			RouteId:       "route-2",
			TargetId:      "target-b",
			ModelFinal:    "moonshot",
			Provider:      "moonshot",
			Success:       false,
			HasFallback:   true,
			FallbackCount: 1,
			Attempts:      []requestlog.AttemptRecord{{Seq: 1, Stage: "business", Outcome: "failure", TargetId: "target-b", ErrorCode: "rate_limit"}},
		},
	}
	if err := s.WriteBatch(context.Background(), records); err != nil {
		t.Fatalf("write: %v", err)
	}

	// Newest first, limit 2.
	res, err := s.Query(context.Background(), requestlog.Query{
		Start:     base,
		End:       base.Add(time.Hour),
		Limit:     2,
		OrderDesc: true,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if res.Total != 3 || len(res.Records) != 2 || res.Records[0].RequestID != "r3" || res.Records[1].RequestID != "r2" {
		t.Fatalf("unexpected desc page: total=%d records=%+v", res.Total, res.Records)
	}
	if res.Records[0].RequestInput != "" || res.Records[0].ResponseOutput != "" {
		t.Fatalf("list projection should strip payload: %+v", res.Records[0])
	}
	if res.Records[0].Attempts[0].ResponseBody != "" {
		t.Fatalf("expected attempt response_body stripped")
	}

	// Filter by route.
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10, RouteID: "route-1",
	})
	if err != nil {
		t.Fatalf("route query: %v", err)
	}
	if res.Total != 2 || len(res.Records) != 2 {
		t.Fatalf("route filter total=%d len=%d", res.Total, len(res.Records))
	}

	// Filter by attempt target and failure status.
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10,
		AttemptTargetID: "target-b", Status: "failure",
	})
	if err != nil {
		t.Fatalf("attempt query: %v", err)
	}
	if res.Total != 2 {
		t.Fatalf("attempt filter total=%d want 2", res.Total)
	}

	// Filter by is_test and has_fallback.
	isTest := true
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10, IsTest: &isTest,
	})
	if err != nil || res.Total != 1 || res.Records[0].RequestID != "r2" {
		t.Fatalf("is_test filter total=%d records=%+v err=%v", res.Total, res.Records, err)
	}
	hasFallback := true
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10, HasFallback: &hasFallback,
	})
	if err != nil || res.Total != 1 || res.Records[0].RequestID != "r3" {
		t.Fatalf("has_fallback filter total=%d records=%+v err=%v", res.Total, res.Records, err)
	}

	// Detail query includes payload.
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10, RequestID: "r1", IncludePayload: true,
	})
	if err != nil || res.Total != 1 || res.Records[0].RequestInput != "sensitive-input" {
		t.Fatalf("detail query total=%d records=%+v err=%v", res.Total, res.Records, err)
	}

	// Truncated when scan cap is reached with more matches remaining.
	res, err = s.Query(context.Background(), requestlog.Query{
		Start: base, End: base.Add(time.Hour), Limit: 10, MaxScanRecords: 2,
	})
	if err != nil {
		t.Fatalf("truncation query: %v", err)
	}
	if !res.Truncated || res.Total != 2 {
		t.Fatalf("expected truncated total=2, got truncated=%v total=%d", res.Truncated, res.Total)
	}
}

func TestQueryYearRangeListsObjectsOnce(t *testing.T) {
	mem := newMemS3()
	s := newTestStore(mem)
	base := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)
	if err := s.WriteBatch(context.Background(), []requestlog.Record{
		{RequestID: "r1", Timestamp: base.Add(time.Minute), Success: true},
	}); err != nil {
		t.Fatalf("write: %v", err)
	}
	mem.mu.Lock()
	mem.listCalls = 0
	mem.mu.Unlock()

	res, err := s.Query(context.Background(), requestlog.Query{
		Start: base.AddDate(-1, 0, 0),
		End:   base.Add(time.Hour),
		Limit: 10,
	})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if res.Total != 1 || res.Records[0].RequestID != "r1" {
		t.Fatalf("unexpected result: total=%d records=%+v", res.Total, res.Records)
	}
	mem.mu.Lock()
	listCalls := mem.listCalls
	mem.mu.Unlock()
	if listCalls != 1 {
		t.Fatalf("year query list calls = %d, want 1", listCalls)
	}

	// A second query inside the TTL reuses the cached key index.
	if _, err := s.Query(context.Background(), requestlog.Query{
		Start: base.AddDate(-1, 0, 0),
		End:   base.Add(time.Hour),
		Limit: 10,
	}); err != nil {
		t.Fatalf("second query: %v", err)
	}
	mem.mu.Lock()
	listCalls = mem.listCalls
	mem.mu.Unlock()
	if listCalls != 1 {
		t.Fatalf("cached list calls = %d, want 1", listCalls)
	}
}

func TestUploadKeyNamingUnchanged(t *testing.T) {
	ts := time.Date(2026, 12, 23, 15, 30, 0, 0, time.UTC)
	got := UploadKey("logs", ts, "chat-20261223-15.jsonl", "node-1")
	want := "logs/date=2026-12-23/hour=15/chat-20261223-15-node-1.jsonl"
	if got != want {
		t.Fatalf("UploadKey = %q, want %q", got, want)
	}
}
