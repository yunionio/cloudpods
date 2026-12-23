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

// Package chatlog is a compatibility facade over requestlog and the S3 JSONL
// backend. New code should use requestlog.Store / requestlog.Service directly
// so other backends (ClickHouse/MySQL) can be plugged in.
package chatlog

import (
	"context"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/requestlog"
	"yunion.io/x/onecloud/pkg/aiproxy/requestlog/s3jsonl"
)

const (
	BodyMaxBytes         = requestlog.BodyMaxBytes
	CurrentSchemaVersion = requestlog.CurrentSchemaVersion

	ForwardModeDirect     = requestlog.ForwardModeDirect
	ForwardModeTranslated = requestlog.ForwardModeTranslated
)

type AttemptRecord = requestlog.AttemptRecord
type Record = requestlog.Record
type Options = s3jsonl.Options

func TruncateBody(s string) string {
	return requestlog.TruncateBody(s)
}

func FillUsageFromJSON(rec *Record, data []byte) bool {
	return requestlog.FillUsageFromJSON(rec, data)
}

func FillToolCallsFromJSON(rec *Record, data []byte) bool {
	return requestlog.FillToolCallsFromJSON(rec, data)
}

// ReadOptions is the legacy read option type. Prefer requestlog.Query.
type ReadOptions struct {
	Start     time.Time
	End       time.Time
	Limit     int
	RequestID string
	Instance  string
	Filter    func(Record) bool
}

// ReadResult is the legacy read result type.
type ReadResult struct {
	Logs      []Record `json:"logs"`
	Truncated bool     `json:"truncated"`
}

// Configure sets up the default request log service with the S3 JSONL store.
func Configure(opts Options) {
	store := s3jsonl.New(opts)
	requestlog.Configure(store, requestlog.Config{
		Enabled:       opts.Enabled && opts.UploadEnabled,
		FlushInterval: time.Duration(opts.UploadIntervalSeconds) * time.Second,
	})
}

// AfterWrite optionally receives each written record (best-effort observers).
var AfterWrite func(*Record)

func Write(rec *Record) {
	requestlog.Write(rec)
	if AfterWrite != nil && rec != nil {
		AfterWrite(rec)
	}
}

func Flush() error {
	return requestlog.Flush(context.Background())
}

func StartUploader(ctx context.Context) {
	requestlog.Start(ctx)
}

func Read(ctx context.Context, opts ReadOptions) (*ReadResult, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 1000
	}
	if limit > 10000 {
		limit = 10000
	}
	q := requestlog.Query{
		Start:          opts.Start,
		End:            opts.End,
		Instance:       opts.Instance,
		RequestID:      opts.RequestID,
		Limit:          limit,
		MaxScanRecords: limit,
		IncludePayload: true,
		Filter:         opts.Filter,
	}
	ret, err := requestlog.Read(ctx, q)
	if err != nil {
		return nil, err
	}
	return &ReadResult{Logs: ret.Records, Truncated: ret.Truncated}, nil
}
