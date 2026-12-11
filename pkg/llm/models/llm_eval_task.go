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

package models

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/utils"
	"yunion.io/x/sqlchemy"

	apis "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/lockman"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/httperrors"
	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

// Capability evaluation is its own resource rather than a mode of
// SLLMBenchmark. A throughput benchmark measures a deployment and finishes in
// minutes; an evaluation measures a model, takes hours, produces a per-sample
// audit trail, and its numbers are only comparable to other numbers that share
// its prompt template, shot count and evaluator version. Folding the two
// together would have meant either a nullable column explosion or a state
// machine with states neither pipeline uses.

func init() {
	GetLLMEvalTaskManager()
}

var llmEvalTaskManager *SLLMEvalTaskManager

func GetLLMEvalTaskManager() *SLLMEvalTaskManager {
	if llmEvalTaskManager != nil {
		return llmEvalTaskManager
	}
	llmEvalTaskManager = &SLLMEvalTaskManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SLLMEvalTask{},
			"llm_eval_tasks_tbl",
			"llm_eval_task",
			"llm_eval_tasks",
		),
	}
	llmEvalTaskManager.SetVirtualObject(llmEvalTaskManager)
	return llmEvalTaskManager
}

type SLLMEvalTaskManager struct {
	db.SVirtualResourceBaseManager
}

const (
	// evalMaxDatasets keeps one task from fan-out-ing into an unbounded run and
	// keeps the persisted spec readable in the UI.
	evalMaxDatasets = 64
	// evalMaxRepeats bounds k-metrics; past this the variance estimate, not the
	// repeat count, is what should change.
	evalMaxRepeats = 16
)

type SLLMEvalTask struct {
	db.SVirtualResourceBase

	LLMId           string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	LLMDeploymentId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	LLMImageId      string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"optional" index:"true"`
	NetworkId       string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`

	Backend string `width:"32" charset:"ascii" nullable:"false" default:"evalscope" list:"user" create:"optional" index:"true"`
	// EvalPackageId attaches an offline dataset package as a read-only disk on
	// the runner. This is how an air-gapped deployment feeds dataset files
	// instead of downloading them from ModelScope mid-run.
	EvalPackageId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional"`
	TargetUrl     string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	// ApiKey is sealed with the row id, never listed, and never rendered into a
	// log line or into the runner's command line.
	ApiKey      string `charset:"utf8" length:"medium" nullable:"true" log:"skip"`
	JudgeApiKey string `charset:"utf8" length:"medium" nullable:"true" log:"skip"`

	Model         string `width:"256" charset:"utf8" nullable:"true" list:"user" create:"optional" update:"user"`
	ModelReportId string `width:"256" charset:"utf8" nullable:"true" list:"user" create:"optional"`

	// Datasets is a JSON array. It is stored as text so that a dataset name
	// containing a separator cannot break a delimited column.
	Datasets      string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	DatasetArgs   string `charset:"utf8" length:"long" nullable:"true" list:"user" create:"optional" update:"user"`
	FewShotNum    int    `nullable:"true" list:"user" create:"optional" update:"user"`
	Seed          int    `nullable:"true" list:"user" create:"optional" update:"user"`
	Repeats       int    `nullable:"true" list:"user" create:"optional" update:"user"`
	EvalBatchSize int    `nullable:"true" list:"user" create:"optional" update:"user"`
	Limit         int    `nullable:"true" list:"user" create:"optional" update:"user"`
	Judge         string `charset:"utf8" length:"long" nullable:"true" list:"user" create:"optional" update:"user"`
	IgnoreErrors  bool   `nullable:"false" default:"false" list:"user" create:"optional"`
	CollectPerf   *bool  `nullable:"true" default:"true" list:"user" create:"optional"`
	// SkipPreflight disables the one-sample probe that runs before the full
	// evaluation. Default is false: a probe that catches a bad API key or a
	// 100% extraction failure is cheaper than an hour of wasted requests.
	SkipPreflight bool `nullable:"false" default:"false" list:"user" create:"optional"`

	State         string `width:"32" charset:"ascii" nullable:"false" default:"pending" list:"user" create:"optional" update:"user" index:"true"`
	TaskId        string `width:"128" charset:"ascii" nullable:"true" list:"user" update:"user"`
	StopRequested bool   `nullable:"false" default:"false" list:"user" update:"user"`

	// StartedAt / FinishedAt / DurationSeconds track wall-clock eval time
	// (state enters running → FinishRun). Distinct from AvgLatencySeconds,
	// which is per-request latency from CollectPerf.
	StartedAt       time.Time `nullable:"true" list:"user" update:"user" json:"started_at"`
	FinishedAt      time.Time `nullable:"true" list:"user" update:"user" json:"finished_at"`
	DurationSeconds int       `nullable:"true" list:"user" update:"user"`

	RunnerServerId string `width:"128" charset:"ascii" nullable:"true" list:"user" update:"user"`
	// KeepRunner leaves the evaluator container alive after the run. It is what
	// makes a regrade cheap: the cached predictions are inside that container,
	// and re-grading them costs no model calls.
	KeepRunner         bool `nullable:"false" default:"false" list:"user" create:"optional" update:"user"`
	MaxDurationSeconds int  `nullable:"true" list:"user" create:"optional" update:"user"`
	// RunnerCPU and RunnerMemoryMB override the service defaults for this
	// task's evaluator container. Zero keeps the default. They are scheduling
	// parameters, not part of EvalSpec: the numbers measure the target, not
	// the container the grader happens to run in.
	RunnerCPU      int `nullable:"true" list:"user" create:"optional"`
	RunnerMemoryMB int `nullable:"true" list:"user" create:"optional"`

	WorkDir string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional"`
	LogPath string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`

	// EvalSpec is the resolved evaluator configuration, and TargetSnapshot the
	// deployment it was pointed at. Together they are the comparability
	// record: two runs differing in any field of EvalSpec are not comparable,
	// which is why both are persisted verbatim instead of being recomputed.
	EvalSpec       string `charset:"utf8" length:"long" nullable:"true" list:"user" update:"user"`
	TargetSnapshot string `charset:"utf8" length:"long" nullable:"true" list:"user" update:"user"`
	// EvalConfigSnapshot is the spec as create or a run-config edit validated
	// it. EvalSpec is overwritten by the run (a regrade adds the cache flags),
	// so keeping both is what lets a later reader tell the requested config
	// from the executed one. Both create and an edit that changes the run
	// config recompute it, so a client cannot forge it.
	EvalConfigSnapshot string `charset:"utf8" length:"long" nullable:"true" list:"user" create:"optional"`

	Report  *api.LLMEvalTaskReport `json:"report,omitempty" length:"long" nullable:"true" list:"user" update:"user"`
	RawLog  string                 `charset:"utf8" length:"long" nullable:"true" update:"user"`
	Message string                 `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`

	AverageScore          float64 `nullable:"true" list:"user" update:"user" index:"true"`
	SampleTotal           int     `nullable:"true" list:"user" update:"user"`
	ScoredTotal           int     `nullable:"true" list:"user" update:"user"`
	StatusFailed          int     `nullable:"true" list:"user" update:"user"`
	ExtractionFailureRate float64 `nullable:"true" list:"user" update:"user"`
	AvgLatencySeconds     float64 `nullable:"true" list:"user" update:"user"`
	AvgOutputTokensPerSec float64 `nullable:"true" list:"user" update:"user"`
	TotalInputTokens      int64   `nullable:"true" list:"user" update:"user"`
	TotalOutputTokens     int64   `nullable:"true" list:"user" update:"user"`
	ReportedDatasetCount  int     `nullable:"true" list:"user" update:"user"`

	ArtifactStorage        string `width:"32" charset:"ascii" nullable:"true" list:"user" update:"user"`
	ArtifactStorageMessage string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`
}

func (man *SLLMEvalTaskManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.LLMEvalTaskListInput,
) (*sqlchemy.SQuery, error) {
	q, err := man.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, input.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	if input.LLMId != "" {
		q = q.Equals("llm_id", input.LLMId)
	}
	if input.LLMDeploymentId != "" {
		depObj, err := GetLLMDeploymentManager().FetchByIdOrName(ctx, userCred, input.LLMDeploymentId)
		if err != nil {
			return nil, errors.Wrap(err, "fetch LLMDeployment")
		}
		q = q.Equals("llm_deployment_id", depObj.GetId())
	}
	if input.State != "" {
		q = q.Equals("state", input.State)
	}
	if input.Backend != "" {
		q = q.Equals("backend", input.Backend)
	}
	return q, nil
}

func (man *SLLMEvalTaskManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	switch field {
	case "backend":
		return q.AppendField(q.Field("backend")).Distinct(), nil
	case "model":
		return q.AppendField(q.Field("model")).Distinct(), nil
	}
	return man.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
}

func (man *SLLMEvalTaskManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input *api.LLMEvalTaskCreateInput,
) (*api.LLMEvalTaskCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = man.SVirtualResourceBaseManager.ValidateCreateData(
		ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, err
	}
	return prepareLLMEvalCreateInput(ctx, userCred, ownerId, input)
}

