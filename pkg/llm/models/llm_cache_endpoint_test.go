package models

import (
	"context"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

func TestResolveCacheServerEndpointSameNetwork(t *testing.T) {
	engine := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-1"}}
	server := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-1", LLMIp: "10.0.0.8"}}
	ep, err := ResolveCacheServerEndpoint(context.Background(), engine, server)
	if err != nil {
		t.Fatalf("ResolveCacheServerEndpoint: %v", err)
	}
	if ep == nil || ep.Ip != "10.0.0.8" || ep.ZmqPort != api.LLM_CACHE_ZMQ_PORT {
		t.Fatalf("endpoint = %+v", ep)
	}
}

func TestResolveCacheServerEndpointHostLocalDefaultNetwork(t *testing.T) {
	engine := &SLLM{}
	server := &SLLM{SLLMBase: SLLMBase{NetworkType: "hostlocal", NetworkId: "net-auto", LLMIp: "10.255.1.8"}}
	ep, err := ResolveCacheServerEndpoint(context.Background(), engine, server)
	if err != nil {
		t.Fatalf("ResolveCacheServerEndpoint: %v", err)
	}
	if ep == nil || ep.Ip != "10.255.1.8" {
		t.Fatalf("endpoint = %+v", ep)
	}
}

func TestResolveCacheServerEndpointCrossNetworkWithoutServer(t *testing.T) {
	engine := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-1"}}
	server := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-2", LLMIp: "10.0.0.8"}}
	if _, err := ResolveCacheServerEndpoint(context.Background(), engine, server); err == nil {
		t.Fatalf("expected error when the cache server has no container server for host-port resolution")
	}
}

func TestResolveCacheServerEndpointMissingIP(t *testing.T) {
	engine := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-1"}}
	server := &SLLM{SLLMBase: SLLMBase{NetworkId: "net-1"}}
	if _, err := ResolveCacheServerEndpoint(context.Background(), engine, server); err == nil {
		t.Fatalf("expected error when the cache server has no pod ip")
	}
}
