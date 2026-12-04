package benchmark

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// EvalScope writes one timestamped run directory per invocation:
//
//	<root>/<YYYYMMDD_HHMMSS>/
//	  configs/task_config.yaml            full task config, api_key masked upstream
//	  logs/eval_log.log
//	  predictions/<model>/<dataset>_<subset>.jsonl   raw model output (cacheable)
//	  reviews/<model>/<dataset>_<subset>.jsonl       per-sample judgement
//	  reports/<model>/<dataset>.json                 aggregated metrics
//	  reports/report.html
//
// predictions/ and reviews/ are deliberately separate stages: a grader or
// extractor change can be re-run over cached predictions without spending a
// single new model call. Parsers here keep that separation intact.

const (
	evalScopeReportsDir     = "reports"
	evalScopeReviewsDir     = "reviews"
	evalScopePredictionsDir = "predictions"
	evalScopeLogsDir        = "logs"
)

type evalScopeMetricIdentity struct {
	Name        string          `json:"name"`
	Aggregation string          `json:"aggregation"`
	Dimensions  json.RawMessage `json:"dimensions"`
}

type evalScopeSubsetScore struct {
	Name        string          `json:"name"`
	Score       float64         `json:"score"`
	Num         int             `json:"num"`
	NumCorrect  int             `json:"num_correct"`
	Metadata    json.RawMessage `json:"metadata"`
	IsAggregate bool            `json:"is_aggregate"`
}

type evalScopeCategory struct {
	Name       json.RawMessage        `json:"name"` // a list in schema v2
	Num        int                    `json:"num"`
	NumCorrect int                    `json:"num_correct"`
	Score      float64                `json:"score"`
	MacroScore float64                `json:"macro_score"`
	Subsets    []evalScopeSubsetScore `json:"subsets"`
}

type evalScopeSemantics struct {
	SemanticID  string `json:"semantic_id"`
	MetricName  string `json:"metric_name"`
	Kind        string `json:"kind"`
	Direction   string `json:"direction"`
	DisplayKind string `json:"display_kind"`
}

type evalScopeMetric struct {
	Identity   evalScopeMetricIdentity `json:"identity"`
	LegacyName *string                 `json:"legacy_name"`
	Num        int                     `json:"num"`
	NumCorrect int                     `json:"num_correct"`
	Score      float64                 `json:"score"`
	MacroScore float64                 `json:"macro_score"`
	Categories []evalScopeCategory     `json:"categories"`
	Semantics  evalScopeSemantics      `json:"semantics"`
}

type evalScopePerfSummary struct {
	NSamples   int                `json:"n_samples"`
	Latency    map[string]float64 `json:"latency"`
	Throughput struct {
		AvgOutputTps float64 `json:"avg_output_tps"`
		AvgReqPs     float64 `json:"avg_req_ps"`
	} `json:"throughput"`
	Usage struct {
		TotalInputTokens  int64 `json:"total_input_tokens"`
		TotalOutputTokens int64 `json:"total_output_tokens"`
		TotalTokensCount  int64 `json:"total_tokens_count"`
	} `json:"usage"`
}

type evalScopeExecutionSummary struct {
	Requested  int  `json:"requested"`
	Succeeded  int  `json:"succeeded"`
	Errored    int  `json:"errored"`
	Incomplete bool `json:"incomplete"`
	Subsets    map[string]struct {
		Requested int `json:"requested"`
		Succeeded int `json:"succeeded"`
		Errored   int `json:"errored"`
	} `json:"subsets"`
}

type evalScopeReportFile struct {
	SchemaVersion         int               `json:"schema_version"`
	Name                  string            `json:"name"`
	DatasetName           string            `json:"dataset_name"`
	DatasetPrettyName     string            `json:"dataset_pretty_name"`
	ModelName             string            `json:"model_name"`
	Metrics               []evalScopeMetric `json:"metrics"`
	PrimaryMetricIdentity *struct {
		Name        string `json:"name"`
		Aggregation string `json:"aggregation"`
	} `json:"primary_metric_identity"`
	PrimaryMetricUnavailableReason *string         `json:"primary_metric_unavailable_reason"`
	JudgeSummary                   json.RawMessage `json:"judge_summary"`
	PerfMetrics                    struct {
		Summary evalScopePerfSummary `json:"summary"`
	} `json:"perf_metrics"`
	ExecutionSummary evalScopeExecutionSummary `json:"execution_summary"`
	Num              int                       `json:"num"`
}

