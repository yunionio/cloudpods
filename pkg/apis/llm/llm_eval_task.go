package llm

import (
	"reflect"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/gotypes"

	"yunion.io/x/onecloud/pkg/apis"
)

// LLMEvalBackend selects the evaluator that runs inside the runner pod.
// Capability evaluation is a separate pipeline from the GuideLLM throughput
// benchmark: different subject under test (model vs deployment), different
// state machine, different artifacts.
const (
	LLMEvalBackendEvalScope = "evalscope"
	// LLMEvalBackendOpenCompass is reserved for a later backend. Create
	// validation rejects it today so a client cannot store a config the
	// runner cannot execute.
	LLMEvalBackendOpenCompass = "opencompass"
)

const (
	LLMEvalStatePending = "pending"
	LLMEvalStateQueued  = "queued"
	LLMEvalStateRunning = "running"
	// LLMEvalStateEvaluating is reserved for a future "predictions done,
	// grading in progress" split. The run task never writes it today; it
	// remains recognised so an orphaned row from a mixed-version upgrade can
	// still be reconciled to error on startup.
	LLMEvalStateEvaluating = "evaluating"
	LLMEvalStateCompleted  = "completed"
	LLMEvalStateStopped    = "stopped"
	LLMEvalStateError      = "error"
)

// LLMEvalSampleStatusSuccess is the only per-sample status EvalScope marks as
// judged. Anything else is a grader-side failure and must not be counted in
// the score denominator; silently averaging those in is how a healthy model
// ends up with a low score.
const LLMEvalSampleStatusSuccess = "success"

const (
	// LLMEvalDefaultImage is the self-built multi-arch runner image
	// (linux/amd64 + linux/arm64 via docker buildx). There is no official
	// upstream image. resolveEvalImage still accepts legacy single-arch
	// tags (*-amd64 / *-arm64) when a cluster has not switched to the
	// multi-arch manifest yet.
	LLMEvalDefaultImage = "registry.cn-beijing.aliyuncs.com/cloudpods/evalscope:1.15.1"
	// LLMEvalRemoteWorkDir is the in-container output root.
	LLMEvalRemoteWorkDir = "/workdir/eval"
	// LLMEvalRemoteApiKeyFile holds the target API key. It is copied in as
	// a 0600 file and referenced through command substitution, so the key
	// never lands in the pod env or in the persisted task spec.
	LLMEvalRemoteApiKeyFile = "/workdir/.eval-api-key"
	// LLMEvalRemoteJudgeApiKeyFile holds the judge credential, kept separate
	// from the target key so a judge misconfiguration cannot silently score
	// the model against an unauthenticated judge.
	LLMEvalRemoteJudgeApiKeyFile = "/workdir/.eval-judge-api-key"
	// LLMEvalDefaultEvalBatchSize matches the EvalScope default for API models.
	LLMEvalDefaultEvalBatchSize = 8
	// LLMEvalDefaultSeed keeps few-shot sampling and k-metrics reproducible.
	LLMEvalDefaultSeed = 42
	// LLMEvalNoAuthApiKey is used when a managed deployment has no configured
	// credential. EvalScope asserts on an empty key and defaults to the literal
	// "EMPTY", which upstream sends as "Authorization: Bearer EMPTY" and then
	// scores zero without failing -- a silent, plausible, worthless report. A
	// distinguishable placeholder keeps that failure class visible.
	LLMEvalNoAuthApiKey = "cloudpods-no-auth"
	// LLMEvalBundledDatasetDir is where the evalscope image ships offline
	// smoke datasets (see build/docker/Dockerfile.evalscope). Without a
	// local_path EvalScope resolves every --datasets name through ModelScope,
	// and names like general_mcq are not hub repos.
	LLMEvalBundledDatasetDir = "/opt/evalscope/datasets"
)

// LLMEvalBundledDatasetLocalPath returns the in-image jsonl for a dataset the
// runner image ships offline. Empty means the dataset still needs ModelScope
// (or an explicit local_path / dataset package).
func LLMEvalBundledDatasetLocalPath(dataset string) string {
	switch dataset {
	case "general_mcq":
		return LLMEvalBundledDatasetDir + "/general_mcq.jsonl"
	default:
		return ""
	}
}

