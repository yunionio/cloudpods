package models

import (
	"context"
	"database/sql"
	stderrors "errors"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/httputils"
	"yunion.io/x/pkg/utils"
	"yunion.io/x/sqlchemy"

	apis "yunion.io/x/onecloud/pkg/apis"
	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	imageapi "yunion.io/x/onecloud/pkg/apis/image"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/lockman"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
	"yunion.io/x/onecloud/pkg/llm/hub"
	"yunion.io/x/onecloud/pkg/llm/options"
	llmutils "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	"yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/util/logclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

func init() {
	GetLLMBenchmarkManager()
}

var llmBenchmarkManager *SLLMBenchmarkManager

func GetLLMBenchmarkManager() *SLLMBenchmarkManager {
	if llmBenchmarkManager != nil {
		return llmBenchmarkManager
	}
	llmBenchmarkManager = &SLLMBenchmarkManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SLLMBenchmark{},
			"llm_benchmarks_tbl",
			"llm_benchmark",
			"llm_benchmarks",
		),
	}
	llmBenchmarkManager.SetVirtualObject(llmBenchmarkManager)
	return llmBenchmarkManager
}

type SLLMBenchmarkManager struct {
	db.SVirtualResourceBaseManager
}

type LLMBenchmarkTokenizerMount struct {
	ImageId           string
	HostPaths         *api.HostPaths
	ModelPath         string
	SizeMB            int
	MountBase         string
	MountSubdirectory string
}

func selectBenchmarkTokenizerModel(llmType, model string, mounted []*SInstantModel) (*SInstantModel, error) {
	matched := make([]*SInstantModel, 0, 1)
	for _, candidate := range mounted {
		if upstreamModelKeyFromInstantModel(llmType, candidate) == strings.TrimSpace(model) {
			matched = append(matched, candidate)
		}
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		return nil, httperrors.NewInputParameterError("multiple mounted models match %s", model)
	}
	if len(mounted) == 1 {
		return mounted[0], nil
	}
	return nil, httperrors.NewInputParameterError("cannot uniquely resolve tokenizer model %s", model)
}

func buildBenchmarkTokenizerMount(llmType string, model *SInstantModel) (*LLMBenchmarkTokenizerMount, error) {
	if model == nil || model.ImageId == "" || model.Status != imageapi.IMAGE_STATUS_ACTIVE || model.GetActualSizeMb() <= 0 {
		return nil, httperrors.NewInvalidStatusError("benchmark tokenizer model image is not active")
	}
	subdirectory := ""
	switch strings.ToLower(strings.TrimSpace(llmType)) {
	case string(api.LLM_CONTAINER_VLLM):
		subdirectory = api.LLM_VLLM
	case string(api.LLM_CONTAINER_SGLANG):
		subdirectory = api.LLM_SGLANG
	default:
		return nil, httperrors.NewInputParameterError("offline synthetic tokenizer is unsupported for %s", llmType)
	}
	modelPath := ""
	for _, mount := range model.Mounts {
		clean := filepath.Clean(mount)
		rel, err := filepath.Rel(api.LLM_VLLM_BASE_PATH, clean)
		if err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			modelPath = clean
			break
		}
	}
	if modelPath == "" {
		return nil, httperrors.NewInvalidStatusError("benchmark tokenizer model has no mount below %s", api.LLM_VLLM_BASE_PATH)
	}
	return &LLMBenchmarkTokenizerMount{
		ImageId:           model.ImageId,
		ModelPath:         modelPath,
		SizeMB:            int(model.GetActualSizeMb()) + 512,
		MountBase:         api.LLM_VLLM_BASE_PATH,
		MountSubdirectory: subdirectory,
	}, nil
}

func resolveBenchmarkTokenizerMount(llm *SLLM, sku *SLLMSku, model string) (*LLMBenchmarkTokenizerMount, error) {
	if SkuHasLocalHostPathModel(sku) {
		return buildLocalPathBenchmarkTokenizerMount(llm, sku, model)
	}
	boolTrue := true
	relations, err := llm.FetchModels(nil, &boolTrue, nil)
	if err != nil {
		return nil, errors.Wrap(err, "fetch mounted models")
	}
	mounted := make([]*SInstantModel, 0, len(relations))
	for i := range relations {
		instant, err := GetInstantModelManager().GetInstantModelById(relations[i].InstantModelId)
		if err != nil {
			return nil, errors.Wrap(err, "fetch mounted instant model")
		}
		mounted = append(mounted, instant)
	}
	llmType := string(llm.GetLLMContainerDriver().GetType())
	selected, err := selectBenchmarkTokenizerModel(llmType, model, mounted)
	if err != nil {
		return nil, err
	}
	return buildBenchmarkTokenizerMount(llmType, selected)
}

// buildLocalPathBenchmarkTokenizerMount resolves the tokenizer directory for
// local_path SKUs: the model files live on the host (mounted into the LLM
// container via HostPaths), so the runner pod reuses the same host-path mounts
// instead of an image overlay disk. The runner is scheduled onto the same host
// as the LLM server, where those directories exist.
func buildLocalPathBenchmarkTokenizerMount(llm *SLLM, sku *SLLMSku, model string) (*LLMBenchmarkTokenizerMount, error) {
	hostPaths := GetEffectiveHostPaths(llm, sku)
	if hostPaths == nil || hostPaths.IsZero() {
		return nil, httperrors.NewInvalidStatusError("local_path model has no host path mounts")
	}
	paths := make([]string, 0, len(*hostPaths))
	for _, hostPath := range *hostPaths {
		rel := hostPath.GetHostPathByContainer(0)
		if rel == nil {
			continue
		}
		if p := strings.TrimSpace(rel.MountPath); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, httperrors.NewInvalidStatusError("local_path model has no container mount path")
	}
	modelPath, err := pickLocalPathBenchmarkModelPath(paths, model)
	if err != nil {
		return nil, err
	}
	return &LLMBenchmarkTokenizerMount{
		HostPaths: hostPaths,
		ModelPath: modelPath,
	}, nil
}

// pickLocalPathBenchmarkModelPath mirrors selectBenchmarkTokenizerModel: exact
// or basename match against the served model name, with a single-path fallback.
func pickLocalPathBenchmarkModelPath(paths []string, model string) (string, error) {
	model = strings.TrimSpace(model)
	if model != "" {
		exact := make([]string, 0, 1)
		basenames := make([]string, 0, 1)
		for _, p := range paths {
			if p == model {
				exact = append(exact, p)
			} else if filepath.Base(p) == model {
				basenames = append(basenames, p)
			}
		}
		if len(exact) == 1 {
			return exact[0], nil
		}
		if len(exact) > 1 || len(basenames) > 1 {
			return "", httperrors.NewInputParameterError("multiple mounted models match %s", model)
		}
		if len(basenames) == 1 {
			return basenames[0], nil
		}
	}
	if len(paths) == 1 {
		return paths[0], nil
	}
	return "", httperrors.NewInputParameterError("cannot uniquely resolve tokenizer model %s", model)
}

