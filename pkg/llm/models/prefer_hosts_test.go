package models

import (
	"testing"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestNormalizePreferHostInputs(t *testing.T) {
	got := normalizePreferHostInputs([]string{" host-1 ", "host-2", "host-1", "", "host-3"})
	want := []string{"host-1", "host-2", "host-3"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestGetSkuPreferHosts(t *testing.T) {
	sku := &SLLMSku{PreferHosts: []string{"host-a", "host-b"}}
	got := GetSkuPreferHosts(sku)
	if len(got) != 2 || got[0] != "host-a" || got[1] != "host-b" {
		t.Fatalf("unexpected hosts: %v", got)
	}
}

func TestGetDeploymentPreferHostsPrefersDeployment(t *testing.T) {
	sku := &SLLMSku{PreferHosts: []string{"sku-host"}}
	dep := &SLLMDeployment{SLLMServiceBase: SLLMServiceBase{PreferHosts: []string{"dep-host"}}}
	got := GetDeploymentPreferHosts(dep, sku)
	if len(got) != 1 || got[0] != "dep-host" {
		t.Fatalf("expected deployment hosts, got %v", got)
	}
}

func TestGetDeploymentPreferHostsFallsBackToSku(t *testing.T) {
	sku := &SLLMSku{PreferHosts: []string{"sku-host"}}
	dep := &SLLMDeployment{}
	got := GetDeploymentPreferHosts(dep, sku)
	if len(got) != 1 || got[0] != "sku-host" {
		t.Fatalf("expected sku hosts, got %v", got)
	}
}

func TestSelectPreferHostForInstanceIndexRoundRobin(t *testing.T) {
	hosts := []string{"h1", "h2", "h3"}
	cases := []struct {
		index int
		want  string
	}{
		{0, "h1"},
		{1, "h2"},
		{2, "h3"},
		{3, "h1"},
		{5, "h3"},
	}
	for _, c := range cases {
		if got := SelectPreferHostForInstanceIndex(hosts, c.index); got != c.want {
			t.Fatalf("index %d: got %q, want %q", c.index, got, c.want)
		}
	}
	if got := SelectPreferHostForInstanceIndex(nil, 0); got != "" {
		t.Fatalf("expected empty for nil hosts, got %q", got)
	}
}

func TestHostInPreferHosts(t *testing.T) {
	if !HostInPreferHosts("anywhere", nil) {
		t.Fatal("empty allow-list should not constrain placement")
	}
	if !HostInPreferHosts("h1", []string{" h1 ", "h2"}) {
		t.Fatal("expected h1 to match the allow-list")
	}
	if HostInPreferHosts("h3", []string{"h1", "h2"}) {
		t.Fatal("expected h3 to be rejected")
	}
	if HostInPreferHosts("  ", []string{"h1"}) {
		t.Fatal("blank host id must be rejected when an allow-list is set")
	}
}

func TestPinSinglePreferHost(t *testing.T) {
	configs := &computeapi.ServerConfigs{}
	got := pinSinglePreferHost(configs, []string{" host-1 "})
	if len(got) != 1 || got[0] != "host-1" {
		t.Fatalf("normalized list: %v", got)
	}
	if configs.PreferHost != "host-1" {
		t.Fatalf("PreferHost = %q", configs.PreferHost)
	}

	configs = &computeapi.ServerConfigs{}
	got = pinSinglePreferHost(configs, []string{"h1", "h2"})
	if configs.PreferHost != "" {
		t.Fatalf("multiple hosts must not pin PreferHost, got %q", configs.PreferHost)
	}
	if len(got) != 2 {
		t.Fatalf("expected both hosts, got %v", got)
	}

	configs = &computeapi.ServerConfigs{PreferHost: "keep"}
	pinSinglePreferHost(configs, nil)
	if configs.PreferHost != "keep" {
		t.Fatalf("empty list must leave PreferHost unchanged, got %q", configs.PreferHost)
	}
}

func TestFilterSchedulableHostsByPrefer(t *testing.T) {
	hosts := []api.LLMSchedulableHostInfo{
		{HostId: "h1", HostName: "one"},
		{HostId: "h2", HostName: "two"},
		{HostId: "h3", HostName: "three"},
	}
	filtered, ok := filterSchedulableHostsByPrefer(hosts, []string{"h3", "h1"})
	if !ok || len(filtered) != 2 || filtered[0].HostId != "h1" || filtered[1].HostId != "h3" {
		t.Fatalf("filtered = %+v ok=%v", filtered, ok)
	}

	filtered, ok = filterSchedulableHostsByPrefer(hosts, []string{"missing"})
	if ok || len(filtered) != 0 {
		t.Fatalf("expected no match, got %+v ok=%v", filtered, ok)
	}

	filtered, ok = filterSchedulableHostsByPrefer(hosts, nil)
	if !ok || len(filtered) != len(hosts) {
		t.Fatalf("empty allow-list should keep every host, got %+v ok=%v", filtered, ok)
	}
}

func TestValidatePreferHostsSubset(t *testing.T) {
	if err := validatePreferHostsSubset([]string{"h1"}, []string{"h1", "h2"}); err != nil {
		t.Fatalf("expected valid subset, got %v", err)
	}
	if err := validatePreferHostsSubset([]string{"h3"}, []string{"h1", "h2"}); err == nil {
		t.Fatal("expected error for host not on sku")
	}
	if err := validatePreferHostsSubset(nil, []string{"h1"}); err == nil {
		t.Fatal("expected error for empty selected hosts")
	}
}