// LLMEvalSubsetScore is one subset row of a dataset metric.
type LLMEvalSubsetScore struct {
	Name       string  `json:"name"`
	Score      float64 `json:"score"`
	Num        int     `json:"num"`
	NumCorrect int     `json:"num_correct"`
}

// LLMEvalMetric is one metric of one dataset, as reported by
// reports/<model>/<dataset>.json.
type LLMEvalMetric struct {
	Name        string               `json:"name"`
	Aggregation string               `json:"aggregation,omitempty"`
	Kind        string               `json:"kind,omitempty"`
	Direction   string               `json:"direction,omitempty"`
	DisplayKind string               `json:"display_kind,omitempty"`
	Num         int                  `json:"num"`
	NumCorrect  int                  `json:"num_correct"`
	Score       float64              `json:"score"`
	MacroScore  float64              `json:"macro_score"`
	Primary     bool                 `json:"primary,omitempty"`
	Subsets     []LLMEvalSubsetScore `json:"subsets,omitempty"`
}

// LLMEvalDatasetReport is the parsed view of a single dataset report plus the
// per-sample judgement statistics derived from reviews/*.jsonl.
//
// The extraction counters are first-class, not diagnostics: an answer that the
// extractor cannot parse is scored 0 even when the model answered correctly.
// Verified empirically — the same model output scored 0% versus 50% depending
// only on whether it matched the mandated answer format. Surfacing this rate is
// what stops a grader bug from being read as a capability regression.
type LLMEvalDatasetReport struct {
	Dataset           string `json:"dataset"`
	DatasetPrettyName string `json:"dataset_pretty_name,omitempty"`
	ModelName         string `json:"model_name,omitempty"`
	SchemaVersion     int    `json:"schema_version"`

	Metrics       []LLMEvalMetric `json:"metrics"`
	PrimaryMetric string          `json:"primary_metric,omitempty"`
	// Score is the primary metric value in 0..1.
	Score float64 `json:"score"`
	Num   int     `json:"num"`

	// Execution accounting from execution_summary.
	Requested  int  `json:"requested"`
	Succeeded  int  `json:"succeeded"`
	Errored    int  `json:"errored"`
	Incomplete bool `json:"incomplete"`

	// Per-sample judgement statistics.
	ReviewTotal     int `json:"review_total"`
	StatusFailed    int `json:"status_failed"`
	ExtractionBase  int `json:"extraction_base"`
	ExtractionEmpty int `json:"extraction_empty"`

	// ExtractionFailureRate is ExtractionEmpty / ExtractionBase, 0 when the
	// benchmark performs no answer extraction.
	ExtractionFailureRate float64 `json:"extraction_failure_rate"`

	JudgeUsed    bool   `json:"judge_used"`
	JudgeSummary string `json:"judge_summary,omitempty"`
	PerfMetrics  string `json:"perf_metrics,omitempty"`

	ReportPath      string `json:"report_path,omitempty"`
	ReviewsPath     string `json:"reviews_path,omitempty"`
	PredictionsPath string `json:"predictions_path,omitempty"`
	Message         string `json:"message,omitempty"`
}

func (r *LLMEvalDatasetReport) String() string {
	return jsonutils.Marshal(r).String()
}

// IsZero reports whether nothing at all was parsed. Slices make a plain
// struct comparison illegal, so compare the fields that carry meaning.
func (r *LLMEvalDatasetReport) IsZero() bool {
	return r == nil || (r.Dataset == "" && len(r.Metrics) == 0 && r.ReviewTotal == 0)
}

