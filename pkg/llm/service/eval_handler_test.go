// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/llm/models"
)

func TestLLMEvalArtifactRoutesRequireAuth(t *testing.T) {
	app := appsrv.NewApplication("test-llm-eval-route", 1, 1, false)
	AddLLMEvalArtifactHandlers(app)

	for _, path := range []string{
		"/llm_eval_tasks/some-id/artifacts",
		"/llm_eval_tasks/some-id/artifacts/log",
		"/llm_eval_tasks/some-id/artifacts/file?path=reports/m/stub.json",
	} {
		req := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s: status = %d, want %d", path, w.Code, http.StatusUnauthorized)
		}
	}
}

func TestHandleLLMEvalArtifactsUnauthorized(t *testing.T) {
	req := httptest.NewRequest("GET", "/llm_eval_tasks/some-id/artifacts", nil)
	w := httptest.NewRecorder()
	handleLLMEvalArtifacts(context.Background(), w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no session: status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

// An artifact is addressed by a caller-supplied relative path, so the path
// check is the only thing standing between a request and another tenant's
// objects. It is tested as a boundary, not as a detail.
func TestValidateEvalArtifactRelPath(t *testing.T) {
	rejected := []string{
		"",
		"/etc/passwd",
		"..",
		"../secret",
		"reports/../../secret",
		"reports/./stub.json",
		`reports\stub.json`,
		"reports//stub.json",
		"reports/",
	}
	for _, rel := range rejected {
		if err := validateEvalArtifactRelPath(rel); err == nil {
			t.Fatalf("path %q should be rejected", rel)
		}
	}

	accepted := []string{
		"evalscope.log",
		"spec.json",
		"reports/stub-model/mmlu.json",
		"reviews/stub-model/mmlu_default.jsonl",
		"configs/task_config.yaml",
	}
	for _, rel := range accepted {
		if err := validateEvalArtifactRelPath(rel); err != nil {
			t.Fatalf("path %q should be accepted: %v", rel, err)
		}
	}
}

func TestWriteLLMEvalArtifactRejectsTraversal(t *testing.T) {
	// The task is never fetched here: the path is refused before any storage is
	// consulted, which is the property worth pinning.
	tasks := &models.SLLMEvalTask{}
	for _, rel := range []string{"../other-project/evalscope.log", "/etc/passwd", ".."} {
		w := httptest.NewRecorder()
		found, err := writeLLMEvalArtifact(context.Background(), w, httptest.NewRequest("GET", "/", nil), tasks, rel)
		if err == nil {
			t.Fatalf("path %q should be refused, found=%v", rel, found)
		}
		if found {
			t.Fatalf("path %q must not be reported as found", rel)
		}
	}
}

func TestEvalArtifactCategoryAndContentType(t *testing.T) {
	categories := map[string]string{
		"reports/stub/mmlu.json":              "report",
		"reviews/stub/mmlu_default.jsonl":     "review",
		"predictions/stub/mmlu_default.jsonl": "prediction",
		"configs/task_config.yaml":            "config",
		"logs/eval_log.log":                   "runner-log",
		"evalscope.log":                       "artifact",
		"target_snapshot.json":                "artifact",
	}
	for rel, want := range categories {
		if got := evalArtifactCategory(rel); got != want {
			t.Fatalf("category(%q) = %q, want %q", rel, got, want)
		}
	}

	types := map[string]string{
		"reports/stub/mmlu.json":          "application/json",
		"reviews/stub/mmlu_default.jsonl": "application/x-ndjson",
		"reports/report.html":             "text/html; charset=utf-8",
		"evalscope.log":                   "text/plain; charset=utf-8",
		"configs/task_config.yaml":        "text/plain; charset=utf-8",
		"artifacts/blob":                  "application/octet-stream",
	}
	for rel, want := range types {
		if got := evalArtifactContentType(rel); got != want {
			t.Fatalf("content type(%q) = %q, want %q", rel, got, want)
		}
	}
}

// A run is a directory, not a fixed set of files: which subset files exist is
// the dataset's decision. A listing that only knew three well-known names hid
// the per-sample evidence while the same endpoint could still serve it by path,
// so the UI could not link to what it had already stored.
func TestBuildLLMEvalArtifactListListsLocalTree(t *testing.T) {
	dir := t.TempDir()
	written := []string{
		"evalscope.log",
		"spec.json",
		"target_snapshot.json",
		"configs/task_config.yaml",
		"logs/eval_log.log",
		"predictions/stub/general_mcq_default.jsonl",
		"reports/report.html",
		"reports/stub/general_mcq.json",
		"reviews/stub/general_mcq_default.jsonl",
	}
	for _, rel := range written {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	// A symlink inside the run directory points wherever it likes, so it must
	// never show up as something the caller may download.
	if err := os.Symlink("/etc/shadow", filepath.Join(dir, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	task := &models.SLLMEvalTask{}
	task.WorkDir = dir
	items, err := buildLLMEvalArtifactList(context.Background(), task)
	if err != nil {
		t.Fatalf("list artifacts: %v", err)
	}
	got := make(map[string]bool, len(items))
	for _, item := range items {
		got[item.Path] = true
	}
	for _, rel := range written {
		if !got[rel] {
			t.Errorf("stored file %s is missing from the listing", rel)
		}
	}
	if got["escape"] {
		t.Error("a symlink must not be listed as an artifact")
	}

	// No workdir at all (deleted task, or a run that never got that far) is an
	// empty answer, not a server error.
	missing := &models.SLLMEvalTask{}
	missing.WorkDir = filepath.Join(dir, "gone")
	items, err = buildLLMEvalArtifactList(context.Background(), missing)
	if err != nil {
		t.Fatalf("listing a vanished workdir must not fail: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("expected no artifacts, got %v", items)
	}
}

// The listing is bounded, but bounded must still mean sorted and complete up to
// the bound, so a page never looks short for no stated reason.
func TestBuildLLMEvalArtifactListIsBounded(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < evalLocalArtifactLimit+5; i++ {
		name := filepath.Join(dir, fmt.Sprintf("predictions/stub/ds_%04d_default.jsonl", i))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	task := &models.SLLMEvalTask{}
	task.WorkDir = dir
	items, err := buildLLMEvalArtifactList(context.Background(), task)
	if err != nil {
		t.Fatalf("list artifacts: %v", err)
	}
	if len(items) != evalLocalArtifactLimit {
		t.Fatalf("listing size %d, want the bound %d", len(items), evalLocalArtifactLimit)
	}
}
