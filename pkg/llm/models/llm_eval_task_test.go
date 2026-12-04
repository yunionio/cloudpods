package models

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	_ "github.com/go-sql-driver/mysql"
	"yunion.io/x/sqlchemy"
	_ "yunion.io/x/sqlchemy/backends"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
)

// A malformed column definition does not fail a request, it panics the whole
// service at startup, after the image has been pulled and the pod scheduled.
// Column specs are resolved against a database backend, and a lazy *sql.DB is
// enough for that: no connection is attempted until a query runs.
func TestLLMEvalTaskTableSpecParses(t *testing.T) {
	if sqlchemy.GetDBWithName(sqlchemy.DefaultDB) == nil {
		conn, err := sql.Open("mysql", "preflight@tcp(127.0.0.1:1)/preflight")
		if err != nil {
			t.Fatalf("lazy db open: %v", err)
		}
		sqlchemy.SetDBWithNameBackend(conn, sqlchemy.DefaultDB, sqlchemy.MySQLBackend)
	}

	man := GetLLMEvalTaskManager()
	columns := man.TableSpec().Columns()
	if len(columns) == 0 {
		t.Fatal("no columns parsed for llm_eval_tasks_tbl")
	}
	// RegisterModelManager runs the same column validation the service runs when
	// it boots, so an illegal tag is caught the way it would panic there.
	if _, ok := db.GlobalModelManagerTables()[man.Keyword()]; !ok {
		db.RegisterModelManager(man)
	}
}

// evalNumArg reads a numeric dataset argument regardless of whether it came
// from the caller's JSON (float64) or from the server's own injection (int).
func evalNumArg(t *testing.T, entry map[string]interface{}, key string) (float64, bool) {
	t.Helper()
	value, ok := entry[key]
	if !ok {
		return 0, false
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	default:
		t.Fatalf("dataset argument %s has unexpected type %T", key, value)
		return 0, false
	}
}

func TestNormalizeEvalDatasets(t *testing.T) {
	got, err := normalizeEvalDatasets([]string{" mmlu ", "gsm8k", "mmlu", ""})
	// An empty entry is a typo, not something to drop quietly: it would come
	// back from the evaluator as an unknown dataset.
	if err == nil {
		t.Fatalf("expected an error for an empty dataset name, got %v", got)
	}

	got, err = normalizeEvalDatasets([]string{" mmlu ", "gsm8k", "mmlu"})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(got) != 2 || got[0] != "mmlu" || got[1] != "gsm8k" {
		t.Fatalf("unexpected datasets %v", got)
	}

	if _, err := normalizeEvalDatasets(nil); err == nil {
		t.Fatal("expected an error when no dataset is given")
	}

	many := make([]string, 0, evalMaxDatasets+1)
	for i := 0; i <= evalMaxDatasets; i++ {
		many = append(many, fmt.Sprintf("ds%03d", i))
	}
	if _, err := normalizeEvalDatasets(many); err == nil {
		t.Fatalf("expected an error for more than %d datasets", evalMaxDatasets)
	}
}

func TestParseEvalJudgeSpec(t *testing.T) {
	spec, err := parseEvalJudgeSpec(`{
		"strategy": "llm",
		"models": [{
			"model_id": "judge-model",
			"api_url": "http://10.0.0.5:8000/v1",
			"eval_type": "openai_api"
		}],
		"repeats": 2
	}`)
	if err != nil {
		t.Fatalf("parse judge: %v", err)
	}
	if len(spec.Models) != 1 || spec.Models[0].ModelID != "judge-model" {
		t.Fatalf("unexpected judge models %+v", spec.Models)
	}
	if spec.Strategy != "llm" || spec.Repeats != 2 {
		t.Fatalf("unexpected judge spec %+v", spec)
	}

	// A credential written next to the prompt template would be stored in
	// plaintext, unlike judge_api_key, which is sealed with the row.
	cases := map[string]string{
		"model key inline":  `{"models":[{"model_id":"j","api_key":"sk-secret"}]}`,
		"top level key":     `{"api_key":"sk-secret","models":[{"model_id":"j"}]}`,
		"odd spelling":      `{"models":[{"model_id":"j"}],"apiKey":"sk-secret"}`,
		"dashed spelling":   `{"models":[{"model_id":"j","api-key":"sk-secret"}]}`,
		"buried in args":    `{"models":[{"model_id":"j","model_args":{"api_key":"sk-secret"}}]}`,
		"key file injected": `{"models":[{"model_id":"j","api_key_file":"/etc/shadow"}]}`,
		"marker in id":      `{"models":[{"model_id":"j@@EVALSCOPE_API_KEY_FILE:/x@@"}]}`,
		"no models":         `{"strategy":"llm"}`,
		"not an object":     `[{"model_id":"j"}]`,
		"not json":          `strategy=llm`,
	}
	for name, raw := range cases {
		if _, err := parseEvalJudgeSpec(raw); err == nil {
			t.Fatalf("%s: expected an error", name)
		}
	}
}

