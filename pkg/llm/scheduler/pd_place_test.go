package scheduler

import "testing"

func TestPickPDHostSpreadPrefersTheOtherHost(t *testing.T) {
	hosts := []PDHostFree{
		{HostId: "a", FreeGPUs: 7},
		{HostId: "b", FreeGPUs: 3},
	}
	roles := map[string]map[string]bool{
		"a": {"prefill": true},
	}
	got, ok := PickPDHost(hosts, 1, "decode", PlacementSpread, roles)
	if !ok || got != "b" {
		t.Fatalf("spread decode = %s ok=%v", got, ok)
	}
}

func TestPickPDHostSpreadUsesMostFreeWhenNeitherHasTheOtherRole(t *testing.T) {
	hosts := []PDHostFree{
		{HostId: "a", FreeGPUs: 8},
		{HostId: "b", FreeGPUs: 3},
	}
	got, ok := PickPDHost(hosts, 1, "prefill", PlacementSpread, nil)
	if !ok || got != "a" {
		t.Fatalf("spread prefill = %s ok=%v", got, ok)
	}
}

func TestPickPDHostBinpackStaysOnTheUsedHost(t *testing.T) {
	hosts := []PDHostFree{
		{HostId: "a", FreeGPUs: 7},
		{HostId: "b", FreeGPUs: 8},
	}
	roles := map[string]map[string]bool{
		"a": {"prefill": true},
	}
	got, ok := PickPDHost(hosts, 1, "decode", PlacementBinpack, roles)
	if !ok || got != "a" {
		t.Fatalf("binpack decode = %s ok=%v", got, ok)
	}
}

func TestPickPDHostBinpackFirstUnitPicksTheFullerHost(t *testing.T) {
	hosts := []PDHostFree{
		{HostId: "a", FreeGPUs: 8},
		{HostId: "b", FreeGPUs: 3},
	}
	got, ok := PickPDHost(hosts, 1, "prefill", PlacementBinpack, nil)
	if !ok || got != "b" {
		t.Fatalf("binpack first = %s ok=%v", got, ok)
	}
}

func TestPickPDHostSkipsAHostThatCannotFit(t *testing.T) {
	hosts := []PDHostFree{
		{HostId: "a", FreeGPUs: 1},
		{HostId: "b", FreeGPUs: 2},
	}
	got, ok := PickPDHost(hosts, 2, "prefill", PlacementSpread, nil)
	if !ok || got != "b" {
		t.Fatalf("fit = %s ok=%v", got, ok)
	}
	if _, ok := PickPDHost(hosts, 4, "prefill", PlacementSpread, nil); ok {
		t.Fatal("expected no host")
	}
}
