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
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// EvalScope is driven entirely through its CLI: there is no config-file loader
// (`--eval-config` belongs to the OpenCompass/VLMEvalKit backends, not to the
// native one), so the whole task is expressed as flags.
//
// Two traps were confirmed against a real 1.15.1 run before this file was
// written, and both fail silently rather than loudly, which is why they are
// encoded here instead of being left to the caller:
//
//  1. The API key cannot travel in argv. It is also not picked up from
//     EVALSCOPE_API_KEY, because TaskConfig.api_key defaults to SecretStr
//     ('EMPTY') which is truthy and short-circuits the environment fallback --
//     omitting --api-key sends "Authorization: Bearer EMPTY" and every sample
//     scores 0 with no error. The key therefore lives in a 0600 file copied
//     into the runner and is expanded by the shell at execution time, so it
//     appears in neither argv, nor the pod env, nor the persisted spec.
//  2. --api-url is handed to the OpenAI SDK as base_url, which appends
//     /chat/completions itself. It must end with /v1 -- the opposite of what
//     NormalizeBenchmarkTargetURL does for GuideLLM.
type EvalScopeSpec struct {
	Model      string `json:"model"`
	ModelID    string `json:"model_id,omitempty"`
	APIURL     string `json:"api_url"`
	APIType    string `json:"api_type,omitempty"`
	ApiKey     string `json:"-"`
	ApiKeyFile string `json:"api_key_file,omitempty"`

	Datasets    []string                          `json:"datasets"`
	DatasetArgs map[string]map[string]interface{} `json:"dataset_args,omitempty"`
	DatasetDir  string                            `json:"dataset_dir,omitempty"`
	DatasetHub  string                            `json:"dataset_hub,omitempty"`

	GenerationConfig map[string]interface{} `json:"generation_config,omitempty"`
	ModelArgs        map[string]interface{} `json:"model_args,omitempty"`

	Limit         int `json:"limit,omitempty"`
	Repeats       int `json:"repeats,omitempty"`
	Seed          int `json:"seed,omitempty"`
	EvalBatchSize int `json:"eval_batch_size,omitempty"`

	IgnoreErrors   bool `json:"ignore_errors,omitempty"`
	CollectPerf    bool `json:"collect_perf,omitempty"`
	AnalysisReport bool `json:"analysis_report,omitempty"`
	Debug          bool `json:"debug,omitempty"`

	WorkDir     string `json:"work_dir"`
	UseCache    string `json:"use_cache,omitempty"`
	RerunReview bool   `json:"rerun_review,omitempty"`

	Judge *EvalScopeJudgeSpec `json:"judge,omitempty"`
}

// MarshalJSONString renders the spec for storage. Credentials are absent by
// construction: both ApiKey fields are json:"-", so the persisted form records
// where a secret lives and never the secret itself.
func (spec EvalScopeSpec) MarshalJSONString() (string, error) {
	encoded, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("encode evalscope spec: %w", err)
	}
	return string(encoded), nil
}

// JudgeApiKeyFile returns the file the judge credential is read from, or ""
// when the judge takes its key some other way. All judge models share one
// credential file in this deployment model.
func (spec EvalScopeSpec) JudgeApiKeyFile() string {
	if spec.Judge == nil {
		return ""
	}
	for _, model := range spec.Judge.Models {
		if file := strings.TrimSpace(model.ApiKeyFile); file != "" {
			return file
		}
	}
	return ""
}

// EvalScopeJudgeSpec is the typed --judge object. Prompt and verdict semantics
// deliberately stay with the benchmark adapter; only transport, identity and
// aggregation are configured here.
type EvalScopeJudgeSpec struct {
	Strategy       string                `json:"strategy,omitempty"`
	Models         []EvalScopeJudgeModel `json:"models"`
	Repeats        int                   `json:"repeats,omitempty"`
	PositionSwap   string                `json:"position_swap,omitempty"`
	Aggregation    string                `json:"aggregation,omitempty"`
	MinValidJudges int                   `json:"min_valid_judges,omitempty"`
}