func TestBuildEvalScopeSpec(t *testing.T) {
	input := &api.LLMEvalTaskCreateInput{
		Backend:       api.LLMEvalBackendEvalScope,
		Model:         "qwen",
		TargetUrl:     "http://10.0.0.5:8000/v1",
		Datasets:      []string{"mmlu", "gsm8k"},
		FewShotNum:    5,
		DatasetArgs:   `{"mmlu":{"few_shot_num":0}}`,
		Seed:          42,
		Repeats:       1,
		EvalBatchSize: 8,
	}
	input.Name = "eval-1"
	spec, err := buildEvalScopeSpec(input)
	if err != nil {
		t.Fatalf("build spec: %v", err)
	}
	if spec.ModelID != "qwen" {
		t.Fatalf("model id should fall back to the model name, got %q", spec.ModelID)
	}
	// A per-dataset value the user wrote by hand wins over the blanket flag.
	if got, ok := evalNumArg(t, spec.DatasetArgs["mmlu"], "few_shot_num"); !ok || got != 0 {
		t.Fatalf("explicit few_shot_num overwritten: %v", spec.DatasetArgs["mmlu"])
	}
	if got, ok := evalNumArg(t, spec.DatasetArgs["gsm8k"], "few_shot_num"); !ok || got != 5 {
		t.Fatalf("few_shot_num not injected for gsm8k: %v", spec.DatasetArgs["gsm8k"])
	}
	// No credential on a managed deployment must not become EvalScope's own
	// "EMPTY" default, which scores 0% without failing.
	if spec.ApiKey != api.LLMEvalNoAuthApiKey {
		t.Fatalf("expected the no-auth placeholder, got %q", spec.ApiKey)
	}
	if spec.ApiKeyFile != api.LLMEvalRemoteApiKeyFile {
		t.Fatalf("unexpected api key file %q", spec.ApiKeyFile)
	}
	if !spec.CollectPerf {
		t.Fatal("perf collection should default to on")
	}
	if spec.WorkDir != api.LLMEvalRemoteWorkDir+"/eval-1" {
		t.Fatalf("unexpected work dir %q", spec.WorkDir)
	}

	off := false
	input.CollectPerf = &off
	input.ApiKey = "sk-target"
	input.LocalDatasetPath = "/data/mmlu.jsonl"
	input.Judge = `{"models":[{"model_id":"judge","api_url":"http://10.0.0.6:8000/v1"}]}`
	input.JudgeApiKey = "sk-judge"
	if _, err = buildEvalScopeSpec(input); err == nil {
		t.Fatal("local_dataset_path with multiple datasets must be rejected")
	}
	input.Datasets = []string{"mmlu"}
	spec, err = buildEvalScopeSpec(input)
	if err != nil {
		t.Fatalf("build spec with judge: %v", err)
	}
	if spec.CollectPerf {
		t.Fatal("explicit --collect-perf=false should be honoured")
	}
	if spec.ApiKey != "" {
		t.Fatalf("a real key must not be carried into the persisted spec, got %q", spec.ApiKey)
	}
	if got := spec.DatasetArgs["mmlu"]["local_path"]; got != "/data/mmlu.jsonl" {
		t.Fatalf("local_path not injected: %v", spec.DatasetArgs["mmlu"])
	}

	// Image-bundled smoke set must not depend on ModelScope (no hub repo).
	smoke := *input
	smoke.Datasets = []string{"general_mcq"}
	smoke.LocalDatasetPath = ""
	smoke.DatasetArgs = ""
	smoke.Judge = ""
	smokeSpec, err := buildEvalScopeSpec(&smoke)
	if err != nil {
		t.Fatalf("build general_mcq spec: %v", err)
	}
	if got := smokeSpec.DatasetArgs["general_mcq"]["local_path"]; got != api.LLMEvalBundledDatasetLocalPath("general_mcq") {
		t.Fatalf("bundled general_mcq local_path = %v", smokeSpec.DatasetArgs["general_mcq"])
	}
	if spec.Judge == nil || spec.Judge.Models[0].ApiKeyFile != api.LLMEvalRemoteJudgeApiKeyFile {
		t.Fatalf("judge credential should be read from a file, got %+v", spec.Judge)
	}

	// A judge configured without a credential keeps no key file at all, so the
	// command cannot silently reference a file that was never written.
	input.JudgeApiKey = ""
	spec, err = buildEvalScopeSpec(input)
	if err != nil {
		t.Fatalf("build spec without judge key: %v", err)
	}
	if spec.Judge != nil && spec.Judge.Models[0].ApiKeyFile != "" {
		t.Fatalf("unexpected judge key file %q", spec.Judge.Models[0].ApiKeyFile)
	}
}

