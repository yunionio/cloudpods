package pdmode

import (
	"encoding/json"
	"fmt"

	"yunion.io/x/onecloud/pkg/llm/lmcache"
)

const (
	multiConnector         = "MultiConnector"
	lmcacheMPConnector     = "LMCacheMPConnector"
	kvLoadFailurePolicyKey = "kv_load_failure_policy"
)

// LocalSharedMPDescriptor builds the engine-side shared-cache connector that
// talks to a node-local lmcache server over ZMQ.
//
// Always sets kv_connector_module_path so vLLM >= 0.20 loads the LMCache-shipped
// connector (matching the standalone server protocol) instead of the bundled one.
func LocalSharedMPDescriptor(host string, zmqPort int) map[string]interface{} {
	return LocalSharedMPDescriptorWithIsolatedIPC(host, zmqPort, false)
}

// LocalSharedMPDescriptorWithIsolatedIPC is LocalSharedMPDescriptor plus the
// LMCache isolated-IPC switch. The server must run with --isolated-ipc when it
// is enabled; a half-enabled pair fails at event import.
func LocalSharedMPDescriptorWithIsolatedIPC(host string, zmqPort int, isolatedIPC bool) map[string]interface{} {
	extra := map[string]interface{}{
		"lmcache.mp.host": fmt.Sprintf("tcp://%s", host),
		"lmcache.mp.port": zmqPort,
		// Explicit: 0.5.x resolves auto by default, but older engines can pick
		// engine-driven mode when the key is absent, which is slow across hosts.
		"lmcache.mp.mp_transfer_mode": "auto",
	}
	if isolatedIPC {
		extra["lmcache.mp.isolated_ipc"] = true
	}
	return map[string]interface{}{
		"kv_connector":              lmcacheMPConnector,
		"kv_connector_module_path":  lmcache.MPConnectorModulePath,
		"kv_role":                   "kv_both",
		"kv_connector_extra_config": extra,
	}
}

// ComposeKVTransfer folds a PD connector and a cache connector into one
// MultiConnector. Order is always [pd, cache]. Outer kv_role follows the PD
// role; kv_load_failure_policy is lifted to the top level.
func ComposeKVTransfer(pd, cache map[string]interface{}, pdRole string) (map[string]interface{}, error) {
	if pd == nil {
		return nil, fmt.Errorf("pdmode: pd descriptor is nil")
	}
	if cache == nil {
		return nil, fmt.Errorf("pdmode: cache descriptor is nil")
	}
	pdCopy := cloneMap(pd)
	cacheCopy := cloneMap(cache)
	composed := map[string]interface{}{
		"kv_connector": multiConnector,
		"kv_role":      pdRole,
		"kv_connector_extra_config": map[string]interface{}{
			"connectors": []map[string]interface{}{pdCopy, cacheCopy},
		},
	}
	if policy, ok := pdCopy[kvLoadFailurePolicyKey]; ok {
		composed[kvLoadFailurePolicyKey] = policy
		delete(pdCopy, kvLoadFailurePolicyKey)
	}
	if _, ok := cacheCopy[kvLoadFailurePolicyKey]; ok {
		delete(cacheCopy, kvLoadFailurePolicyKey)
	}
	return composed, nil
}

// MarshalKVTransferConfig encodes a descriptor as the --kv-transfer-config value.
func MarshalKVTransferConfig(descriptor map[string]interface{}) (string, error) {
	raw, err := json.Marshal(descriptor)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func cloneMap(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		switch t := v.(type) {
		case map[string]interface{}:
			out[k] = cloneMap(t)
		default:
			out[k] = v
		}
	}
	return out
}