func prepareLLMEvalCreateInput(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	input *api.LLMEvalTaskCreateInput,
) (*api.LLMEvalTaskCreateInput, error) {
	input.LLMId = strings.TrimSpace(input.LLMId)
	input.LLMDeploymentId = strings.TrimSpace(input.LLMDeploymentId)
	input.TargetUrl = strings.TrimSpace(input.TargetUrl)
	input.Model = strings.TrimSpace(input.Model)
	input.ApiKey = strings.TrimSpace(input.ApiKey)
	input.JudgeApiKey = strings.TrimSpace(input.JudgeApiKey)
	input.NetworkId = strings.TrimSpace(input.NetworkId)
	if input.Backend == "" {
		input.Backend = api.LLMEvalBackendEvalScope
	}
	if input.Backend != api.LLMEvalBackendEvalScope {
		return input, httperrors.NewInputParameterError(
			"evaluation backend %q is not supported; only %q is implemented", input.Backend, api.LLMEvalBackendEvalScope)
	}
	datasets, err := normalizeEvalDatasets(input.Datasets)
	if err != nil {
		return input, err
	}
	input.Datasets = datasets

	var llm *SLLM
	var dep *SLLMDeployment
	if input.TargetUrl != "" {
		if input.LLMId != "" || input.LLMDeploymentId != "" {
			return input, errors.Wrap(httperrors.ErrInputParameter,
				"target_url and llm_id/llm_deployment_id are mutually exclusive")
		}
		if input.Model == "" {
			return input, errors.Wrap(httperrors.ErrMissingParameter, "model is required with target_url")
		}
		// NetworkId is optional for external targets: empty means the runner
		// pod is auto-scheduled onto a classic underlay network. When set, the
		// runner is pinned to that network (must still reach target_url).
		if err := validateBenchmarkNetwork(ctx, userCred, input.NetworkId); err != nil {
			return input, err
		}
	} else {
		llm, dep, err = resolveLLMTarget(ctx, userCred, input.LLMId, input.LLMDeploymentId)
		if err != nil {
			return input, err
		}
		access, err := llm.GetLLMAccessUrlInfo(ctx, userCred, jsonutils.NewDict())
		if err != nil {
			return input, errors.Wrap(err, "GetLLMAccessUrlInfo")
		}
		targetURL := ""
		if access != nil {
			targetURL = access.InternalUrl
			if targetURL == "" {
				targetURL = access.LoginUrl
			}
		}
		if targetURL == "" {
			return input, errors.Wrap(httperrors.ErrInvalidStatus, "target url is empty")
		}
		input.TargetUrl = targetURL
		if input.Model == "" {
			sku, skuErr := llm.GetLLMSku(llm.LLMSkuId)
			if skuErr != nil {
				return input, errors.Wrap(skuErr, "GetLLMSku")
			}
			if input.Model = resolveBenchmarkModel(ctx, targetURL, sku.LLMType, llm); input.Model == "" {
				return input, errors.Wrapf(httperrors.ErrInvalidStatus,
					"cannot determine served model name for llm %s; pass model explicitly", llm.Name)
			}
		}
	}

	image, err := resolveEvalImage(ctx, userCred, input.EvalImage)
	if err != nil {
		return input, err
	}
	defaultLLMEvalTaskInput(input)
	if err := validateLLMEvalTaskInput(input); err != nil {
		return input, err
	}

	spec, err := buildEvalScopeSpec(input)
	if err != nil {
		return input, err
	}
	// Validate through the command builder: it is the single place that knows
	// what EvalScope accepts, and a config it rejects must not be stored.
	if _, err := bench.EvalScopeRunCommand(spec); err != nil {
		return input, errors.Wrap(err, "invalid evaluation configuration")
	}

	workDirRoot := evalWorkDirRoot()
	input.WorkDir = filepath.Join(workDirRoot, input.Name)
	if !benchmarkWorkDirIsSafe(workDirRoot, input.WorkDir) {
		return input, httperrors.NewInputParameterError("name produces unsafe evaluation workdir")
	}

	if llm != nil {
		input.LLMId = llm.Id
		input.LLMDeploymentId = llm.LLMDeploymentId
		if dep != nil {
			input.LLMDeploymentId = dep.Id
		}
	}
	input.LLMImageId = image.Id
	input.EvalConfigSnapshot = jsonutils.Marshal(spec).String()
	input.TargetSnapshot = evalTargetSnapshotJSON(
		input.LLMId, input.LLMDeploymentId, image.Id, image.Name, input.Backend,
		input.TargetUrl, input.Model, input.Datasets,
		input.FewShotNum, input.Seed, input.Repeats, input.Limit, input.EvalBatchSize,
		evalImageVersion(image))
	return input, nil
}

// evalTargetSnapshotJSON is the comparability record of the target a run
// points at. Create and a run-config rebuild both render it, so a later reader
// always sees the same shape regardless of which path produced the row.
func evalTargetSnapshotJSON(
	llmId, llmDeploymentId, imageId, imageName, backend, targetUrl, model string,
	datasets []string,
	fewShotNum, seed, repeats, limit, evalBatchSize int,
	evalVersion string,
) string {
	return jsonutils.Marshal(map[string]interface{}{
		"llm_id":            llmId,
		"llm_deployment_id": llmDeploymentId,
		"llm_image_id":      imageId,
		"llm_image_name":    imageName,
		"backend":           backend,
		"target_url":        targetUrl,
		"model":             model,
		"datasets":          datasets,
		"few_shot_num":      fewShotNum,
		"seed":              seed,
		"repeats":           repeats,
		"limit":             limit,
		"eval_batch_size":   evalBatchSize,
		"eval_version":      evalVersion,
	}).String()
}

func normalizeEvalDatasets(datasets []string) ([]string, error) {
	seen := make(map[string]bool, len(datasets))
	ret := make([]string, 0, len(datasets))
	for _, dataset := range datasets {
		dataset = strings.TrimSpace(dataset)
		if dataset == "" {
			return nil, httperrors.NewInputParameterError("dataset name is empty")
		}
		if seen[dataset] {
			continue
		}
		seen[dataset] = true
		ret = append(ret, dataset)
	}
	if len(ret) == 0 {
		return nil, errors.Wrap(httperrors.ErrMissingParameter, "datasets")
	}
	if len(ret) > evalMaxDatasets {
		return nil, httperrors.NewInputParameterError("at most %d datasets per evaluation", evalMaxDatasets)
	}
	return ret, nil
}

func defaultLLMEvalTaskInput(input *api.LLMEvalTaskCreateInput) {
	if input.Seed == 0 {
		seed := options.Options.LLMEvalDefaultSeed
		if seed <= 0 {
			seed = api.LLMEvalDefaultSeed
		}
		input.Seed = seed
	}
	if input.EvalBatchSize <= 0 {
		batch := options.Options.LLMEvalDefaultBatch
		if batch <= 0 {
			batch = api.LLMEvalDefaultEvalBatchSize
		}
		input.EvalBatchSize = batch
	}
	if input.Repeats <= 0 {
		input.Repeats = 1
	}
	// Judge and repeat metrics only make sense together with a rule-graded
	// benchmark; nothing to default here beyond the counters above.
	if input.ModelReportId == "" {
		input.ModelReportId = input.Model
	}
}

func validateLLMEvalTaskInput(input *api.LLMEvalTaskCreateInput) error {
	if input.Repeats > evalMaxRepeats {
		return httperrors.NewInputParameterError("repeats must be <= %d", evalMaxRepeats)
	}
	if input.Limit < 0 {
		return httperrors.NewInputParameterError("limit must not be negative")
	}
	if max := options.Options.LLMEvalMaxLimit; max > 0 && input.Limit > max {
		return httperrors.NewInputParameterError("limit must be <= %d", max)
	}
	if err := validateEvalMaxDurationSeconds(input.MaxDurationSeconds); err != nil {
		return err
	}
	if input.EvalBatchSize < 1 || input.EvalBatchSize > 256 {
		return httperrors.NewInputParameterError("eval_batch_size must be within 1..256")
	}
	if input.FewShotNum < 0 || input.FewShotNum > 32 {
		return httperrors.NewInputParameterError("few_shot_num must be within 0..32")
	}
	// Only the override is bounded; 0 means "ask the service", which validates
	// its own default at startup.
	if input.RunnerCPU < 0 || input.RunnerCPU > 64 {
		return httperrors.NewInputParameterError("runner_cpu must be 0 (use the default) or within 1..64")
	}
	if input.RunnerMemoryMB < 0 || input.RunnerMemoryMB > 262144 ||
		(input.RunnerMemoryMB > 0 && input.RunnerMemoryMB < 256) {
		return httperrors.NewInputParameterError("runner_memory_mb must be 0 (use the default) or within 256..262144")
	}
	if path := strings.TrimSpace(input.LocalDatasetPath); path != "" && len(input.Datasets) > 1 {
		return httperrors.NewInputParameterError(
			"local_dataset_path applies the same file to every dataset; use a single dataset, or set per-dataset local_path in dataset_args")
	}
	if input.Judge != "" {
		if _, err := parseEvalJudgeSpec(input.Judge); err != nil {
			return err
		}
	}
	return nil
}