func TestValidateLLMEvalTaskInput(t *testing.T) {
	base := func() *api.LLMEvalTaskCreateInput {
		return &api.LLMEvalTaskCreateInput{
			Backend:       api.LLMEvalBackendEvalScope,
			Seed:          42,
			Repeats:       1,
			EvalBatchSize: 8,
		}
	}
	if err := validateLLMEvalTaskInput(base()); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}

	bad := base()
	bad.EvalBatchSize = 0
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for a zero batch size")
	}

	bad = base()
	bad.Repeats = evalMaxRepeats + 1
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for too many repeats")
	}

	bad = base()
	bad.FewShotNum = -1
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for a negative few_shot_num")
	}

	bad = base()
	bad.Judge = `{"models":[]}`
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for a judge with no model")
	}

	// Runner sizing: 0 means "service default" and must stay legal, because a
	// smoke run on a small host is the case the override exists for.
	bad = base()
	bad.RunnerCPU = 0
	bad.RunnerMemoryMB = 0
	if err := validateLLMEvalTaskInput(bad); err != nil {
		t.Fatalf("zero runner sizing must fall back to the default: %v", err)
	}

	bad = base()
	bad.RunnerMemoryMB = 64
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for an absurdly small runner")
	}

	bad = base()
	bad.RunnerCPU = 999
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for too many runner cpus")
	}

	bad = base()
	bad.Datasets = []string{"mmlu", "gsm8k"}
	bad.LocalDatasetPath = "/data/one.jsonl"
	if err := validateLLMEvalTaskInput(bad); err == nil {
		t.Fatal("expected an error for local_dataset_path with multiple datasets")
	}

	ok := base()
	ok.Datasets = []string{"mmlu"}
	ok.LocalDatasetPath = "/data/mmlu.jsonl"
	if err := validateLLMEvalTaskInput(ok); err != nil {
		t.Fatalf("single-dataset local_dataset_path must be accepted: %v", err)
	}
}

func TestEvalImageLabelCandidates(t *testing.T) {
	got := evalImageLabelCandidates("1.15.1-amd64")
	want := []string{"1.15.1-amd64", "1.15.1-arm64", "1.15.1-aarch64", "1.15.1"}
	if len(got) != len(want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidates = %v, want %v", got, want)
		}
	}
	got = evalImageLabelCandidates("1.15.1-arm64")
	if got[0] != "1.15.1-arm64" || got[1] != "1.15.1-amd64" {
		t.Fatalf("arm64 candidates = %v", got)
	}
	got = evalImageLabelCandidates("1.15.1")
	wantMulti := []string{"1.15.1", "1.15.1-amd64", "1.15.1-arm64", "1.15.1-aarch64"}
	if len(got) != len(wantMulti) {
		t.Fatalf("multi-arch candidates = %v, want %v", got, wantMulti)
	}
	for i := range wantMulti {
		if got[i] != wantMulti[i] {
			t.Fatalf("multi-arch candidates = %v, want %v", got, wantMulti)
		}
	}
}

