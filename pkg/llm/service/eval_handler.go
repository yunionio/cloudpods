package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"yunion.io/x/jsonutils"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

// Evaluation artifacts are a directory, not a fixed set of files: EvalScope
// writes one report and one per-sample review file per subset, and which subsets
// exist is decided by the dataset. So the list endpoint reflects what is
// actually stored rather than a hardcoded kind list, and a single file is
// addressed by its relative path.

// evalLocalArtifactLimit caps one listing. A run writes one predictions and one
// reviews file per subset, so the count is decided upstream; the cap keeps a
// pathological directory from turning a page into a crawl.
const evalLocalArtifactLimit = 512

// evalInlineArtifacts are the artifacts every run has, addressed by a short
// name so a UI can link to them without knowing the run directory layout.
var evalInlineArtifacts = map[string]string{
	"log":             "evalscope.log",
	"spec":            "spec.json",
	"target-snapshot": "target_snapshot.json",
}

// evalArtifactKeyword matches the mcclient/apigateway GetSpecific unwrap key
// (singular resource keyword). Listing and query-based downloads go through
// /v1/llm_eval_tasks/<id>/artifacts without a custom gateway proxy.
const evalArtifactKeyword = "llm_eval_task"

// evalArtifactDownloadLimit caps an in-JSON download so a runaway report cannot
// pin the llm process. Streaming /artifacts/<type> remains available for larger
// files when callers talk to the llm service (or /api/s/llm) directly.
const evalArtifactDownloadLimit = 32 << 20

func AddLLMEvalArtifactHandlers(app *appsrv.Application) {
	app.AddHandler2("GET", "/llm_eval_tasks/<id>/artifacts", auth.Authenticate(handleLLMEvalArtifacts), nil, "llm_eval_task_artifacts", nil)
	app.AddHandler2("GET", "/llm_eval_tasks/<id>/artifacts/<type>", auth.Authenticate(handleLLMEvalArtifact), nil, "llm_eval_task_artifact", nil)
}

type llmEvalArtifactItem struct {
	Path     string `json:"path"`
	Filename string `json:"filename"`
	Category string `json:"category"`
	Ready    bool   `json:"ready"`
}

