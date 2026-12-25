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
	"sync"
	"time"

	"yunion.io/x/log"
)

const (
	defaultFlushInterval   = 10 * time.Second
	defaultMaxBatchRecords = 1000
	defaultMaxBatchBytes   = 4 << 20
	defaultMaxPendingRecs  = 10000
	defaultMaxPendingBytes = 64 << 20
)

// Config controls the in-memory batching writer.
type Config struct {
	Enabled           bool
	FlushInterval     time.Duration
	MaxBatchRecords   int
	MaxBatchBytes     int
	MaxPendingRecords int
	MaxPendingBytes   int
}

func (c Config) normalize() Config {
	if c.FlushInterval <= 0 {
		c.FlushInterval = defaultFlushInterval
	}
	if c.MaxBatchRecords <= 0 {
		c.MaxBatchRecords = defaultMaxBatchRecords
	}
	if c.MaxBatchBytes <= 0 {
		c.MaxBatchBytes = defaultMaxBatchBytes
	}
	if c.MaxPendingRecords <= 0 {
		c.MaxPendingRecords = defaultMaxPendingRecs
	}
	if c.MaxPendingBytes <= 0 {
		c.MaxPendingBytes = defaultMaxPendingBytes
	}
	return c
}

// Service buffers request log records in memory and flushes them to a Store in
// batches. It intentionally does not use local WAL/disk persistence: aiproxy
// is deployed stateless, and tail loss on abrupt termination is accepted.
type Service struct {
	store Store
	cfg   Config
	now   func() time.Time

	mu              sync.Mutex
	buf             []Record
	bufBytes        int
	inflightRecords int
	inflightBytes   int
	flushing        bool
	flushErr        error
	retryAt         time.Time
	started         bool
	dropped         int64
	written         int64

	wg sync.WaitGroup
}

func NewService(store Store, cfg Config) *Service {
	return &Service{
		store: store,
		cfg:   cfg.normalize(),
		now:   time.Now,
	}
}

func (s *Service) Config() Config {
	if s == nil {
		return Config{}
	}
	return s.cfg
}

func (s *Service) Stats() (written, dropped int64) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.written, s.dropped
}

func estimateRecordBytes(rec *Record) int {
	size := 256
	if rec == nil {
		return size
	}
	size += len(rec.RequestInput) + len(rec.ResponseOutput) +
		len(rec.DecisionRequest) + len(rec.DecisionResponse) +
		len(rec.ErrorMessage) + len(rec.ModelRequested) + len(rec.ModelFinal)
	for i := range rec.Attempts {
		size += 128 + len(rec.Attempts[i].ErrorMessage) + len(rec.Attempts[i].ResponseBody)
	}
	return size
}

// Write appends one record to the in-memory buffer.
func (s *Service) Write(rec *Record) {
	if s == nil || rec == nil || !s.cfg.Enabled {
		return
	}
	if rec.Timestamp.IsZero() {
		rec.Timestamp = s.now().UTC()
	}
	rec.Normalize()
	size := estimateRecordBytes(rec)

	s.mu.Lock()
	if s.cfg.MaxPendingRecords > 0 && len(s.buf)+s.inflightRecords >= s.cfg.MaxPendingRecords {
		s.dropped++
		s.mu.Unlock()
		log.Errorf("requestlog buffer full: drop record %s (pending records limit %d)", rec.RequestID, s.cfg.MaxPendingRecords)
		return
	}
	if s.cfg.MaxPendingBytes > 0 && s.bufBytes+s.inflightBytes+size > s.cfg.MaxPendingBytes {
		s.dropped++
		s.mu.Unlock()
		log.Errorf("requestlog buffer full: drop record %s (pending bytes limit %d)", rec.RequestID, s.cfg.MaxPendingBytes)
		return
	}
	s.buf = append(s.buf, *rec)
	s.bufBytes += size
	shouldKick := len(s.buf) >= s.cfg.MaxBatchRecords || (s.cfg.MaxBatchBytes > 0 && s.bufBytes >= s.cfg.MaxBatchBytes)
	s.mu.Unlock()

	if shouldKick {
		s.kickFlush()
	}
}

func (s *Service) kickFlush() {
	s.mu.Lock()
	if s.flushing || len(s.buf) == 0 {
		s.mu.Unlock()
		return
	}
	if !s.retryAt.IsZero() && s.now().Before(s.retryAt) {
		s.mu.Unlock()
		return
	}
	s.flushing = true
	s.wg.Add(1)
	s.mu.Unlock()
	go s.flushLoop()
}

