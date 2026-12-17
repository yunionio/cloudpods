package llm_container

import (
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/llm/models"
)

func TestBuildVLLMEntrypointScriptMountedModelsFlag(t *testing.T) {
	sleepScript := buildVLLMEntrypointScript("", 1, nil, nil, false, nil, false)
	if !strings.Contains(sleepScript, "sleep infinity") {
		t.Fatalf("expected idle script without model path, got %q", sleepScript)
	}
	if strings.Contains(sleepScript, "find ") {
		t.Fatalf("idle script should not find models, got %q", sleepScript)
	}
	if strings.Contains(sleepScript, "/opt/dtk/env.sh") {
		t.Fatalf("idle script should not source dtk env, got %q", sleepScript)
	}

	nested := "/data/models/huggingface/Qwen3-8B"
	serveScript := buildVLLMEntrypointScript(nested, 1, nil, &api.LLMSpecVllm{LLMEngineSpec: api.LLMEngineSpec{PreferredModel: "Qwen3-8B"}}, false, nil, false)
	if strings.Contains(serveScript, "sleep infinity") {
		t.Fatalf("expected serve script with model path, got %q", serveScript)
	}
	if !strings.Contains(serveScript, api.LLM_VLLM_EXEC_PATH) {
		t.Fatalf("expected vllm exec in serve script, got %q", serveScript)
	}
	if !strings.Contains(serveScript, nested) {
		t.Fatalf("expected nested model path in serve script, got %q", serveScript)
	}
	if strings.Contains(serveScript, "/opt/dtk/env.sh") {
		t.Fatalf("non-hygon serve script should not source dtk env, got %q", serveScript)
	}
	if strings.Contains(serveScript, "find ") {
		t.Fatalf("serve script should not find under MODELS_PATH, got %q", serveScript)
	}
	if strings.Contains(serveScript, api.LLM_VLLM_MODELS_PATH+"'") || strings.Contains(serveScript, "mkdir -p '"+api.LLM_VLLM_MODELS_PATH) {
		t.Fatalf("serve script should not select via MODELS_PATH root, got %q", serveScript)
	}
}

func TestBuildVLLMEntrypointScriptHygonSourcesDTKEnv(t *testing.T) {
	modelPath := "/data/models/huggingface/Qwen3-8B"
	script := buildVLLMEntrypointScript(modelPath, 2, nil, nil, true, nil, false)
	if !strings.Contains(script, "/opt/dtk/env.sh") {
		t.Fatalf("expected dtk env source, got %q", script)
	}
	if !strings.Contains(script, "/opt/dtk-*/env.sh") {
		t.Fatalf("expected dtk version fallback, got %q", script)
	}
	if !strings.Contains(script, api.LLM_VLLM_EXEC_PATH) {
		t.Fatalf("expected vllm exec after env source, got %q", script)
	}
	idx := strings.Index(script, "/opt/dtk/env.sh")
	execIdx := strings.Index(script, "exec "+api.LLM_VLLM_EXEC_PATH)
	if idx < 0 || execIdx < 0 || idx > execIdx {
		t.Fatalf("expected env source before exec vllm, got %q", script)
	}
}

func TestBuildSGLangEntrypointScriptNestedModelPath(t *testing.T) {
	sleepScript := buildSGLangEntrypointScript("", 1, nil, nil, nil)
	if !strings.Contains(sleepScript, "sleep infinity") {
		t.Fatalf("expected idle script without model path, got %q", sleepScript)
	}

	nested := "/data/models/huggingface/Qwen3-8B"
	serveScript := buildSGLangEntrypointScript(nested, 1, nil, &api.LLMSpecSGLang{LLMEngineSpec: api.LLMEngineSpec{PreferredModel: "Qwen3-8B"}}, nil)
	if strings.Contains(serveScript, "sleep infinity") {
		t.Fatalf("expected serve script with model path, got %q", serveScript)
	}
	if !strings.Contains(serveScript, api.LLM_SGLANG_EXEC_PATH) {
		t.Fatalf("expected sglang exec in serve script, got %q", serveScript)
	}
	if !strings.Contains(serveScript, nested) {
		t.Fatalf("expected nested model path in serve script, got %q", serveScript)
	}
	if strings.Contains(serveScript, "find ") {
		t.Fatalf("serve script should not find under MODELS_PATH, got %q", serveScript)
	}
}

func TestLocalPathSkuEnablesServeEntrypoint(t *testing.T) {
	hostPaths := api.HostPaths{
		{
			Type: "directory",
			Path: "/data/models/Qwen3-8B",
			Containers: api.ContainerHostPathRelations{
				"0": {MountPath: "/data/models/huggingface/Qwen3-8B"},
			},
		},
	}
	sku := &models.SLLMSku{
		LLMType:   string(api.LLM_CONTAINER_VLLM),
		Source:    api.LLM_MODEL_SOURCE_LOCAL_PATH,
		LocalPath: "/data/models/Qwen3-8B",
	}
	sku.HostPaths = &hostPaths
	paths := models.CollectContainerModelMountPaths(nil, sku)
	modelPath := models.PickContainerModelMountPath(paths, "Qwen3-8B")
	if modelPath != "/data/models/huggingface/Qwen3-8B" {
		t.Fatalf("expected nested local_path mount, got %q", modelPath)
	}
	script := buildVLLMEntrypointScript(modelPath, 1, nil, nil, false, nil, false)
	if !strings.Contains(script, modelPath) {
		t.Fatalf("expected script to embed mount path, got %q", script)
	}
}
