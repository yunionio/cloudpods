package llm

import (
	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/apis"
	"yunion.io/x/onecloud/pkg/mcclient/options"
)

type LLMEvalTaskShowOptions struct {
	options.BaseShowOptions
}

func (o *LLMEvalTaskShowOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

type LLMEvalTaskListOptions struct {
	options.BaseListOptions

	LLMId           string `json:"llm_id" token:"llm" help:"filter by LLM id or name"`
	LLMDeploymentId string `json:"llm_deployment_id" token:"llm-deployment" help:"filter by LLM deployment id or name"`
	State           string `json:"state" choices:"pending|queued|running|completed|stopped|error" help:"filter by state"`
	Backend         string `json:"backend" choices:"evalscope" help:"filter by evaluator backend"`
}

func (o *LLMEvalTaskListOptions) Params() (jsonutils.JSONObject, error) {
	return options.ListStructToParams(o)
}

type LLMEvalTaskCreateOptions struct {
	apis.VirtualResourceCreateInput

	LLMId           string `json:"llm_id" token:"llm" help:"target LLM id or name"`
	LLMDeploymentId string `json:"llm_deployment_id" token:"llm-deployment" help:"target LLM deployment id or name"`
	Backend         string `json:"backend" default:"evalscope" choices:"evalscope" help:"evaluator backend"`
	EvalImage       string `json:"eval_image" help:"evaluator llm_image id or name"`

	Model         string `json:"model" help:"served model name; required for an external target"`
	TargetUrl     string `json:"target_url" help:"external OpenAI-compatible service root, mutually exclusive with llm"`
	ApiKey        string `json:"api_key" help:"API key for an external target; never returned by list or get"`
	JudgeApiKey   string `json:"judge_api_key" help:"API key for the judge model; never returned by list or get"`
	NetworkId     string `json:"network_id" help:"network used by the evaluation runner"`
	ModelReportId string `json:"model_report_id" help:"name the reports are filed under; defaults to the model"`

	Datasets         []string `json:"datasets" help:"EvalScope benchmark names, e.g. mmlu, gsm8k; repeatable or comma separated"`
	DatasetArgs      string   `json:"dataset_args" help:"JSON object of per-dataset arguments, keyed by dataset name"`
	LocalDatasetPath string   `json:"local_dataset_path" help:"offline dataset file for a single dataset; multi-dataset runs must use dataset_args.*.local_path"`
	EvalPackageId    string   `json:"eval_package_id" help:"offline dataset package id or name"`

	FewShotNum       int    `json:"few_shot_num" help:"few-shot examples per sample, applied to every dataset"`
	GenerationConfig string `json:"generation_config" help:"JSON object of sampling parameters, e.g. {\"temperature\":0}"`
	Seed             int    `json:"seed" help:"random seed; keep it fixed to compare two runs"`
	Repeats          int    `json:"repeats" help:"generations per sample, for pass@k / avg@k / maj@k"`
	EvalBatchSize    int    `json:"eval_batch_size" help:"concurrent requests to the target"`
	Limit            int    `json:"limit" help:"evaluate at most this many samples per subset; use it as a smoke run"`
	Judge            string `json:"judge" help:"JSON object describing the LLM-as-judge configuration"`

	IgnoreErrors  bool  `json:"ignore_errors" help:"keep going when individual samples error out; off by default"`
	CollectPerf   *bool `json:"collect_perf" help:"collect latency and throughput while generating (default true)"`
	SkipPreflight bool  `json:"skip_preflight" help:"skip the one-sample probe that catches auth and extraction failures before the full run"`

	MaxDurationSeconds int  `json:"max_duration_seconds" help:"abort the run after this many seconds"`
	KeepRunner         bool `json:"keep_runner" help:"keep the runner container after the run completes or fails"`

	RunnerCPU      int `json:"runner_cpu" help:"evaluator container CPU; 0 uses the service default"`
	RunnerMemoryMB int `json:"runner_memory_mb" help:"evaluator container memory in MB; 0 uses the service default"`
}

func (o *LLMEvalTaskCreateOptions) Params() (jsonutils.JSONObject, error) {
	return jsonutils.Marshal(o), nil
}

type LLMEvalTaskUpdateOptions struct {
	options.BaseIdOptions

	Name             string   `json:"name,omitempty"`
	Description      *string  `json:"description,omitempty"`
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
	// MaxDurationSeconds caps how long the platform waits for a detached run;
	// 0 keeps the auto estimate. Editable after the run so a later retry can
	// wait longer (or fail faster) without recreating the task.
	MaxDurationSeconds *int  `json:"max_duration_seconds,omitempty"`
	KeepRunner         *bool `json:"keep_runner,omitempty" negative:"no-keep-runner" help:"keep the runner after the run; --no-keep-runner releases a runner still alive"`
}

func (o *LLMEvalTaskUpdateOptions) GetId() string {
	return o.ID
}

func (o *LLMEvalTaskUpdateOptions) Params() (jsonutils.JSONObject, error) {
	return options.StructToParams(o)
}

type LLMEvalTaskRetryOptions struct {
	options.BaseIdOptions

	ReuseRunner bool `json:"reuse_runner" help:"rerun inside the existing runner container"`
	RegradeOnly bool `json:"regrade_only" help:"re-grade the cached predictions instead of generating again"`
}

func (o *LLMEvalTaskRetryOptions) GetId() string {
	return o.ID
}

func (o *LLMEvalTaskRetryOptions) Params() (jsonutils.JSONObject, error) {
	return jsonutils.Marshal(o), nil
}

type LLMEvalTaskDeleteOptions struct {
	options.BaseIdOptions
}

func (o *LLMEvalTaskDeleteOptions) GetId() string {
	return o.ID
}

type LLMEvalTaskStopOptions struct {
	options.BaseIdOptions
}

func (o *LLMEvalTaskStopOptions) GetId() string {
	return o.ID
}

type LLMEvalTaskArtifactOptions struct {
	ID     string `help:"ID or name of evaluation task"`
	Path   string `json:"path" help:"artifact path, e.g. log, spec, reports/<model>/<dataset>.json"`
	Output string `short-token:"o" help:"destination file, if omitted, output to stdout"`
}