// The run task reads the spec back from the row. Create validated a spec and
// stored the snapshot; a row whose eval_spec was never written must still be
// runnable, otherwise every task fails with "has no evaluator spec" before a
// single container is started.
func TestEvalScopeSpecFallsBackToSnapshot(t *testing.T) {
	input := &api.LLMEvalTaskCreateInput{
		Backend:   api.LLMEvalBackendEvalScope,
		TargetUrl: "http://127.0.0.1:18123/v1",
		Model:     "stub",
		Datasets:  []string{"general_mcq"},
	}
	input.Name = "eval-fallback"
	defaultLLMEvalTaskInput(input)
	spec, err := buildEvalScopeSpec(input)
	if err != nil {
		t.Fatalf("build spec: %v", err)
	}
	snapshot, err := spec.MarshalJSONString()
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}

	task := &SLLMEvalTask{}
	task.EvalConfigSnapshot = snapshot
	got, err := task.EvalScopeSpec()
	if err != nil {
		t.Fatalf("spec from snapshot: %v", err)
	}
	if got.Model != "stub" || len(got.Datasets) != 1 || got.Datasets[0] != "general_mcq" {
		t.Fatalf("snapshot spec mismatch: %+v", got)
	}
	if got.ApiKeyFile != api.LLMEvalRemoteApiKeyFile {
		t.Fatalf("spec lost the api key file: %+v", got)
	}

	// The executed spec wins over the snapshot: that is what records a regrade.
	runSpec := spec
	runSpec.UseCache = "/workdir/eval/20261201_120000"
	runSpec.RerunReview = true
	encoded, err := runSpec.MarshalJSONString()
	if err != nil {
		t.Fatalf("marshal run spec: %v", err)
	}
	task.EvalSpec = encoded
	got, err = task.EvalScopeSpec()
	if err != nil {
		t.Fatalf("spec from row: %v", err)
	}
	if got.UseCache != runSpec.UseCache || !got.RerunReview {
		t.Fatalf("stored spec did not win over the snapshot: %+v", got)
	}

	empty := &SLLMEvalTask{}
	if _, err := empty.EvalScopeSpec(); err == nil {
		t.Fatal("expected an error when neither spec nor snapshot is stored")
	}
}

func evalIntPtr(v int) *int { return &v }

func evalStrPtr(v string) *string { return &v }

// An edited run config must run through the spec the edit produced, not the
// spec of the run it replaced. The stored EvalSpec describes the last
// execution; the rebuild re-derives from the row's columns plus the create-
// validated snapshot, and refuses a merge the evaluator would not accept.
func TestRebuildEvalSpecForUpdate(t *testing.T) {
	create := &api.LLMEvalTaskCreateInput{
		Backend:          api.LLMEvalBackendEvalScope,
		TargetUrl:        "http://127.0.0.1:18123/v1",
		Model:            "stub",
		Datasets:         []string{"general_mcq"},
		GenerationConfig: `{"temperature":0}`,
	}
	collectPerfOff := false
	create.CollectPerf = &collectPerfOff
	create.Name = "eval-rebuild"
	defaultLLMEvalTaskInput(create)
	baseSpec, err := buildEvalScopeSpec(create)
	if err != nil {
		t.Fatalf("build base spec: %v", err)
	}
	snapshot, err := baseSpec.MarshalJSONString()
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}

	// The row still holds the pre-edit configuration.
	task := &SLLMEvalTask{}
	task.Id = "eval-task-1"
	task.Name = "eval-rebuild"
	task.Backend = api.LLMEvalBackendEvalScope
	task.TargetUrl = "http://127.0.0.1:18123/v1"
	task.Model = "stub"
	task.ModelReportId = "stub"
	task.Datasets = `["general_mcq"]`
	task.CollectPerf = &collectPerfOff
	task.Seed = 42
	task.Repeats = 1
	task.EvalBatchSize = 8
	task.EvalConfigSnapshot = snapshot

	update := api.LLMEvalTaskUpdateInput{
		Model:      evalStrPtr("qwen"),
		Datasets:   []string{"mmlu", "gsm8k"},
		FewShotNum: evalIntPtr(3),
	}
	spec, merged, err := rebuildEvalSpecForUpdate(task, &update)
	if err != nil {
		t.Fatalf("rebuild spec: %v", err)
	}
	if spec.Model != "qwen" || len(spec.Datasets) != 2 || spec.Datasets[0] != "mmlu" || spec.Datasets[1] != "gsm8k" {
		t.Fatalf("edited configuration did not reach the spec: %+v", spec)
	}
	// The report id followed the model because it was still the create default.
	if spec.ModelID != "qwen" || merged.ModelReportId != "qwen" {
		t.Fatalf("model id did not follow the edited model: %+v", spec)
	}
	// GenerationConfig has no column of its own and edits cannot change it, so
	// it must survive the rebuild from the snapshot.
	if got, ok := spec.GenerationConfig["temperature"]; !ok || got == nil {
		t.Fatalf("generation config lost in rebuild: %+v", spec.GenerationConfig)
	}
	// A create-time collect_perf choice must survive an edit that says nothing
	// about it.
	if spec.CollectPerf {
		t.Fatal("collect_perf=false did not survive the rebuild")
	}
	// The few-shot injection applies to the edited datasets.
	if got, ok := evalNumArg(t, spec.DatasetArgs["mmlu"], "few_shot_num"); !ok || got != 3 {
		t.Fatalf("few_shot_num not injected for mmlu: %v", spec.DatasetArgs["mmlu"])
	}
	if got, ok := evalNumArg(t, spec.DatasetArgs["gsm8k"], "few_shot_num"); !ok || got != 3 {
		t.Fatalf("few_shot_num not injected for gsm8k: %v", spec.DatasetArgs["gsm8k"])
	}
	// The rebuilt spec must be renderable as a command, exactly like create.
	if _, err := bench.EvalScopeRunCommand(spec); err != nil {
		t.Fatalf("rebuilt spec is not renderable: %v", err)
	}

	// A merge the evaluator would refuse is rejected before the row changes.
	tooMany := api.LLMEvalTaskUpdateInput{Repeats: evalIntPtr(99)}
	if _, _, err := rebuildEvalSpecForUpdate(task, &tooMany); err == nil {
		t.Fatal("repeats above the maximum was accepted")
	}
	badBatch := api.LLMEvalTaskUpdateInput{EvalBatchSize: evalIntPtr(257)}
	if _, _, err := rebuildEvalSpecForUpdate(task, &badBatch); err == nil {
		t.Fatal("eval_batch_size above the maximum was accepted")
	}
	// A row without a create-validated spec cannot be rebuilt.
	noSnapshot := &SLLMEvalTask{}
	noSnapshot.Id = "eval-task-2"
	if _, _, err := rebuildEvalSpecForUpdate(noSnapshot, &update); err == nil {
		t.Fatal("rebuild without a snapshot was accepted")
	}
}

