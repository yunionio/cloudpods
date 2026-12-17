package lmcache

import (
	"strconv"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// ServerCmd builds the lmcache server argv.
type ServerCmd struct {
	MemoryMB                 int
	ChunkSize                int
	ZmqPort                  int
	MetricsPort              int
	EvictionPolicy           string
	EvictionTriggerWatermark float64
	EvictionRatio            float64
	CoordinatorURL           string
	CoordinatorAdvertiseIP   string
	P2PAdvertiseURL          string
	MaxWorkers               int
	IsolatedIPC              bool
}

func (c ServerCmd) Args() []string {
	zmq := c.ZmqPort
	if zmq <= 0 {
		zmq = api.LLM_CACHE_ZMQ_PORT
	}
	metrics := c.MetricsPort
	if metrics <= 0 {
		metrics = api.LLM_CACHE_METRICS_PORT
	}
	policy := strings.TrimSpace(c.EvictionPolicy)
	if policy == "" {
		policy = "LRU"
	}
	watermark := c.EvictionTriggerWatermark
	if watermark <= 0 {
		watermark = 0.85
	}
	ratio := c.EvictionRatio
	if ratio <= 0 {
		ratio = 0.1
	}
	ram := c.MemoryMB / 1024
	if ram <= 0 {
		ram = api.LLM_CACHE_DEFAULT_MEMORY_MB / 1024
	}
	workers := c.MaxWorkers
	if workers <= 0 {
		workers = api.LLM_CACHE_DEFAULT_MAX_WORKERS
	}
	args := []string{
		"lmcache", "server",
		// lmcache >= 0.5.9 defaults to gRPC. The engine connector selects ZMQ
		// with its "tcp://" host prefix, so the transport must stay explicit.
		"--transport", api.LLM_CACHE_TRANSPORT_ZMQ,
		"--host", "0.0.0.0",
		"--port", strconv.Itoa(zmq),
		"--l1-size-gb", strconv.Itoa(ram),
		"--http-host", "0.0.0.0",
		"--http-port", strconv.Itoa(metrics),
		"--supported-transfer-mode", "auto",
		"--worker-reap-timeout-seconds", "60",
		"--eviction-policy", policy,
		"--eviction-trigger-watermark", formatFloat(watermark),
		"--eviction-ratio", formatFloat(ratio),
		"--l1-align-bytes", "65536",
		"--max-workers", strconv.Itoa(workers),
	}
	if c.IsolatedIPC {
		args = append(args, "--isolated-ipc")
	}
	if c.ChunkSize > 0 {
		args = append(args, "--chunk-size", strconv.Itoa(c.ChunkSize))
	}
	if u := strings.TrimSpace(c.CoordinatorURL); u != "" {
		args = append(args, "--coordinator-url", u)
	}
	if ip := strings.TrimSpace(c.CoordinatorAdvertiseIP); ip != "" {
		args = append(args, "--coordinator-advertise-ip", ip)
	}
	if u := strings.TrimSpace(c.P2PAdvertiseURL); u != "" {
		args = append(args, "--p2p-advertise-url", u)
	}
	return args
}

func (c ServerCmd) Shell() string {
	return "exec " + joinQuoted(c.Args())
}

// CoordinatorCmd builds the lmcache coordinator argv.
type CoordinatorCmd struct {
	Port int
}

func (c CoordinatorCmd) Args() []string {
	port := c.Port
	if port <= 0 {
		port = api.LLM_CACHE_COORDINATOR_PORT
	}
	return []string{
		"lmcache", "coordinator",
		"--host", "0.0.0.0",
		"--port", strconv.Itoa(port),
	}
}

func (c CoordinatorCmd) Shell() string {
	return "exec " + joinQuoted(c.Args())
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func joinQuoted(args []string) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		parts = append(parts, shellQuoteSingle(a))
	}
	return strings.Join(parts, " ")
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