func parseEvalJudgeSpec(raw string) (*bench.EvalScopeJudgeSpec, error) {
	doc, err := jsonutils.ParseString(strings.TrimSpace(raw))
	if err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "judge must be a JSON object: "+err.Error())
	}
	// The judge blob is persisted verbatim next to the prompt template, so a
	// credential written anywhere inside it would be stored in plaintext, while
	// judge_api_key is sealed with the row. EvalScopeJudgeModel.ApiKey is
	// deliberately not bindable from JSON, so the raw document is probed before
	// anything is decoded.
	if evalJSONHasSecretKey(doc.Interface(), 0) {
		return nil, httperrors.NewInputParameterError(
			"judge api_key must be passed as judge_api_key so it is stored sealed")
	}
	spec := new(bench.EvalScopeJudgeSpec)
	if err := doc.Unmarshal(spec); err != nil {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "judge must be a JSON object: "+err.Error())
	}
	for _, model := range spec.Models {
		if model.ApiKeyFile != "" || strings.Contains(model.ModelID, evalSecretMarker) {
			return nil, httperrors.NewInputParameterError("judge api_key must not be supplied inline")
		}
	}
	if len(spec.Models) == 0 {
		return nil, httperrors.NewInputParameterError("judge requires at least one model")
	}
	return spec, nil
}

// evalSecretKeyDepth bounds the probe. A judge configuration nests at most
// models[].model_args, so anything deeper is either malformed or something
// deliberately buried, and rejecting it is the cheaper mistake.
const evalSecretKeyDepth = 4

func evalJSONHasSecretKey(value interface{}, depth int) bool {
	if depth > evalSecretKeyDepth {
		return true
	}
	switch node := value.(type) {
	case map[string]interface{}:
		for key, child := range node {
			if isEvalSecretKey(key) || evalJSONHasSecretKey(child, depth+1) {
				return true
			}
		}
	case []interface{}:
		for _, child := range node {
			if evalJSONHasSecretKey(child, depth+1) {
				return true
			}
		}
	}
	return false
}

// isEvalSecretKey matches the credential key however it is spelled, because
// jsonutils decodes keys case- and underscore-insensitively and the rejected
// spelling would otherwise survive into the stored blob unrecognised.
func isEvalSecretKey(key string) bool {
	normalized := strings.NewReplacer("-", "_", " ", "", "\t", "").Replace(strings.ToLower(strings.TrimSpace(key)))
	return normalized == "api_key" || normalized == "apikey"
}

const evalSecretMarker = "@@EVALSCOPE_API_KEY_FILE:"

// unmarshalEvalJSON decodes one of the JSON blobs a user may pass through
// verbatim (dataset args, generation config). It goes through jsonutils rather
// than encoding/json so the same key-matching rules apply everywhere else.
func unmarshalEvalJSON(raw string, obj interface{}) error {
	doc, err := jsonutils.ParseString(strings.TrimSpace(raw))
	if err != nil {
		return err
	}
	return doc.Unmarshal(obj)
}

// buildEvalScopeSpec turns the stored input into exactly what the runner will
// execute. Nothing downstream re-derives these values, so what the UI shows is
// what ran.
func buildEvalScopeSpec(input *api.LLMEvalTaskCreateInput) (bench.EvalScopeSpec, error) {
	datasetArgs := map[string]map[string]interface{}{}
	if strings.TrimSpace(input.DatasetArgs) != "" {
		parsed := map[string]map[string]interface{}{}
		if err := unmarshalEvalJSON(input.DatasetArgs, &parsed); err != nil {
			return bench.EvalScopeSpec{}, errors.Wrap(httperrors.ErrInputParameter,
				"dataset_args must be a JSON object keyed by dataset name")
		}
		datasetArgs = parsed
	}
	if input.FewShotNum > 0 {
		for _, dataset := range input.Datasets {
			entry := datasetArgs[dataset]
			if entry == nil {
				entry = map[string]interface{}{}
			}
			if _, ok := entry["few_shot_num"]; !ok {
				entry["few_shot_num"] = input.FewShotNum
			}
			datasetArgs[dataset] = entry
		}
	}
	if path := strings.TrimSpace(input.LocalDatasetPath); path != "" {
		if len(input.Datasets) != 1 {
			return bench.EvalScopeSpec{}, httperrors.NewInputParameterError(
				"local_dataset_path requires exactly one dataset; use dataset_args for per-dataset paths")
		}
		dataset := input.Datasets[0]
		entry := datasetArgs[dataset]
		if entry == nil {
			entry = map[string]interface{}{}
		}
		// local_path replaces dataset_id upstream, so an offline run points
		// the dataset at a file from the mounted package instead of ModelScope.
		if _, ok := entry["local_path"]; !ok {
			entry["local_path"] = path
		}
		datasetArgs[dataset] = entry
	}
	// Drop mistaken /opt/evalscope/datasets/<hub>.jsonl paths (UI used to mark
	// every catalog entry offline). Hub datasets live in the ModelScope cache;
	// a fake local_path makes EvalScope treat the path as a hub repo id.
	scrubMistakenBundledEvalDatasetPaths(datasetArgs)
	// Image-bundled offline datasets (e.g. general_mcq) must not fall through
	// to ModelScope: the hub has no modelscope/general_mcq repo, and preflight
	// then fails with NotExistError before any model call.
	injectBundledEvalDatasetPaths(input.Datasets, datasetArgs)

	generation := map[string]interface{}{}
	if strings.TrimSpace(input.GenerationConfig) != "" {
		if err := unmarshalEvalJSON(input.GenerationConfig, &generation); err != nil {
			return bench.EvalScopeSpec{}, errors.Wrap(httperrors.ErrInputParameter,
				"generation_config must be a JSON object")
		}
	}

	spec := bench.EvalScopeSpec{
		Model:            input.Model,
		ModelID:          input.ModelReportId,
		APIURL:           input.TargetUrl,
		Datasets:         input.Datasets,
		DatasetArgs:      datasetArgs,
		GenerationConfig: generation,
		Limit:            input.Limit,
		Repeats:          input.Repeats,
		Seed:             input.Seed,
		EvalBatchSize:    input.EvalBatchSize,
		IgnoreErrors:     input.IgnoreErrors,
		// On by default: the timings come out of the same requests the grader
		// is already making, and having them costs nothing.
		CollectPerf: input.CollectPerf == nil || *input.CollectPerf,
		WorkDir:     evalRemoteWorkDir(input),
		ApiKeyFile:  api.LLMEvalRemoteApiKeyFile,
	}
	if spec.ModelID == "" {
		spec.ModelID = input.Model
	}
	if strings.TrimSpace(input.ApiKey) == "" {
		// A managed deployment has no credential to store. EvalScope insists on
		// a non-empty key, so send something identifiable rather than letting
		// it fall back to its own "EMPTY" default.
		spec.ApiKey = api.LLMEvalNoAuthApiKey
	}
	if strings.TrimSpace(input.Judge) != "" {
		judge, err := parseEvalJudgeSpec(input.Judge)
		if err != nil {
			return bench.EvalScopeSpec{}, err
		}
		if strings.TrimSpace(input.JudgeApiKey) != "" {
			for i := range judge.Models {
				judge.Models[i].ApiKeyFile = api.LLMEvalRemoteJudgeApiKeyFile
			}
		}
		spec.Judge = judge
	}
	return spec, nil
}

func evalRemoteWorkDir(input *api.LLMEvalTaskCreateInput) string {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = "eval"
	}
	return api.LLMEvalRemoteWorkDir + "/" + name
}

// evalRowDatasets parses the stored datasets column back into a list.
func evalRowDatasets(t *SLLMEvalTask) ([]string, error) {
	if strings.TrimSpace(t.Datasets) == "" {
		return nil, errors.Wrapf(httperrors.ErrInvalidStatus,
			"evaluation task %s has no datasets stored", t.Id)
	}
	var datasets []string
	doc, err := jsonutils.ParseString(t.Datasets)
	if err != nil {
		return nil, errors.Wrap(err, "parse stored datasets")
	}
	if err := doc.Unmarshal(&datasets); err != nil {
		return nil, errors.Wrap(err, "unmarshal stored datasets")
	}
	return datasets, nil
}