// LLMEvalTaskReport is the aggregated result of one evaluation run.
type LLMEvalTaskReport struct {
	RunID      string                 `json:"run_id,omitempty"`
	ModelName  string                 `json:"model_name,omitempty"`
	Datasets   []LLMEvalDatasetReport `json:"datasets"`
	DatasetNum int                    `json:"dataset_num"`

	SampleTotal  int `json:"sample_total"`
	StatusFailed int `json:"status_failed"`
	// ScoredTotal excludes grader-side failures from the denominator.
	ScoredTotal int `json:"scored_total"`

	ExtractionBase        int     `json:"extraction_base"`
	ExtractionEmpty       int     `json:"extraction_empty"`
	ExtractionFailureRate float64 `json:"extraction_failure_rate"`

	// AverageScore is the unweighted mean of primary metric scores. It is a
	// convenience aggregate only: it is not an official leaderboard score and
	// carries no cross-dataset weighting policy. Never present it as one.
	AverageScore float64 `json:"average_score"`

	AvgLatencySeconds        float64 `json:"avg_latency_seconds,omitempty"`
	AvgOutputTokensPerSecond float64 `json:"avg_output_tokens_per_second,omitempty"`
	TotalInputTokens         int64   `json:"total_input_tokens,omitempty"`
	TotalOutputTokens        int64   `json:"total_output_tokens,omitempty"`

	Message string `json:"message,omitempty"`
}

func (r *LLMEvalTaskReport) String() string {
	return jsonutils.Marshal(r).String()
}

// IsZero reports whether the run produced no dataset report at all.
func (r *LLMEvalTaskReport) IsZero() bool {
	return r == nil || (len(r.Datasets) == 0 && r.RunID == "")
}

