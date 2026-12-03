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

package models

import "testing"

func TestSpreadVirtualDeviceSlotsTwoCardsPreferDistinct(t *testing.T) {
	a := SIsolatedDevice{}
	a.Id = "card-a"
	a.Addr = "01:00.0"
	b := SIsolatedDevice{}
	b.Id = "card-b"
	b.Addr = "02:00.0"
	out := spreadVirtualDeviceSlots([]SIsolatedDevice{a, b}, []int{2, 2})
	if len(out) != 4 {
		t.Fatalf("len=%d, want 4", len(out))
	}
	// First two slots for count=2 should be different physical cards.
	if out[0].Id == out[1].Id {
		t.Fatalf("first two slots same card %s; want spread across A and B", out[0].Id)
	}
	if out[0].Id != "card-a" || out[1].Id != "card-b" {
		t.Fatalf("got %s,%s want card-a,card-b", out[0].Id, out[1].Id)
	}
	if out[2].Id != "card-a" || out[3].Id != "card-b" {
		t.Fatalf("remaining slots got %s,%s want card-a,card-b", out[2].Id, out[3].Id)
	}
}

func TestSpreadVirtualDeviceSlotsSingleCardAllowsPack(t *testing.T) {
	a := SIsolatedDevice{}
	a.Id = "card-a"
	out := spreadVirtualDeviceSlots([]SIsolatedDevice{a}, []int{2})
	if len(out) != 2 {
		t.Fatalf("len=%d, want 2", len(out))
	}
	if out[0].Id != "card-a" || out[1].Id != "card-a" {
		t.Fatalf("expected both slots on card-a, got %s,%s", out[0].Id, out[1].Id)
	}
}

func TestSpreadVirtualDeviceSlotsUnevenFree(t *testing.T) {
	a := SIsolatedDevice{}
	a.Id = "card-a"
	b := SIsolatedDevice{}
	b.Id = "card-b"
	// A has 1 free, B has 2 free → [A,B,B]
	out := spreadVirtualDeviceSlots([]SIsolatedDevice{a, b}, []int{1, 2})
	if len(out) != 3 {
		t.Fatalf("len=%d, want 3", len(out))
	}
	if out[0].Id != "card-a" || out[1].Id != "card-b" {
		t.Fatalf("first round got %s,%s want card-a,card-b", out[0].Id, out[1].Id)
	}
	if out[2].Id != "card-b" {
		t.Fatalf("third slot got %s, want card-b", out[2].Id)
	}
	// Request count=2 → distinct cards.
	if out[0].Id == out[1].Id {
		t.Fatal("count=2 prefix should span two cards")
	}
}

func TestSpreadVirtualDeviceSlotsEmpty(t *testing.T) {
	if out := spreadVirtualDeviceSlots(nil, nil); out != nil {
		t.Fatalf("nil input: got %v", out)
	}
	a := SIsolatedDevice{}
	a.Id = "card-a"
	if out := spreadVirtualDeviceSlots([]SIsolatedDevice{a}, []int{0}); out != nil {
		t.Fatalf("zero free: got %v", out)
	}
}
