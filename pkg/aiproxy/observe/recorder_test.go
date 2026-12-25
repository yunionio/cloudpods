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
	"errors"
	"sync"
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
)

func TestAsyncRecorderWritesAndRetries(t *testing.T) {
	var mu sync.Mutex
	var got []string
	attempts := 0
	sink := SinkFunc(func(ctx context.Context, rec engine.RequestRecord) error {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		if attempts == 1 {
			return errors.New("transient")
		}
		got = append(got, rec.RequestID)
		return nil
	})
	r := NewAsyncRecorder(sink, 8, 1)
	_ = r.Record(context.Background(), engine.RequestRecord{RequestID: "r1"})
	r.Close()
	if len(got) != 1 || got[0] != "r1" {
		t.Fatalf("got %v attempts=%d", got, attempts)
	}
}

func TestAsyncRecorderDeadLetterReplay(t *testing.T) {
	fail := true
	sink := SinkFunc(func(ctx context.Context, rec engine.RequestRecord) error {
		if fail {
			return errors.New("down")
		}
		return nil
	})
	r := NewAsyncRecorder(sink, 4, 1)
	_ = r.Record(context.Background(), engine.RequestRecord{RequestID: "r2"})
	r.Close()
	if len(r.DeadLetters()) != 1 {
		t.Fatalf("dead letters = %d", len(r.DeadLetters()))
	}
	fail = false
	if n := r.ReplayDeadLetters(); n != 1 || len(r.DeadLetters()) != 0 {
		t.Fatalf("replay n=%d remaining=%d", n, len(r.DeadLetters()))
	}
	time.Sleep(10 * time.Millisecond)
}