// A retry that asks to re-grade from a destroyed runner does not re-grade: it
// re-infers, costs a whole run and still reports the numbers as a re-grade.
// That combination has to be refused, not softened into something else.
func TestEvalRetryPlan(t *testing.T) {
	cases := []struct {
		name            string
		reuseRunner     bool
		regradeOnly     bool
		wantReplace     bool
		wantRegrade     bool
		wantErrContains string
	}{
		{name: "fresh run", wantReplace: true},
		{name: "reuse runner", reuseRunner: true, wantReplace: false},
		{
			name:            "regrade without the runner",
			regradeOnly:     true,
			wantErrContains: "regrade_only requires reuse_runner",
		},
		{name: "regrade on the cached runner", reuseRunner: true, regradeOnly: true, wantRegrade: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			replace, regrade, err := evalRetryPlan(c.reuseRunner, c.regradeOnly)
			if c.wantErrContains != "" {
				if err == nil {
					t.Fatalf("expected an error mentioning %q", c.wantErrContains)
				}
				if !strings.Contains(err.Error(), c.wantErrContains) {
					t.Fatalf("error %q does not mention %q", err, c.wantErrContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if replace != c.wantReplace || regrade != c.wantRegrade {
				t.Fatalf("plan mismatch: replace=%v regrade=%v, want replace=%v regrade=%v",
					replace, regrade, c.wantReplace, c.wantRegrade)
			}
		})
	}
}

// A row left in a live state by a dead process is not live: the states that
// ReconcileLLMEvalTasksOnStart closes must be exactly the ones a run occupies,
// and never a terminal one whose numbers a user may already be reading.
func TestIsLLMEvalOrphanState(t *testing.T) {
	for _, state := range []string{
		api.LLMEvalStatePending, api.LLMEvalStateQueued,
		api.LLMEvalStateRunning, api.LLMEvalStateEvaluating,
	} {
		if !isLLMEvalOrphanState(state) {
			t.Errorf("state %s should be reconciled after a restart", state)
		}
	}
	for _, state := range []string{
		api.LLMEvalStateCompleted, api.LLMEvalStateStopped, api.LLMEvalStateError, "", "whatever",
	} {
		if isLLMEvalOrphanState(state) {
			t.Errorf("state %q should be left alone", state)
		}
	}
}

// A re-grade is only cheap while the container that produced the generations is
// still addressed by the row. Clearing the runner id on the way into a reused
// retry turns "re-grade" into a full re-inference that the caller pays for and
// the report cannot tell apart, so which retry keeps the id is worth pinning.
func TestEvalRetryKeepsRunner(t *testing.T) {
	cases := []struct {
		name        string
		reuseRunner bool
		regradeOnly bool
		wantKept    bool
	}{
		{name: "fresh run drops the runner", wantKept: false},
		{name: "reuse keeps the runner", reuseRunner: true, wantKept: true},
		{name: "regrade keeps the runner", reuseRunner: true, regradeOnly: true, wantKept: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			replaceRunner, _, err := evalRetryPlan(c.reuseRunner, c.regradeOnly)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			// The row keeps the runner exactly when the run is told not to
			// replace it; the two must never disagree.
			if kept := !replaceRunner; kept != c.wantKept {
				t.Fatalf("keep runner = %v, want %v", kept, c.wantKept)
			}
		})
	}
}