// rebuildEvalSpecForUpdate re-derives the spec a retry would run with after
// run-config fields were edited. The stored EvalSpec describes the last
// execution and must not survive an edit untouched: the row's columns are
// what the next run has to execute, so the merge goes through the same
// builder and validator as create. Anything invalid is rejected here, before
// the row changes.
//
// GenerationConfig has no column of its own — it lives only inside the
// persisted spec and updates cannot change it — so it carries over from the
// create-validated snapshot untouched. Create-only inputs (local_dataset_path,
// model_args) are likewise not re-derivable from columns; a task that used
// them must express per-dataset overrides through dataset_args.
func rebuildEvalSpecForUpdate(t *SLLMEvalTask, input *api.LLMEvalTaskUpdateInput) (bench.EvalScopeSpec, *api.LLMEvalTaskCreateInput, error) {
	base := bench.EvalScopeSpec{}
	if strings.TrimSpace(t.EvalConfigSnapshot) == "" {
		return bench.EvalScopeSpec{}, nil, errors.Wrapf(httperrors.ErrInvalidStatus,
			"evaluation task %s has no create-validated evaluator spec to rebuild from", t.Id)
	}
	doc, err := jsonutils.ParseString(t.EvalConfigSnapshot)
	if err != nil {
		return bench.EvalScopeSpec{}, nil, errors.Wrap(err, "parse create-validated evaluator spec")
	}
	if err := doc.Unmarshal(&base); err != nil {
		return bench.EvalScopeSpec{}, nil, errors.Wrap(err, "unmarshal create-validated evaluator spec")
	}

	datasets, err := evalRowDatasets(t)
	if err != nil {
		return bench.EvalScopeSpec{}, nil, err
	}
	if input.Datasets != nil {
		datasets, err = normalizeEvalDatasets(input.Datasets)
		if err != nil {
			return bench.EvalScopeSpec{}, nil, err
		}
	}
	datasetArgs := t.DatasetArgs
	if input.DatasetArgs != nil {
		datasetArgs = *input.DatasetArgs
	}
	model := t.Model
	if input.Model != nil {
		model = strings.TrimSpace(*input.Model)
	}
	targetURL := t.TargetUrl
	if input.TargetUrl != nil {
		targetURL = strings.TrimSpace(*input.TargetUrl)
	}
	judge := t.Judge
	if input.Judge != nil {
		judge = *input.Judge
	}
	// ModelReportId defaults to the model at create and has no edit path of
	// its own. An edit that changes the model follows it when the stored id is
	// still the default, so reports do not stay filed under a name the target
	// no longer serves; a deliberately chosen id is kept.
	modelReportId := t.ModelReportId
	if modelReportId == "" || modelReportId == t.Model {
		modelReportId = model
	}

	merged := &api.LLMEvalTaskCreateInput{
		LLMId:           t.LLMId,
		LLMDeploymentId: t.LLMDeploymentId,
		Backend:         t.Backend,
		TargetUrl:       targetURL,
		Model:           model,
		ModelReportId:   modelReportId,
		NetworkId:       t.NetworkId,
		Datasets:        datasets,
		DatasetArgs:     datasetArgs,
		FewShotNum:      t.FewShotNum,
		Seed:            t.Seed,
		Repeats:         t.Repeats,
		EvalBatchSize:   t.EvalBatchSize,
		Limit:           t.Limit,
		Judge:           judge,
		IgnoreErrors:    t.IgnoreErrors,
		// Not every column feeds the spec, but the ones that do must survive
		// an edit: collect_perf is a create-time choice with no edit path.
		CollectPerf:        t.CollectPerf,
		MaxDurationSeconds: t.MaxDurationSeconds,
		RunnerCPU:          t.RunnerCPU,
		RunnerMemoryMB:     t.RunnerMemoryMB,
	}
	merged.Name = t.Name
	if input.FewShotNum != nil {
		merged.FewShotNum = *input.FewShotNum
	}
	if input.Seed != nil {
		merged.Seed = *input.Seed
	}
	if input.Repeats != nil {
		merged.Repeats = *input.Repeats
	}
	if input.EvalBatchSize != nil {
		merged.EvalBatchSize = *input.EvalBatchSize
	}
	if input.Limit != nil {
		merged.Limit = *input.Limit
	}
	if len(base.GenerationConfig) > 0 {
		encoded, mErr := json.Marshal(base.GenerationConfig)
		if mErr != nil {
			return bench.EvalScopeSpec{}, nil, errors.Wrap(mErr, "encode generation config")
		}
		merged.GenerationConfig = string(encoded)
	}
	// The persisted spec records where a credential lives, never the
	// credential itself (both ApiKey fields are json:"-"), so presence is all
	// the rebuild needs. A sealed column counts as present.
	if strings.TrimSpace(t.ApiKey) != "" {
		merged.ApiKey = "set"
	}
	if input.ApiKey != nil {
		if strings.TrimSpace(*input.ApiKey) != "" {
			merged.ApiKey = "set"
		} else {
			merged.ApiKey = ""
		}
	}
	if strings.TrimSpace(t.JudgeApiKey) != "" {
		merged.JudgeApiKey = "set"
	}
	if input.JudgeApiKey != nil {
		if strings.TrimSpace(*input.JudgeApiKey) != "" {
			merged.JudgeApiKey = "set"
		} else {
			merged.JudgeApiKey = ""
		}
	}

	defaultLLMEvalTaskInput(merged)
	if err := validateLLMEvalTaskInput(merged); err != nil {
		return bench.EvalScopeSpec{}, nil, err
	}
	spec, err := buildEvalScopeSpec(merged)
	if err != nil {
		return bench.EvalScopeSpec{}, nil, err
	}
	if _, err := bench.EvalScopeRunCommand(spec); err != nil {
		return bench.EvalScopeSpec{}, nil, errors.Wrap(err, "invalid evaluation configuration")
	}
	return spec, merged, nil
}

func resolveEvalImage(ctx context.Context, userCred mcclient.TokenCredential, imageName string) (*SLLMImage, error) {
	if imageName != "" {
		obj, err := GetLLMImageManager().FetchByIdOrName(ctx, userCred, imageName)
		if err != nil {
			return nil, errors.Wrap(err, "fetch eval image")
		}
		image := obj.(*SLLMImage)
		if image.LLMType != string(api.LLM_IMAGE_TYPE_EVAL) {
			return nil, errors.Wrapf(httperrors.ErrInputParameter, "image %s is not eval type", image.Name)
		}
		return image, nil
	}
	defaultImage := strings.TrimSpace(options.Options.LLMEvalDefaultImage)
	if defaultImage == "" {
		defaultImage = api.LLMEvalDefaultImage
	}
	name, label := parseImageRef(defaultImage)
	for _, candidate := range evalImageLabelCandidates(label) {
		image := &SLLMImage{}
		err := GetLLMImageManager().Query().
			Equals("image_name", name).
			Equals("image_label", candidate).
			Equals("llm_type", string(api.LLM_IMAGE_TYPE_EVAL)).
			First(image)
		if err != nil {
			continue
		}
		image.SetModelManager(GetLLMImageManager(), image)
		if candidate != label {
			log.Infof("default eval image %s:%s not found; using registered %s:%s",
				name, label, image.ImageName, image.ImageLabel)
		}
		return image, nil
	}
	// No legacy / configured row yet — auto-create like GuideLLM does for
	// benchmarks, so a fresh install can run evals without climc seed.
	return EnsureDefaultEvalImage(ctx)
}

// EnsureDefaultEvalImage returns the llm_image record matching the configured
// default EvalScope image (options.Options.LLMEvalDefaultImage, falling back to
// api.LLMEvalDefaultImage). When no such record exists it is auto-created as a
// public manual eval image, so capability evaluation works out of the box —
// including offline deployments where the option points at a locally reachable
// registry. Legacy single-arch tags (*-amd64/*-arm64) are still preferred by
// resolveEvalImage when present; this only inserts the canonical multi-arch ref.
func EnsureDefaultEvalImage(ctx context.Context) (*SLLMImage, error) {
	defaultImage := strings.TrimSpace(options.Options.LLMEvalDefaultImage)
	if defaultImage == "" {
		defaultImage = api.LLMEvalDefaultImage
	}
	name, label := parseImageRef(defaultImage)
	image := &SLLMImage{}
	err := GetLLMImageManager().Query().
		Equals("image_name", name).
		Equals("image_label", label).
		Equals("llm_type", string(api.LLM_IMAGE_TYPE_EVAL)).
		First(image)
	if err == nil {
		image.SetModelManager(GetLLMImageManager(), image)
		return image, nil
	}
	if errors.Cause(err) != sql.ErrNoRows {
		return nil, errors.Wrap(err, "query default eval image")
	}

	isPublic := true
	input := api.LLMImageCreateInput{
		SharableVirtualResourceCreateInput: apis.SharableVirtualResourceCreateInput{
			SharableResourceBaseCreateInput: apis.SharableResourceBaseCreateInput{
				IsPublic:    &isPublic,
				PublicScope: "system",
			},
		},
		ImageName:   name,
		ImageLabel:  label,
		LLMType:     string(api.LLM_IMAGE_TYPE_EVAL),
		ImageSource: api.LLM_IMAGE_SOURCE_MANUAL,
	}
	input.Name = defaultEvalImageName(name, label)
	adminCred := auth.AdminCredential()
	obj, err := db.DoCreate(GetLLMImageManager(), ctx, adminCred, nil, jsonutils.Marshal(input), adminCred)
	if err != nil {
		existing := &SLLMImage{}
		existErr := GetLLMImageManager().Query().
			Equals("image_name", name).
			Equals("image_label", label).
			Equals("llm_type", string(api.LLM_IMAGE_TYPE_EVAL)).
			First(existing)
		if existErr == nil {
			existing.SetModelManager(GetLLMImageManager(), existing)
			log.Infof("default eval llm_image %s created concurrently, reuse %s", defaultImage, existing.GetId())
			return existing, nil
		}
		return nil, errors.Wrap(err, "auto create default eval llm_image")
	}
	image = obj.(*SLLMImage)
	log.Infof("auto created default eval llm_image %s (%s)", defaultImage, image.GetId())
	return image, nil
}