type evalScopeReviewScore struct {
	Value               map[string]json.RawMessage `json:"value"`
	Status              string                     `json:"status"`
	JudgeSummary        json.RawMessage            `json:"judge_summary"`
	ExtractedPrediction string                     `json:"extracted_prediction"`
	Prediction          string                     `json:"prediction"`
	Explanation         *string                    `json:"explanation"`
	MainScoreName       string                     `json:"main_score_name"`
}

type evalScopeReviewLine struct {
	Index       int             `json:"index"`
	Target      json.RawMessage `json:"target"`
	SampleScore struct {
		Score           evalScopeReviewScore       `json:"score"`
		SampleID        int                        `json:"sample_id"`
		GroupID         int                        `json:"group_id"`
		GenerationIndex *int                       `json:"generation_index"`
		SampleMetadata  map[string]json.RawMessage `json:"sample_metadata"`
	} `json:"sample_score"`
}

// evalScopeReviewStats is the per-sample judgement tally for one dataset.
type evalScopeReviewStats struct {
	ReviewTotal     int
	StatusFailed    int
	ExtractionBase  int
	ExtractionEmpty int
	JudgeUsed       bool
}

// FindEvalScopeRunDir returns the newest run directory under root. EvalScope
// names run directories with a lexicographically sortable timestamp, so the
// greatest name that actually contains a reports/ subtree is the run to read.
func FindEvalScopeRunDir(root string) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", fmt.Errorf("read evalscope output root %s: %w", root, err)
	}
	candidates := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		// The one-sample probe is copied under workDir/preflight/. Treating it
		// as a candidate would beat a flattened full-run reports/ at the root
		// (or an older timestamp) and publish the probe score as the result.
		if name == "preflight" {
			continue
		}
		reports := filepath.Join(root, name, evalScopeReportsDir)
		if info, err := os.Stat(reports); err == nil && info.IsDir() {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		// root may already be the run directory itself (copy flattens into
		// workDir/reports when pulling from the container).
		if info, err := os.Stat(filepath.Join(root, evalScopeReportsDir)); err == nil && info.IsDir() {
			return root, nil
		}
		return "", fmt.Errorf("no evalscope run directory with reports/ under %s", root)
	}
	sort.Strings(candidates)
	return filepath.Join(root, candidates[len(candidates)-1]), nil
}

// ParseEvalScopeRun reads one run directory into an aggregated report.
//
// It is deliberately strict: a missing or unparsable report is an error rather
// than a zero score, because a silently empty report is indistinguishable from
// "the model is terrible" once it reaches a chart.
func ParseEvalScopeRun(runDir string) (*api.LLMEvalTaskReport, error) {
	modelDirs, err := filepath.Glob(filepath.Join(runDir, evalScopeReportsDir, "*"))
	if err != nil {
		return nil, fmt.Errorf("glob evalscope reports: %w", err)
	}
	sort.Strings(modelDirs)

	ret := &api.LLMEvalTaskReport{RunID: filepath.Base(runDir)}
	orphanReviews := make([]string, 0)
	for _, modelDir := range modelDirs {
		info, err := os.Stat(modelDir)
		if err != nil || !info.IsDir() {
			continue
		}
		paths, err := filepath.Glob(filepath.Join(modelDir, "*.json"))
		if err != nil {
			return nil, fmt.Errorf("glob evalscope reports: %w", err)
		}
		sort.Strings(paths)
		reports := make([]evalScopeParsedReport, 0, len(paths))
		for _, path := range paths {
			if filepath.Base(path) == "report.html" {
				continue
			}
			report, err := parseEvalScopeReportFile(path)
			if err != nil {
				return nil, err
			}
			stem := strings.TrimSuffix(filepath.Base(path), ".json")
			names := []string{stem}
			if report.Dataset != stem {
				names = append(names, report.Dataset)
			}
			reports = append(reports, evalScopeParsedReport{report: report, names: names})
		}
		if len(reports) == 0 {
			continue
		}
		model := filepath.Base(modelDir)
		orphans, err := attachEvalScopeSampleFiles(runDir, model, reports)
		if err != nil {
			return nil, err
		}
		orphanReviews = append(orphanReviews, orphans...)
		for _, parsed := range reports {
			report := parsed.report
			if report.ModelName != "" && report.ModelName != model {
				return nil, fmt.Errorf(
					"evalscope report %s claims model %q but sits under reports/%s",
					report.ReportPath, report.ModelName, model,
				)
			}
			if ret.ModelName != "" && ret.ModelName != model {
				// One task evaluates one model under test. Averaging two
				// models into one score would be a fabrication, so refuse
				// instead: point the task at a fresh --work-dir.
				return nil, fmt.Errorf(
					"mixed models in one run %s: %s and %s (use a distinct --work-dir per model)",
					runDir, ret.ModelName, model,
				)
			}
			ret.ModelName = model
			ret.Datasets = append(ret.Datasets, *report)
		}
	}
	if len(ret.Datasets) == 0 {
		return nil, fmt.Errorf("no evalscope report json found under %s", filepath.Join(runDir, evalScopeReportsDir))
	}
	if len(orphanReviews) > 0 {
		// Reviews exist that no report claims: a dataset that died before
		// aggregating. Say so instead of reporting a clean run.
		ret.Message = joinEvalScopeMessage(ret.Message, fmt.Sprintf(
			"%d review file(s) matched no dataset report: %s",
			len(orphanReviews), strings.Join(orphanReviews, ", "),
		))
	}
	summarizeEvalScopeRun(ret)
	return ret, nil
}

