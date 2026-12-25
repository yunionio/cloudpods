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

import "context"

// Store is the persistence/query backend for request logs.
// Implementations include the S3 JSONL store and future ClickHouse/MySQL stores.
type Store interface {
	Writer
	Reader
	Flush(ctx context.Context) error
	Close(ctx context.Context) error
	Capabilities() Capabilities
}

// Writer writes a batch of request log records to a backend.
type Writer interface {
	WriteBatch(ctx context.Context, records []Record) error
}

// Reader queries request log records from a backend.
type Reader interface {
	Query(ctx context.Context, query Query) (*QueryResult, error)
}
