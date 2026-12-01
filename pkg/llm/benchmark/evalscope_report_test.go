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

package benchmark

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

const evalScopeTestData = "testdata/evalscope"

// TestParseEvalScopeRunPass checks the happy path against the real artifact of
// an EvalScope 1.15.1 run against a stub OpenAI endpoint: 4 questions, the stub
// always answers B, 2 of them are actually B.
func TestParseEvalScopeRunPass(t *testing.T) {
	report := parseEvalScopeFixture(t, "run_pass")

	if report.RunID != "run_pass" {
		t.Fatalf("run id = %q, want run_pass", report.RunID)
	}
	if report.ModelName != "stub" {
		t.Fatalf("model = %q, want stub", report.ModelName)
	}
	if report.DatasetNum != 1 || len(report.Datasets) != 1 {
		t.Fatalf("dataset num = %d/%d, want 1", report.DatasetNum, len(report.Datasets))
	}

	dataset := report.Datasets[0]
	if dataset.Dataset != "general_mcq" {
		t.Fatalf("dataset = %q, want general_mcq", dataset.Dataset)
	}
	if dataset.DatasetPrettyName != "General-MCQ" {
		t.Fatalf("pretty name = %q, want General-MCQ", dataset.DatasetPrettyName)
	}
	if dataset.SchemaVersion != 2 {
		t.Fatalf("schema version = %d, want 2", dataset.SchemaVersion)
	}
	if dataset.PrimaryMetric != "accuracy" {
		t.Fatalf("primary metric = %q, want accuracy", dataset.PrimaryMetric)
	}
	assertScore(t, "score", dataset.Score, 0.5)
	if dataset.Num != 4 || dataset.ReviewTotal != 4 {
		t.Fatalf("num/reviews = %d/%d, want 4/4", dataset.Num, dataset.ReviewTotal)
	}
	if dataset.Requested != 4 || dataset.Succeeded != 4 || dataset.Errored != 0 || dataset.Incomplete {
		t.Fatalf("execution summary = %+v, want 4/4/0/false", dataset)
	}
	if dataset.ExtractionBase != 4 || dataset.ExtractionEmpty != 0 {
		t.Fatalf("extraction = %d/%d, want 4/0", dataset.ExtractionBase, dataset.ExtractionEmpty)
	}
	assertScore(t, "extraction failure rate", dataset.ExtractionFailureRate, 0)
	if dataset.JudgeUsed {
		t.Fatal("judge_used = true, want false for a rule-graded benchmark")
	}

	if len(dataset.Metrics) != 1 {
		t.Fatalf("metrics = %d, want 1", len(dataset.Metrics))
	}
	metric := dataset.Metrics[0]
	if metric.Name != "accuracy" || !metric.Primary {
		t.Fatalf("metric = %+v, want primary accuracy", metric)
	}
	if metric.Num != 4 || metric.NumCorrect != 2 {
		t.Fatalf("metric num/correct = %d/%d, want 4/2", metric.Num, metric.NumCorrect)
	}
	if metric.Kind != "quality" || metric.Direction != "higher_is_better" || metric.DisplayKind != "percent" {
		t.Fatalf("metric semantics = %+v, want quality/higher_is_better/percent", metric)
	}
	if len(metric.Subsets) != 1 || metric.Subsets[0].Name != "default" {
		t.Fatalf("subsets = %+v, want one default subset", metric.Subsets)
	}
	assertScore(t, "subset score", metric.Subsets[0].Score, 0.5)

	// Perf side-car: capability runs also carry per-request latency, which is
	// how a capability task can be told apart from a stuck one.
	if report.TotalInputTokens != 40 || report.TotalOutputTokens != 24 {
		t.Fatalf("tokens = %d/%d, want 40/24", report.TotalInputTokens, report.TotalOutputTokens)
	}
	if report.AvgLatencySeconds <= 0 {
		t.Fatalf("avg latency = %v, want > 0", report.AvgLatencySeconds)
	}
	if report.AvgOutputTokensPerSecond <= 0 {
		t.Fatalf("avg tps = %v, want > 0", report.AvgOutputTokensPerSecond)
	}
	if report.ScoredTotal != 4 {
		t.Fatalf("scored total = %d, want 4", report.ScoredTotal)
	}
}