type EvalScopeJudgeModel struct {
	ModelID          string                 `json:"model_id"`
	JudgeID          string                 `json:"judge_id,omitempty"`
	APIURL           string                 `json:"api_url,omitempty"`
	APIType          string                 `json:"eval_type,omitempty"`
	ApiKey           string                 `json:"-"`
	ApiKeyFile       string                 `json:"api_key_file,omitempty"`
	ModelArgs        map[string]interface{} `json:"model_args,omitempty"`
	GenerationConfig map[string]interface{} `json:"generation_config,omitempty"`
}

const (
	// EvalScopeApiKeyPlaceholder marks where a secret is spliced into a JSON
	// argument by command substitution.
	evalScopeSecretTokenPrefix = "@@EVALSCOPE_API_KEY_FILE:"
	evalScopeSecretTokenSuffix = "@@"
	// evalScopeApiKeySentinel is what the evaluator sends when no key is
	// supplied; a run that ends up with it is worthless, not merely unlucky.
	evalScopeApiKeySentinel = "EMPTY"
)

// NormalizeEvalTargetURL turns a deployment endpoint into the OpenAI-compatible
// base URL EvalScope expects: scheme://host[:port][/prefix]/v1.
//
// A trailing /chat/completions is accepted and removed because the SDK re-adds
// it. Note this is the inverse of the perf path, where GuideLLM wants the bare
// origin -- reusing that normalizer here would silently produce 404s.
func NormalizeEvalTargetURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("api_url must be an http or https URL")
	}
	path := strings.TrimRight(parsed.Path, "/")
	if len(path) >= len("/chat/completions") && strings.EqualFold(path[len(path)-len("/chat/completions"):], "/chat/completions") {
		path = path[:len(path)-len("/chat/completions")]
	}
	path = strings.TrimRight(path, "/")
	if len(path) >= len("/v1") && strings.EqualFold(path[len(path)-len("/v1"):], "/v1") {
		path = path[:len(path)-len("/v1")]
	}
	path = strings.TrimRight(path, "/")
	parsed.Path = path + "/v1"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

// EvalScopeLogPath is where the run's stdout and stderr are collected. It sits
// beside, not inside, the work dir so that copying the run directory cannot
// drag the log into the report tree.
func EvalScopeLogPath(workDir string) string {
	return strings.TrimRight(workDir, "/") + ".log"
}

// EvalScopeDonePath is the marker whose .exit / .pid halves record the detached
// run. It lives outside the work dir for the same reason as the log.
func EvalScopeDonePath(workDir string) string {
	return strings.TrimRight(workDir, "/") + ".done"
}

// Validate rejects the configurations that produce a plausible-looking but
// meaningless report. A run that authenticates as "EMPTY" is the archetype: it
// completes, writes a report, and scores zero on everything.
func (spec EvalScopeSpec) Validate() error {
	if strings.TrimSpace(spec.Model) == "" {
		return fmt.Errorf("evalscope model is required")
	}
	if len(spec.Datasets) == 0 {
		return fmt.Errorf("evalscope requires at least one dataset")
	}
	for _, dataset := range spec.Datasets {
		if strings.TrimSpace(dataset) == "" {
			return fmt.Errorf("evalscope dataset name is empty")
		}
		if !isSafeEvalScopeWord(dataset) {
			return fmt.Errorf("evalscope dataset %q contains unsupported characters", dataset)
		}
	}
	if strings.TrimSpace(spec.WorkDir) == "" {
		return fmt.Errorf("evalscope work_dir is required")
	}
	if strings.TrimSpace(spec.ApiKeyFile) == "" && strings.TrimSpace(spec.ApiKey) == "" {
		return fmt.Errorf("evalscope api key is required")
	}
	if strings.TrimSpace(spec.ApiKey) == evalScopeApiKeySentinel {
		return fmt.Errorf("evalscope api key %q is the evaluator's no-auth sentinel", evalScopeApiKeySentinel)
	}
	if _, err := NormalizeEvalTargetURL(spec.APIURL); err != nil {
		return err
	}
	if spec.Judge != nil {
		if len(spec.Judge.Models) == 0 {
			return fmt.Errorf("evalscope judge requires at least one model")
		}
		for _, model := range spec.Judge.Models {
			if strings.TrimSpace(model.ModelID) == "" {
				return fmt.Errorf("evalscope judge model_id is required")
			}
			if strings.TrimSpace(model.ApiKeyFile) == "" && strings.TrimSpace(model.ApiKey) == "" {
				return fmt.Errorf("evalscope judge %s api key is required", model.ModelID)
			}
		}
	}
	// Every JSON blob a caller can steer is rendered through secretAwareWord
	// when the command is built, so a smuggled secret token would be expanded
	// exactly like the legitimate one. Reject the placeholder in all of them,
	// not only in the dataset args.
	for _, blob := range []interface{}{spec.DatasetArgs, spec.GenerationConfig, spec.ModelArgs} {
		if err := rejectEvalScopeToken(blob); err != nil {
			return err
		}
	}
	return nil
}