func parseEvalScopeReportFile(path string) (*api.LLMEvalDatasetReport, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read evalscope report %s: %w", path, err)
	}
	var file evalScopeReportFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("decode evalscope report %s: %w", path, err)
	}
	if file.SchemaVersion != 2 {
		return nil, fmt.Errorf(
			"evalscope report %s: unsupported schema_version %d (expected 2; pin the runner image)",
			path, file.SchemaVersion,
		)
	}
	dataset := file.DatasetName
	if dataset == "" {
		dataset = strings.TrimSuffix(filepath.Base(path), ".json")
	}

	ret := &api.LLMEvalDatasetReport{
		Dataset:           dataset,
		DatasetPrettyName: file.DatasetPrettyName,
		ModelName:         file.ModelName,
		SchemaVersion:     file.SchemaVersion,
		Requested:         file.ExecutionSummary.Requested,
		Succeeded:         file.ExecutionSummary.Succeeded,
		Errored:           file.ExecutionSummary.Errored,
		Incomplete:        file.ExecutionSummary.Incomplete,
		Num:               file.Num,
		ReportPath:        path,
	}
	if file.ExecutionSummary.Requested == 0 {
		ret.Num = file.Num
	}
	if file.PerfMetrics.Summary.NSamples > ret.Num {
		ret.Num = file.PerfMetrics.Summary.NSamples
	}

	primary := ""
	if file.PrimaryMetricIdentity != nil {
		primary = file.PrimaryMetricIdentity.Name
	}
	for i := range file.Metrics {
		metric := &file.Metrics[i]
		name := metric.Identity.Name
		if name == "" {
			name = metric.Semantics.MetricName
		}
		entry := api.LLMEvalMetric{
			Name:        name,
			Aggregation: metric.Identity.Aggregation,
			Kind:        metric.Semantics.Kind,
			Direction:   metric.Semantics.Direction,
			DisplayKind: metric.Semantics.DisplayKind,
			Num:         metric.Num,
			NumCorrect:  metric.NumCorrect,
			Score:       metric.Score,
			MacroScore:  metric.MacroScore,
			Primary:     primary != "" && name == primary,
		}
		for _, category := range metric.Categories {
			for _, subset := range category.Subsets {
				entry.Subsets = append(entry.Subsets, api.LLMEvalSubsetScore{
					Name:       subset.Name,
					Score:      subset.Score,
					Num:        subset.Num,
					NumCorrect: subset.NumCorrect,
				})
			}
		}
		ret.Metrics = append(ret.Metrics, entry)
	}
	if primary != "" {
		ret.PrimaryMetric = primary
		for _, entry := range ret.Metrics {
			if entry.Name == primary {
				ret.Score = entry.Score
				break
			}
		}
	} else if len(ret.Metrics) > 0 {
		// No declared primary: fall back to the first metric and say so,
		// rather than silently presenting an arbitrary metric as the score.
		ret.PrimaryMetric = ret.Metrics[0].Name
		ret.Score = ret.Metrics[0].Score
		ret.Message = "primary metric not declared by the evaluator; used first metric " + ret.PrimaryMetric
	}
	if file.PrimaryMetricUnavailableReason != nil && *file.PrimaryMetricUnavailableReason != "" {
		ret.Message = joinEvalScopeMessage(ret.Message, "primary metric unavailable: "+*file.PrimaryMetricUnavailableReason)
	}
	if len(file.JudgeSummary) > 0 && !bytes.Equal(file.JudgeSummary, []byte("null")) {
		ret.JudgeUsed = true
		ret.JudgeSummary = string(file.JudgeSummary)
	}
	if len(file.PerfMetrics.Summary.Latency) > 0 || file.PerfMetrics.Summary.NSamples > 0 {
		if encoded, err := json.Marshal(file.PerfMetrics.Summary); err == nil {
			ret.PerfMetrics = string(encoded)
		}
	}
	return ret, nil
}