// defaultEvalImageName derives the llm_image name for the auto-created default
// eval image: "default-eval-" + sanitized label + a short hash of the full ref.
func defaultEvalImageName(imageName, label string) string {
	base := strings.Trim(sanitizeBenchmarkImageLabel(label), "-")
	if base == "" {
		base = strings.Trim(sanitizeBenchmarkImageLabel(imageName), "-")
	}
	if len(base) > 100 {
		base = base[:100]
	}
	parts := []string{"default-eval"}
	if base != "" {
		parts = append(parts, base)
	}
	hash := crc32.ChecksumIEEE([]byte(imageName + ":" + label))
	parts = append(parts, fmt.Sprintf("%08x", hash))
	return strings.Join(parts, "-")
}

// evalImageLabelCandidates lists the default tag first, then the opposite
// amd64/arm64 spelling, then the version without an arch suffix. The llm
// service host architecture is not the runner host architecture, so a
// hard-coded -amd64 default must not be the only thing resolveEvalImage
// looks for on an arm64 cluster.
func evalImageLabelCandidates(label string) []string {
	label = strings.TrimSpace(label)
	if label == "" {
		return []string{"latest"}
	}
	out := []string{label}
	seen := map[string]bool{label: true}
	add := func(next string) {
		next = strings.TrimSpace(next)
		if next == "" || seen[next] {
			return
		}
		seen[next] = true
		out = append(out, next)
	}
	switch {
	case strings.HasSuffix(label, "-amd64"):
		base := strings.TrimSuffix(label, "-amd64")
		add(base + "-arm64")
		add(base + "-aarch64")
		add(base)
	case strings.HasSuffix(label, "-arm64"):
		base := strings.TrimSuffix(label, "-arm64")
		add(base + "-amd64")
		add(base + "-aarch64")
		add(base)
	case strings.HasSuffix(label, "-aarch64"):
		base := strings.TrimSuffix(label, "-aarch64")
		add(base + "-arm64")
		add(base + "-amd64")
		add(base)
	default:
		// Multi-arch default tag (e.g. 1.15.1): also accept legacy
		// single-arch llm_image rows that predate the manifest.
		add(label + "-amd64")
		add(label + "-arm64")
		add(label + "-aarch64")
	}
	return out
}

func evalImageVersion(image *SLLMImage) string {
	if image == nil {
		return ""
	}
	if image.ImageLabel != "" {
		return image.ImageLabel
	}
	return image.ImageName
}

func evalWorkDirRoot() string {
	if root := strings.TrimSpace(options.Options.LLMEvalWorkDir); root != "" {
		return root
	}
	return "/opt/cloud/workspace/llm/evaluations"
}

// removeEvalWorkDir drops the copied-out artifacts of one task. Callers must
// have checked the path against the configured root first: this is a recursive
// delete of a path that originated in user input.
func removeEvalWorkDir(path string) error {
	if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
		return errors.Wrapf(err, "remove evaluation workdir %s", path)
	}
	return nil
}

// ---------------------------------------------------------------------------
// lifecycle
// ---------------------------------------------------------------------------

func (man *SLLMEvalTaskManager) CreateAndStart(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	input *api.LLMEvalTaskCreateInput,
) (*SLLMEvalTask, error) {
	data := jsonutils.Marshal(input)
	obj, err := db.DoCreate(man, ctx, userCred, nil, data, ownerId)
	if err != nil {
		return nil, errors.Wrap(err, "DoCreate eval task")
	}
	task := obj.(*SLLMEvalTask)
	// Materialise the resolved spec on the row before anything can start: the
	// run task reads the spec back from the row, and a task that was created but
	// never started should still show what it would have run. The run overwrites
	// it with the spec that actually executed, which is what makes a regrade
	// distinguishable from a re-inference.
	if spec, err := buildEvalScopeSpec(input); err != nil {
		log.Errorf("build evaluator spec for %s: %s", task.Id, err)
	} else if err := task.SetEvalSpec(ctx, spec); err != nil {
		log.Errorf("record evaluator spec for %s: %s", task.Id, err)
	}
	func() {
		lockman.LockObject(ctx, task)
		defer lockman.ReleaseObject(ctx, task)
		task.PostCreate(ctx, userCred, ownerId, nil, data)
		if err := man.GetExtraHook().AfterPostCreate(ctx, userCred, ownerId, task, nil, data); err != nil {
			logclient.AddActionLogWithContext(ctx, task, logclient.ACT_POST_CREATE_HOOK, err, userCred, false)
		}
	}()
	notes := task.GetShortDesc(ctx)
	db.OpsLog.LogEvent(task, db.ACT_CREATE, notes, userCred)
	logclient.AddActionLogWithContext(ctx, task, logclient.ACT_CREATE, notes, userCred, true)
	man.OnCreateComplete(ctx, []db.IModel{task}, userCred, ownerId, nil, []jsonutils.JSONObject{data})
	return task, nil
}

func (t *SLLMEvalTask) PostCreate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	// Secrets arrive in the create payload; seal them and drop them from the
	// data that gets logged, so no code path below can print a key by accident.
	apiKey, judgeKey := "", ""
	if data != nil {
		if value, err := data.GetString("api_key"); err == nil {
			apiKey = strings.TrimSpace(value)
		}
		if value, err := data.GetString("judge_api_key"); err == nil {
			judgeKey = strings.TrimSpace(value)
		}
		if dict, ok := data.(*jsonutils.JSONDict); ok {
			dict.RemoveIgnoreCase("api_key")
			dict.RemoveIgnoreCase("judge_api_key")
		}
	}
	t.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	if apiKey != "" || judgeKey != "" {
		if err := t.sealKeys(apiKey, judgeKey); err != nil {
			log.Errorf("seal eval task %s keys: %s", t.Id, err)
			_ = t.SetState(ctx, userCred, api.LLMEvalStateError)
			return
		}
	}
	if err := t.StartRunTask(ctx, userCred, "", false, false); err != nil {
		logclient.AddActionLogWithContext(ctx, t, logclient.ACT_EVALUATION_RUN, err, userCred, false)
		_ = t.SetState(ctx, userCred, api.LLMEvalStateError)
	}
}

func (t *SLLMEvalTask) sealKeys(apiKey, judgeKey string) error {
	sealed := t.ApiKey
	sealedJudge := t.JudgeApiKey
	if strings.TrimSpace(apiKey) != "" {
		value, err := sealBenchmarkAPIKey(t.Id, apiKey)
		if err != nil {
			return errors.Wrap(err, "seal target api key")
		}
		sealed = value
	}
	if strings.TrimSpace(judgeKey) != "" {
		value, err := sealBenchmarkAPIKey(t.Id, judgeKey)
		if err != nil {
			return errors.Wrap(err, "seal judge api key")
		}
		sealedJudge = value
	}
	_, err := db.Update(t, func() error {
		t.ApiKey = sealed
		t.JudgeApiKey = sealedJudge
		return nil
	})
	return err
}

func (t *SLLMEvalTask) OpenApiKey() (string, error) {
	if strings.TrimSpace(t.ApiKey) == "" {
		// Same placeholder the spec was built with, so the file written into the
		// runner always matches what the persisted spec describes.
		return api.LLMEvalNoAuthApiKey, nil
	}
	return OpenBenchmarkAPIKey(t.Id, t.ApiKey)
}

func (t *SLLMEvalTask) OpenJudgeApiKey() (string, error) {
	if strings.TrimSpace(t.JudgeApiKey) == "" {
		return "", nil
	}
	return OpenBenchmarkAPIKey(t.Id, t.JudgeApiKey)
}

func (t *SLLMEvalTask) SetState(ctx context.Context, userCred mcclient.TokenCredential, state string) error {
	_, err := db.Update(t, func() error {
		t.State = state
		return nil
	})
	return err
}

// SetRunning marks the task as running and stamps StartedAt for this attempt.
// DurationSeconds is cleared so a retry does not inherit the previous run's clock.
func (t *SLLMEvalTask) SetRunning(ctx context.Context, userCred mcclient.TokenCredential) error {
	now := time.Now().UTC()
	_, err := db.Update(t, func() error {
		t.State = api.LLMEvalStateRunning
		t.StartedAt = now
		t.FinishedAt = time.Time{}
		t.DurationSeconds = 0
		return nil
	})
	return err
}

func (t *SLLMEvalTask) SetRunner(ctx context.Context, serverId string) error {
	_, err := db.Update(t, func() error {
		t.RunnerServerId = serverId
		return nil
	})
	return err
}

func (t *SLLMEvalTask) SetMessage(ctx context.Context, message string) error {
	_, err := db.Update(t, func() error {
		t.Message = message
		return nil
	})
	return err
}

// FinishRun settles the state after the task returns. A stop request wins over
// the error: cancelling a run is not a failure, and recording it as one makes
// real failures harder to find later.
func (t *SLLMEvalTask) FinishRun(ctx context.Context, runErr error) (string, error) {
	lockman.LockObject(ctx, t)
	defer lockman.ReleaseObject(ctx, t)

	obj, err := GetLLMEvalTaskManager().FetchById(t.Id)
	if err != nil {
		return "", err
	}
	current := obj.(*SLLMEvalTask)
	state := api.LLMEvalStateCompleted
	if current.StopRequested {
		state = api.LLMEvalStateStopped
	} else if runErr != nil {
		state = api.LLMEvalStateError
	}
	now := time.Now().UTC()
	_, err = db.Update(current, func() error {
		current.State = state
		current.FinishedAt = now
		if !current.StartedAt.IsZero() {
			secs := int(now.Sub(current.StartedAt).Seconds())
			if secs < 0 {
				secs = 0
			}
			current.DurationSeconds = secs
		}
		return nil
	})
	if err == nil {
		t.State = state
		t.StopRequested = current.StopRequested
		t.FinishedAt = current.FinishedAt
		t.DurationSeconds = current.DurationSeconds
		t.StartedAt = current.StartedAt
	}
	return state, err
}