// TestParseEvalScopeRunExtractionFailed is the regression that motivated the
// whole extraction accounting. Both fixtures come from the same stub answering
// every question with the correct letter; the only difference is phrasing. The
// non-conforming wording yields extracted_prediction == "" and therefore a
// score of 0, which is indistinguishable from a broken model unless the
// extraction rate is reported next to the score.
func TestParseEvalScopeRunExtractionFailed(t *testing.T) {
	pass := parseEvalScopeFixture(t, "run_pass")
	bad := parseEvalScopeFixture(t, "run_extraction_failed")

	passDataset, badDataset := pass.Datasets[0], bad.Datasets[0]
	assertScore(t, "conforming score", passDataset.Score, 0.5)
	assertScore(t, "non-conforming score", badDataset.Score, 0)

	if badDataset.Succeeded != 4 || badDataset.Errored != 0 {
		t.Fatalf("bad run execution summary = %+v, want 4 succeeded / 0 errored", badDataset)
	}
	if badDataset.StatusFailed != 0 {
		t.Fatalf("status failed = %d, want 0: the grader worked, the extractor did not", badDataset.StatusFailed)
	}
	if badDataset.ExtractionBase != 4 || badDataset.ExtractionEmpty != 4 {
		t.Fatalf("extraction = %d/%d, want 4/4", badDataset.ExtractionBase, badDataset.ExtractionEmpty)
	}
	assertScore(t, "extraction failure rate", badDataset.ExtractionFailureRate, 1.0)
	assertScore(t, "run extraction failure rate", bad.ExtractionFailureRate, 1.0)

	// The point of the pair: a 0% score with a 100% extraction failure rate is
	// a harness bug, and nothing in the score itself says so.
	if bad.AverageScore == 0 && pass.AverageScore == 0 {
		t.Fatal("both fixtures scored 0, the fixtures no longer exercise the difference")
	}
	if bad.Message != "" && !strings.Contains(bad.Message, "excluded") {
		t.Fatalf("unexpected message %q", bad.Message)
	}
}

func TestParseEvalScopeRunPathsRecorded(t *testing.T) {
	report := parseEvalScopeFixture(t, "run_pass")
	dataset := report.Datasets[0]
	for name, path := range map[string]string{
		"report":      dataset.ReportPath,
		"reviews":     dataset.ReviewsPath,
		"predictions": dataset.PredictionsPath,
	} {
		if path == "" {
			t.Fatalf("%s path empty", name)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("%s path %s: %v", name, path, err)
		}
	}
	if !strings.HasSuffix(dataset.ReviewsPath, "general_mcq_default.jsonl") {
		t.Fatalf("reviews path = %q", dataset.ReviewsPath)
	}
}