// evalScopeParsedReport pairs a parsed dataset report with the names its
// sample files may be prefixed with.
type evalScopeParsedReport struct {
	report *api.LLMEvalDatasetReport
	names  []string
}

// attachEvalScopeSampleFiles folds per-sample judgement statistics into the
// dataset reports and records the prediction file of each dataset.
//
// EvalScope names sample files <benchmark>_<subset>.jsonl, and benchmark names
// contain underscores, so a plain prefix match would let "gsm8k" steal
// "gsm8k_v2_default.jsonl". Upstream resolves this by matching against the
// known benchmark names longest-first (report/diagnosis.py:split_review_name);
// this mirrors it, taking the known set from the reports actually produced for
// this model -- which is exactly the set these files could belong to.
//
// Files that match no report are returned as orphans: reviews without a report
// mean a dataset that died before aggregating, which must not pass silently.
func attachEvalScopeSampleFiles(runDir, model string, reports []evalScopeParsedReport) ([]string, error) {
	owners := map[string]*api.LLMEvalDatasetReport{}
	names := make([]string, 0, len(reports)*2)
	for _, parsed := range reports {
		for _, name := range parsed.names {
			if name == "" {
				continue
			}
			if previous, ok := owners[name]; ok && previous != parsed.report {
				return nil, fmt.Errorf("duplicate evalscope dataset %q in run %s model %s", name, runDir, model)
			}
			owners[name] = parsed.report
			names = append(names, name)
		}
	}
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })

	reviewPaths := map[*api.LLMEvalDatasetReport][]string{}
	predictionPaths := map[*api.LLMEvalDatasetReport][]string{}
	orphanReviews := make([]string, 0)

	for _, item := range []struct {
		dir      string
		into     map[*api.LLMEvalDatasetReport][]string
		orphanes *[]string
	}{
		{filepath.Join(runDir, evalScopeReviewsDir, model), reviewPaths, &orphanReviews},
		{filepath.Join(runDir, evalScopePredictionsDir, model), predictionPaths, nil},
	} {
		entries, err := os.ReadDir(item.dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("read evalscope samples %s: %w", item.dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			stem := strings.TrimSuffix(entry.Name(), ".jsonl")
			owner := matchEvalScopeOwner(stem, names, owners)
			if owner == nil {
				if item.orphanes != nil {
					*item.orphanes = append(*item.orphanes, filepath.Join(item.dir, entry.Name()))
				}
				continue
			}
			item.into[owner] = append(item.into[owner], filepath.Join(item.dir, entry.Name()))
		}
	}

	for _, parsed := range reports {
		report := parsed.report
		matched := reviewPaths[report]
		sort.Strings(matched)
		if len(matched) == 0 {
			report.Message = joinEvalScopeMessage(
				report.Message, "no reviews/*.jsonl for this dataset; per-sample statistics unavailable")
		} else {
			stats := evalScopeReviewStats{}
			for _, path := range matched {
				if err := walkEvalScopeReviews(path, &stats); err != nil {
					return nil, err
				}
			}
			report.ReviewTotal = stats.ReviewTotal
			report.StatusFailed = stats.StatusFailed
			report.ExtractionBase = stats.ExtractionBase
			report.ExtractionEmpty = stats.ExtractionEmpty
			report.ExtractionFailureRate = 0
			if stats.ExtractionBase > 0 {
				report.ExtractionFailureRate = float64(stats.ExtractionEmpty) / float64(stats.ExtractionBase)
			}
			if stats.JudgeUsed {
				report.JudgeUsed = true
			}
			report.ReviewsPath = matched[0]
		}
		if predictions := predictionPaths[report]; len(predictions) > 0 {
			sort.Strings(predictions)
			report.PredictionsPath = predictions[0]
		}
	}
	sort.Strings(orphanReviews)
	return orphanReviews, nil
}