// FinishRunMessage settles a run and records why it ended. The message is
// written first because FinishRun re-reads the row: setting it afterwards
// would race with the state update and could be lost.
func (t *SLLMEvalTask) FinishRunMessage(ctx context.Context, runErr error, message string) (string, error) {
	if runErr != nil && strings.TrimSpace(message) != "" {
		if err := t.SetMessage(ctx, message); err != nil {
			return "", err
		}
	}
	return t.FinishRun(ctx, runErr)
}

func resetLLMEvalResultFields(task *SLLMEvalTask) {
	task.TaskId = ""
	task.StopRequested = false
	task.RunnerServerId = ""
	task.LogPath = ""
	task.Report = nil
	task.RawLog = ""
	task.Message = ""
	task.AverageScore = 0
	task.SampleTotal = 0
	task.ScoredTotal = 0
	task.StatusFailed = 0
	task.ExtractionFailureRate = 0
	task.AvgLatencySeconds = 0
	task.AvgOutputTokensPerSec = 0
	task.TotalInputTokens = 0
	task.TotalOutputTokens = 0
	task.ReportedDatasetCount = 0
	task.ArtifactStorage = ""
	task.ArtifactStorageMessage = ""
	task.StartedAt = time.Time{}
	task.FinishedAt = time.Time{}
	task.DurationSeconds = 0
}

func (t *SLLMEvalTask) StartRunTask(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	parentTaskId string,
	replaceRunner bool,
	regradeOnly bool,
) error {
	params := jsonutils.NewDict()
	if replaceRunner {
		params.Set("replace_runner", jsonutils.JSONTrue)
	}
	if regradeOnly {
		params.Set("regrade_only", jsonutils.JSONTrue)
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMEvalRunTask", t, userCred, params, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask LLMEvalRunTask")
	}
	if _, err := db.Update(t, func() error {
		t.TaskId = task.GetId()
		t.State = api.LLMEvalStatePending
		return nil
	}); err != nil {
		return err
	}
	return task.ScheduleRun(nil)
}

// UpdateReport stores the parsed report and the flat columns that make a
// leaderboard queryable without parsing JSON per row.
func (t *SLLMEvalTask) UpdateReport(ctx context.Context, userCred mcclient.TokenCredential, report *api.LLMEvalTaskReport) error {
	if report == nil {
		return nil
	}
	_, err := db.Update(t, func() error {
		t.Report = report
		t.ReportedDatasetCount = report.DatasetNum
		t.SampleTotal = report.SampleTotal
		t.ScoredTotal = report.ScoredTotal
		t.StatusFailed = report.StatusFailed
		t.ExtractionFailureRate = report.ExtractionFailureRate
		t.AverageScore = report.AverageScore
		t.AvgLatencySeconds = report.AvgLatencySeconds
		t.AvgOutputTokensPerSec = report.AvgOutputTokensPerSecond
		t.TotalInputTokens = report.TotalInputTokens
		t.TotalOutputTokens = report.TotalOutputTokens
		t.Message = report.Message
		return nil
	})
	return err
}

func (t *SLLMEvalTask) UpdateLogPath(ctx context.Context, logPath string) error {
	_, err := db.Update(t, func() error {
		t.LogPath = logPath
		return nil
	})
	return err
}

func (t *SLLMEvalTask) UpdateArtifactLocations(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	locations map[string]string,
	storage, message string,
) error {
	_, err := db.Update(t, func() error {
		t.LogPath = locations["log"]
		t.ArtifactStorage = storage
		t.ArtifactStorageMessage = message
		return nil
	})
	return err
}

func (t *SLLMEvalTask) ArtifactPath(kind string) (string, error) {
	switch kind {
	case "log":
		return t.LogPath, nil
	default:
		return "", httperrors.NewInputParameterError("unknown evaluation artifact type %s", kind)
	}
}

// IsExternal reports whether the task points at a bare endpoint rather than at
// a managed deployment. External targets have no server to borrow a network
// from, so the runner needs an explicit network.
func (t *SLLMEvalTask) IsExternal() bool {
	return strings.TrimSpace(t.LLMId) == "" && strings.TrimSpace(t.LLMDeploymentId) == ""
}

// EvalScopeSpec returns the configuration the runner will execute. The stored
// spec is authoritative: re-deriving it from the columns at run time would let
// a row whose config was edited after validation run something nobody checked.
// Before the first run the create-time snapshot stands in for it.
func (t *SLLMEvalTask) EvalScopeSpec() (bench.EvalScopeSpec, error) {
	spec := bench.EvalScopeSpec{}
	stored := t.EvalSpec
	if strings.TrimSpace(stored) == "" {
		// A task that never got as far as writing the spec it ran still has the
		// config create validated. Falling back to it keeps a create/retry
		// round trip from failing on a bookkeeping column, and both columns are
		// produced by the same builder, so nothing unvalidated can run.
		stored = t.EvalConfigSnapshot
	}
	if strings.TrimSpace(stored) == "" {
		return spec, errors.Wrapf(httperrors.ErrInvalidStatus, "evaluation task %s has no evaluator spec", t.Id)
	}
	doc, err := jsonutils.ParseString(stored)
	if err != nil {
		return spec, errors.Wrap(err, "parse stored evaluator spec")
	}
	if err := doc.Unmarshal(&spec); err != nil {
		return spec, errors.Wrap(err, "unmarshal evaluator spec")
	}
	// Older rows may lack local_path for image-bundled datasets (or carry a
	// mistaken hub *.jsonl path); normalize before the runner sees the spec.
	if spec.DatasetArgs == nil {
		spec.DatasetArgs = map[string]map[string]interface{}{}
	}
	scrubMistakenBundledEvalDatasetPaths(spec.DatasetArgs)
	injectBundledEvalDatasetPaths(spec.Datasets, spec.DatasetArgs)
	return spec, nil
}

// scrubMistakenBundledEvalDatasetPaths removes local_path values that point at
// the bundled dataset directory for datasets that are not actually shipped as
// jsonl there. Those datasets must resolve through the prefetched ModelScope
// cache; keeping the fake path makes EvalScope request
// modelscope//opt/evalscope/datasets/<name>.jsonl and fail with NotExistError.
func scrubMistakenBundledEvalDatasetPaths(datasetArgs map[string]map[string]interface{}) {
	if datasetArgs == nil {
		return
	}
	prefix := strings.TrimRight(api.LLMEvalBundledDatasetDir, "/") + "/"
	for dataset, entry := range datasetArgs {
		if entry == nil {
			continue
		}
		path, _ := entry["local_path"].(string)
		path = strings.TrimSpace(path)
		if path == "" || !strings.HasPrefix(path, prefix) {
			continue
		}
		if api.LLMEvalBundledDatasetLocalPath(dataset) != "" {
			continue
		}
		delete(entry, "local_path")
		if len(entry) == 0 {
			delete(datasetArgs, dataset)
		} else {
			datasetArgs[dataset] = entry
		}
	}
}

// injectBundledEvalDatasetPaths sets local_path for datasets the evalscope
// image ships under /opt/evalscope/datasets, unless the caller already chose
// one. Explicit empty local_path is left alone so an intentional override still
// wins.
func injectBundledEvalDatasetPaths(datasets []string, datasetArgs map[string]map[string]interface{}) {
	if datasetArgs == nil {
		return
	}
	for _, dataset := range datasets {
		path := api.LLMEvalBundledDatasetLocalPath(dataset)
		if path == "" {
			continue
		}
		entry := datasetArgs[dataset]
		if entry == nil {
			entry = map[string]interface{}{}
		}
		if _, ok := entry["local_path"]; ok {
			continue
		}
		entry["local_path"] = path
		datasetArgs[dataset] = entry
	}
}

// SetEvalSpec records the spec actually used, which for a regrade differs from
// the stored one by the cache and review flags. Keeping it in the row means the
// record always describes the run that produced the numbers.
func (t *SLLMEvalTask) SetEvalSpec(ctx context.Context, spec bench.EvalScopeSpec) error {
	encoded, err := spec.MarshalJSONString()
	if err != nil {
		return errors.Wrap(err, "marshal evaluator spec")
	}
	_, err = db.Update(t, func() error {
		t.EvalSpec = encoded
		return nil
	})
	return err
}

func (t *SLLMEvalTask) UpdateRawLog(ctx context.Context, rawLog string) error {
	_, err := db.Update(t, func() error {
		t.RawLog = rawLog
		return nil
	})
	return err
}

// ArtifactObjectURI resolves one relative artifact path of this task to its
// stored location. The relative path is validated by the store, so a caller
// cannot walk out of this task's prefix.
func (t *SLLMEvalTask) ArtifactObjectURI(relKey string) (string, error) {
	if t.ArtifactStorage != api.LLMBenchmarkArtifactStorageMinio {
		return "", httperrors.NewInputParameterError("evaluation artifacts are stored locally")
	}
	return bench.DefaultEvalArtifactStore().OwnerObjectURI(t.ProjectId, t.Id, relKey)
}

