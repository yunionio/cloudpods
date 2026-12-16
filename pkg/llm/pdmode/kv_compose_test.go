package pdmode

import (
	"encoding/json"
	"testing"
)

func TestLocalSharedMPDescriptor(t *testing.T) {
	d := LocalSharedMPDescriptor("10.0.0.8", 5555)
	if d["kv_connector"] != lmcacheMPConnector {
		t.Fatalf("connector = %v", d["kv_connector"])
	}
	if d["kv_connector_module_path"] != "lmcache.integration.vllm.lmcache_mp_connector" {
		t.Fatalf("module_path = %v", d["kv_connector_module_path"])
	}
	if d["kv_role"] != "kv_both" {
		t.Fatalf("role = %v", d["kv_role"])
	}
	extra := d["kv_connector_extra_config"].(map[string]interface{})
	if extra["lmcache.mp.host"] != "tcp://10.0.0.8" {
		t.Fatalf("host = %v", extra["lmcache.mp.host"])
	}
	if extra["lmcache.mp.port"] != 5555 {
		t.Fatalf("port = %v", extra["lmcache.mp.port"])
	}
	if extra["lmcache.mp.mp_transfer_mode"] != "auto" {
		t.Fatalf("mp_transfer_mode = %v", extra["lmcache.mp.mp_transfer_mode"])
	}
	if _, ok := extra["lmcache.mp.isolated_ipc"]; ok {
		t.Fatalf("isolated_ipc must not be set by default")
	}

	iso := LocalSharedMPDescriptorWithIsolatedIPC("10.0.0.8", 5555, true)
	isoExtra := iso["kv_connector_extra_config"].(map[string]interface{})
	if isoExtra["lmcache.mp.isolated_ipc"] != true {
		t.Fatalf("isolated_ipc = %v", isoExtra["lmcache.mp.isolated_ipc"])
	}
}

func TestComposeKVTransferPrefill(t *testing.T) {
	pd := map[string]interface{}{
		"kv_connector":           "NixlConnector",
		"kv_role":                "kv_producer",
		"kv_load_failure_policy": "fail",
	}
	cache := LocalSharedMPDescriptor("10.0.0.8", 5555)
	composed, err := ComposeKVTransfer(pd, cache, "kv_producer")
	if err != nil {
		t.Fatal(err)
	}
	if composed["kv_connector"] != multiConnector {
		t.Fatalf("outer connector = %v", composed["kv_connector"])
	}
	if composed["kv_role"] != "kv_producer" {
		t.Fatalf("outer role = %v", composed["kv_role"])
	}
	if composed["kv_load_failure_policy"] != "fail" {
		t.Fatalf("policy = %v", composed["kv_load_failure_policy"])
	}
	extra := composed["kv_connector_extra_config"].(map[string]interface{})
	conns := extra["connectors"].([]map[string]interface{})
	if len(conns) != 2 {
		t.Fatalf("connectors len = %d", len(conns))
	}
	if conns[0]["kv_connector"] != "NixlConnector" {
		t.Fatalf("first = %v", conns[0]["kv_connector"])
	}
	if conns[1]["kv_connector"] != lmcacheMPConnector {
		t.Fatalf("second = %v", conns[1]["kv_connector"])
	}
	if conns[1]["kv_connector_module_path"] != "lmcache.integration.vllm.lmcache_mp_connector" {
		t.Fatalf("second module_path = %v", conns[1]["kv_connector_module_path"])
	}
	raw, err := MarshalKVTransferConfig(composed)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &round); err != nil {
		t.Fatal(err)
	}
}
