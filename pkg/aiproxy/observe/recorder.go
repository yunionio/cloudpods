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

package observe

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
)

// Sink persists one request record idempotently (by RequestID).
type Sink interface {
	Write(ctx context.Context, rec engine.RequestRecord) error
}

// SinkFunc adapts a function to Sink.
type SinkFunc func(ctx context.Context, rec engine.RequestRecord) error

func (f SinkFunc) Write(ctx context.Context, rec engine.RequestRecord) error {
	return f(ctx, rec)
}

// AsyncRecorder buffers RequestRecords and writes them asynchronously with retries.
type AsyncRecorder struct {
	sink       Sink
	queue      chan engine.RequestRecord
	deadMu     sync.Mutex
	deadLetter []engine.RequestRecord
	stopCh     chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup
	dropped    int64
	maxRetries int
}

// NewAsyncRecorder starts worker goroutines consuming the bounded queue.
func NewAsyncRecorder(sink Sink, queueSize, workers int) *AsyncRecorder {
	if queueSize <= 0 {
		queueSize = 1024
	}
	if workers <= 0 {
		workers = 1
	}
	r := &AsyncRecorder{
		sink:       sink,
		queue:      make(chan engine.RequestRecord, queueSize),
		stopCh:     make(chan struct{}),
		maxRetries: 3,
	}
	for i := 0; i < workers; i++ {
		r.wg.Add(1)
		go r.worker()
	}
	return r
}

// Record enqueues a record; a full queue drops and increments the dropped counter.
func (r *AsyncRecorder) Record(ctx context.Context, rec engine.RequestRecord) error {
	if r == nil || r.sink == nil {
		return nil
	}
	select {
	case r.queue <- rec:
	default:
		atomic.AddInt64(&r.dropped, 1)
		log.Warningf("observe queue full; dropped request record %s", rec.RequestID)
	}
	return nil
}

func (r *AsyncRecorder) worker() {
	defer r.wg.Done()
	for {
		select {
		case <-r.stopCh:
			r.flush()
			return
		case rec := <-r.queue:
			r.writeWithRetry(rec)
		}
	}
}

func (r *AsyncRecorder) writeWithRetry(rec engine.RequestRecord) {
	var err error
	for i := 0; i < r.maxRetries; i++ {
		err = r.sink.Write(context.Background(), rec)
		if err == nil {
			return
		}
		time.Sleep(time.Duration(i+1) * 10 * time.Millisecond)
	}
	r.deadMu.Lock()
	r.deadLetter = append(r.deadLetter, rec)
	r.deadMu.Unlock()
}

func (r *AsyncRecorder) flush() {
	for {
		select {
		case rec := <-r.queue:
			r.writeWithRetry(rec)
		default:
			return
		}
	}
}

// Close drains queued records and stops workers.
func (r *AsyncRecorder) Close() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() { close(r.stopCh) })
	r.wg.Wait()
}

// DeadLetters returns records that exhausted retries.
func (r *AsyncRecorder) DeadLetters() []engine.RequestRecord {
	if r == nil {
		return nil
	}
	r.deadMu.Lock()
	defer r.deadMu.Unlock()
	out := make([]engine.RequestRecord, len(r.deadLetter))
	copy(out, r.deadLetter)
	return out
}

// ReplayDeadLetters retries dead-letter records.
func (r *AsyncRecorder) ReplayDeadLetters() int {
	if r == nil {
		return 0
	}
	r.deadMu.Lock()
	items := r.deadLetter
	r.deadLetter = nil
	r.deadMu.Unlock()
	replayed := 0
	for _, rec := range items {
		if err := r.sink.Write(context.Background(), rec); err == nil {
			replayed++
		} else {
			r.deadMu.Lock()
			r.deadLetter = append(r.deadLetter, rec)
			r.deadMu.Unlock()
		}
	}
	return replayed
}

// Dropped returns the count of dropped records due to queue pressure.
func (r *AsyncRecorder) Dropped() int64 {
	return atomic.LoadInt64(&r.dropped)
}
