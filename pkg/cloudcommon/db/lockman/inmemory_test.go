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

package lockman

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/petermattis/goid"

	"yunion.io/x/log"
	"yunion.io/x/pkg/utils"
)

func TestInMemoryLockManager(t *testing.T) {
	lockman := NewInMemoryLockManager()
	shared := newSharedObject()
	cfg := &testLockManagerConfig{
		players: 3,
		cycles:  3,
		lockman: lockman,
		shared:  shared,
	}
	testLockManager(t, cfg)
}

func TestRunManu(t *testing.T) {
	rand.Seed(100)
	lockman := NewInMemoryLockManager()
	var counter atomic.Int64
	var wg sync.WaitGroup
	MAX := 512
	for i := 0; i < MAX; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			now := time.Now()
			ms := now.UnixMilli()
			ctx = context.WithValue(ctx, "time", ms)
			lockman.LockKey(ctx, "test")
			defer lockman.UnlockKey(ctx, "test")
			counter.Add(1)
			time.Sleep(1 + time.Duration(rand.Intn(50))*time.Millisecond)
			t.Logf("counter: %d", counter.Load())
		}()
	}
	// Wait for every goroutine to finish, not just for the counter to
	// reach MAX: the stragglers still hold the lock and keep reading
	// debug_log, which TestRunManu2 writes afterwards.
	wg.Wait()
	t.Logf("complete")
}

type app struct {
	ctx     context.Context
	key     string
	lockman ILockManager
}

func (app *app) run() {
	app.lockman.LockKey(app.ctx, app.key)
	defer app.lockman.UnlockKey(app.ctx, app.key)

	fmt.Printf("run for goid: %d key %s\n", goid.Get(), app.key)
}

type emptyKey struct{}

func TestRunManu3(t *testing.T) {
	for i := 0; i < 100; i++ {
		TestRunManu2(t)
	}
}

func TestRunManu2(t *testing.T) {
	rand.Seed(100)
	lockman := NewInMemoryLockManager()

	debug_log = true

	// 使用 WaitGroup 来等待所有 goroutine 完成
	var wg sync.WaitGroup
	MAX_GOROUTINE := 4096
	MAX_KEY := 4

	complete := make(chan struct{})

	go func() {
		for {
			select {
			case <-time.After(time.Second):
				t.Logf("timeout")
				utils.DumpAllGoroutineStack(os.Stdout)
			case <-complete:
				return
			}
		}
	}()

	bgCtx := context.Background()

	// 为每个 goroutine 创建独立的 context
	for i := 0; i < MAX_GOROUTINE; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// 为每个 goroutine 创建新的 context
			ctx := context.WithValue(bgCtx, emptyKey{}, id)
			log.Infof("ctx for id %d: %p", id, ctx)
			app := &app{
				ctx:     ctx,
				key:     fmt.Sprintf("test-%d", id%MAX_KEY),
				lockman: lockman,
			}
			app.run()
		}(i)
	}

	// 等待所有 goroutine 完成
	wg.Wait()
	close(complete)
	t.Logf("complete")
}

func inMemoryLockTableSize(lm *SInMemoryLockManager) int {
	lm.tableLock.Lock()
	defer lm.tableLock.Unlock()
	return len(lm.lockTable)
}

func inMemoryLockTableWaiterCount(lm *SInMemoryLockManager, key string) int {
	lm.tableLock.Lock()
	rec := lm.lockTable[key]
	lm.tableLock.Unlock()
	if rec == nil {
		return -1
	}
	rec.lock.Lock()
	defer rec.lock.Unlock()
	return rec.waiter.Len()
}

