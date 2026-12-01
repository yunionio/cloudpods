#!/usr/bin/env python3
# Copyright 2019 Yunion
#
# Prefetch the P1 EvalScope catalog into the ModelScope snapshot cache so the
# runner image can evaluate without contacting ModelScope/Hugging Face at run
# time. EvalScope's DatasetHub resolves offline via:
#   snapshot_download(..., repo_type="dataset", local_files_only=True)
#
# Keep this list aligned with dashboard EVAL_DATASETS (except general_mcq, which
# ships as a bundled jsonl under /opt/evalscope/datasets).

from __future__ import annotations

import os
import sys
import time

# Catalog name -> ModelScope / HF dataset id used by the matching adapter's
# BenchmarkMeta.dataset_id (first entry).
CATALOG_DATASETS = [
    ("mmlu", "cais/mmlu"),
    ("mmlu_pro", "TIGER-Lab/MMLU-Pro"),
    ("ceval", "evalscope/ceval"),
    ("cmmlu", "evalscope/cmmlu"),
    ("gsm8k", "AI-ModelScope/gsm8k"),
    ("math_500", "AI-ModelScope/MATH-500"),
    ("gpqa_diamond", "AI-ModelScope/gpqa_diamond"),
    ("ifeval", "opencompass/ifeval"),
    ("hellaswag", "evalscope/hellaswag"),
    ("boolq", "google/boolq"),
    ("longbench_v2", "ZhipuAI/LongBench-v2"),
]


def main() -> int:
    # Leave MODELSCOPE_CACHE unset so the cache lands under $HOME/.cache/modelscope,
    # which is exactly where EvalScope's offline snapshot lookup looks.
    from modelscope.hub.snapshot_download import snapshot_download

    failed: list[tuple[str, str]] = []
    for name, dataset_id in CATALOG_DATASETS:
        started = time.time()
        print(f"prefetch {name} ({dataset_id}) ...", flush=True)
        try:
            path = snapshot_download(dataset_id, repo_type="dataset")
        except Exception as exc:  # noqa: BLE001 - surface every hub failure
            print(f"FAIL {name}: {exc}", flush=True)
            failed.append((name, str(exc)))
            continue
        elapsed = time.time() - started
        size = 0
        for root, _, files in os.walk(path):
            for filename in files:
                size += os.path.getsize(os.path.join(root, filename))
        print(
            f"OK {name} -> {path} ({size / (1024 * 1024):.1f} MiB, {elapsed:.1f}s)",
            flush=True,
        )

    if failed:
        print("prefetch failed:", file=sys.stderr)
        for name, err in failed:
            print(f"  {name}: {err}", file=sys.stderr)
        return 1

    # Smoke the offline path EvalScope uses at runtime.
    from evalscope.api.dataset.hub import _try_modelscope_cached_snapshot

    for name, dataset_id in CATALOG_DATASETS:
        snap = _try_modelscope_cached_snapshot(dataset_id)
        if not snap or not os.path.isdir(snap):
            print(f"offline resolve failed for {name} ({dataset_id})", file=sys.stderr)
            return 1
        print(f"offline-ok {name} -> {snap}", flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