func (t *SLLMEvalTask) ListArtifacts(ctx context.Context) ([]string, error) {
	if t.ArtifactStorage != api.LLMBenchmarkArtifactStorageMinio {
		return nil, httperrors.NewInputParameterError("evaluation artifacts are stored locally")
	}
	return bench.DefaultEvalArtifactStore().ListOwner(ctx, t.ProjectId, t.Id)
}

// ---------------------------------------------------------------------------
// actions
// ---------------------------------------------------------------------------

func (t *SLLMEvalTask) ValidateUpdateCondition(ctx context.Context) error {
	return validateEvalMutableState(t.State)
}

// PostUpdate releases a runner the caller just said they no longer want kept.
// Region refuses a plain server-delete on a runner ("Virtual server is locked,
// cannot delete") because runners are created protected against accidental
// deletion, so without this the only way to give the container's CPU and memory
// back would be to delete the evaluation record together with its report.
func (t *SLLMEvalTask) PostUpdate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	t.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	keep, err := data.Bool("keep_runner")
	if err != nil || keep || t.KeepRunner || t.RunnerServerId == "" {
		return
	}
	if !utils.IsInStringArray(t.State, []string{
		api.LLMEvalStateCompleted, api.LLMEvalStateStopped, api.LLMEvalStateError,
	}) {
		// A running run owns that container; the run itself releases it when
		// it finishes. Taking it away here would fail the evaluation.
		return
	}
	if err := t.DeleteRunnerServer(ctx, userCred); err != nil {
		// The row is updated either way; a leaked runner is visible in the
		// console and retry recreates what it needs.
		log.Warningf("release runner of evaluation %s: %s", t.Id, err)
	}
}

func validateEvalMutableState(state string) error {
	if utils.IsInStringArray(state, []string{
		api.LLMEvalStatePending, api.LLMEvalStateQueued, api.LLMEvalStateRunning, api.LLMEvalStateEvaluating,
	}) {
		return httperrors.NewInvalidStatusError("evaluation is %s, stop it first", state)
	}
	return nil
}

func (t *SLLMEvalTask) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.LLMEvalTaskUpdateInput,
) (api.LLMEvalTaskUpdateInput, error) {
	if err := validateEvalMutableState(t.State); err != nil {
		return input, err
	}
	if input.Datasets != nil {
		datasets, err := normalizeEvalDatasets(input.Datasets)
		if err != nil {
			return input, err
		}
		input.Datasets = datasets
	}
	if input.Repeats != nil && (*input.Repeats < 1 || *input.Repeats > evalMaxRepeats) {
		return input, httperrors.NewInputParameterError("repeats must be within 1..%d", evalMaxRepeats)
	}
	if input.EvalBatchSize != nil && (*input.EvalBatchSize < 1 || *input.EvalBatchSize > 256) {
		return input, httperrors.NewInputParameterError("eval_batch_size must be within 1..256")
	}
	if input.Limit != nil && *input.Limit < 0 {
		return input, httperrors.NewInputParameterError("limit must not be negative")
	}
	if input.MaxDurationSeconds != nil {
		if err := validateEvalMaxDurationSeconds(*input.MaxDurationSeconds); err != nil {
			return input, err
		}
	}
	if input.Judge != nil && strings.TrimSpace(*input.Judge) != "" {
		if _, err := parseEvalJudgeSpec(*input.Judge); err != nil {
			return input, err
		}
	}
	if input.ChangesRunConfig() {
		// An edited run config is rebuilt and validated here, so a merge the
		// evaluator would refuse is rejected before the row changes instead
		// of surfacing as a failed run. PreUpdate runs the same rebuild and
		// stores its result.
		if _, _, err := rebuildEvalSpecForUpdate(t, &input); err != nil {
			return input, err
		}
	}
	return input, nil
}

// validateEvalMaxDurationSeconds: 0 means "auto-estimate the wait"; a positive
// value is an absolute wait budget for the detached EvalScope process.
const evalMaxDurationSecondsCap = 72 * 3600

func validateEvalMaxDurationSeconds(seconds int) error {
	if seconds < 0 {
		return httperrors.NewInputParameterError("max_duration_seconds must not be negative")
	}
	if seconds > evalMaxDurationSecondsCap {
		return httperrors.NewInputParameterError(
			"max_duration_seconds must be <= %d (72h)", evalMaxDurationSecondsCap)
	}
	return nil
}

// PreUpdate keeps secrets out of the plain columns and keeps stale results from
// describing a run that no longer matches the row. The framework logs the
// update itself; what it must not log is a credential.
func (t *SLLMEvalTask) PreUpdate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) {
	dataDict, ok := data.(*jsonutils.JSONDict)
	if !ok {
		return
	}
	input := api.LLMEvalTaskUpdateInput{}
	_ = dataDict.Unmarshal(&input)
	if input.ApiKey != nil {
		sealed, err := sealEvalApiKeyUpdate(t.Id, input.ApiKey)
		if err != nil {
			// Keep the previously stored key: writing "" would destroy the
			// credential a retry needs, and the row would then silently run
			// with the no-auth placeholder instead of failing visibly.
			log.Errorf("seal eval task %s api key: %s", t.Id, err)
		} else if _, err := db.Update(t, func() error {
			t.ApiKey = sealed
			return nil
		}); err != nil {
			log.Errorf("update eval task %s api key: %s", t.Id, err)
		}
	}
	if input.JudgeApiKey != nil {
		sealed, err := sealEvalApiKeyUpdate(t.Id, input.JudgeApiKey)
		if err != nil {
			log.Errorf("seal eval task %s judge api key: %s", t.Id, err)
		} else if _, err := db.Update(t, func() error {
			t.JudgeApiKey = sealed
			return nil
		}); err != nil {
			log.Errorf("update eval task %s judge api key: %s", t.Id, err)
		}
	}
	dataDict.RemoveIgnoreCase("api_key")
	dataDict.RemoveIgnoreCase("judge_api_key")
	if input.ChangesRunConfig() {
		// Results are a property of the configuration that produced them. Once
		// the configuration moves, keeping the old numbers next to the new
		// config is how a wrong score survives a review. The stored EvalSpec
		// moves with them — it describes the run that was just invalidated,
		// and leaving it in place would make a retry execute the previous
		// spec while the row shows the edited one. The rebuild supplies the
		// spec the next run will use, clears EvalSpec so the run records its
		// own, and refreshes both snapshots.
		// ValidateUpdateData runs the same rebuild and rejects anything the
		// evaluator would refuse, so a failure here is a row that changed
		// underneath the update, not bad user input.
		spec, merged, rebuildErr := rebuildEvalSpecForUpdate(t, &input)
		if rebuildErr != nil {
			log.Errorf("rebuild evaluator spec of %s: %s", t.Id, rebuildErr)
		}
		encoded, snapshot := "", ""
		if rebuildErr == nil {
			var encErr error
			encoded, encErr = spec.MarshalJSONString()
			if encErr != nil {
				log.Errorf("encode evaluator spec of %s: %s", t.Id, encErr)
				encoded = ""
			} else {
				snapshot = rebuildEvalTargetSnapshot(t, merged)
			}
		}
		if _, err := db.Update(t, func() error {
			if encoded != "" {
				t.EvalSpec = ""
				t.EvalConfigSnapshot = encoded
				t.TargetSnapshot = snapshot
			}
			resetLLMEvalResultFields(t)
			return nil
		}); err != nil {
			log.Errorf("reset eval task %s results: %s", t.Id, err)
		}
	}
}

// sealEvalApiKeyUpdate seals a user-supplied credential for storage. An empty
// value clears the key; a seal failure is reported as an error rather than a
// silent empty string, so the caller keeps the previously stored key instead
// of destroying it.
func sealEvalApiKeyUpdate(id string, key *string) (string, error) {
	if key == nil {
		return "", nil
	}
	value := strings.TrimSpace(*key)
	if value == "" {
		return "", nil
	}
	return sealBenchmarkAPIKey(id, value)
}

// rebuildEvalTargetSnapshot refreshes the comparability record after a run
// config edit. The evaluator image version comes from the row's image; a
// fetch failure degrades to an empty version rather than blocking the update.
func rebuildEvalTargetSnapshot(t *SLLMEvalTask, merged *api.LLMEvalTaskCreateInput) string {
	imageName, version := "", ""
	if obj, err := GetLLMImageManager().FetchById(t.LLMImageId); err != nil {
		log.Warningf("fetch eval image %s of %s for target snapshot: %s", t.LLMImageId, t.Id, err)
	} else if image, ok := obj.(*SLLMImage); ok {
		imageName, version = image.Name, evalImageVersion(image)
	}
	return evalTargetSnapshotJSON(
		t.LLMId, t.LLMDeploymentId, t.LLMImageId, imageName, t.Backend,
		merged.TargetUrl, merged.Model, merged.Datasets,
		merged.FewShotNum, merged.Seed, merged.Repeats, merged.Limit, merged.EvalBatchSize,
		version)
}

