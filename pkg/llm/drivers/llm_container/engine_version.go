package llm_container

import (
	"context"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/llm/lmcache"
	"yunion.io/x/onecloud/pkg/llm/models"
)

// vllmVersionProbeCmd reads the installed vLLM version without importing
// torch. importlib.metadata covers normal wheels; the import fallback handles
// editable/dev installs that have no distribution metadata.
const vllmVersionProbeCmd = `python3 -c 'import importlib.metadata as m; print(m.version("vllm"))' 2>/dev/null || python3 -c 'import vllm; print(getattr(vllm, "__version__", ""))'`

// sharedCacheVersionCheckPy is the preflight run before vLLM starts when the
// engine version is unknown. It only needs importlib.metadata, so the check is
// cheap compared to loading torch/vLLM.
const sharedCacheVersionCheckPy = `import importlib.metadata as m, sys
v = ""
try:
    v = m.version("vllm")
except Exception:
    try:
        import vllm
        v = getattr(vllm, "__version__", "")
    except Exception as exc:
        sys.exit(f"shared KV cache: cannot determine vLLM version: {exc}")
parts = []
for p in v.split("+")[0].split("-")[0].split(".")[:3]:
    try:
        parts.append(int(p))
    except ValueError:
        parts.append(0)
while len(parts) < 3:
    parts.append(0)
if tuple(parts) < tuple(int(x) for x in "__MIN__".split(".")):
    sys.exit(f"shared KV cache requires vLLM >= __MIN__; image reports {v}")
`

// sharedCacheEngineVersionCheckScript guards cache-attached engines whose
// backend version is unknown (e.g. `latest` images). Without it an old vLLM
// fails much later with an opaque connector import error.
func sharedCacheEngineVersionCheckScript() string {
	code := strings.ReplaceAll(sharedCacheVersionCheckPy, "__MIN__", lmcache.MinEngineVersion)
	return "if command -v python3 >/dev/null 2>&1; then PY=python3; " +
		"elif command -v python >/dev/null 2>&1; then PY=python; " +
		"else echo \"shared KV cache: python not found, cannot verify vLLM version\" >&2; exit 1; fi\n" +
		"\"$PY\" -c " + shellQuoteSingle(code) + " || exit 1"
}

// probeVLLMVersion returns the vLLM version installed in the running engine.
func probeVLLMVersion(ctx context.Context, llm *models.SLLM) (string, error) {
	if llm == nil {
		return "", errors.Error("empty llm")
	}
	ctr, err := llm.GetLLMSContainer(ctx)
	if err != nil {
		return "", errors.Wrap(err, "get llm container")
	}
	if ctr == nil || strings.TrimSpace(ctr.Id) == "" {
		return "", errors.Error("llm container is not synced yet")
	}
	out, err := exec(ctx, ctr.Id, vllmVersionProbeCmd, 60)
	if err != nil {
		return "", errors.Wrap(err, "exec vllm version probe")
	}
	return lmcache.ParseProbeVersion(out)
}

// probeAndPersistVLLMBackendVersion fills sku.backend_version from the running
// engine the first time it can be detected. It is best-effort: failures are
// logged and never fail the instance.
func probeAndPersistVLLMBackendVersion(ctx context.Context, llm *models.SLLM) {
	if llm == nil || llm.IsPDRouter() || strings.TrimSpace(llm.LLMSkuId) == "" {
		return
	}
	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil || sku == nil {
		return
	}
	if strings.TrimSpace(sku.BackendVersion) != "" {
		return
	}
	version, err := probeVLLMVersion(ctx, llm)
	if err != nil || version == "" {
		log.Warningf("vllm %s: probe backend version: %v", llm.Id, err)
		return
	}
	if _, err := db.Update(sku, func() error {
		sku.BackendVersion = version
		return nil
	}); err != nil {
		log.Warningf("vllm %s: persist backend_version %s on sku %s: %v", llm.Id, version, sku.Id, err)
		return
	}
	log.Infof("vllm %s: detected backend_version %s, saved on sku %s", llm.Id, version, sku.Id)
}
