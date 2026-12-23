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

package manager

import (
	"testing"

	o "yunion.io/x/onecloud/pkg/scheduler/options"
)

func TestReloadCancelQueueShutdown(t *testing.T) {
	o.Options.ExpireQueueMaxLength = 10

	stopCh := make(chan struct{})
	q := NewReloadCancelQueue(stopCh)

	done := make(chan struct{})
	go func() {
		q.Run()
		close(done)
	}()

	// Empty tasks: processTask skips both reload and cancel when HostIds
	// and ExpireHosts are empty, so no schedManager global is needed.
	q.Add(&ReloadCancelTask{ResType: "host"})
	q.Add(&ReloadCancelTask{ResType: "host"})

	close(stopCh)
	// Run must return cleanly. The old code closed q.queue both explicitly
	// (before wg.Wait) and via defer, panicking with a double close here on
	// every shutdown.
	<-done

	// Add after shutdown must not panic: the queue channel is never closed,
	// so a late Add just buffers (or is dropped when full). The old code
	// sent on a closed channel here.
	q.Add(&ReloadCancelTask{ResType: "host"})
}