func (s *Service) flushLoop() {
	defer s.wg.Done()
	for {
		s.mu.Lock()
		if len(s.buf) == 0 {
			s.flushing = false
			s.mu.Unlock()
			return
		}
		batch := append([]Record(nil), s.buf...)
		batchBytes := s.bufBytes
		s.buf = nil
		s.bufBytes = 0
		s.inflightRecords += len(batch)
		s.inflightBytes += batchBytes
		s.mu.Unlock()

		var err error
		if s.store == nil {
			err = context.Canceled
		} else {
			err = s.store.WriteBatch(context.Background(), batch)
		}

		s.mu.Lock()
		s.inflightRecords -= len(batch)
		s.inflightBytes -= batchBytes
		if s.inflightRecords < 0 {
			s.inflightRecords = 0
		}
		if s.inflightBytes < 0 {
			s.inflightBytes = 0
		}
		if err != nil {
			requeued := append(append([]Record(nil), batch...), s.buf...)
			if s.cfg.MaxPendingRecords > 0 && len(requeued) > s.cfg.MaxPendingRecords {
				dropped := len(requeued) - s.cfg.MaxPendingRecords
				s.dropped += int64(dropped)
				requeued = requeued[:s.cfg.MaxPendingRecords]
			}
			s.buf = requeued
			s.recomputePendingBytesLocked()
			s.flushErr = err
			s.retryAt = s.now().Add(s.retryDelay())
			s.flushing = false
			s.mu.Unlock()
			log.Errorf("requestlog flush batch (%d records) failed: %v", len(batch), err)
			return
		}
		s.flushErr = nil
		s.retryAt = time.Time{}
		s.written += int64(len(batch))
		s.mu.Unlock()
	}
}

func (s *Service) retryDelay() time.Duration {
	if s.cfg.FlushInterval > 0 && s.cfg.FlushInterval < time.Second {
		return s.cfg.FlushInterval
	}
	return time.Second
}

func (s *Service) recomputePendingBytesLocked() {
	total := 0
	for i := range s.buf {
		total += estimateRecordBytes(&s.buf[i])
	}
	s.bufBytes = total
}

// Flush forces buffered records to be written and waits until all in-flight
// writes finish or ctx expires.
func (s *Service) Flush(ctx context.Context) error {
	if s == nil || !s.cfg.Enabled {
		return nil
	}
	for {
		s.mu.Lock()
		done := len(s.buf) == 0 && !s.flushing && s.inflightRecords == 0
		err := s.flushErr
		if done {
			s.mu.Unlock()
			return err
		}
		s.retryAt = time.Time{}
		s.mu.Unlock()

		s.kickFlush()
		select {
		case <-ctx.Done():
			s.mu.Lock()
			lastErr := s.flushErr
			s.mu.Unlock()
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// Start begins periodic flushing until ctx is cancelled.
func (s *Service) Start(ctx context.Context) {
	if s == nil || !s.cfg.Enabled {
		return
	}
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.cfg.FlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.kickFlush()
			case <-ctx.Done():
				flushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_ = s.Flush(flushCtx)
				cancel()
				return
			}
		}
	}()
}

// Wait waits for background goroutines to stop.
func (s *Service) Wait() {
	if s == nil {
		return
	}
	s.wg.Wait()
}

// Close flushes and waits for background goroutines.
func (s *Service) Close(ctx context.Context) error {
	if s == nil {
		return nil
	}
	err := s.Flush(ctx)
	s.wg.Wait()
	return err
}

var (
	defaultMu      sync.RWMutex
	defaultService *Service
)

// Configure replaces the global request log service.
func Configure(store Store, cfg Config) {
	defaultMu.Lock()
	defaultService = NewService(store, cfg)
	defaultMu.Unlock()
}

// Default returns the active global service.
func Default() *Service {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultService
}

func Write(rec *Record) {
	if svc := Default(); svc != nil {
		svc.Write(rec)
	}
}

func Flush(ctx context.Context) error {
	if svc := Default(); svc != nil {
		return svc.Flush(ctx)
	}
	return nil
}

func Start(ctx context.Context) {
	if svc := Default(); svc != nil {
		svc.Start(ctx)
	}
}

func Read(ctx context.Context, q Query) (*QueryResult, error) {
	svc := Default()
	if svc == nil || svc.store == nil {
		return &QueryResult{Records: []Record{}}, nil
	}
	return svc.store.Query(ctx, q)
}

func StoreCapabilities() Capabilities {
	svc := Default()
	if svc == nil || svc.store == nil {
		return Capabilities{}
	}
	return svc.store.Capabilities()
}
