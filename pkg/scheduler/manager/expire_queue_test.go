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

	"yunion.io/x/onecloud/pkg/scheduler/api"
	o "yunion.io/x/onecloud/pkg/scheduler/options"
)

func TestExpireManagerShutdown(t *testing.T) {
	o.Options.ExpireQueueMaxLength = 100
	o.Options.ExpireQueueConsumptionPeriod = "3s"
	o.Options.ExpireQueueDealLength = 10

	stopCh := make(chan struct{})
	em := NewExpireManager(stopCh)

	done := make(chan struct{})
	go func() {
		em.Run()
		close(done)
	}()

	em.Add(&api.ExpireArgs{DirtyHosts: []string{"host-1"}, SessionId: "s1"})
	em.Add(&api.ExpireArgs{DirtyHosts: []string{"host-2"}, SessionId: "s2"})

	close(stopCh)
	// Run's stop branch drains the channel via batchMergeExpire and
	// returns. The old code also closed expireChannel and set it to nil
	// here, racing with concurrent Add callers.
	<-done

	// Add after shutdown must neither panic (send on a closed channel) nor
	// block forever (send on a nil channel): Add selects on stopCh and the
	// channel is left open.
	em.Add(&api.ExpireArgs{DirtyHosts: []string{"host-3"}, SessionId: "s3"})
}