func matchEvalScopeOwner(stem string, names []string, owners map[string]*api.LLMEvalDatasetReport) *api.LLMEvalDatasetReport {
	for _, name := range names {
		if stem == name || strings.HasPrefix(stem, name+"_") {
			return owners[name]
		}
	}
	return nil
}

func walkEvalScopeReviews(path string, stats *evalScopeReviewStats) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open evalscope reviews %s: %w", path, err)
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	line := 0
	for {
		raw, err := reader.ReadBytes('\n')
		if len(raw) > 0 {
			line++
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) > 0 {
				var review evalScopeReviewLine
				if err := json.Unmarshal(trimmed, &review); err != nil {
					return fmt.Errorf("decode evalscope review %s:%d: %w", path, line, err)
				}
				stats.ReviewTotal++
				score := review.SampleScore.Score
				if score.Status != api.LLMEvalSampleStatusSuccess {
					// Grader-side failure. Must stay out of the score
					// denominator; counting it as wrong understates the model.
					stats.StatusFailed++
				} else {
					if len(review.SampleScore.Score.JudgeSummary) > 0 &&
						!bytes.Equal(review.SampleScore.Score.JudgeSummary, []byte("null")) {
						stats.JudgeUsed = true
					}
					// Only a judged sample that actually produced text can
					// meaningfully fail extraction. Benchmarks without an
					// extractor keep ExtractionBase at 0, so the rate stays 0
					// instead of looking like a total failure.
					if strings.TrimSpace(score.Prediction) != "" {
						stats.ExtractionBase++
						if strings.TrimSpace(score.ExtractedPrediction) == "" {
							stats.ExtractionEmpty++
						}
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read evalscope reviews %s: %w", path, err)
		}
	}
}

func summarizeEvalScopeRun(ret *api.LLMEvalTaskReport) {
	ret.DatasetNum = len(ret.Datasets)
	scoreSum := 0.0
	scoreCount := 0
	latencySum := 0.0
	latencyCount := 0
	tpsSum := 0.0
	tpsCount := 0
	for i := range ret.Datasets {
		dataset := &ret.Datasets[i]
		ret.SampleTotal += dataset.Num
		ret.StatusFailed += dataset.StatusFailed
		ret.ScoredTotal += dataset.ReviewTotal - dataset.StatusFailed
		ret.ExtractionBase += dataset.ExtractionBase
		ret.ExtractionEmpty += dataset.ExtractionEmpty
		if dataset.PrimaryMetric != "" {
			scoreSum += dataset.Score
			scoreCount++
		}
		if dataset.PerfMetrics == "" {
			continue
		}
		var summary evalScopePerfSummary
		if err := json.Unmarshal([]byte(dataset.PerfMetrics), &summary); err != nil {
			continue
		}
		if mean, ok := summary.Latency["mean"]; ok {
			latencySum += mean
			latencyCount++
		}
		if summary.Throughput.AvgOutputTps > 0 {
			tpsSum += summary.Throughput.AvgOutputTps
			tpsCount++
		}
		ret.TotalInputTokens += summary.Usage.TotalInputTokens
		ret.TotalOutputTokens += summary.Usage.TotalOutputTokens
	}
	if ret.SampleTotal > 0 && ret.StatusFailed > 0 {
		ret.Message = joinEvalScopeMessage(ret.Message, fmt.Sprintf(
			"%d/%d samples excluded from the denominator as grader-side failures",
			ret.StatusFailed, ret.SampleTotal,
		))
	}
	if scoreCount > 0 {
		ret.AverageScore = scoreSum / float64(scoreCount)
	}
	if ret.ExtractionBase > 0 {
		ret.ExtractionFailureRate = float64(ret.ExtractionEmpty) / float64(ret.ExtractionBase)
	}
	if latencyCount > 0 {
		ret.AvgLatencySeconds = latencySum / float64(latencyCount)
	}
	if tpsCount > 0 {
		ret.AvgOutputTokensPerSecond = tpsSum / float64(tpsCount)
	}
}

// ParseEvalScopeDatasetReport parses a single reports/<model>/<dataset>.json
// without requiring a full run directory. Useful for tests and re-parsing a
// cached artifact.
func ParseEvalScopeDatasetReport(path string) (*api.LLMEvalDatasetReport, error) {
	report, err := parseEvalScopeReportFile(path)
	return report, err
}

func joinEvalScopeMessage(existing, added string) string {
	if existing == "" {
		return added
	}
	return existing + "; " + added
}