// TestInMemoryLockManagerRecordCleanup is a regression test for the unbounded
// lockTable growth: UnlockKey used to ignore the needClean result of
// unlockContext, so a record was never removed from lockTable. Keys that are
// locked exactly once with a unique id (e.g. "action-<id>" of every action
// log written to the logger service) accumulated one record (~250B) each,
// forever.
func TestInMemoryLockManagerRecordCleanup(t *testing.T) {
	lm := NewInMemoryLockManager().(*SInMemoryLockManager)
	ctx := context.Background()

	const n = 1000
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("action-%d", i)
		lm.LockKey(ctx, key)
		if size := inMemoryLockTableSize(lm); size != 1 {
			t.Fatalf("key %s: record should be in lockTable while locked, got %d", key, size)
		}
		lm.UnlockKey(ctx, key)
		if size := inMemoryLockTableSize(lm); size != 0 {
			t.Fatalf("key %s: lockTable should be empty after release, got %d", key, size)
		}
	}

	// a previously cleaned key can be locked again
	key := fmt.Sprintf("action-%d", n-1)
	lm.LockKey(ctx, key)
	if size := inMemoryLockTableSize(lm); size != 1 {
		t.Fatalf("key %s: record should be recreated, got %d", key, size)
	}
	lm.UnlockKey(ctx, key)
	if size := inMemoryLockTableSize(lm); size != 0 {
		t.Fatalf("key %s: lockTable should be empty after release, got %d", key, size)
	}
}

func TestInMemoryLockManagerRecursiveRecordCleanup(t *testing.T) {
	lm := NewInMemoryLockManager().(*SInMemoryLockManager)
	ctx := context.Background()
	key := "recursive"

	const depth = 3
	for i := 0; i < depth; i++ {
		lm.LockKey(ctx, key)
	}
	if size := inMemoryLockTableSize(lm); size != 1 {
		t.Fatalf("expect 1 record while locked, got %d", size)
	}
	for i := 0; i < depth; i++ {
		lm.UnlockKey(ctx, key)
	}
	if size := inMemoryLockTableSize(lm); size != 0 {
		t.Fatalf("lockTable should be empty after full release, got %d", size)
	}
}

// TestInMemoryLockManagerWaiterRecordCleanup verifies the record survives
// while another goroutine is queued on it, and is cleaned up once the last
// holder releases.
func TestInMemoryLockManagerWaiterRecordCleanup(t *testing.T) {
	lm := NewInMemoryLockManager().(*SInMemoryLockManager)
	ctx := context.Background()
	key := "contended"

	// hold the lock from this goroutine, then let another goroutine block on it
	lm.LockKey(ctx, key)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		lm.LockKey(ctx, key) // blocks until the holder releases
		lm.UnlockKey(ctx, key)
	}()

	// wait until the waiter is queued on the record
	deadline := time.Now().Add(10 * time.Second)
	for inMemoryLockTableWaiterCount(lm, key) < 1 {
		if time.Now().After(deadline) {
			t.Fatal("waiter did not queue in time")
		}
		time.Sleep(time.Millisecond)
	}

	// release the holder: the record must survive because of the waiter
	lm.UnlockKey(ctx, key)
	if size := inMemoryLockTableSize(lm); size != 1 {
		t.Fatalf("record should survive while a waiter is queued, got %d", size)
	}

	wg.Wait()
	if size := inMemoryLockTableSize(lm); size != 0 {
		t.Fatalf("lockTable should be empty after all releases, got %d", size)
	}
}

// TestInMemoryLockManagerConcurrentRecordCleanup hammers the manager with
// shared keys (contention, waiters, record survival) and unique keys (the
// logger action-log pattern). Run it with -race to exercise the refs
// accounting against concurrent lockers.
func TestInMemoryLockManagerConcurrentRecordCleanup(t *testing.T) {
	lm := NewInMemoryLockManager().(*SInMemoryLockManager)
	ctx := context.Background()

	const goroutineCount = 32
	const iterations = 200

	var wg sync.WaitGroup
	for g := 0; g < goroutineCount; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				shared := fmt.Sprintf("shared-%d", i%4)
				lm.LockKey(ctx, shared)

				unique := fmt.Sprintf("action-%d-%d", g, i)
				lm.LockKey(ctx, unique)
				lm.UnlockKey(ctx, unique)

				lm.UnlockKey(ctx, shared)
			}
		}(g)
	}
	wg.Wait()

	if size := inMemoryLockTableSize(lm); size != 0 {
		t.Fatalf("lockTable should be empty after all goroutines finished, got %d records", size)
	}
}

func TestInMemoryLockManagerUnlockNonExistentKey(t *testing.T) {
	lm := NewInMemoryLockManager().(*SInMemoryLockManager)
	ctx := context.Background()

	// must only log an error, not panic
	lm.UnlockKey(ctx, "non-existent")
	if size := inMemoryLockTableSize(lm); size != 0 {
		t.Fatalf("lockTable should be empty, got %d", size)
	}
}