type SLLMBenchmark struct {
	db.SVirtualResourceBase

	LLMId              string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	LLMDeploymentId    string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	LLMSkuId           string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	LLMImageId         string `width:"128" charset:"ascii" nullable:"false" list:"user" create:"optional" index:"true"`
	BenchmarkPackageId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" index:"true"`
	NetworkId          string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`

	Backend               string `width:"64" charset:"ascii" nullable:"true" list:"user" create:"optional"`
	Model                 string `width:"256" charset:"utf8" nullable:"true" list:"user" create:"optional" update:"user"`
	Tokenizer             string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	TokenizerDownloadUrls string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`
	ApiKey                string `charset:"utf8" length:"medium" nullable:"true" log:"skip"`
	TargetUrl             string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	RequestFormat         string `width:"64" charset:"ascii" nullable:"true" list:"user" create:"optional"`

	Profile             string `width:"32" charset:"ascii" nullable:"false" default:"constant" list:"user" create:"optional"`
	DatasetName         string `width:"64" charset:"ascii" nullable:"false" default:"synthetic_text" list:"user" create:"optional"`
	DatasetInputTokens  int    `nullable:"true" list:"user" create:"optional" update:"user"`
	DatasetOutputTokens int    `nullable:"true" list:"user" create:"optional" update:"user"`
	DatasetPath         string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional"`

	RequestRate        float64 `nullable:"true" list:"user" create:"optional" update:"user"`
	WarmupRequests     int     `nullable:"true" list:"user" create:"optional" update:"user"`
	SloAvgTtftMs       float64 `nullable:"true" list:"user" create:"optional"`
	SloAvgTpotMs       float64 `nullable:"true" list:"user" create:"optional"`
	SloAvgLatencyMs    float64 `nullable:"true" list:"user" create:"optional"`
	TotalRequests      int     `nullable:"true" list:"user" create:"optional" update:"user"`
	MaxDurationSeconds int     `nullable:"true" list:"user" create:"optional" update:"user"`
	MaxErrors          int     `nullable:"true" list:"user" create:"optional" update:"user"`
	KeepRunner         bool    `nullable:"false" default:"false" list:"user" create:"optional"`

	State         string `width:"32" charset:"ascii" nullable:"false" default:"pending" list:"user" create:"optional" update:"user" index:"true"`
	TaskId        string `width:"128" charset:"ascii" nullable:"true" list:"user" update:"user"`
	StopRequested bool   `nullable:"false" default:"false" list:"user" update:"user"`

	RunnerServerId string `width:"128" charset:"ascii" nullable:"true" list:"user" update:"user"`

	WorkDir    string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional"`
	LogPath    string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`
	ResultJson string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`
	ResultCsv  string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`

	DatasetPreflight    *api.LLMBenchmarkDatasetPreflight `json:"dataset_preflight,omitempty" length:"long" nullable:"true" list:"user" update:"user"`
	PreflightLogPath    string                            `charset:"utf8" length:"medium" nullable:"true" update:"user"`
	PreflightResultJson string                            `charset:"utf8" length:"medium" nullable:"true" update:"user"`
	RawPreflightLog     string                            `charset:"utf8" length:"long" nullable:"true" update:"user"`
	RawPreflightResult  string                            `charset:"utf8" length:"long" nullable:"true" update:"user"`

	DatasetEvaluation    *api.LLMBenchmarkDatasetEvaluation `json:"dataset_evaluation,omitempty" length:"long" nullable:"true" list:"user" update:"user"`
	EvaluationResultJson string                             `charset:"utf8" length:"medium" nullable:"true" update:"user"`
	EvaluationResultCsv  string                             `charset:"utf8" length:"medium" nullable:"true" update:"user"`
	EvaluationLogPath    string                             `charset:"utf8" length:"medium" nullable:"true" update:"user"`

	ArtifactStorage        string `width:"32" charset:"ascii" nullable:"true" list:"user" update:"user"`
	ArtifactStorageMessage string `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`

	TargetSnapshot string `charset:"utf8" length:"long" nullable:"true" list:"user" create:"optional" update:"user"`
	GuideLLMSpec   string `charset:"utf8" length:"long" nullable:"true" list:"user" create:"optional" update:"user"`
	RawMetrics     string `charset:"utf8" length:"long" nullable:"true" list:"user" update:"user"`
	RawLog         string `charset:"utf8" length:"long" nullable:"true" update:"user"`
	RawCsv         string `charset:"utf8" length:"long" nullable:"true" update:"user"`

	RequestsPerSecondMean     float64 `nullable:"true" list:"user" update:"user"`
	InputTokensPerSecondMean  float64 `nullable:"true" list:"user" update:"user"`
	OutputTokensPerSecondMean float64 `nullable:"true" list:"user" update:"user"`
	TokensPerSecondMean       float64 `nullable:"true" list:"user" update:"user"`
	RequestLatencyMeanSec     float64 `nullable:"true" list:"user" update:"user"`
	RequestLatencyP95Sec      float64 `nullable:"true" list:"user" update:"user"`
	RequestLatencyP99Sec      float64 `nullable:"true" list:"user" update:"user"`
	TimeToFirstTokenMeanMs    float64 `nullable:"true" list:"user" update:"user"`
	TimeToFirstTokenP95Ms     float64 `nullable:"true" list:"user" update:"user"`
	TimeToFirstTokenP99Ms     float64 `nullable:"true" list:"user" update:"user"`
	InterTokenLatencyMeanMs   float64 `nullable:"true" list:"user" update:"user"`
	InterTokenLatencyP95Ms    float64 `nullable:"true" list:"user" update:"user"`
	InterTokenLatencyP99Ms    float64 `nullable:"true" list:"user" update:"user"`
	RequestConcurrencyMean    float64 `nullable:"true" list:"user" update:"user"`
	RequestConcurrencyMax     float64 `nullable:"true" list:"user" update:"user"`

	RequestTotal      int     `nullable:"true" list:"user" update:"user"`
	RequestSuccessful int     `nullable:"true" list:"user" update:"user"`
	RequestErrored    int     `nullable:"true" list:"user" update:"user"`
	RequestIncomplete int     `nullable:"true" list:"user" update:"user"`
	ErrorRate         float64 `nullable:"true" list:"user" update:"user"`
}

func (man *SLLMBenchmarkManager) ValidateCreateData(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, input *api.LLMBenchmarkCreateInput) (*api.LLMBenchmarkCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = man.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate VirtualResourceCreateInput")
	}
	return prepareLLMBenchmarkCreateInput(ctx, userCred, ownerId, input)
}

func prepareLLMBenchmarkCreateInput(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, input *api.LLMBenchmarkCreateInput) (*api.LLMBenchmarkCreateInput, error) {
	input.LLMId = strings.TrimSpace(input.LLMId)
	input.LLMDeploymentId = strings.TrimSpace(input.LLMDeploymentId)
	input.TargetUrl = strings.TrimSpace(input.TargetUrl)
	input.Model = strings.TrimSpace(input.Model)
	input.ApiKey = strings.TrimSpace(input.ApiKey)
	input.Tokenizer = strings.TrimSpace(input.Tokenizer)
	input.NetworkId = strings.TrimSpace(input.NetworkId)
	if input.TargetUrl != "" {
		if input.LLMId != "" || input.LLMDeploymentId != "" {
			return input, errors.Wrap(httperrors.ErrInputParameter, "target_url and llm_id/llm_deployment_id are mutually exclusive")
		}
		return prepareExternalLLMBenchmarkCreateInput(ctx, userCred, input)
	}
	if input.ApiKey != "" || input.Tokenizer != "" || input.NetworkId != "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "api_key, tokenizer, and network_id only apply to an external target_url")
	}
	llm, dep, err := resolveBenchmarkTarget(ctx, userCred, input)
	if err != nil {
		return input, err
	}
	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil {
		return input, errors.Wrap(err, "GetLLMSku")
	}
	// The benchmark driver (GuideLLM) only speaks /v1/chat/completions, so
	// embedding/reranker deployments would fail with an opaque upstream error.
	if err := rejectNonChatBenchmarkTarget(sku); err != nil {
		return input, err
	}
	image, err := resolveBenchmarkImage(ctx, userCred, input.BenchmarkImage)
	if err != nil {
		return input, err
	}
	pkg, err := resolveBenchmarkPackage(ctx, userCred, input.BenchmarkPackage)
	if err != nil {
		return input, err
	}
	if pkg != nil {
		benchmarkProjectID := ""
		if ownerId != nil {
			benchmarkProjectID = ownerId.GetProjectId()
		}
		if err := validateBenchmarkPackageProject(pkg.ProjectId, benchmarkProjectID); err != nil {
			return input, err
		}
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

	defaultLLMBenchmarkInput(input, pkg)
	if err := validateLLMBenchmarkInput(input, pkg != nil); err != nil {
		return input, err
	}
	if input.Model == "" {
		input.Model = resolveBenchmarkModel(ctx, targetURL, sku.LLMType, llm)
	}
	if pkg == nil {
		if _, err := resolveBenchmarkTokenizerMount(llm, sku, input.Model); err != nil {
			return input, errors.Wrap(err, "resolve offline benchmark tokenizer")
		}
	}

	input.LLMId = llm.Id
	input.LLMSkuId = sku.Id
	input.LLMImageId = image.Id
	input.BenchmarkPackageId = ""
	if pkg != nil {
		input.BenchmarkPackageId = pkg.Id
	}
	input.LLMDeploymentId = llm.LLMDeploymentId
	if dep != nil {
		input.LLMDeploymentId = dep.Id
	}
	input.Backend = sku.LLMType
	input.TargetUrl = targetURL
	workDir := benchmarkWorkDirRoot()
	input.WorkDir = filepath.Join(workDir, input.Name)
	if !benchmarkWorkDirIsSafe(workDir, input.WorkDir) {
		return input, httperrors.NewInputParameterError("name produces unsafe benchmark workdir")
	}
	input.TargetSnapshot = jsonutils.Marshal(map[string]interface{}{
		"llm_id":               llm.Id,
		"llm_name":             llm.Name,
		"llm_status":           llm.Status,
		"llm_deployment_id":    input.LLMDeploymentId,
		"llm_sku_id":           sku.Id,
		"llm_sku_name":         sku.Name,
		"backend":              sku.LLMType,
		"llm_image_id":         image.Id,
		"llm_image_name":       image.Name,
		"benchmark_package_id": input.BenchmarkPackageId,
		"target_url":           targetURL,
		"request_format":       input.RequestFormat,
		"model":                input.Model,
		"request_rate":         input.RequestRate,
		"warmup_requests":      warmupCount(input.WarmupRequests),
		"total_requests":       input.TotalRequests,
	}).String()
	spec := bench.BuildGuideLLMSpec(benchmarkSpecInput(input))
	input.GuideLLMSpec = jsonutils.Marshal(spec).String()
	return input, nil
}

func prepareExternalLLMBenchmarkCreateInput(ctx context.Context, userCred mcclient.TokenCredential, input *api.LLMBenchmarkCreateInput) (*api.LLMBenchmarkCreateInput, error) {
	if input.BenchmarkPackage != "" || input.DatasetName == api.LLMBenchmarkDatasetPackage {
		return input, errors.Wrap(httperrors.ErrInputParameter, "benchmark_package only applies to an internal deployment")
	}
	targetURL, err := bench.NormalizeBenchmarkTargetURL(input.TargetUrl)
	if err != nil {
		return input, errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.TargetUrl = targetURL
	if input.Model == "" {
		return input, httperrors.NewMissingParameterError("model")
	}
	if err := validateBenchmarkNetwork(ctx, userCred, input.NetworkId); err != nil {
		return input, err
	}
	pageURL, err := externalTokenizerPageURL(input.Tokenizer)
	if err != nil {
		return input, errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.Tokenizer = pageURL
	image, err := resolveBenchmarkImage(ctx, userCred, input.BenchmarkImage)
	if err != nil {
		return input, err
	}
	defaultLLMBenchmarkInput(input, nil)
	if err := validateLLMBenchmarkInput(input, false); err != nil {
		return input, err
	}
	input.LLMId = ""
	input.LLMDeploymentId = ""
	input.LLMSkuId = ""
	input.LLMImageId = image.Id
	input.BenchmarkPackageId = ""
	input.Backend = api.LLMBenchmarkBackendExternal
	input.DatasetName = api.LLMBenchmarkDatasetSyntheticText
	input.DatasetPath = ""
	workDir := benchmarkWorkDirRoot()
	input.WorkDir = filepath.Join(workDir, input.Name)
	if !benchmarkWorkDirIsSafe(workDir, input.WorkDir) {
		return input, httperrors.NewInputParameterError("name produces unsafe benchmark workdir")
	}
	input.TargetSnapshot = jsonutils.Marshal(map[string]interface{}{
		"backend":         api.LLMBenchmarkBackendExternal,
		"target_url":      input.TargetUrl,
		"model":           input.Model,
		"tokenizer":       input.Tokenizer,
		"network_id":      input.NetworkId,
		"llm_image_id":    image.Id,
		"llm_image_name":  image.Name,
		"request_format":  input.RequestFormat,
		"request_rate":    input.RequestRate,
		"warmup_requests": warmupCount(input.WarmupRequests),
		"total_requests":  input.TotalRequests,
	}).String()
	spec := bench.BuildGuideLLMSpec(benchmarkSpecInput(input))
	input.GuideLLMSpec = jsonutils.Marshal(spec).String()
	return input, nil
}

func benchmarkSpecInput(input *api.LLMBenchmarkCreateInput) bench.GuideLLMSpecInput {
	return bench.GuideLLMSpecInput{
		TargetURL:           input.TargetUrl,
		RequestFormat:       input.RequestFormat,
		Model:               input.Model,
		RequestRate:         input.RequestRate,
		WarmupRequests:      warmupCount(input.WarmupRequests),
		TotalRequests:       input.TotalRequests,
		MaxDurationSeconds:  input.MaxDurationSeconds,
		MaxErrors:           input.MaxErrors,
		DatasetInputTokens:  input.DatasetInputTokens,
		DatasetOutputTokens: input.DatasetOutputTokens,
		DatasetPath:         input.DatasetPath,
	}
}

// validateBenchmarkNetwork: empty networkId means auto-schedule the runner; a
// non-empty id must resolve to an existing network the caller can use.
func validateBenchmarkNetwork(ctx context.Context, userCred mcclient.TokenCredential, networkId string) error {
	networkId = strings.TrimSpace(networkId)
	if networkId == "" {
		return nil
	}
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	if _, err := compute.Networks.Get(s, networkId, nil); err != nil {
		return errors.Wrap(err, "fetch network")
	}
	return nil
}

func (b *SLLMBenchmark) IsExternal() bool {
	return b.Backend == api.LLMBenchmarkBackendExternal || (strings.TrimSpace(b.LLMId) == "" && strings.TrimSpace(b.LLMDeploymentId) == "")
}

func externalTokenizerPageURL(raw string) (string, error) {
	modelID, err := bench.ParseModelScopeModelID(raw)
	if err != nil {
		return "", err
	}
	return bench.ModelScopeModelPageURL(hub.ResolveModelScopeEndpoint(), modelID), nil
}

func (b *SLLMBenchmark) SetTokenizerDownloadUrls(urls []string) error {
	encoded := jsonutils.Marshal(urls).String()
	_, err := db.Update(b, func() error {
		b.TokenizerDownloadUrls = encoded
		return nil
	})
	if err != nil {
		return errors.Wrap(err, "save tokenizer download urls")
	}
	return nil
}

func benchmarkWorkDirRoot() string {
	if root := options.Options.LLMBenchmarkWorkDir; root != "" {
		return root
	}
	return "/opt/cloud/workspace/llm/benchmarks"
}

func benchmarkWorkDirIsSafe(root, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && rel != "." && rel != ".." && !filepath.IsAbs(rel) &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveBenchmarkTarget(ctx context.Context, userCred mcclient.TokenCredential, input *api.LLMBenchmarkCreateInput) (*SLLM, *SLLMDeployment, error) {
	return resolveLLMTarget(ctx, userCred, input.LLMId, input.LLMDeploymentId)
}

// resolveLLMTarget turns either a running LLM or a deployment into the LLM a
// run should point at. Shared with capability evaluation: both measure a
// deployment and must agree on what "the target" means, or the two pipelines
// drift into measuring different things.
func resolveLLMTarget(ctx context.Context, userCred mcclient.TokenCredential, llmId, deploymentId string) (*SLLM, *SLLMDeployment, error) {
	if llmId != "" && deploymentId != "" {
		return nil, nil, errors.Wrap(httperrors.ErrInputParameter, "llm_id and llm_deployment_id are mutually exclusive")
	}
	if deploymentId != "" {
		depObj, err := GetLLMDeploymentManager().FetchByIdOrName(ctx, userCred, deploymentId)
		if err != nil {
			return nil, nil, errors.Wrap(err, "fetch LLMDeployment")
		}
		dep := depObj.(*SLLMDeployment)
		if err := db.IsObjectRbacAllowed(ctx, dep, userCred, policy.PolicyActionGet); err != nil {
			return nil, nil, err
		}
		llm := &SLLM{}
		err = GetLLMManager().Query().
			Equals("llm_deployment_id", dep.Id).
			Equals("status", api.LLM_STATUS_RUNNING).
			Asc("created_at").
			First(llm)
		if err != nil {
			if errors.Cause(err) == sql.ErrNoRows {
				return nil, nil, errors.Wrapf(httperrors.ErrInvalidStatus, "deployment %s has no running llm", dep.Name)
			}
			return nil, nil, errors.Wrap(err, "query running deployment LLM")
		}
		llm.SetModelManager(GetLLMManager(), llm)
		return llm, dep, nil
	}
	if llmId == "" {
		return nil, nil, errors.Wrap(httperrors.ErrMissingParameter, "llm_id or llm_deployment_id")
	}
	llm, err := FetchAccessibleLLM(ctx, userCred, llmId)
	if err != nil {
		return nil, nil, errors.Wrap(err, "fetch LLM")
	}
	if llm.Status != api.LLM_STATUS_RUNNING {
		return nil, nil, errors.Wrapf(httperrors.ErrInvalidStatus, "llm %s status is %s", llm.Name, llm.Status)
	}
	return llm, nil, nil
}

func resolveBenchmarkModel(ctx context.Context, targetURL string, llmType string, llm *SLLM) string {
	if providerType, ok := benchmarkProviderType(llmType); ok {
		out, err := GetLLMManager().performProviderModels(ctx, api.LLMProviderModelsInput{
			URL:          targetURL,
			ProviderType: providerType,
		})
		if err == nil {
			for _, model := range out.Models {
				if model = strings.TrimSpace(model); model != "" {
					return model
				}
			}
		}
	}
	if infos, err := llm.FetchMountedModelInfo(); err == nil && len(infos) > 0 {
		return upstreamModelKeyFromMountedInfo(llmType, &infos[0])
	}
	return ""
}

func benchmarkProviderType(llmType string) (api.LLMClientType, bool) {
	switch strings.ToLower(strings.TrimSpace(llmType)) {
	case string(api.LLM_CONTAINER_OLLAMA):
		return api.LLM_CLIENT_OLLAMA, true
	case string(api.LLM_CONTAINER_VLLM), string(api.LLM_CONTAINER_SGLANG):
		return api.LLM_CLIENT_OPENAI, true
	default:
		return "", false
	}
}

func defaultLLMBenchmarkInput(input *api.LLMBenchmarkCreateInput, pkg *SLLMBenchmarkPackage) {
	if input.RequestFormat == "" {
		input.RequestFormat = api.LLMBenchmarkDefaultRequestFormat
	}
	if input.Profile == "" {
		input.Profile = api.LLMBenchmarkProfileConstant
	}
	if pkg != nil || input.Profile != api.LLMBenchmarkProfileConstant {
		if input.WarmupRequests == nil {
			warmup := 0
			input.WarmupRequests = &warmup
		}
	} else if input.WarmupRequests == nil {
		warmup := options.Options.LLMBenchmarkDefaultWarmupRequests
		if warmup <= 0 {
			warmup = api.LLMBenchmarkDefaultWarmupRequests
		}
		input.WarmupRequests = &warmup
	}
	if pkg != nil {
		if input.DatasetName == "" || input.DatasetName == api.LLMBenchmarkDatasetSyntheticText {
			input.DatasetName = api.LLMBenchmarkDatasetPackage
		}
		if input.DatasetPath == "" {
			input.DatasetPath = pkg.DatasetPath
		}
	} else if input.DatasetName == "" {
		input.DatasetName = api.LLMBenchmarkDatasetSyntheticText
	}
	if input.RequestRate <= 0 {
		input.RequestRate = float64(options.Options.LLMBenchmarkDefaultRequestRate)
		if input.RequestRate <= 0 {
			input.RequestRate = 1
		}
	}
	if input.TotalRequests <= 0 {
		input.TotalRequests = options.Options.LLMBenchmarkDefaultTotalRequests
		if input.TotalRequests <= 0 {
			input.TotalRequests = 100
		}
	}
	if input.MaxDurationSeconds <= 0 {
		input.MaxDurationSeconds = 600
	}
	if input.MaxErrors <= 0 {
		input.MaxErrors = 10
	}
	if input.DatasetInputTokens <= 0 {
		input.DatasetInputTokens = options.Options.LLMBenchmarkDefaultInputTokens
		if input.DatasetInputTokens <= 0 {
			input.DatasetInputTokens = 1024
		}
	}
	if input.DatasetOutputTokens <= 0 {
		input.DatasetOutputTokens = options.Options.LLMBenchmarkDefaultOutputTokens
		if input.DatasetOutputTokens <= 0 {
			input.DatasetOutputTokens = 128
		}
	}
}

// rejectNonChatBenchmarkTarget rejects embedding/reranker/image deployments.
// GuideLLM only drives /v1/chat/completions, so benchmarking those targets would
// surface as an opaque upstream 400 rather than a clear input error.
func rejectNonChatBenchmarkTarget(sku *SLLMSku) error {
	if sku == nil {
		return nil
	}
	for _, cat := range []string{
		api.LLM_MODEL_CATEGORY_EMBEDDING,
		api.LLM_MODEL_CATEGORY_RERANKER,
		api.LLM_MODEL_CATEGORY_IMAGE,
		api.LLM_MODEL_CATEGORY_SPEECH_TO_TEXT,
		api.LLM_MODEL_CATEGORY_TEXT_TO_SPEECH,
	} {
		if api.HasLLMModelCategory(sku.Categories, cat) {
			return errors.Wrapf(httperrors.ErrInputParameter,
				"benchmark only supports chat models; sku %s is a %s model", sku.Name, cat)
		}
	}
	return nil
}

func validateLLMBenchmarkInput(input *api.LLMBenchmarkCreateInput, hasPackage bool) error {
	if input.RequestFormat != api.LLMBenchmarkDefaultRequestFormat {
		return errors.Wrap(httperrors.ErrInputParameter, "request_format only supports "+api.LLMBenchmarkDefaultRequestFormat)
	}
	switch input.Profile {
	case api.LLMBenchmarkProfileConstant, api.LLMBenchmarkProfilePeak, api.LLMBenchmarkProfileSlo:
	default:
		return errors.Wrap(httperrors.ErrInputParameter, "profile only supports constant, peak, or slo")
	}
	if hasPackage && input.Profile != api.LLMBenchmarkProfileConstant {
		return errors.Wrap(httperrors.ErrInputParameter, "benchmark_package only supports constant")
	}
	if hasPackage && input.WarmupRequests != nil && *input.WarmupRequests > 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "warmup_requests only apply to synthetic_text")
	}
	if input.SloAvgTtftMs < 0 || input.SloAvgTpotMs < 0 || input.SloAvgLatencyMs < 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "slo thresholds must be >= 0")
	}
	if input.Profile == api.LLMBenchmarkProfileSlo && input.SloAvgTtftMs <= 0 && input.SloAvgTpotMs <= 0 && input.SloAvgLatencyMs <= 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "slo profile requires a TTFT, TPOT, or latency threshold")
	}
	if input.WarmupRequests != nil && *input.WarmupRequests < 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "warmup_requests must be >= 0")
	}
	if hasPackage {
		if input.DatasetName != api.LLMBenchmarkDatasetPackage {
			return errors.Wrap(httperrors.ErrInputParameter, "dataset_name must be benchmark_package when benchmark_package is set")
		}
		if strings.TrimSpace(input.DatasetPath) == "" {
			return httperrors.NewMissingParameterError("dataset_path")
		}
	} else if input.DatasetName != api.LLMBenchmarkDatasetSyntheticText {
		return errors.Wrap(httperrors.ErrInputParameter, "dataset_name only supports synthetic_text")
	}
	if max := options.Options.LLMBenchmarkMaxRequestRate; max > 0 && input.RequestRate > float64(max) {
		return errors.Wrapf(httperrors.ErrInputParameter, "request_rate must be <= %d", max)
	}
	if input.Profile == api.LLMBenchmarkProfileConstant && input.WarmupRequests != nil && input.TotalRequests > 0 && *input.WarmupRequests >= input.TotalRequests {
		zero := 0
		input.WarmupRequests = &zero
	}
	if max := options.Options.LLMBenchmarkMaxTotalRequests; max > 0 && input.TotalRequests > max {
		return errors.Wrapf(httperrors.ErrInputParameter, "total_requests must be <= %d", max)
	}
	if max := options.Options.LLMBenchmarkMaxDurationSeconds; max > 0 && input.MaxDurationSeconds > max {
		return errors.Wrapf(httperrors.ErrInputParameter, "max_duration_seconds must be <= %d", max)
	}
	return nil
}

func validateBenchmarkMutableState(state string) error {
	if utils.IsInStringArray(state, []string{
		api.LLMBenchmarkStateCompleted,
		api.LLMBenchmarkStateStopped,
		api.LLMBenchmarkStateError,
	}) {
		return nil
	}
	return httperrors.NewInvalidStatusError("benchmark is %s", state)
}

func (b *SLLMBenchmark) ValidateUpdateCondition(ctx context.Context) error {
	return validateBenchmarkMutableState(b.State)
}

func positiveBenchmarkUpdate(name string, value *int) error {
	if value != nil && *value <= 0 {
		return httperrors.NewInputParameterError("%s must be greater than 0", name)
	}
	return nil
}

func positiveBenchmarkRate(value *float64) error {
	if value != nil && *value <= 0 {
		return httperrors.NewInputParameterError("%s must be greater than 0", "request_rate")
	}
	return nil
}

func warmupCount(value *int) int {
	if value == nil || *value < 0 {
		return 0
	}
	return *value
}

func intPtr(value int) *int {
	return &value
}

func (b *SLLMBenchmark) ValidateUpdateData(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.LLMBenchmarkUpdateInput) (api.LLMBenchmarkUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = b.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "ValidateUpdateData")
	}
	if err := validateBenchmarkMutableState(b.State); err != nil {
		return input, err
	}
	if err := positiveBenchmarkRate(input.RequestRate); err != nil {
		return input, err
	}
	if input.WarmupRequests != nil && *input.WarmupRequests < 0 {
		return input, httperrors.NewInputParameterError("%s must be greater than or equal to 0", "warmup_requests")
	}
	for name, value := range map[string]*int{
		"total_requests":        input.TotalRequests,
		"max_duration_seconds":  input.MaxDurationSeconds,
		"max_errors":            input.MaxErrors,
		"dataset_input_tokens":  input.DatasetInputTokens,
		"dataset_output_tokens": input.DatasetOutputTokens,
	} {
		if err := positiveBenchmarkUpdate(name, value); err != nil {
			return input, err
		}
	}
	if b.BenchmarkPackageId != "" && (input.DatasetInputTokens != nil || input.DatasetOutputTokens != nil) {
		return input, httperrors.NewInputParameterError("dataset token fields only apply to synthetic_text")
	}
	if b.IsExternal() {
		if input.TargetUrl != nil {
			normalized, err := bench.NormalizeBenchmarkTargetURL(*input.TargetUrl)
			if err != nil {
				return input, errors.Wrap(httperrors.ErrInputParameter, err.Error())
			}
			input.TargetUrl = &normalized
		}
		if input.Model != nil && strings.TrimSpace(*input.Model) == "" {
			return input, httperrors.NewMissingParameterError("model")
		}
		if input.NetworkId != nil {
			networkId := strings.TrimSpace(*input.NetworkId)
			if err := validateBenchmarkNetwork(ctx, userCred, networkId); err != nil {
				return input, err
			}
			input.NetworkId = &networkId
		}
		if input.Tokenizer != nil {
			pageURL, err := externalTokenizerPageURL(*input.Tokenizer)
			if err != nil {
				return input, errors.Wrap(httperrors.ErrInputParameter, err.Error())
			}
			input.Tokenizer = &pageURL
		}
		if input.ApiKey != nil {
			apiKey := strings.TrimSpace(*input.ApiKey)
			input.ApiKey = &apiKey
		}
	} else if input.TargetUrl != nil || input.ApiKey != nil || input.Tokenizer != nil || input.NetworkId != nil {
		return input, errors.Wrap(httperrors.ErrInputParameter, "target_url only applies to an external benchmark")
	}
	candidate := benchmarkCreateInputFromModel(b)
	applyLLMBenchmarkUpdateInput(candidate, input)
	if err := validateLLMBenchmarkInput(candidate, b.BenchmarkPackageId != ""); err != nil {
		return input, err
	}
	if !b.IsExternal() && b.BenchmarkPackageId == "" && benchmarkUpdateChangesRunConfig(input) {
		obj, err := GetLLMManager().FetchById(b.LLMId)
		if err != nil {
			return input, errors.Wrap(err, "fetch benchmark LLM")
		}
		llm := obj.(*SLLM)
		sku, err := llm.GetLLMSku(llm.LLMSkuId)
		if err != nil {
			return input, errors.Wrap(err, "fetch benchmark LLM sku")
		}
		if _, err := resolveBenchmarkTokenizerMount(llm, sku, candidate.Model); err != nil {
			return input, errors.Wrap(err, "resolve offline benchmark tokenizer")
		}
	}
	return input, nil
}

func benchmarkCreateInputFromModel(b *SLLMBenchmark) *api.LLMBenchmarkCreateInput {
	ret := &api.LLMBenchmarkCreateInput{
		LLMId:               b.LLMId,
		LLMDeploymentId:     b.LLMDeploymentId,
		LLMImageId:          b.LLMImageId,
		BenchmarkPackageId:  b.BenchmarkPackageId,
		RequestFormat:       b.RequestFormat,
		Model:               b.Model,
		Profile:             b.Profile,
		RequestRate:         b.RequestRate,
		WarmupRequests:      intPtr(b.WarmupRequests),
		SloAvgTtftMs:        b.SloAvgTtftMs,
		SloAvgTpotMs:        b.SloAvgTpotMs,
		SloAvgLatencyMs:     b.SloAvgLatencyMs,
		TotalRequests:       b.TotalRequests,
		MaxDurationSeconds:  b.MaxDurationSeconds,
		MaxErrors:           b.MaxErrors,
		KeepRunner:          b.KeepRunner,
		DatasetName:         b.DatasetName,
		DatasetInputTokens:  b.DatasetInputTokens,
		DatasetOutputTokens: b.DatasetOutputTokens,
		DatasetPath:         b.DatasetPath,
		Backend:             b.Backend,
		TargetUrl:           b.TargetUrl,
		NetworkId:           b.NetworkId,
		Tokenizer:           b.Tokenizer,
		ApiKey:              b.ApiKey,
		WorkDir:             b.WorkDir,
		TargetSnapshot:      b.TargetSnapshot,
		GuideLLMSpec:        b.GuideLLMSpec,
	}
	ret.Name = b.Name
	ret.Description = b.Description
	return ret
}

func applyLLMBenchmarkUpdateInput(candidate *api.LLMBenchmarkCreateInput, input api.LLMBenchmarkUpdateInput) {
	if input.Model != nil {
		candidate.Model = strings.TrimSpace(*input.Model)
	}
	if input.TargetUrl != nil {
		candidate.TargetUrl = strings.TrimSpace(*input.TargetUrl)
	}
	if input.Tokenizer != nil {
		candidate.Tokenizer = strings.TrimSpace(*input.Tokenizer)
	}
	if input.NetworkId != nil {
		candidate.NetworkId = strings.TrimSpace(*input.NetworkId)
	}
	if input.ApiKey != nil {
		candidate.ApiKey = strings.TrimSpace(*input.ApiKey)
	}
	if input.RequestRate != nil {
		candidate.RequestRate = *input.RequestRate
	}
	if input.WarmupRequests != nil {
		candidate.WarmupRequests = input.WarmupRequests
	}
	if input.TotalRequests != nil {
		candidate.TotalRequests = *input.TotalRequests
	}
	if input.MaxDurationSeconds != nil {
		candidate.MaxDurationSeconds = *input.MaxDurationSeconds
	}
	if input.MaxErrors != nil {
		candidate.MaxErrors = *input.MaxErrors
	}
	if input.DatasetInputTokens != nil {
		candidate.DatasetInputTokens = *input.DatasetInputTokens
	}
	if input.DatasetOutputTokens != nil {
		candidate.DatasetOutputTokens = *input.DatasetOutputTokens
	}
}

func benchmarkUpdateChangesRunConfig(input api.LLMBenchmarkUpdateInput) bool {
	return input.Model != nil ||
		input.TargetUrl != nil ||
		input.Tokenizer != nil ||
		input.NetworkId != nil ||
		input.RequestRate != nil ||
		input.WarmupRequests != nil ||
		input.TotalRequests != nil ||
		input.MaxDurationSeconds != nil ||
		input.MaxErrors != nil ||
		input.DatasetInputTokens != nil ||
		input.DatasetOutputTokens != nil
}

func buildLLMBenchmarkUpdateData(b *SLLMBenchmark, input api.LLMBenchmarkUpdateInput) *jsonutils.JSONDict {
	if !benchmarkUpdateChangesRunConfig(input) {
		return jsonutils.NewDict()
	}
	candidate := benchmarkCreateInputFromModel(b)
	applyLLMBenchmarkUpdateInput(candidate, input)

	spec := bench.BuildGuideLLMSpec(benchmarkSpecInput(candidate))
	snapshot, _ := jsonutils.ParseString(b.TargetSnapshot)
	snapshotDict, ok := snapshot.(*jsonutils.JSONDict)
	if !ok {
		snapshotDict = jsonutils.NewDict()
	}
	snapshotDict.Set("model", jsonutils.NewString(candidate.Model))
	snapshotDict.Set("target_url", jsonutils.NewString(candidate.TargetUrl))
	snapshotDict.Set("tokenizer", jsonutils.NewString(candidate.Tokenizer))
	snapshotDict.Set("network_id", jsonutils.NewString(candidate.NetworkId))
	snapshotDict.Set("request_rate", jsonutils.NewFloat64(candidate.RequestRate))
	snapshotDict.Set("total_requests", jsonutils.NewInt(int64(candidate.TotalRequests)))

	data := jsonutils.NewDict()
	if input.Model != nil {
		data.Set("model", jsonutils.NewString(candidate.Model))
	}
	if input.TargetUrl != nil {
		data.Set("target_url", jsonutils.NewString(candidate.TargetUrl))
	}
	if input.Tokenizer != nil {
		data.Set("tokenizer", jsonutils.NewString(candidate.Tokenizer))
		data.Set("tokenizer_download_urls", jsonutils.NewString(""))
	}
	if input.NetworkId != nil {
		data.Set("network_id", jsonutils.NewString(candidate.NetworkId))
	}
	if input.RequestRate != nil {
		data.Set("request_rate", jsonutils.NewFloat64(candidate.RequestRate))
	}
	if input.WarmupRequests != nil {
		data.Set("warmup_requests", jsonutils.NewInt(int64(warmupCount(candidate.WarmupRequests))))
	}
	if input.TotalRequests != nil {
		data.Set("total_requests", jsonutils.NewInt(int64(candidate.TotalRequests)))
	}
	if input.MaxDurationSeconds != nil {
		data.Set("max_duration_seconds", jsonutils.NewInt(int64(candidate.MaxDurationSeconds)))
	}
	if input.MaxErrors != nil {
		data.Set("max_errors", jsonutils.NewInt(int64(candidate.MaxErrors)))
	}
	if input.DatasetInputTokens != nil {
		data.Set("dataset_input_tokens", jsonutils.NewInt(int64(candidate.DatasetInputTokens)))
	}
	if input.DatasetOutputTokens != nil {
		data.Set("dataset_output_tokens", jsonutils.NewInt(int64(candidate.DatasetOutputTokens)))
	}
	data.Set("guide_llm_spec", jsonutils.NewString(jsonutils.Marshal(spec).String()))
	data.Set("target_snapshot", jsonutils.NewString(snapshotDict.String()))
	data.Set("state", jsonutils.NewString(api.LLMBenchmarkStateStopped))
	for _, field := range []string{
		"task_id", "runner_server_id",
		"log_path", "result_json", "result_csv", "raw_metrics", "raw_log", "raw_csv",
		"preflight_log_path", "preflight_result_json",
		"raw_preflight_log", "raw_preflight_result",
		"evaluation_result_json", "evaluation_result_csv", "evaluation_log_path",
		"artifact_storage", "artifact_storage_message",
	} {
		data.Set(field, jsonutils.NewString(""))
	}
	data.Set("dataset_preflight", jsonutils.JSONNull)
	data.Set("dataset_evaluation", jsonutils.JSONNull)
	data.Set("stop_requested", jsonutils.JSONFalse)
	for _, field := range []string{
		"requests_per_second_mean", "request_latency_mean_sec", "error_rate",
	} {
		data.Set(field, jsonutils.NewFloat64(0))
	}
	for _, field := range []string{
		"request_total", "request_successful", "request_errored",
	} {
		data.Set(field, jsonutils.NewInt(0))
	}
	return data
}

func sanitizeLLMBenchmarkUpdateData(data *jsonutils.JSONDict) {
	for _, field := range []string{
		"state", "task_id", "stop_requested",
		"runner_server_id",
		"log_path", "result_json", "result_csv",
		"dataset_preflight", "preflight_log_path", "preflight_result_json",
		"raw_preflight_log", "raw_preflight_result",
		"dataset_evaluation", "evaluation_result_json", "evaluation_result_csv", "evaluation_log_path",
		"artifact_storage", "artifact_storage_message",
		"target_snapshot", "guide_llm_spec", "raw_metrics", "raw_log", "raw_csv",
		"api_key", "keep_runner",
		"requests_per_second_mean", "request_latency_mean_sec",
		"request_total", "request_successful", "request_errored", "error_rate",
	} {
		data.RemoveIgnoreCase(field)
	}
}

func (b *SLLMBenchmark) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	dataDict := data.(*jsonutils.JSONDict)
	input := api.LLMBenchmarkUpdateInput{}
	_ = dataDict.Unmarshal(&input)
	if input.ApiKey != nil {
		key := strings.TrimSpace(*input.ApiKey)
		sealed, err := sealBenchmarkAPIKey(b.Id, key)
		if err != nil {
			log.Errorf("seal benchmark %s api key: %s", b.Id, err)
		} else if _, err := db.Update(b, func() error {
			b.ApiKey = sealed
			return nil
		}); err != nil {
			log.Errorf("update benchmark %s api key: %s", b.Id, err)
		}
	}
	dataDict.RemoveIgnoreCase("api_key")
	if benchmarkUpdateChangesRunConfig(input) {
		if err := b.CleanupArtifacts(ctx); err != nil {
			log.Warningf("cleanup benchmark %s artifacts before update: %s", b.Id, err)
		}
	}
	sanitizeLLMBenchmarkUpdateData(dataDict)
	dataDict.Update(buildLLMBenchmarkUpdateData(b, input))
	b.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
}

func resolveBenchmarkPackage(ctx context.Context, userCred mcclient.TokenCredential, packageName string) (*SLLMBenchmarkPackage, error) {
	if packageName == "" {
		return nil, nil
	}
	obj, err := GetLLMBenchmarkPackageManager().FetchByIdOrName(ctx, userCred, packageName)
	if err != nil {
		return nil, errors.Wrap(err, "fetch benchmark package")
	}
	pkg := obj.(*SLLMBenchmarkPackage)
	if pkg.ImageId == "" {
		return nil, httperrors.NewInvalidStatusError("benchmark package %s has no image", pkg.Name)
	}
	if pkg.Status != imageapi.IMAGE_STATUS_ACTIVE {
		return nil, httperrors.NewInvalidStatusError("benchmark package %s is %s", pkg.Name, pkg.Status)
	}
	return pkg, nil
}

func PrepareLLMBenchmarkCreateInput(pkg *SLLMBenchmarkPackage, spec *api.LLMBenchmarkCreateInput) (*api.LLMBenchmarkCreateInput, error) {
	if spec == nil {
		return nil, nil
	}
	if pkg == nil || pkg.Id == "" {
		return nil, errors.Wrap(httperrors.ErrInputParameter, "empty benchmark package")
	}
	if pkg.Status != imageapi.IMAGE_STATUS_ACTIVE || pkg.ImageId == "" {
		return nil, httperrors.NewInvalidStatusError("benchmark package %s is not active", pkg.Name)
	}

	input := *spec
	input.BenchmarkPackage = pkg.Id
	input.BenchmarkPackageId = pkg.Id
	input.DatasetName = api.LLMBenchmarkDatasetPackage
	input.DatasetPath = pkg.DatasetPath
	return &input, nil
}

func validateBenchmarkPackageUnusedCount(count int) error {
	if count > 0 {
		return errors.Wrap(httperrors.ErrInvalidStatus, "benchmark package is still used by benchmarks")
	}
	return nil
}

func validateBenchmarkPackageProject(packageProjectID, benchmarkProjectID string) error {
	if packageProjectID != benchmarkProjectID {
		return httperrors.NewInputParameterError("benchmark package and benchmark must belong to the same project")
	}
	return nil
}

func CountBenchmarkPackageReferences(packageID, excludeBenchmarkID string) (int, error) {
	if packageID == "" {
		return 0, nil
	}
	q := GetLLMBenchmarkManager().Query().
		Equals("benchmark_package_id", packageID).
		IsFalse("deleted")
	if excludeBenchmarkID != "" {
		q = q.NotEquals("id", excludeBenchmarkID)
	}
	count, err := q.CountWithError()
	if err != nil {
		return 0, errors.Wrap(err, "count benchmark package references")
	}
	return count, nil
}

func ValidateBenchmarkPackageUnused(packageID, excludeBenchmarkID string) error {
	count, err := CountBenchmarkPackageReferences(packageID, excludeBenchmarkID)
	if err != nil {
		return err
	}
	return validateBenchmarkPackageUnusedCount(count)
}

func buildLLMBenchmarkCopyCreateInput(source *SLLMBenchmark, input api.LLMBenchmarkCopyInput) (*api.LLMBenchmarkCreateInput, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, httperrors.NewMissingParameterError("name")
	}
	if source.IsExternal() {
		if strings.TrimSpace(input.LLMDeploymentId) != "" {
			return nil, errors.Wrap(httperrors.ErrInputParameter, "target_url and llm_deployment_id are mutually exclusive")
		}
	} else if strings.TrimSpace(input.LLMDeploymentId) == "" {
		return nil, httperrors.NewMissingParameterError("llm_deployment_id")
	}
	if source.BenchmarkPackageId != "" && (input.DatasetInputTokens != nil || input.DatasetOutputTokens != nil) {
		return nil, httperrors.NewInputParameterError("dataset token fields only apply to synthetic_text")
	}
	ret := &api.LLMBenchmarkCreateInput{
		BenchmarkImage:      source.LLMImageId,
		BenchmarkPackage:    source.BenchmarkPackageId,
		RequestFormat:       source.RequestFormat,
		Profile:             source.Profile,
		RequestRate:         source.RequestRate,
		WarmupRequests:      intPtr(source.WarmupRequests),
		SloAvgTtftMs:        source.SloAvgTtftMs,
		SloAvgTpotMs:        source.SloAvgTpotMs,
		SloAvgLatencyMs:     source.SloAvgLatencyMs,
		TotalRequests:       source.TotalRequests,
		MaxDurationSeconds:  source.MaxDurationSeconds,
		MaxErrors:           source.MaxErrors,
		KeepRunner:          source.KeepRunner,
		DatasetName:         source.DatasetName,
		DatasetInputTokens:  source.DatasetInputTokens,
		DatasetOutputTokens: source.DatasetOutputTokens,
		DatasetPath:         source.DatasetPath,
	}
	if source.IsExternal() {
		ret.TargetUrl = source.TargetUrl
		ret.Model = source.Model
		ret.NetworkId = source.NetworkId
		ret.Tokenizer = source.Tokenizer
		if input.ApiKey != nil {
			ret.ApiKey = strings.TrimSpace(*input.ApiKey)
		} else {
			plain, err := openBenchmarkAPIKey(source.Id, source.ApiKey)
			if err != nil {
				return nil, err
			}
			ret.ApiKey = plain
		}
		if input.TargetUrl != nil {
			ret.TargetUrl = strings.TrimSpace(*input.TargetUrl)
		}
		if input.NetworkId != nil {
			ret.NetworkId = strings.TrimSpace(*input.NetworkId)
		}
		if input.Tokenizer != nil {
			ret.Tokenizer = strings.TrimSpace(*input.Tokenizer)
		}
	} else {
		ret.LLMDeploymentId = input.LLMDeploymentId
	}
	ret.Name = input.Name
	ret.Description = source.Description
	if input.Description != nil {
		ret.Description = *input.Description
	}
	if input.Model != nil {
		ret.Model = strings.TrimSpace(*input.Model)
	}
	if input.RequestRate != nil {
		ret.RequestRate = *input.RequestRate
	}
	if input.WarmupRequests != nil {
		ret.WarmupRequests = input.WarmupRequests
	}
	if input.TotalRequests != nil {
		ret.TotalRequests = *input.TotalRequests
	}
	if input.MaxDurationSeconds != nil {
		ret.MaxDurationSeconds = *input.MaxDurationSeconds
	}
	if input.MaxErrors != nil {
		ret.MaxErrors = *input.MaxErrors
	}
	if input.DatasetInputTokens != nil {
		ret.DatasetInputTokens = *input.DatasetInputTokens
	}
	if input.DatasetOutputTokens != nil {
		ret.DatasetOutputTokens = *input.DatasetOutputTokens
	}
	if input.KeepRunner != nil {
		ret.KeepRunner = *input.KeepRunner
	}
	return ret, nil
}

func resolveBenchmarkImage(ctx context.Context, userCred mcclient.TokenCredential, imageName string) (*SLLMImage, error) {
	var image *SLLMImage
	if imageName != "" {
		obj, err := GetLLMImageManager().FetchByIdOrName(ctx, userCred, imageName)
		if err != nil {
			return nil, errors.Wrap(err, "fetch benchmark image")
		}
		image = obj.(*SLLMImage)
	} else {
		var err error
		image, err = EnsureDefaultBenchmarkImage(ctx)
		if err != nil {
			return nil, err
		}
	}
	if image.LLMType != string(api.LLM_IMAGE_TYPE_BENCHMARK) {
		return nil, errors.Wrapf(httperrors.ErrInputParameter, "image %s is not benchmark type", image.Name)
	}
	return image, nil
}

// EnsureDefaultBenchmarkImage returns the llm_image record matching the
// configured default benchmark image (options.Options.LLMBenchmarkDefaultImage,
// falling back to api.LLMBenchmarkDefaultImage). When no such record exists it
// is auto-created as a public manual benchmark image, so benchmarks work out
// of the box — including offline deployments where the option points at a
// locally reachable registry.
func EnsureDefaultBenchmarkImage(ctx context.Context) (*SLLMImage, error) {
	defaultImage := options.Options.LLMBenchmarkDefaultImage
	if defaultImage == "" {
		defaultImage = api.LLMBenchmarkDefaultImage
	}
	name, label := parseImageRef(defaultImage)
	image := &SLLMImage{}
	err := GetLLMImageManager().Query().
		Equals("image_name", name).
		Equals("image_label", label).
		Equals("llm_type", string(api.LLM_IMAGE_TYPE_BENCHMARK)).
		First(image)
	if err == nil {
		image.SetModelManager(GetLLMImageManager(), image)
		return image, nil
	}
	if errors.Cause(err) != sql.ErrNoRows {
		return nil, errors.Wrap(err, "query default benchmark image")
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
		LLMType:     string(api.LLM_IMAGE_TYPE_BENCHMARK),
		ImageSource: api.LLM_IMAGE_SOURCE_MANUAL,
	}
	input.Name = defaultBenchmarkImageName(name, label)
	adminCred := auth.AdminCredential()
	obj, err := db.DoCreate(GetLLMImageManager(), ctx, adminCred, nil, jsonutils.Marshal(input), adminCred)
	if err != nil {
		// A concurrent ensure may have created the row between the query and
		// the insert; reuse it instead of failing the benchmark create.
		existing := &SLLMImage{}
		existErr := GetLLMImageManager().Query().
			Equals("image_name", name).
			Equals("image_label", label).
			Equals("llm_type", string(api.LLM_IMAGE_TYPE_BENCHMARK)).
			First(existing)
		if existErr == nil {
			existing.SetModelManager(GetLLMImageManager(), existing)
			log.Infof("default benchmark llm_image %s created concurrently, reuse %s", defaultImage, existing.GetId())
			return existing, nil
		}
		return nil, errors.Wrap(err, "auto create default benchmark llm_image")
	}
	image = obj.(*SLLMImage)
	log.Infof("auto created default benchmark llm_image %s (%s)", defaultImage, image.GetId())
	return image, nil
}

// defaultBenchmarkImageName derives the llm_image name for the auto-created
// default benchmark image: "default-benchmark-" + sanitized label + a short
// hash of the full ref for determinism. Always fits the 128-char name column.
func defaultBenchmarkImageName(imageName, label string) string {
	base := strings.Trim(sanitizeBenchmarkImageLabel(label), "-")
	if base == "" {
		base = strings.Trim(sanitizeBenchmarkImageLabel(imageName), "-")
	}
	if len(base) > 100 {
		base = base[:100]
	}
	parts := []string{"default-benchmark"}
	if base != "" {
		parts = append(parts, base)
	}
	hash := crc32.ChecksumIEEE([]byte(imageName + ":" + label))
	parts = append(parts, fmt.Sprintf("%08x", hash))
	return strings.Join(parts, "-")
}

// sanitizeBenchmarkImageLabel lowercases and replaces non-alphanumeric
// characters with '-', producing a readable fragment for image names.
func sanitizeBenchmarkImageLabel(label string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(label) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func parseImageRef(ref string) (string, string) {
	idx := strings.LastIndex(ref, ":")
	if idx <= 0 {
		return ref, "latest"
	}
	return ref[:idx], ref[idx+1:]
}

func (man *SLLMBenchmarkManager) ListItemFilter(ctx context.Context, q *sqlchemy.SQuery, userCred mcclient.TokenCredential, input api.LLMBenchmarkListInput) (*sqlchemy.SQuery, error) {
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
	return q, nil
}

func (man *SLLMBenchmarkManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := man.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	if !isLLMBenchmarkDeploymentExtraField(field) {
		return q, httperrors.ErrNotFound
	}
	depQ := GetLLMDeploymentManager().Query("id", "name").Distinct().SubQuery()
	q.AppendField(depQ.Field("name", field))
	q = q.Join(depQ, sqlchemy.Equals(q.Field("llm_deployment_id"), depQ.Field("id")))
	q.GroupBy(depQ.Field("name"))
	return q, nil
}

func isLLMBenchmarkDeploymentExtraField(field string) bool {
	return field == "llm_deployment"
}

func (man *SLLMBenchmarkManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.LLMBenchmarkDetails {
	virtRows := man.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	benchmarks := make([]SLLMBenchmark, len(objs))
	jsonutils.Update(&benchmarks, objs)

	rows := make([]api.LLMBenchmarkDetails, len(objs))
	deploymentIds := make([]string, 0, len(objs))
	for i := range rows {
		rows[i].VirtualResourceDetails = virtRows[i]
		if benchmarks[i].LLMDeploymentId != "" {
			deploymentIds = append(deploymentIds, benchmarks[i].LLMDeploymentId)
		}
	}
	if len(deploymentIds) == 0 {
		return rows
	}

	deploymentNames, err := db.FetchIdNameMap2(GetLLMDeploymentManager(), deploymentIds)
	if err != nil {
		return rows
	}
	for i := range rows {
		rows[i].LLMDeployment = deploymentNames[benchmarks[i].LLMDeploymentId]
	}
	return rows
}

func (man *SLLMBenchmarkManager) CreateAndStart(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, input *api.LLMBenchmarkCreateInput) (*SLLMBenchmark, error) {
	data := jsonutils.Marshal(input)
	obj, err := db.DoCreate(man, ctx, userCred, nil, data, ownerId)
	if err != nil {
		return nil, errors.Wrap(err, "DoCreate benchmark")
	}
	benchmark := obj.(*SLLMBenchmark)
	func() {
		lockman.LockObject(ctx, benchmark)
		defer lockman.ReleaseObject(ctx, benchmark)
		benchmark.PostCreate(ctx, userCred, ownerId, nil, data)
		if err := man.GetExtraHook().AfterPostCreate(ctx, userCred, ownerId, benchmark, nil, data); err != nil {
			logclient.AddActionLogWithContext(ctx, benchmark, logclient.ACT_POST_CREATE_HOOK, err, userCred, false)
		}
	}()
	notes := benchmark.GetShortDesc(ctx)
	db.OpsLog.LogEvent(benchmark, db.ACT_CREATE, notes, userCred)
	logclient.AddActionLogWithContext(ctx, benchmark, logclient.ACT_CREATE, notes, userCred, true)
	man.OnCreateComplete(ctx, []db.IModel{benchmark}, userCred, ownerId, nil, []jsonutils.JSONObject{data})
	return benchmark, nil
}

func (b *SLLMBenchmark) PerformCopy(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.LLMBenchmarkCopyInput) (jsonutils.JSONObject, error) {
	createInput, err := buildLLMBenchmarkCopyCreateInput(b, input)
	if err != nil {
		return nil, err
	}
	benchmark, err := GetLLMBenchmarkManager().CreateAndStart(ctx, userCred, b.GetOwnerId(), createInput)
	if err != nil {
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, b, logclient.ACT_BENCHMARK_COPY, benchmark.Id, userCred, true)
	ret := jsonutils.NewDict()
	ret.Set("benchmark_id", jsonutils.NewString(benchmark.Id))
	ret.Set("state", jsonutils.NewString(benchmark.State))
	return ret, nil
}

const benchmarkAPIKeyPrefix = "aescfb64:"

func sealBenchmarkAPIKey(id, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.Error("empty benchmark id")
	}
	if strings.HasPrefix(value, benchmarkAPIKeyPrefix) {
		return value, nil
	}
	enc, err := utils.EncryptAESBase64(id, value)
	if err != nil {
		return "", errors.Wrap(err, "EncryptAESBase64")
	}
	return benchmarkAPIKeyPrefix + enc, nil
}

func openBenchmarkAPIKey(id, stored string) (string, error) {
	stored = strings.TrimSpace(stored)
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, benchmarkAPIKeyPrefix) {
		return stored, nil
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", errors.Error("empty benchmark id")
	}
	plain, err := utils.DescryptAESBase64(id, strings.TrimPrefix(stored, benchmarkAPIKeyPrefix))
	if err != nil {
		return "", errors.Wrap(err, "decrypt benchmark api key")
	}
	return plain, nil
}

func OpenBenchmarkAPIKey(id, stored string) (string, error) {
	return openBenchmarkAPIKey(id, stored)
}

func (b *SLLMBenchmark) PostCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	key := ""
	if data != nil {
		if value, err := data.GetString("api_key"); err == nil {
			key = strings.TrimSpace(value)
		}
		if dict, ok := data.(*jsonutils.JSONDict); ok {
			dict.RemoveIgnoreCase("api_key")
		}
	}
	b.SVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	if key != "" {
		sealed, err := sealBenchmarkAPIKey(b.Id, key)
		if err != nil {
			log.Errorf("seal benchmark %s api key: %s", b.Id, err)
			_ = b.SetState(ctx, userCred, api.LLMBenchmarkStateError)
			return
		}
		if _, err := db.Update(b, func() error {
			b.ApiKey = sealed
			return nil
		}); err != nil {
			log.Errorf("save benchmark %s api key: %s", b.Id, err)
			_ = b.SetState(ctx, userCred, api.LLMBenchmarkStateError)
			return
		}
	}
	if err := b.StartRunTask(ctx, userCred, "", false); err != nil {
		logclient.AddActionLogWithContext(ctx, b, logclient.ACT_BENCHMARK_RUN, err, userCred, false)
		_ = b.SetState(ctx, userCred, api.LLMBenchmarkStateError)
	}
}

func (b *SLLMBenchmark) SetState(ctx context.Context, userCred mcclient.TokenCredential, state string) error {
	_, err := db.Update(b, func() error {
		b.State = state
		return nil
	})
	return err
}

func (b *SLLMBenchmark) FinishRun(ctx context.Context, runErr error) (string, error) {
	lockman.LockObject(ctx, b)
	defer lockman.ReleaseObject(ctx, b)

	obj, err := GetLLMBenchmarkManager().FetchById(b.Id)
	if err != nil {
		return "", err
	}
	current := obj.(*SLLMBenchmark)
	state := benchmarkRunFinalState(current.State, current.StopRequested, runErr)
	_, err = db.Update(current, func() error {
		current.State = state
		return nil
	})
	if err == nil {
		b.State = state
		b.StopRequested = current.StopRequested
	}
	return state, err
}

func (b *SLLMBenchmark) SetRunner(ctx context.Context, serverId string) error {
	_, err := db.Update(b, func() error {
		b.RunnerServerId = serverId
		return nil
	})
	return err
}

func resetLLMBenchmarkResultFields(b *SLLMBenchmark) {
	b.TaskId = ""
	b.StopRequested = false
	b.RunnerServerId = ""
	b.LogPath = ""
	b.ResultJson = ""
	b.ResultCsv = ""
	b.RawMetrics = ""
	b.RawLog = ""
	b.RawCsv = ""
	b.DatasetPreflight = nil
	b.PreflightLogPath = ""
	b.PreflightResultJson = ""
	b.RawPreflightLog = ""
	b.RawPreflightResult = ""
	b.DatasetEvaluation = nil
	b.EvaluationResultJson = ""
	b.EvaluationResultCsv = ""
	b.EvaluationLogPath = ""
	b.ArtifactStorage = ""
	b.ArtifactStorageMessage = ""
	b.RequestsPerSecondMean = 0
	b.InputTokensPerSecondMean = 0
	b.OutputTokensPerSecondMean = 0
	b.TokensPerSecondMean = 0
	b.RequestLatencyMeanSec = 0
	b.RequestLatencyP95Sec = 0
	b.RequestLatencyP99Sec = 0
	b.TimeToFirstTokenMeanMs = 0
	b.TimeToFirstTokenP95Ms = 0
	b.TimeToFirstTokenP99Ms = 0
	b.InterTokenLatencyMeanMs = 0
	b.InterTokenLatencyP95Ms = 0
	b.InterTokenLatencyP99Ms = 0
	b.RequestConcurrencyMean = 0
	b.RequestConcurrencyMax = 0
	b.RequestTotal = 0
	b.RequestSuccessful = 0
	b.RequestErrored = 0
	b.RequestIncomplete = 0
	b.ErrorRate = 0
}

func (b *SLLMBenchmark) StartRunTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string, replaceRunner bool) error {
	params := jsonutils.NewDict()
	if replaceRunner {
		params.Set("replace_runner", jsonutils.JSONTrue)
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMBenchmarkRunTask", b, userCred, params, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask")
	}
	if _, err := db.Update(b, func() error {
		b.TaskId = task.GetId()
		b.State = api.LLMBenchmarkStatePending
		return nil
	}); err != nil {
		return err
	}
	return task.ScheduleRun(nil)
}

func (b *SLLMBenchmark) UpdateMetrics(ctx context.Context, userCred mcclient.TokenCredential, metrics *bench.LLMBenchmarkMetrics) error {
	_, err := db.Update(b, func() error {
		b.RequestsPerSecondMean = floatValue(metrics.RequestsPerSecondMean)
		b.InputTokensPerSecondMean = floatValue(metrics.InputTokensPerSecondMean)
		b.OutputTokensPerSecondMean = floatValue(metrics.OutputTokensPerSecondMean)
		b.TokensPerSecondMean = floatValue(metrics.TokensPerSecondMean)
		b.RequestLatencyMeanSec = floatValue(metrics.RequestLatencyMeanSec)
		b.RequestLatencyP95Sec = floatValue(metrics.RequestLatencyP95Sec)
		b.RequestLatencyP99Sec = floatValue(metrics.RequestLatencyP99Sec)
		b.TimeToFirstTokenMeanMs = floatValue(metrics.TimeToFirstTokenMeanMs)
		b.TimeToFirstTokenP95Ms = floatValue(metrics.TimeToFirstTokenP95Ms)
		b.TimeToFirstTokenP99Ms = floatValue(metrics.TimeToFirstTokenP99Ms)
		b.InterTokenLatencyMeanMs = floatValue(metrics.InterTokenLatencyMeanMs)
		b.InterTokenLatencyP95Ms = floatValue(metrics.InterTokenLatencyP95Ms)
		b.InterTokenLatencyP99Ms = floatValue(metrics.InterTokenLatencyP99Ms)
		b.RequestConcurrencyMean = floatValue(metrics.RequestConcurrencyMean)
		b.RequestConcurrencyMax = floatValue(metrics.RequestConcurrencyMax)
		b.RequestTotal = metrics.RequestTotal
		b.RequestSuccessful = metrics.RequestSuccessful
		b.RequestErrored = metrics.RequestErrored
		b.RequestIncomplete = metrics.RequestIncomplete
		b.ErrorRate = floatValue(metrics.ErrorRate)
		return nil
	})
	return err
}

func (b *SLLMBenchmark) UpdateDatasetPreflight(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	summary api.LLMBenchmarkDatasetPreflight,
	resultPath, logPath string,
) error {
	_, err := db.Update(b, func() error {
		b.DatasetPreflight = &summary
		b.PreflightResultJson = resultPath
		b.PreflightLogPath = logPath
		return nil
	})
	return err
}

func (b *SLLMBenchmark) UpdateDatasetEvaluation(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	summary api.LLMBenchmarkDatasetEvaluation,
	resultJSON, resultCSV, logPath string,
) error {
	_, err := db.Update(b, func() error {
		b.DatasetEvaluation = &summary
		b.EvaluationResultJson = resultJSON
		b.EvaluationResultCsv = resultCSV
		b.EvaluationLogPath = logPath
		return nil
	})
	return err
}

func floatValue(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func (b *SLLMBenchmark) ArtifactPath(kind string) (string, error) {
	switch kind {
	case "preflight":
		return b.PreflightResultJson, nil
	case "preflight-log":
		return b.PreflightLogPath, nil
	case "log":
		return b.LogPath, nil
	case "json":
		return b.ResultJson, nil
	case "csv":
		return b.ResultCsv, nil
	case "evaluation":
		return b.EvaluationResultJson, nil
	case "evaluation-csv":
		return b.EvaluationResultCsv, nil
	case "evaluation-log":
		return b.EvaluationLogPath, nil
	default:
		return "", httperrors.NewInputParameterError("unknown artifact type %s", kind)
	}
}

func (b *SLLMBenchmark) ArtifactLocations() map[string]string {
	return map[string]string{
		"preflight":      b.PreflightResultJson,
		"preflight-log":  b.PreflightLogPath,
		"log":            b.LogPath,
		"json":           b.ResultJson,
		"csv":            b.ResultCsv,
		"evaluation":     b.EvaluationResultJson,
		"evaluation-csv": b.EvaluationResultCsv,
		"evaluation-log": b.EvaluationLogPath,
	}
}

func applyLLMBenchmarkArtifactLocations(b *SLLMBenchmark, locations map[string]string) {
	b.PreflightResultJson = locations["preflight"]
	b.PreflightLogPath = locations["preflight-log"]
	b.LogPath = locations["log"]
	b.ResultJson = locations["json"]
	b.ResultCsv = locations["csv"]
	b.EvaluationResultJson = locations["evaluation"]
	b.EvaluationResultCsv = locations["evaluation-csv"]
	b.EvaluationLogPath = locations["evaluation-log"]
}

func (b *SLLMBenchmark) UpdateArtifactLocations(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	locations map[string]string,
	storage, message string,
) error {
	_, err := db.Update(b, func() error {
		applyLLMBenchmarkArtifactLocations(b, locations)
		b.ArtifactStorage = storage
		b.ArtifactStorageMessage = message
		return nil
	})
	return err
}

func (b *SLLMBenchmark) CleanupArtifacts(ctx context.Context) error {
	var firstErr error
	if err := bench.DefaultArtifactStore().DeleteBenchmark(ctx, b.ProjectId, b.Id); err != nil {
		firstErr = err
	}
	if b.WorkDir == "" {
		return firstErr
	}
	if !benchmarkWorkDirIsSafe(benchmarkWorkDirRoot(), b.WorkDir) {
		if firstErr != nil {
			return firstErr
		}
		return errors.Errorf("unsafe benchmark workdir %s", b.WorkDir)
	}
	if err := os.RemoveAll(b.WorkDir); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

func (b *SLLMBenchmark) ValidateDeleteCondition(ctx context.Context, info jsonutils.JSONObject) error {
	if utils.IsInStringArray(b.State, []string{api.LLMBenchmarkStatePending, api.LLMBenchmarkStateQueued, api.LLMBenchmarkStateValidating, api.LLMBenchmarkStateRunning}) {
		return httperrors.NewInvalidStatusError("benchmark is %s, stop it first", b.State)
	}
	return nil
}

func (b *SLLMBenchmark) CustomizeDelete(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) error {
	return b.StartDeleteTask(ctx, userCred, "")
}

func (b *SLLMBenchmark) StartDeleteTask(ctx context.Context, userCred mcclient.TokenCredential, parentTaskId string) error {
	task, err := taskman.TaskManager.NewTask(ctx, "LLMBenchmarkDeleteTask", b, userCred, nil, parentTaskId, "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask LLMBenchmarkDeleteTask")
	}
	return task.ScheduleRun(nil)
}

func (b *SLLMBenchmark) Delete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return nil
}

func (b *SLLMBenchmark) RealDelete(ctx context.Context, userCred mcclient.TokenCredential) error {
	return b.SVirtualResourceBase.Delete(ctx, userCred)
}

func benchmarkRetestCreateInput(b *SLLMBenchmark) (*api.LLMBenchmarkCreateInput, error) {
	createInput := benchmarkCreateInputFromModel(b)
	createInput.BenchmarkImage = b.LLMImageId
	createInput.BenchmarkPackage = b.BenchmarkPackageId
	if b.IsExternal() {
		createInput.LLMId = ""
		createInput.LLMDeploymentId = ""
		plain, err := openBenchmarkAPIKey(b.Id, createInput.ApiKey)
		if err != nil {
			return nil, err
		}
		createInput.ApiKey = plain
		return createInput, nil
	}
	// TargetUrl on an internal benchmark is the resolved access URL, not a create input.
	createInput.TargetUrl = ""
	createInput.ApiKey = ""
	createInput.Tokenizer = ""
	createInput.NetworkId = ""
	if createInput.LLMDeploymentId != "" {
		createInput.LLMId = ""
	}
	return createInput, nil
}

func (b *SLLMBenchmark) PerformRetest(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.LLMBenchmarkRetestInput) (jsonutils.JSONObject, error) {
	if err := validateBenchmarkMutableState(b.State); err != nil {
		return nil, err
	}

	createInput, err := benchmarkRetestCreateInput(b)
	if err != nil {
		return nil, err
	}
	prepared, err := prepareLLMBenchmarkCreateInput(ctx, userCred, b.GetOwnerId(), createInput)
	if err != nil {
		return nil, err
	}

	reuse := input.ReuseRunner
	runnerServerId := b.RunnerServerId
	if reuse && runnerServerId == "" {
		return nil, httperrors.NewInvalidStatusError("runner container is not running")
	}
	if err := b.CleanupArtifacts(ctx); err != nil {
		log.Warningf("cleanup benchmark %s artifacts before retest: %s", b.Id, err)
	}

	_, err = db.Update(b, func() error {
		b.LLMId = prepared.LLMId
		b.LLMDeploymentId = prepared.LLMDeploymentId
		b.LLMSkuId = prepared.LLMSkuId
		b.LLMImageId = prepared.LLMImageId
		b.BenchmarkPackageId = prepared.BenchmarkPackageId
		b.Backend = prepared.Backend
		b.TargetUrl = prepared.TargetUrl
		b.Model = prepared.Model
		b.Tokenizer = prepared.Tokenizer
		b.NetworkId = prepared.NetworkId
		sealed, err := sealBenchmarkAPIKey(b.Id, prepared.ApiKey)
		if err != nil {
			return err
		}
		b.ApiKey = sealed
		b.WorkDir = prepared.WorkDir
		b.TargetSnapshot = prepared.TargetSnapshot
		b.GuideLLMSpec = prepared.GuideLLMSpec
		resetLLMBenchmarkResultFields(b)
		b.RunnerServerId = runnerServerId
		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "reset benchmark")
	}
	if err := b.StartRunTask(ctx, userCred, "", !reuse); err != nil {
		_ = b.SetState(ctx, userCred, api.LLMBenchmarkStateError)
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, b, logclient.ACT_BENCHMARK_RETEST, jsonutils.Marshal(map[string]bool{
		"reuse_runner": reuse,
	}), userCred, true)
	return nil, nil
}

func requestLLMBenchmarkStop(b *SLLMBenchmark) {
	b.StopRequested = true
}

func (b *SLLMBenchmark) PerformStop(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	obj, err := GetLLMBenchmarkManager().FetchById(b.Id)
	if err != nil {
		return nil, err
	}
	current := obj.(*SLLMBenchmark)
	if !utils.IsInStringArray(current.State, []string{api.LLMBenchmarkStatePending, api.LLMBenchmarkStateQueued, api.LLMBenchmarkStateValidating, api.LLMBenchmarkStateRunning}) {
		return nil, httperrors.NewInvalidStatusError("benchmark is %s", current.State)
	}
	_, err = db.Update(current, func() error {
		requestLLMBenchmarkStop(current)
		return nil
	})
	if err != nil {
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, current, logclient.ACT_BENCHMARK_STOP, nil, userCred, true)
	stopLLMBenchmarkAsync(current.Id, userCred)
	return nil, nil
}

func stopLLMBenchmarkAsync(benchmarkId string, userCred mcclient.TokenCredential) {
	go func() {
		ctx := context.Background()
		obj, err := GetLLMBenchmarkManager().FetchById(benchmarkId)
		if err != nil {
			log.Warningf("fetch benchmark %s for stop: %s", benchmarkId, err)
			return
		}
		benchmark := obj.(*SLLMBenchmark)
		if err := benchmark.DeleteRunnerServer(ctx, userCred); err != nil {
			log.Warningf("delete benchmark %s runner: %s", benchmarkId, err)
		}
	}()
}

const benchmarkRunnerDeleteTimeoutSeconds = 180

// waitBenchmarkRunnerDeleted blocks until the runner VM is really gone. The
// evaluator reuses the same runner machinery, so it shares this wait: a retry
// that starts while the old container still exists would attach to the wrong
// pod.
func waitBenchmarkRunnerDeleted(ctx context.Context, id string) error {
	return llmutils.WaitDelete[computeapi.ServerDetails](ctx, &compute.Servers, id, benchmarkRunnerDeleteTimeoutSeconds)
}

func (b *SLLMBenchmark) runnerServerName() string {
	return "llm-bench-" + b.Id
}

func (b *SLLMBenchmark) DeleteRunnerServer(ctx context.Context, userCred mcclient.TokenCredential) error {
	ids := make([]string, 0, 2)
	if b.RunnerServerId != "" {
		ids = append(ids, b.RunnerServerId)
	}
	namedId, err := lookupBenchmarkRunnerId(ctx, userCred, b.runnerServerName())
	if err != nil {
		return err
	}
	if namedId != "" && namedId != b.RunnerServerId {
		ids = append(ids, namedId)
	}
	for _, id := range ids {
		if err := requestBenchmarkRunnerDelete(ctx, userCred, id); err != nil {
			return err
		}
		if err := waitBenchmarkRunnerDeleted(ctx, id); err != nil {
			return errors.Wrap(err, "wait runner server deleted")
		}
	}
	if b.RunnerServerId == "" {
		return nil
	}
	_, err = db.Update(b, func() error {
		b.RunnerServerId = ""
		return nil
	})
	return err
}

func lookupBenchmarkRunnerId(ctx context.Context, userCred mcclient.TokenCredential, name string) (string, error) {
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	resp, err := compute.Servers.GetByName(s, name, jsonutils.Marshal(map[string]string{
		"scope":          "max",
		"pending_delete": "all",
	}))
	if err != nil {
		if isBenchmarkRunnerNotFound(err) {
			return "", nil
		}
		return "", errors.Wrap(err, "get runner server by name")
	}
	id, err := resp.GetString("id")
	if err != nil {
		return "", errors.Wrap(err, "runner server id")
	}
	return id, nil
}

func requestBenchmarkRunnerDelete(ctx context.Context, userCred mcclient.TokenCredential, id string) error {
	s := auth.GetSession(ctx, userCred, options.Options.Region)
	_, _ = compute.Servers.Update(s, id, jsonutils.Marshal(map[string]interface{}{
		"disable_delete": false,
	}))
	_, err := compute.Servers.DeleteWithParam(s, id, jsonutils.Marshal(map[string]interface{}{
		"override_pending_delete": true,
	}), nil)
	if err != nil && !isBenchmarkRunnerNotFound(err) {
		return err
	}
	return nil
}

func isBenchmarkRunnerNotFound(err error) bool {
	var clientErr *httputils.JSONClientError
	return stderrors.As(err, &clientErr) && clientErr.Code == 404
}

func (b *SLLMBenchmark) ResolveTokenizerMount() (*LLMBenchmarkTokenizerMount, error) {
	obj, err := GetLLMManager().FetchById(b.LLMId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch benchmark LLM")
	}
	llm := obj.(*SLLM)
	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil {
		return nil, errors.Wrap(err, "fetch benchmark LLM sku")
	}
	return resolveBenchmarkTokenizerMount(llm, sku, b.Model)
}

func (b *SLLMBenchmark) RunnerPodInput(image *SLLMImage, server *computeapi.ServerDetails, tokenizer *LLMBenchmarkTokenizerMount) (*computeapi.ServerCreateInput, error) {
	if server == nil || len(server.Nics) == 0 || server.Nics[0].NetworkId == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "target server network is empty")
	}
	return b.runnerPodInput(image, server.Nics[0].NetworkId, server.HostId, tokenizer)
}

func (b *SLLMBenchmark) ExternalRunnerPodInput(image *SLLMImage) (*computeapi.ServerCreateInput, error) {
	return b.runnerPodInput(image, b.NetworkId, "", nil)
}

func (b *SLLMBenchmark) runnerPodInput(image *SLLMImage, networkId, hostId string, tokenizer *LLMBenchmarkTokenizerMount) (*computeapi.ServerCreateInput, error) {
	cpu := options.Options.LLMBenchmarkRunnerCPU
	if cpu <= 0 {
		cpu = 1
	}
	mem := options.Options.LLMBenchmarkRunnerMemoryMB
	if mem <= 0 {
		mem = 2048
	}
	input := bench.RunnerPodInput{
		Name:      "llm-bench-" + b.Id,
		NetworkId: networkId,
		HostId:    hostId,
		CPU:       cpu,
		MemoryMB:  mem,
	}
	if image != nil {
		if image.ContainerImageId != "" {
			input.ContainerImageId = image.ContainerImageId
		} else {
			input.Image = image.ToContainerImage()
		}
	}
	if b.BenchmarkPackageId != "" {
		obj, err := GetLLMBenchmarkPackageManager().FetchById(b.BenchmarkPackageId)
		if err != nil {
			return nil, errors.Wrap(err, "fetch benchmark package")
		}
		pkg := obj.(*SLLMBenchmarkPackage)
		input.PackageImageId = pkg.ImageId
		input.PackageMountBase = api.LLMBenchmarkPackageMountBase
		input.PackageSizeMB = int(pkg.ActualSizeMb) + 512
	}
	if tokenizer != nil && (tokenizer.HostPaths == nil || tokenizer.HostPaths.IsZero()) {
		input.ModelImageId = tokenizer.ImageId
		input.ModelSizeMB = tokenizer.SizeMB
		input.ModelMountBase = tokenizer.MountBase
		input.ModelMountSubdirectory = tokenizer.MountSubdirectory
	}
	ret := bench.BuildRunnerPodInput(input)
	if tokenizer != nil && tokenizer.HostPaths != nil && !tokenizer.HostPaths.IsZero() {
		// local_path tokenizer: mount the same host paths as the LLM
		// container (the runner pod is scheduled onto the LLM's host) instead
		// of an image overlay disk.
		ret.Pod.Containers[0].VolumeMounts = append(ret.Pod.Containers[0].VolumeMounts,
			GetHostPathVolumeMounts(tokenizer.HostPaths, 0)...)
	}
	return ret, nil
}