// isSafeEvalScopeWord keeps model and dataset names to what a CLI identifier
// can legitimately contain. Shell quoting already makes injection impossible;
// this exists so a typo cannot quietly produce a dataset named "mmlu " or a
// name that cannot be matched back to its report file.
func isSafeEvalScopeWord(value string) bool {
	for _, r := range value {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// rejectEvalScopeToken stops caller-supplied JSON from smuggling a secret-file
// expansion into the command line.
func rejectEvalScopeToken(value interface{}) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode evalscope arguments: %w", err)
	}
	if strings.Contains(string(encoded), evalScopeSecretTokenPrefix) {
		return fmt.Errorf("evalscope arguments may not contain the secret placeholder")
	}
	return nil
}

// EvalScopeRunCommand renders the evaluation as a single sh -lc script.
//
// Secrets are the only part not passed as a literal: they are expanded from a
// file by the shell at execution time. Everything else is quoted verbatim, so
// what is logged is what runs.
func EvalScopeRunCommand(spec EvalScopeSpec) ([]string, error) {
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	apiURL, err := NormalizeEvalTargetURL(spec.APIURL)
	if err != nil {
		return nil, err
	}

	parts := []string{"evalscope eval"}
	parts = append(parts, "--model", shellQuote(spec.Model))
	if spec.ModelID != "" {
		parts = append(parts, "--model-id", shellQuote(spec.ModelID))
	}
	parts = append(parts, "--api-url", shellQuote(apiURL))
	parts = append(parts, "--api-key", secretWord(spec.ApiKeyFile, spec.ApiKey))
	if spec.APIType != "" {
		parts = append(parts, "--eval-type", shellQuote(spec.APIType))
	} else {
		parts = append(parts, "--eval-type", shellQuote("openai_api"))
	}

	datasets := make([]string, 0, len(spec.Datasets))
	for _, dataset := range spec.Datasets {
		datasets = append(datasets, shellQuote(dataset))
	}
	parts = append(parts, "--datasets", strings.Join(datasets, " "))

	if len(spec.DatasetArgs) > 0 {
		encoded, err := json.Marshal(spec.DatasetArgs)
		if err != nil {
			return nil, fmt.Errorf("encode evalscope dataset_args: %w", err)
		}
		parts = append(parts, "--dataset-args", secretAwareWord(string(encoded)))
	}
	if spec.DatasetDir != "" {
		parts = append(parts, "--dataset-dir", shellQuote(spec.DatasetDir))
	}
	if spec.DatasetHub != "" {
		parts = append(parts, "--dataset-hub", shellQuote(spec.DatasetHub))
	}
	if len(spec.ModelArgs) > 0 {
		encoded, err := json.Marshal(spec.ModelArgs)
		if err != nil {
			return nil, fmt.Errorf("encode evalscope model_args: %w", err)
		}
		parts = append(parts, "--model-args", secretAwareWord(string(encoded)))
	}
	if len(spec.GenerationConfig) > 0 {
		encoded, err := json.Marshal(spec.GenerationConfig)
		if err != nil {
			return nil, fmt.Errorf("encode evalscope generation_config: %w", err)
		}
		parts = append(parts, "--generation-config", secretAwareWord(string(encoded)))
	}
	if spec.Limit > 0 {
		parts = append(parts, "--limit", fmt.Sprintf("%d", spec.Limit))
	}
	if spec.Repeats > 1 {
		parts = append(parts, "--repeats", fmt.Sprintf("%d", spec.Repeats))
	}
	if spec.Seed > 0 {
		parts = append(parts, "--seed", fmt.Sprintf("%d", spec.Seed))
	}
	if spec.EvalBatchSize > 0 {
		parts = append(parts, "--eval-batch-size", fmt.Sprintf("%d", spec.EvalBatchSize))
	}
	if spec.UseCache != "" {
		parts = append(parts, "--use-cache", shellQuote(spec.UseCache))
		if spec.RerunReview {
			parts = append(parts, "--rerun-review")
		}
	}
	if spec.IgnoreErrors {
		parts = append(parts, "--ignore-errors")
	}
	if spec.AnalysisReport {
		parts = append(parts, "--analysis-report")
	}
	if spec.Judge != nil {
		encoded, err := spec.Judge.json()
		if err != nil {
			return nil, err
		}
		parts = append(parts, "--judge", secretAwareWord(encoded))
	}
	if spec.Debug {
		parts = append(parts, "--debug")
	}
	// --collect-perf is on by default; say so explicitly because the latency
	// side-car is what lets the UI tell a slow model from a stuck run.
	parts = append(parts, "--collect-perf")
	if !spec.CollectPerf {
		parts = append(parts[:len(parts)-1], "--no-collect-perf")
	}
	parts = append(parts, "--work-dir", shellQuote(spec.WorkDir))

	// The key file must exist and be non-empty. Without this check a missing
	// file expands to an empty string, EvalScope falls back to its sentinel,
	// and the task "succeeds" with a zeroed report.
	guard := "test -s " + shellQuote(spec.ApiKeyFile)
	if strings.TrimSpace(spec.ApiKeyFile) == "" {
		guard = "true"
	}
	script := strings.Join([]string{
		"mkdir -p " + shellQuote(spec.WorkDir),
		guard,
		strings.Join(parts, " ") + " > " + shellQuote(EvalScopeLogPath(spec.WorkDir)) + " 2>&1",
	}, " && ")
	return []string{"sh", "-lc", script}, nil
}

