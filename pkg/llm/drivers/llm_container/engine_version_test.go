package llm_container

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedCacheEngineVersionCheckScript(t *testing.T) {
	script := sharedCacheEngineVersionCheckScript()
	for _, want := range []string{"importlib.metadata", "vllm", "0.20.0"} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
	if !strings.Contains(script, "exit 1") {
		t.Fatalf("script must abort on an old vLLM:\n%s", script)
	}
}

func TestVLLMVersionProbeCmd(t *testing.T) {
	if !strings.Contains(vllmVersionProbeCmd, `m.version("vllm")`) {
		t.Fatalf("probe should read distribution metadata: %s", vllmVersionProbeCmd)
	}
	if !strings.Contains(vllmVersionProbeCmd, "import vllm") {
		t.Fatalf("probe should fall back to the module version: %s", vllmVersionProbeCmd)
	}
}

// TestSharedCacheEngineVersionCheckScriptBehavior runs the preflight against a
// fake vllm distribution so both the shell quoting and the version comparison
// are exercised.
func TestSharedCacheEngineVersionCheckScriptBehavior(t *testing.T) {
	if _, err := osexec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	if _, err := osexec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	cases := []struct {
		version string
		wantErr bool
	}{
		{version: "0.31.0", wantErr: false},
		{version: "0.19.9", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.version, func(t *testing.T) {
			dir := t.TempDir()
			dist := filepath.Join(dir, "vllm-"+tc.version+".dist-info")
			if err := os.MkdirAll(dist, 0o755); err != nil {
				t.Fatal(err)
			}
			meta := "Metadata-Version: 2.1\nName: vllm\nVersion: " + tc.version + "\n"
			if err := os.WriteFile(filepath.Join(dist, "METADATA"), []byte(meta), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := osexec.Command("sh", "-c", sharedCacheEngineVersionCheckScript())
			cmd.Env = append(os.Environ(), "PYTHONPATH="+dir)
			out, err := cmd.CombinedOutput()
			if tc.wantErr && err == nil {
				t.Fatalf("expected failure for %s, output:\n%s", tc.version, out)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected failure for %s: %v\n%s", tc.version, err, out)
			}
			if tc.wantErr && !strings.Contains(string(out), tc.version) {
				t.Fatalf("error should report the detected version:\n%s", out)
			}
		})
	}
}