type llmEvalArtifactDownload struct {
	Path        string `json:"path"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
	Partial     bool   `json:"partial,omitempty"`
}

func handleLLMEvalArtifacts(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	t, ok := fetchLLMEvalTaskForArtifact(ctx, w, evalArtifactParam(ctx, "<id>"))
	if !ok {
		return
	}
	// ?type=log / ?path=reports/... keeps download on the same GetSpecific path
	// the gateway already knows (/v1/<res>/<id>/artifacts), so nested
	// /artifacts/<type> does not need a custom apigateway forwarder.
	if rel := evalArtifactDownloadRel(r); rel != "" {
		payload, found, err := readLLMEvalArtifactPayload(ctx, t, rel)
		if err != nil {
			httperrors.GeneralServerError(ctx, w, err)
			return
		}
		if !found {
			httperrors.NotFoundError(ctx, w, "artifact %s not found", rel)
			return
		}
		appsrv.SendJSON(w, jsonutils.Marshal(map[string]interface{}{
			evalArtifactKeyword: payload,
		}))
		return
	}
	items, err := buildLLMEvalArtifactList(ctx, t)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	appsrv.SendJSON(w, jsonutils.Marshal(map[string]interface{}{
		evalArtifactKeyword: map[string]interface{}{
			"artifacts":       items,
			"storage":         t.ArtifactStorage,
			"storage_message": t.ArtifactStorageMessage,
		},
	}))
}

func handleLLMEvalArtifact(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	id := evalArtifactParam(ctx, "<id>")
	kind := evalArtifactParam(ctx, "<type>")
	if kind == "" {
		httperrors.InvalidInputError(ctx, w, "missing artifact type")
		return
	}
	t, ok := fetchLLMEvalTaskForArtifact(ctx, w, id)
	if !ok {
		return
	}
	rel := resolveEvalArtifactRel(kind, r)
	if strings.TrimSpace(rel) == "" {
		httperrors.InvalidInputError(ctx, w, "missing artifact path")
		return
	}
	found, err := writeLLMEvalArtifact(ctx, w, r, t, rel)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	if !found {
		httperrors.NotFoundError(ctx, w, "artifact %s not found", rel)
	}
}

func evalArtifactDownloadRel(r *http.Request) string {
	if r == nil {
		return ""
	}
	if typ := strings.TrimSpace(evalArtifactQuery(r, "type")); typ != "" {
		return resolveEvalArtifactRel(typ, r)
	}
	if path := strings.TrimSpace(evalArtifactQuery(r, "path")); path != "" {
		return path
	}
	return ""
}

func resolveEvalArtifactRel(kind string, r *http.Request) string {
	if name, exists := evalInlineArtifacts[kind]; exists {
		return name
	}
	if kind == "file" || kind == "" {
		return evalArtifactQuery(r, "path")
	}
	// Anything else is still addressed by its relative path, which keeps
	// `.../artifacts/reports/stub/mmlu.json` unusable but
	// `.../artifacts/<name>.json` convenient.
	return kind
}

func evalArtifactParam(ctx context.Context, key string) string {
	params := appsrv.AppContextGetParams(ctx)
	if params == nil {
		return ""
	}
	return params.Params[key]
}

func evalArtifactQuery(r *http.Request, key string) string {
	if r == nil || r.URL == nil {
		return ""
	}
	return r.URL.Query().Get(key)
}

func fetchLLMEvalTaskForArtifact(
	ctx context.Context,
	w http.ResponseWriter,
	id string,
) (*models.SLLMEvalTask, bool) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return nil, false
	}
	if strings.TrimSpace(id) == "" {
		httperrors.InvalidInputError(ctx, w, "missing evaluation task id")
		return nil, false
	}
	obj, err := models.GetLLMEvalTaskManager().FetchByIdOrName(ctx, userCred, id)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return nil, false
	}
	return obj.(*models.SLLMEvalTask), true
}

func buildLLMEvalArtifactList(ctx context.Context, t *models.SLLMEvalTask) ([]llmEvalArtifactItem, error) {
	paths := make([]string, 0, 16)
	seen := make(map[string]bool)
	add := func(rel string) {
		if rel == "" || seen[rel] {
			return
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	if t.ArtifactStorage == api.LLMBenchmarkArtifactStorageMinio {
		// The bucket is the truth: a run writes an open-ended set of subset
		// files, and a column that duplicated it would drift.
		stored, err := t.ListArtifacts(ctx)
		if err != nil {
			return nil, err
		}
		for _, rel := range stored {
			add(rel)
		}
	} else {
		// Local storage: report only what is actually on disk, so the console
		// never offers a download of something already cleaned up. Which
		// subset files exist is the dataset's decision, so the whole tree is
		// listed rather than three well-known names — otherwise the
		// per-sample predictions and reviews stay invisible to a UI even
		// though the same endpoint happily serves them by path.
		for _, rel := range []string{"evalscope.log", "spec.json", "target_snapshot.json"} {
			if _, err := os.Stat(evalLocalArtifactPath(t, rel)); err == nil {
				add(rel)
			}
		}
		entries, err := evalLocalArtifactPaths(t)
		if err != nil {
			return nil, err
		}
		for _, rel := range entries {
			add(rel)
		}
		if t.RawLog != "" && !seen["evalscope.log"] {
			add("evalscope.log")
		}
	}
	items := make([]llmEvalArtifactItem, 0, len(paths))
	for _, rel := range paths {
		items = append(items, llmEvalArtifactItem{
			Path:     rel,
			Filename: filepath.Base(rel),
			Category: evalArtifactCategory(rel),
			Ready:    true,
		})
	}
	return items, nil
}

// evalArtifactCategory groups a path for display. It reads the directory
// EvalScope chose, so the grouping stays honest when upstream adds a new one.
func evalArtifactCategory(rel string) string {
	head := rel
	if idx := strings.Index(rel, "/"); idx >= 0 {
		head = rel[:idx]
	}
	switch head {
	case "reports":
		return "report"
	case "reviews":
		return "review"
	case "predictions":
		return "prediction"
	case "configs":
		return "config"
	case "logs":
		return "runner-log"
	default:
		return "artifact"
	}
}

// writeLLMEvalArtifact streams one artifact. The relative path is validated by
// the store, so a request cannot reach another project's objects.
func writeLLMEvalArtifact(
	ctx context.Context,
	w http.ResponseWriter,
	r *http.Request,
	t *models.SLLMEvalTask,
	rel string,
) (bool, error) {
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "./")
	if err := validateEvalArtifactRelPath(rel); err != nil {
		return false, httperrors.NewInputParameterError("%s", err)
	}
	store := bench.DefaultEvalArtifactStore()

	// Inline copy first: a run whose upload failed still has its log on disk,
	// and losing access to it would remove the only clue about why.
	if location := evalLocalArtifactPath(t, rel); location != "" {
		if ready, err := store.Exists(ctx, location); err != nil {
			return false, err
		} else if ready {
			setEvalArtifactHeaders(w, rel)
			http.ServeFile(w, r, location)
			return true, nil
		}
	}
	if rel == "evalscope.log" && t.RawLog != "" {
		// The stored tail is all there is once the workdir is gone. It is
		// partial, and the header says so rather than pretending otherwise.
		setEvalArtifactHeaders(w, rel)
		w.Header().Set("X-Artifact-Partial", "true")
		_, err := io.WriteString(w, t.RawLog)
		return true, err
	}
	if t.ArtifactStorage == api.LLMBenchmarkArtifactStorageMinio {
		location, err := t.ArtifactObjectURI(rel)
		if err != nil {
			return false, err
		}
		body, err := store.Open(ctx, location)
		if err != nil {
			return false, err
		}
		defer body.Close()
		setEvalArtifactHeaders(w, rel)
		_, err = io.Copy(w, body)
		return true, err
	}
	return false, nil
}

// readLLMEvalArtifactPayload loads one artifact for the keyword-wrapped JSON
// download used by apigateway GetSpecific (?type= / ?path=).
func readLLMEvalArtifactPayload(
	ctx context.Context,
	t *models.SLLMEvalTask,
	rel string,
) (*llmEvalArtifactDownload, bool, error) {
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "./")
	if err := validateEvalArtifactRelPath(rel); err != nil {
		return nil, false, httperrors.NewInputParameterError("%s", err)
	}
	store := bench.DefaultEvalArtifactStore()
	payload := &llmEvalArtifactDownload{
		Path:        rel,
		Filename:    filepath.Base(rel),
		ContentType: evalArtifactContentType(rel),
	}

	readLimited := func(r io.Reader) ([]byte, error) {
		data, err := io.ReadAll(io.LimitReader(r, evalArtifactDownloadLimit+1))
		if err != nil {
			return nil, err
		}
		if len(data) > evalArtifactDownloadLimit {
			return nil, httperrors.NewTooLargeEntityError(
				"artifact %s exceeds %d bytes; use streaming /artifacts/<type>",
				rel, evalArtifactDownloadLimit,
			)
		}
		return data, nil
	}
	fill := func(data []byte, partial bool) *llmEvalArtifactDownload {
		payload.Partial = partial
		if utf8.Valid(data) && !bytes.Contains(data, []byte{0}) {
			payload.Encoding = "utf-8"
			payload.Content = string(data)
			return payload
		}
		payload.Encoding = "base64"
		payload.Content = base64.StdEncoding.EncodeToString(data)
		return payload
	}

	if location := evalLocalArtifactPath(t, rel); location != "" {
		if ready, err := store.Exists(ctx, location); err != nil {
			return nil, false, err
		} else if ready {
			f, err := os.Open(location)
			if err != nil {
				return nil, false, err
			}
			defer f.Close()
			data, err := readLimited(f)
			if err != nil {
				return nil, false, err
			}
			return fill(data, false), true, nil
		}
	}
	if rel == "evalscope.log" && t.RawLog != "" {
		return fill([]byte(t.RawLog), true), true, nil
	}
	if t.ArtifactStorage == api.LLMBenchmarkArtifactStorageMinio {
		location, err := t.ArtifactObjectURI(rel)
		if err != nil {
			return nil, false, err
		}
		body, err := store.Open(ctx, location)
		if err != nil {
			return nil, false, err
		}
		defer body.Close()
		data, err := readLimited(body)
		if err != nil {
			return nil, false, err
		}
		return fill(data, false), true, nil
	}
	return nil, false, nil
}

func evalLocalArtifactPath(t *models.SLLMEvalTask, rel string) string {
	if strings.TrimSpace(t.WorkDir) == "" {
		return ""
	}
	return filepath.Join(t.WorkDir, filepath.FromSlash(rel))
}

// evalLocalArtifactPaths lists a finished run's directory. EvalScope decides
// how many subset files a dataset produces, so the count is unbounded
// upstream; evalLocalArtifactLimit bounds what one request may return, and a
// truncated listing is still useful while a silently short one is not.
func evalLocalArtifactPaths(t *models.SLLMEvalTask) ([]string, error) {
	root := strings.TrimSpace(t.WorkDir)
	if root == "" {
		return nil, nil
	}
	rels := make([]string, 0, 16)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				// The workdir is removed when the task is deleted; an empty
				// listing is the honest answer, not a 500.
				return filepath.SkipDir
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			// A symlink inside a run directory points somewhere the request
			// was never allowed to read.
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if validateEvalArtifactRelPath(rel) != nil {
			return nil
		}
		rels = append(rels, rel)
		if len(rels) >= evalLocalArtifactLimit {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return rels, nil
}

func validateEvalArtifactRelPath(rel string) error {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return fmt.Errorf("invalid artifact path")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("invalid artifact path")
		}
	}
	return nil
}

func setEvalArtifactHeaders(w http.ResponseWriter, rel string) {
	w.Header().Set("Content-Type", evalArtifactContentType(rel))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(rel)))
}

func evalArtifactContentType(rel string) string {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".json":
		return "application/json"
	case ".jsonl":
		return "application/x-ndjson"
	case ".html":
		return "text/html; charset=utf-8"
	case ".csv":
		return "text/csv"
	case ".yaml", ".yml", ".log", ".txt", ".md":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