type LLMEvalTaskCreateInput struct {
	apis.VirtualResourceCreateInput

	LLMId           string `json:"llm_id,omitempty"`
	LLMDeploymentId string `json:"llm_deployment_id,omitempty"`
	Backend         string `json:"backend,omitempty"`
	EvalImage       string `json:"eval_image,omitempty"`
	// LLMImageId is resolved server-side from EvalImage; it is listed here only
	// so the resolved row survives into the created record. Any client-supplied
	// value is overwritten during validation.
	LLMImageId string `json:"llm_image_id,omitempty"`

	TargetUrl     string `json:"target_url,omitempty"`
	ApiKey        string `json:"api_key,omitempty"`
	JudgeApiKey   string `json:"judge_api_key,omitempty"`
	Model         string `json:"model,omitempty"`
	ModelReportId string `json:"model_report_id,omitempty"`
	RequestFormat string `json:"request_format,omitempty"`
	NetworkId     string `json:"network_id,omitempty"`

	Datasets    []string `json:"datasets,omitempty"`
	DatasetArgs string   `json:"dataset_args,omitempty"`
	// LocalDatasetPath injects the same local_path into every selected
	// dataset. It is therefore only valid with a single dataset; multi-
	// dataset offline runs must set per-dataset local_path through
	// dataset_args instead.
	LocalDatasetPath string `json:"local_dataset_path,omitempty"`
	EvalPackageId    string `json:"eval_package_id,omitempty"`

	FewShotNum       int    `json:"few_shot_num,omitempty"`
	GenerationConfig string `json:"generation_config,omitempty"`
	Seed             int    `json:"seed,omitempty"`
	Repeats          int    `json:"repeats,omitempty"`
	EvalBatchSize    int    `json:"eval_batch_size,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	Judge            string `json:"judge,omitempty"`
	// SkipPreflight skips the one-sample-per-subset probe that normally
	// runs before the full evaluation. Use it only when the target and
	// dataset path are already known good; otherwise a typo burns a full
	// suite of requests before the first failure surfaces.
	SkipPreflight bool `json:"skip_preflight,omitempty"`

	// IgnoreErrors keeps going when individual samples error out. Off by
	// default: a run where every request 401s must fail loudly rather than
	// publish a 0% score.
	IgnoreErrors bool `json:"ignore_errors,omitempty"`
	// CollectPerf asks EvalScope for per-request latency/throughput while it
	// generates. It is free information here and deliberately not a
	// replacement for the GuideLLM pipeline.
	CollectPerf *bool  `json:"collect_perf,omitempty"`
	WorkDir     string `json:"work_dir,omitempty"`

	MaxDurationSeconds int  `json:"max_duration_seconds,omitempty"`
	KeepRunner         bool `json:"keep_runner,omitempty"`

	// RunnerCPU and RunnerMemoryMB size the evaluator container. Zero means
	// "use the service default", which is sized for a server: a smoke run of a
	// handful of samples does not need it, and edge hosts with a couple of GB
	// free could not schedule one at all.
	RunnerCPU      int `json:"runner_cpu,omitempty"`
	RunnerMemoryMB int `json:"runner_memory_mb,omitempty"`

	// Snapshot fields: comparability credentials. Persisted verbatim and
	// shown in the UI, because two runs differing in any of these are not
	// comparable.
	TargetSnapshot     string `json:"target_snapshot,omitempty"`
	EvalConfigSnapshot string `json:"eval_config_snapshot,omitempty"`
}

type LLMEvalTaskUpdateInput struct {
	apis.VirtualResourceBaseUpdateInput

	Model            *string  `json:"model,omitempty"`
	TargetUrl        *string  `json:"target_url,omitempty"`
	ApiKey           *string  `json:"api_key,omitempty"`
	JudgeApiKey      *string  `json:"judge_api_key,omitempty"`
	NetworkId        *string  `json:"network_id,omitempty"`
	Datasets         []string `json:"datasets,omitempty"`
	DatasetArgs      *string  `json:"dataset_args,omitempty"`
	FewShotNum       *int     `json:"few_shot_num,omitempty"`
	GenerationConfig *string  `json:"generation_config,omitempty"`
	Seed             *int     `json:"seed,omitempty"`
	Repeats          *int     `json:"repeats,omitempty"`
	EvalBatchSize    *int     `json:"eval_batch_size,omitempty"`
	Limit            *int     `json:"limit,omitempty"`
	Judge            *string  `json:"judge,omitempty"`
	// MaxDurationSeconds caps how long the platform waits for the detached
	// EvalScope process. 0 keeps the auto estimate. Editable after the run so
	// a later retry can wait longer (or fail faster) without recreating the
	// task.
	MaxDurationSeconds *int `json:"max_duration_seconds,omitempty"`
	// KeepRunner is updateable because it is the only lever an operator has to
	// hand a runner's CPU and memory back without deleting the report with it.
	KeepRunner *bool `json:"keep_runner,omitempty"`
}

// LLMEvalTaskRetryInput re-runs an evaluation. ReuseRunner keeps the container
// and reuses its cached predictions; with --rerun-review that re-grades cached
// generations without spending a single new model call, which is what a grader
// or prompt-template fix should cost.
type LLMEvalTaskRetryInput struct {
	ReuseRunner bool `json:"reuse_runner"`
	RegradeOnly bool `json:"regrade_only"`
}

func (input *LLMEvalTaskUpdateInput) ChangesRunConfig() bool {
	return input.Model != nil || input.TargetUrl != nil || input.ApiKey != nil ||
		input.Datasets != nil || input.DatasetArgs != nil || input.FewShotNum != nil ||
		input.GenerationConfig != nil || input.Seed != nil || input.Repeats != nil ||
		input.EvalBatchSize != nil || input.Limit != nil || input.Judge != nil
}

type LLMEvalTaskListInput struct {
	apis.VirtualResourceListInput

	LLMId           string `json:"llm_id"`
	LLMDeploymentId string `json:"llm_deployment_id"`
	State           string `json:"state"`
	Backend         string `json:"backend"`
}

type LLMEvalTaskDetails struct {
	apis.VirtualResourceDetails

	LLMDeployment string `json:"llm_deployment"`
}

func init() {
	gotypes.RegisterSerializable(reflect.TypeOf(new(LLMEvalDatasetReport)), func() gotypes.ISerializable {
		return new(LLMEvalDatasetReport)
	})
	gotypes.RegisterSerializable(reflect.TypeOf(new(LLMEvalTaskReport)), func() gotypes.ISerializable {
		return new(LLMEvalTaskReport)
	})
}