// evalRetryPlan turns the two retry flags into what the run task needs.
// Re-grading rides on the predictions the runner already produced; without that
// container EvalScope would re-infer everything and the retry would silently
// cost a full run again while claiming otherwise, so the combination is
// rejected instead of quietly downgraded.
func evalRetryPlan(reuseRunner, regradeOnly bool) (replaceRunner bool, regrade bool, err error) {
	if regradeOnly && !reuseRunner {
		return false, false, httperrors.NewInvalidStatusError(
			"regrade_only requires reuse_runner, the cached predictions live in the runner")
	}
	return !reuseRunner, regradeOnly, nil
}

func (t *SLLMEvalTask) PerformRetry(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.LLMEvalTaskRetryInput,
) (jsonutils.JSONObject, error) {
	if err := validateEvalMutableState(t.State); err != nil {
		return nil, err
	}
	replaceRunner, regrade, err := evalRetryPlan(input.ReuseRunner, input.RegradeOnly)
	if err != nil {
		return nil, err
	}
	if input.ReuseRunner && strings.TrimSpace(t.RunnerServerId) == "" {
		// Better a 400 now than a task that goes to error when the run cannot
		// find the container: the runner is gone (stopped, released, or never
		// created), so there is nothing to reuse and the caller wants a run.
		return nil, httperrors.NewInvalidStatusError(
			"no evaluation runner to reuse, retry without reuse_runner to run it again")
	}
	previousRunner := t.RunnerServerId
	if _, err := db.Update(t, func() error {
		resetLLMEvalResultFields(t)
		if input.ReuseRunner {
			// The generations being re-graded, and the secrets the runner was
			// started with, live inside that container. Losing the id here
			// would turn a re-grade into a silent re-inference.
			t.RunnerServerId = previousRunner
		}
		return nil
	}); err != nil {
		return nil, errors.Wrap(err, "reset evaluation")
	}
	if err := t.StartRunTask(ctx, userCred, "", replaceRunner, regrade); err != nil {
		_ = t.SetState(ctx, userCred, api.LLMEvalStateError)
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, t, logclient.ACT_EVALUATION_RETRY, jsonutils.Marshal(map[string]bool{
		"reuse_runner": input.ReuseRunner,
		"regrade_only": regrade,
	}), userCred, true)
	return nil, nil
}

func (t *SLLMEvalTask) PerformStop(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) (jsonutils.JSONObject, error) {
	obj, err := GetLLMEvalTaskManager().FetchById(t.Id)
	if err != nil {
		return nil, err
	}
	current := obj.(*SLLMEvalTask)
	if !utils.IsInStringArray(current.State, []string{
		api.LLMEvalStatePending, api.LLMEvalStateQueued, api.LLMEvalStateRunning, api.LLMEvalStateEvaluating,
	}) {
		return nil, httperrors.NewInvalidStatusError("evaluation is %s", current.State)
	}
	if _, err := db.Update(current, func() error {
		current.StopRequested = true
		return nil
	}); err != nil {
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, current, logclient.ACT_EVALUATION_STOP, nil, userCred, true)
	stopLLMEvalAsync(current.Id, userCred)
	return nil, nil
}

// stopLLMEvalAsync tears the runner down out of band. The run polls
// StopRequested and exits on its own; deleting the server regardless means a
// wedged process cannot keep a container and its disk alive forever.
func stopLLMEvalAsync(taskId string, userCred mcclient.TokenCredential) {
	go func() {
		ctx := context.Background()
		obj, err := GetLLMEvalTaskManager().FetchById(taskId)
		if err != nil {
			log.Warningf("fetch eval task %s for stop: %s", taskId, err)
			return
		}
		task := obj.(*SLLMEvalTask)
		if err := task.DeleteRunnerServer(ctx, userCred); err != nil {
			log.Warningf("delete eval task %s runner: %s", taskId, err)
		}
	}()
}

func (t *SLLMEvalTask) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	if utils.IsInStringArray(t.State, []string{
		api.LLMEvalStatePending, api.LLMEvalStateQueued, api.LLMEvalStateRunning, api.LLMEvalStateEvaluating,
	}) {
		return httperrors.NewInvalidStatusError("evaluation is %s, stop it first", t.State)
	}
	return nil
}

func (t *SLLMEvalTask) CustomizeDelete(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) error {
	return t.StartDeleteTask(ctx, userCred, "")
}

func (t *SLLMEvalTask) StartDeleteTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	task, err := taskman.TaskManager.NewTask(ctx, "LLMEvalDeleteTask", t, userCred, nil, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask LLMEvalDeleteTask")
	}
	return task.ScheduleRun(nil)
}

func (t *SLLMEvalTask) Delete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return nil
}

func (t *SLLMEvalTask) RealDelete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return t.SVirtualResourceBase.Delete(ctx, userCred)
}

func (t *SLLMEvalTask) CleanupArtifacts(ctx context.Context) error {
	var firstErr error
	if err := bench.DefaultEvalArtifactStore().DeleteOwner(ctx, t.ProjectId, t.Id); err != nil {
		firstErr = err
	}
	if t.WorkDir == "" {
		return firstErr
	}
	if !benchmarkWorkDirIsSafe(evalWorkDirRoot(), t.WorkDir) {
		if firstErr != nil {
			return firstErr
		}
		return errors.Errorf("unsafe evaluation workdir %s", t.WorkDir)
	}
	if err := removeEvalWorkDir(t.WorkDir); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (t *SLLMEvalTask) runnerServerName() string {
	return "llm-eval-" + t.Id
}

func (t *SLLMEvalTask) DeleteRunnerServer(ctx context.Context, userCred mcclient.TokenCredential) error {
	ids := make([]string, 0, 2)
	if t.RunnerServerId != "" {
		ids = append(ids, t.RunnerServerId)
	}
	namedId, err := lookupBenchmarkRunnerId(ctx, userCred, t.runnerServerName())
	if err != nil {
		return err
	}
	if namedId != "" && namedId != t.RunnerServerId {
		ids = append(ids, namedId)
	}
	for _, id := range ids {
		if err := requestBenchmarkRunnerDelete(ctx, userCred, id); err != nil {
			return err
		}
		if err := waitBenchmarkRunnerDeleted(ctx, id); err != nil {
			return errors.Wrap(err, "wait eval runner server deleted")
		}
	}
	if t.RunnerServerId == "" {
		return nil
	}
	_, err = db.Update(t, func() error {
		t.RunnerServerId = ""
		return nil
	})
	return err
}

// RunnerPodInput builds the container that hosts the evaluator. It reuses the
// benchmark runner machinery, including the package-image mount, which is how
// an air-gapped deployment gets its dataset files: a dataset package is
// attached as a read-only disk instead of being downloaded mid-run.
func (t *SLLMEvalTask) RunnerPodInput(image *SLLMImage, server *computeapi.ServerDetails) (*computeapi.ServerCreateInput, error) {
	if server == nil || len(server.Nics) == 0 || server.Nics[0].NetworkId == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "target server network is empty")
	}
	return t.runnerPodInput(image, server.Nics[0].NetworkId, server.HostId)
}

func (t *SLLMEvalTask) ExternalRunnerPodInput(image *SLLMImage) (*computeapi.ServerCreateInput, error) {
	return t.runnerPodInput(image, t.NetworkId, "")
}

func (t *SLLMEvalTask) runnerPodInput(image *SLLMImage, networkId, hostId string) (*computeapi.ServerCreateInput, error) {
	cpu := t.RunnerCPU
	if cpu <= 0 {
		cpu = options.Options.LLMEvalRunnerCPU
	}
	if cpu <= 0 {
		cpu = 1
	}
	mem := t.RunnerMemoryMB
	if mem <= 0 {
		mem = options.Options.LLMEvalRunnerMemoryMB
	}
	if mem <= 0 {
		mem = 4096
	}
	input := bench.RunnerPodInput{
		Name:          t.runnerServerName(),
		ContainerName: "evalscope",
		NetworkId:     networkId,
		HostId:        hostId,
		CPU:           cpu,
		MemoryMB:      mem,
		// The container must outlive the run and must not tail a GuideLLM log
		// that will never exist; tailing the evaluation log is what keeps it
		// alive and makes `kubectl logs`-style debugging work.
		Command: []string{"sh", "-lc",
			"mkdir -p " + api.LLMEvalRemoteWorkDir +
				" && exec tail -F " + bench.EvalScopeLogPath(api.LLMEvalRemoteWorkDir) + " 2>/dev/null || exec sleep infinity"},
	}
	if image != nil {
		if image.ContainerImageId != "" {
			input.ContainerImageId = image.ContainerImageId
		} else {
			input.Image = image.ToContainerImage()
		}
	}
	if t.EvalPackageId != "" {
		obj, err := GetLLMBenchmarkPackageManager().FetchById(t.EvalPackageId)
		if err != nil {
			return nil, errors.Wrap(err, "fetch eval dataset package")
		}
		pkg := obj.(*SLLMBenchmarkPackage)
		input.PackageImageId = pkg.ImageId
		input.PackageMountBase = api.LLMBenchmarkPackageMountBase
		input.PackageSizeMB = int(pkg.ActualSizeMb) + 512
	}
	return bench.BuildRunnerPodInput(input), nil
}