// EvalScopePreflightSpec returns a one-sample probe derived from a full run.
// It really calls the model: the failures worth catching before an hour-long
// run are authentication, an unreadable dataset and an answer format the
// extractor cannot parse -- none of which --dry-run can see.
//
// The probe is narrowed to a single dataset. Multi-subset hubs (ceval, mmlu,
// mmlu_pro, …) treat --limit as per-subset, so probing every selected dataset
// can spend tens of minutes just downloading shards and still blow the
// preflight wait budget. Prefer a dataset that already has a local_path so the
// probe stays offline.
func EvalScopePreflightSpec(spec EvalScopeSpec) (EvalScopeSpec, error) {
	if err := spec.Validate(); err != nil {
		return EvalScopeSpec{}, err
	}
	preflight := spec
	preflight.Limit = 1
	preflight.Repeats = 0
	preflight.UseCache = ""
	preflight.RerunReview = false
	preflight.AnalysisReport = false
	preflight.Judge = nil
	preflight.WorkDir = strings.TrimRight(spec.WorkDir, "/") + "-preflight"
	preflight.Datasets = pickEvalScopePreflightDatasets(spec)
	preflight.DatasetArgs = filterEvalScopeDatasetArgs(spec.DatasetArgs, preflight.Datasets)
	return preflight, nil
}

func pickEvalScopePreflightDatasets(spec EvalScopeSpec) []string {
	if len(spec.Datasets) == 0 {
		return nil
	}
	for _, name := range spec.Datasets {
		args, ok := spec.DatasetArgs[name]
		if !ok {
			continue
		}
		if path, _ := args["local_path"].(string); strings.TrimSpace(path) != "" {
			return []string{name}
		}
	}
	return []string{spec.Datasets[0]}
}

