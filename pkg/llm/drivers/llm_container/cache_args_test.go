package llm_container

import (
	"encoding/json"
	"testing"

	"yunion.io/x/onecloud/pkg/llm/pdmode"
)

func TestMergePDAndCacheInjection(t *testing.T) {
	pdRaw, _ := pdmode.MarshalKVTransferConfig(map[string]interface{}{
		"kv_connector":           "NixlConnector",
		"kv_role":                "kv_producer",
		"kv_load_failure_policy": "fail",
	})
	cacheRaw, _ := pdmode.MarshalKVTransferConfig(pdmode.LocalSharedMPDescriptor("10.0.0.8", 5555))
	pdInj := pdmode.Injection{
		Env:  map[string]string{"VLLM_NIXL_SIDE_CHANNEL_PORT": "5600"},
		Args: []string{"--kv-transfer-config", pdRaw},
	}
	cacheInj := pdmode.Injection{
		Env:  map[string]string{"PYTHONHASHSEED": "0"},
		Args: []string{"--kv-transfer-config", cacheRaw, "--shutdown-timeout", "20"},
	}
	merged, ok, err := mergePDAndCacheInjection(pdInj, true, cacheInj, true)
	if err != nil || !ok {
		t.Fatalf("merge: ok=%v err=%v", ok, err)
	}
	if merged.Env["PYTHONHASHSEED"] != "0" || merged.Env["VLLM_NIXL_SIDE_CHANNEL_PORT"] != "5600" {
		t.Fatalf("env = %#v", merged.Env)
	}
	var cfg map[string]interface{}
	if err := json.Unmarshal([]byte(merged.Args[1]), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["kv_connector"] != "MultiConnector" {
		t.Fatalf("connector = %v", cfg["kv_connector"])
	}
}
