package modelweight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestKVBytesPerToken(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "config.json"), `{
		"num_hidden_layers": 28,
		"num_attention_heads": 16,
		"num_key_value_heads": 8,
		"head_dim": 128,
		"torch_dtype": "bfloat16"
	}`)
	got, err := KVBytesPerToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := int64(2 * 28 * 8 * 128 * 2)
	if got != want {
		t.Fatalf("kv bytes per token = %d, want %d", got, want)
	}

	dir2 := t.TempDir()
	writeTestFile(t, filepath.Join(dir2, "config.json"), `{
		"text_config": {
			"num_hidden_layers": 4,
			"num_attention_heads": 8,
			"hidden_size": 512,
			"torch_dtype": "float16"
		}
	}`)
	got, err = KVBytesPerToken(dir2)
	if err != nil {
		t.Fatal(err)
	}
	want = int64(2 * 4 * 8 * 64 * 2)
	if got != want {
		t.Fatalf("nested kv bytes per token = %d, want %d", got, want)
	}
}

func TestInspectDir(t *testing.T) {
	t.Run("selects safetensors and ignores duplicates and training state", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "config.json"), "{}")
		writeTestFile(t, filepath.Join(dir, "model-00001-of-00002.safetensors"), "1234567890")
		writeTestFile(t, filepath.Join(dir, "model-00002-of-00002.safetensors"), "12345")
		writeTestFile(t, filepath.Join(dir, "pytorch_model.bin"), strings.Repeat("b", 100))
		writeTestFile(t, filepath.Join(dir, "consolidated.safetensors"), strings.Repeat("c", 50))
		writeTestFile(t, filepath.Join(dir, "optimizer.pt"), strings.Repeat("o", 1000))
		writeTestFile(t, filepath.Join(dir, "training_args.bin"), strings.Repeat("t", 100))
		link := filepath.Join(dir, "model.safetensors")
		if err := os.Symlink(filepath.Join(dir, "model-00001-of-00002.safetensors"), link); err != nil {
			t.Fatal(err)
		}
		result, err := InspectDir(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// 10 bytes shard 1 + 5 bytes shard 2 + 10 bytes symlink target.
		if result.WeightBytes != 25 {
			t.Fatalf("weight bytes = %d, want 25", result.WeightBytes)
		}
	})

	t.Run("consolidated safetensors counts when it is the only copy", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "consolidated.safetensors"), "123456")
		writeTestFile(t, filepath.Join(dir, "pytorch_model.bin"), "1234567890")
		result, err := InspectDir(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.WeightBytes != 6 {
			t.Fatalf("weight bytes = %d, want 6", result.WeightBytes)
		}
	})

	t.Run("diffusion model uses pipeline components and default variants", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "model_index.json"), `{"_class_name":"FluxPipeline","unet":["diffusers","UNet2DConditionModel"],"text_encoder":["transformers","CLIPTextModel"]}`)
		writeTestFile(t, filepath.Join(dir, "unet", "diffusion_pytorch_model.safetensors"), "12345")
		writeTestFile(t, filepath.Join(dir, "unet", "diffusion_pytorch_model.fp16.safetensors"), "1234567890")
		writeTestFile(t, filepath.Join(dir, "unet", "openvino_model.bin"), "123456789012345")
		writeTestFile(t, filepath.Join(dir, "text_encoder", "model.safetensors"), "123")
		writeTestFile(t, filepath.Join(dir, "text_encoder", "model.fp16.safetensors"), "123456")
		result, err := InspectDir(dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result.WeightBytes != 8 {
			t.Fatalf("weight bytes = %d, want 8", result.WeightBytes)
		}
	})

	t.Run("rejects unfinished download", func(t *testing.T) {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "model.safetensors"), "1234")
		writeTestFile(t, filepath.Join(dir, "model.part"), "partial")
		if _, err := InspectDir(dir); err == nil {
			t.Fatal("expected unfinished .part file to fail inspection")
		}
	})
}
