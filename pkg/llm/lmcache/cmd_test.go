package lmcache

import (
	"strings"
	"testing"
)

func TestServerCmdWithoutP2P(t *testing.T) {
	args := ServerCmd{MemoryMB: 20480, ZmqPort: 5555, MetricsPort: 8001}.Args()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "lmcache server") {
		t.Fatalf("args = %s", joined)
	}
	if !strings.Contains(joined, "--transport zmq") {
		t.Fatalf("args must pin the zmq transport: %s", joined)
	}
	if !strings.Contains(joined, "--max-workers ") {
		t.Fatalf("args must include a worker pool size: %s", joined)
	}
	if strings.Contains(joined, "--isolated-ipc") {
		t.Fatalf("isolated ipc must stay opt-in: %s", joined)
	}
	if strings.Contains(joined, "--coordinator-url") || strings.Contains(joined, "--p2p-advertise-url") {
		t.Fatalf("p2p flags should be omitted: %s", joined)
	}
}

func TestServerCmdWithP2P(t *testing.T) {
	args := ServerCmd{
		MemoryMB:               16384,
		CoordinatorURL:         "http://10.0.0.1:8265",
		CoordinatorAdvertiseIP: "10.0.0.2",
		P2PAdvertiseURL:        "http://10.0.0.2:5560",
	}.Args()
	joined := strings.Join(args, " ")
	for _, want := range []string{"--coordinator-url", "--coordinator-advertise-ip", "--p2p-advertise-url"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
}

func TestServerCmdIsolatedIPC(t *testing.T) {
	args := ServerCmd{IsolatedIPC: true, MaxWorkers: 6}.Args()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--isolated-ipc") {
		t.Fatalf("args = %s", joined)
	}
	if !strings.Contains(joined, "--max-workers 6") {
		t.Fatalf("args = %s", joined)
	}
}

func TestCoordinatorCmd(t *testing.T) {
	args := CoordinatorCmd{Port: 8265}.Args()
	if len(args) < 4 || args[0] != "lmcache" || args[1] != "coordinator" {
		t.Fatalf("args = %#v", args)
	}
}