func TestFindEvalScopeRunDirPicksNewestRunWithReports(t *testing.T) {
	root := filepath.Join(t.TempDir(), "outputs")
	for _, name := range []string{"20260101_000000", "20260102_000000", "20260103_000000"} {
		if err := os.MkdirAll(filepath.Join(root, name, "reports"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A directory that was created but never produced reports must not win.
	if err := os.MkdirAll(filepath.Join(root, "20260104_000000", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := FindEvalScopeRunDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "20260103_000000" {
		t.Fatalf("run dir = %q, want 20260103_000000", got)
	}

	// The run directory itself is accepted too, which is what the task layer
	// passes after it has already resolved the timestamp.
	if got, err := FindEvalScopeRunDir(got); err != nil || got != filepath.Join(root, "20260103_000000") {
		t.Fatalf("re-resolve = %q, %v", got, err)
	}
}

func TestFindEvalScopeRunDirNoRuns(t *testing.T) {
	if _, err := FindEvalScopeRunDir(t.TempDir()); err == nil {
		t.Fatal("want error for an output root without runs")
	}
}

func TestFindEvalScopeRunDirSkipsPreflightWhenRootHasReports(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{
		filepath.Join(root, "preflight", "reports"),
		filepath.Join(root, "reports", "stub"),
	} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := FindEvalScopeRunDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Fatalf("run dir = %q, want the workdir root with the full-run reports/", got)
	}
}

func TestParseEvalScopeRunRejectsUnknownSchema(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	path := filepath.Join(runDir, "reports", "stub", "general_mcq.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["schema_version"] = 3
	rewritten, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, rewritten, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEvalScopeRun(runDir); err == nil {
		t.Fatal("want error for an unknown report schema")
	} else if !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("error = %v, want it to name schema_version", err)
	}
}

func TestParseEvalScopeRunNoReports(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	if err := os.RemoveAll(filepath.Join(runDir, "reports")); err != nil {
		t.Fatal(err)
	}
	// A silently empty report is worse than an error: it is indistinguishable
	// from a model that answered everything wrong once it reaches a chart.
	if _, err := ParseEvalScopeRun(runDir); err == nil {
		t.Fatal("want error when no report json exists")
	}
}

func TestParseEvalScopeRunMissingReviews(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	if err := os.RemoveAll(filepath.Join(runDir, "reviews")); err != nil {
		t.Fatal(err)
	}
	report, err := ParseEvalScopeRun(runDir)
	if err != nil {
		t.Fatal(err)
	}
	dataset := report.Datasets[0]
	if dataset.ReviewTotal != 0 {
		t.Fatalf("review total = %d, want 0", dataset.ReviewTotal)
	}
	if !strings.Contains(dataset.Message, "reviews") {
		t.Fatalf("message = %q, want it to disclose the missing reviews", dataset.Message)
	}
	// The score itself is still trustworthy because it comes from reports/.
	assertScore(t, "score", dataset.Score, 0.5)
}

// TestParseEvalScopeReviewsExcludeGraderFailures feeds the parser a run whose
// grader blew up on part of the samples. Those samples must leave the
// denominator instead of being averaged in as wrong answers.
func TestParseEvalScopeReviewsExcludeGraderFailures(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	reviews := filepath.Join(runDir, "reviews", "stub", "general_mcq_default.jsonl")
	lines := []string{
		evalScopeReviewJSON(0, "success", "B", "答案：B", 1),
		evalScopeReviewJSON(1, "error", "", "答案：C", 0),
		evalScopeReviewJSON(2, "success", "D", "答案：D", 1),
		evalScopeReviewJSON(3, "success", "", "I do not know", 0),
	}
	if err := os.WriteFile(reviews, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := ParseEvalScopeRun(runDir)
	if err != nil {
		t.Fatal(err)
	}
	dataset := report.Datasets[0]
	if dataset.ReviewTotal != 4 {
		t.Fatalf("review total = %d, want 4", dataset.ReviewTotal)
	}
	if dataset.StatusFailed != 1 {
		t.Fatalf("status failed = %d, want 1", dataset.StatusFailed)
	}
	if report.ScoredTotal != 3 {
		t.Fatalf("scored total = %d, want 3", report.ScoredTotal)
	}
	// The empty prediction is an extraction miss, not a grader failure, so it
	// counts against extraction but not against status_failed.
	if dataset.ExtractionBase != 3 || dataset.ExtractionEmpty != 1 {
		t.Fatalf("extraction = %d/%d, want 3/1", dataset.ExtractionBase, dataset.ExtractionEmpty)
	}
	assertScore(t, "extraction failure rate", dataset.ExtractionFailureRate, 1.0/3.0)
	if !strings.Contains(report.Message, "excluded") {
		t.Fatalf("message = %q, want it to disclose the excluded samples", report.Message)
	}
}

// TestParseEvalScopeReviewsMatchLongestDataset guards the file-to-dataset
// resolution. Sample files are named <dataset>_<subset>.jsonl and dataset names
// contain underscores, so "general_mcq_extra_default.jsonl" must belong to
// general_mcq_extra when that dataset has its own report, and to no dataset at
// all when it does not. A plain prefix match would silently credit the shorter
// name with the longer dataset's samples.
func TestParseEvalScopeReviewsMatchDatasetPrefix(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	reports := filepath.Join(runDir, "reports", "stub")
	reviews := filepath.Join(runDir, "reviews", "stub")

	source, err := os.ReadFile(filepath.Join(reports, "general_mcq.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(source, &doc); err != nil {
		t.Fatal(err)
	}
	doc["dataset_name"] = "general_mcq_extra"
	doc["name"] = "stub@general_mcq_extra"
	encoded, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reports, "general_mcq_extra.json"), encoded, 0o644); err != nil {
		t.Fatal(err)
	}

	writeReviews := func(name string, lines ...string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(reviews, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeReviews("general_mcq_extra_default.jsonl",
		evalScopeReviewJSON(0, "success", "A", "答案：A", 1),
		evalScopeReviewJSON(1, "success", "A", "答案：A", 1),
	)
	// Nobody reports this dataset: an orphan, not a subset of general_mcq.
	writeReviews("zzz_unreported_default.jsonl",
		evalScopeReviewJSON(0, "success", "A", "答案：A", 1),
	)

	report, err := ParseEvalScopeRun(runDir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, dataset := range report.Datasets {
		got[dataset.Dataset] = dataset.ReviewTotal
	}
	if got["general_mcq"] != 4 {
		t.Fatalf("general_mcq reviews = %d, want 4", got["general_mcq"])
	}
	if got["general_mcq_extra"] != 2 {
		t.Fatalf("general_mcq_extra reviews = %d, want 2", got["general_mcq_extra"])
	}
	if !strings.Contains(report.Message, "zzz_unreported_default.jsonl") {
		t.Fatalf("message = %q, want it to disclose the orphan review file", report.Message)
	}
}

func TestParseEvalScopeRunRejectsCorruptReview(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	reviews := filepath.Join(runDir, "reviews", "stub", "general_mcq_default.jsonl")
	if err := os.WriteFile(reviews, []byte("{\"index\": 0, \"broken\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEvalScopeRun(runDir); err == nil {
		t.Fatal("want error on a malformed review line")
	}
}

func TestParseEvalScopeDatasetReportStandalone(t *testing.T) {
	path := filepath.Join(evalScopeTestData, "run_pass", "reports", "stub", "general_mcq.json")
	dataset, err := ParseEvalScopeDatasetReport(path)
	if err != nil {
		t.Fatal(err)
	}
	assertScore(t, "score", dataset.Score, 0.5)
	if dataset.ModelName != "stub" || dataset.Dataset != "general_mcq" {
		t.Fatalf("dataset = %+v", dataset)
	}
	if dataset.IsZero() {
		t.Fatal("IsZero = true for a parsed report")
	}
	empty := &api.LLMEvalDatasetReport{}
	if !empty.IsZero() {
		t.Fatal("IsZero = false for an empty report")
	}
}

func TestParseEvalScopeRunMixedModelsRejected(t *testing.T) {
	runDir := copyEvalScopeFixture(t, "run_pass")
	src := filepath.Join(runDir, "reports", "stub", "general_mcq.json")
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["model_name"] = "other"
	doc["dataset_name"] = "other_bench"
	rewritten, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(runDir, "reports", "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "reports", "other", "other_bench.json"), rewritten, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseEvalScopeRun(runDir); err == nil {
		t.Fatal("want error when one run reports two models")
	}
}

func assertScore(t *testing.T, name string, got, want float64) {
	t.Helper()
	tolerance := 1e-9
	if want < 0 {
		tolerance = -tolerance
	}
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	if diff > tolerance {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

func parseEvalScopeFixture(t *testing.T, name string) *api.LLMEvalTaskReport {
	t.Helper()
	report, err := ParseEvalScopeRun(filepath.Join(evalScopeTestData, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	if report.IsZero() {
		t.Fatalf("parse %s produced an empty report", name)
	}
	return report
}

// copyEvalScopeFixture gives a test a private, mutable copy of a fixture run.
func copyEvalScopeFixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join(evalScopeTestData, name)
	dst := filepath.Join(t.TempDir(), name)
	if err := copyEvalScopeTree(src, dst); err != nil {
		t.Fatalf("copy fixture %s: %v", name, err)
	}
	return dst
}

func copyEvalScopeTree(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		from := filepath.Join(src, entry.Name())
		to := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyEvalScopeTree(from, to); err != nil {
				return err
			}
			continue
		}
		raw, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.WriteFile(to, raw, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// evalScopeReviewJSON builds one reviews/*.jsonl line in the shape EvalScope
// 1.15.1 emits for a rule-graded benchmark.
func evalScopeReviewJSON(index int, status, extracted, prediction string, accuracy float64) string {
	line := map[string]any{
		"index":  index,
		"target": []string{"B"},
		"sample_score": map[string]any{
			"score": map[string]any{
				"value":                map[string]any{"accuracy": accuracy},
				"status":               status,
				"extracted_prediction": extracted,
				"prediction":           prediction,
				"main_score_name":      "accuracy",
			},
			"sample_id":        index,
			"group_id":         index,
			"generation_index": 0,
			"sample_metadata":  map[string]any{"id": "q1"},
		},
	}
	encoded, err := json.Marshal(line)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