func filterEvalScopeDatasetArgs(
	args map[string]map[string]interface{},
	datasets []string,
) map[string]map[string]interface{} {
	if len(args) == 0 || len(datasets) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(datasets))
	for _, name := range datasets {
		keep[name] = struct{}{}
	}
	out := make(map[string]map[string]interface{}, len(datasets))
	for name, value := range args {
		if _, ok := keep[name]; ok {
			out[name] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// EvalScopePreflightCommand builds the detached-ready command for
// EvalScopePreflightSpec.
func EvalScopePreflightCommand(spec EvalScopeSpec) ([]string, error) {
	preflight, err := EvalScopePreflightSpec(spec)
	if err != nil {
		return nil, err
	}
	return EvalScopeRunCommand(preflight)
}

// EvalScopeShouldPreflight reports whether a full run should first spend one
// sample per subset probing the target. A regrade has nothing to probe, a
// limit of 1 is already the probe, and an explicit skip is the caller's call.
func EvalScopeShouldPreflight(spec EvalScopeSpec, skip, regradeOnly bool) bool {
	if skip || regradeOnly {
		return false
	}
	return spec.Limit != 1
}

// EvalScopeBackgroundCommand detaches a run built by EvalScopeRunCommand.
// EvalScope writes no sentinel of its own -- its output directory appears
// half-written and stays that way -- so the launcher records completion.
func EvalScopeBackgroundCommand(command []string, workDir string) ([]string, error) {
	return BackgroundCommandWithMarker(command, EvalScopeDonePath(workDir), EvalScopeLogPath(workDir))
}

// EvalScopeStopCommand kills a detached run. The launcher started the process
// as a session leader, so the negative pid reaches the evalscope process and
// everything it forked; the positive fallback covers an implementation that
// exec'd without a new session. The trailing true keeps the exit code of the
// last kill from turning a successful stop into a failed exec.
func EvalScopeStopCommand(workDir string) []string {
	pidFile := shellQuote(ResultPidPath(EvalScopeDonePath(workDir)))
	return []string{"sh", "-lc", strings.Join([]string{
		`pid=$(cat ` + pidFile + ` 2>/dev/null || true)`,
		`if [ -n "$pid" ]; then kill -TERM -$pid 2>/dev/null || kill -TERM $pid 2>/dev/null; fi`,
		`sleep 2`,
		`if [ -n "$pid" ]; then kill -KILL -$pid 2>/dev/null || kill -KILL $pid 2>/dev/null; fi`,
		`true`,
	}, "; ")}
}

// EvalScopeListReportDirsCommand lists run directories that actually contain a
// report, one per line, as <run>/reports paths. Selecting on the reports
// directory in one find keeps this free of shell loops and means a run that is
// still writing is never mistaken for a finished one.
func EvalScopeListReportDirsCommand(workDir string) []string {
	return []string{"sh", "-lc",
		"find " + shellQuote(workDir) +
			" -mindepth 2 -maxdepth 2 -type d -name reports -print 2>/dev/null | sort"}
}

// EvalScopeListFilesCommand lists every file of a run directory, relative to
// that directory, one per line. Relative paths are what the artifact store
// keys objects by, so the copy-out and the upload agree by construction.
func EvalScopeListFilesCommand(runDir string) []string {
	return []string{"sh", "-lc",
		"cd " + shellQuote(runDir) + " && find . -type f -print 2>/dev/null | sed 's|^\\./||' | sort"}
}

// EvalScopeChmodSecretCommand tightens the permissions of a copied-in secret
// file. CopyTo hands the container's umask, which is not something the control
// plane should be relying on for a credential.
func EvalScopeChmodSecretCommand(files ...string) []string {
	quoted := make([]string, 0, len(files))
	for _, file := range files {
		if strings.TrimSpace(file) == "" {
			continue
		}
		quoted = append(quoted, shellQuote(file))
	}
	if len(quoted) == 0 {
		return []string{"sh", "-lc", "true"}
	}
	return []string{"sh", "-lc", "chmod 600 " + strings.Join(quoted, " ")}
}

func (judge *EvalScopeJudgeSpec) json() (string, error) {
	body := map[string]interface{}{}
	if judge.Strategy != "" {
		body["strategy"] = judge.Strategy
	}
	models := make([]map[string]interface{}, 0, len(judge.Models))
	for _, model := range judge.Models {
		entry := map[string]interface{}{"model_id": model.ModelID}
		if model.JudgeID != "" {
			entry["judge_id"] = model.JudgeID
		}
		if model.APIURL != "" {
			normalized, err := NormalizeEvalTargetURL(model.APIURL)
			if err != nil {
				return "", fmt.Errorf("evalscope judge %s: %w", model.ModelID, err)
			}
			entry["api_url"] = normalized
		}
		if model.APIType != "" {
			entry["eval_type"] = model.APIType
		} else if model.APIURL != "" {
			entry["eval_type"] = "openai_api"
		}
		if file := strings.TrimSpace(model.ApiKeyFile); file != "" {
			entry["api_key"] = evalScopeSecretToken(file)
		} else if key := strings.TrimSpace(model.ApiKey); key != "" {
			entry["api_key"] = key
		}
		if len(model.ModelArgs) > 0 {
			entry["model_args"] = model.ModelArgs
		}
		if len(model.GenerationConfig) > 0 {
			entry["generation_config"] = model.GenerationConfig
		}
		models = append(models, entry)
	}
	body["models"] = models
	if judge.Repeats > 1 {
		body["repeats"] = judge.Repeats
	}
	if judge.PositionSwap != "" {
		body["position_swap"] = judge.PositionSwap
	}
	if judge.Aggregation != "" {
		body["aggregation"] = judge.Aggregation
	}
	if judge.MinValidJudges > 0 {
		body["min_valid_judges"] = judge.MinValidJudges
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("encode evalscope judge: %w", err)
	}
	return string(encoded), nil
}

func evalScopeSecretToken(file string) string {
	return evalScopeSecretTokenPrefix + file + evalScopeSecretTokenSuffix
}

var evalScopeSecretTokenRegexp = regexp.MustCompile(
	regexp.QuoteMeta(evalScopeSecretTokenPrefix) + `([^'"\s]+)` + regexp.QuoteMeta(evalScopeSecretTokenSuffix))

// secretWord renders one argument holding a secret. The file form keeps the
// secret out of argv, the pod env and any persisted spec; the literal form
// exists only for tests and for callers that have nowhere to put a file.
func secretWord(file, literal string) string {
	if file = strings.TrimSpace(file); file != "" {
		return `"$(cat ` + shellQuote(file) + `)"`
	}
	return shellQuote(literal)
}

// secretAwareWord renders a JSON argument that may embed secret tokens,
// splicing each one as a command substitution between quoted segments.
func secretAwareWord(value string) string {
	matches := evalScopeSecretTokenRegexp.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return shellQuote(value)
	}
	var builder strings.Builder
	cursor := 0
	for _, match := range matches {
		builder.WriteString(shellQuote(value[cursor:match[0]]))
		builder.WriteString(secretWord(value[match[2]:match[3]], ""))
		cursor = match[1]
	}
	builder.WriteString(shellQuote(value[cursor:]))
	return builder.String()
}

const (
	// EvalScope needs an interpreter, a dataset download or load, and a
	// connection pool before the first request goes out.
	evalScopeStartupSlackSeconds = 900
	// A judged or long-generation sample can take minutes; anything slower than
	// this is a hung endpoint, and waiting longer hides it.
	evalScopePerRequestSeconds = 180
	evalScopeMaxWaitSeconds    = 72 * 3600
)

// EvalScopeWaitSeconds bounds how long the task layer waits for a detached run
// to write its exit marker. It is an upper bound for "something is wrong", not
// a prediction: an evaluation over a full suite legitimately takes hours.
func EvalScopeWaitSeconds(requestTotal, evalBatchSize int) int {
	if requestTotal < 1 {
		requestTotal = 1
	}
	if evalBatchSize < 1 {
		evalBatchSize = api.LLMEvalDefaultEvalBatchSize
	}
	wall := int(math.Ceil(float64(requestTotal) / float64(evalBatchSize) * evalScopePerRequestSeconds))
	wait := evalScopeStartupSlackSeconds + wall
	if wait > evalScopeMaxWaitSeconds {
		wait = evalScopeMaxWaitSeconds
	}
	return wait
}

// EvalScopeRequestEstimate is a conservative request count used only to size
// the wait: samples x repeats, with the limit applied per dataset.
func EvalScopeRequestEstimate(datasetCount, samplesPerDataset, repeats int) int {
	if datasetCount < 1 {
		datasetCount = 1
	}
	if samplesPerDataset < 1 {
		samplesPerDataset = 1
	}
	if repeats < 1 {
		repeats = 1
	}
	return datasetCount * samplesPerDataset * repeats
}
