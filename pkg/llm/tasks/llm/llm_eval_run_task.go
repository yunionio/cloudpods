package llm

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/httperrors"
	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/llm/options"
	llmutils "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	computemod "yunion.io/x/onecloud/pkg/mcclient/modules/compute"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

// Capability evaluation is driven the same way the throughput benchmark is: one
// short exec-sync call starts the work detached inside the runner, then the
// task polls a marker file. It has to be that way -- the region's exec-sync
// handler closes its stream long before an evaluation finishes, and an
// evaluation over a real suite is measured in hours.

type LLMEvalRunTask struct {
	taskman.STask
}

type LLMEvalDeleteTask struct {
	taskman.STask
}

func init() {
	taskman.RegisterTask(LLMEvalRunTask{})
	taskman.RegisterTask(LLMEvalDeleteTask{})
}

const (
	evalStartTimeoutSeconds = 60
	evalPollTimeoutSeconds  = 15
	evalListTimeoutSeconds  = 60

	// evalRunnerWaitSeconds bounds the pod start, which on a busy host includes
	// pulling an image that is a few hundred megabytes.
	evalRunnerWaitSeconds = 900

	// evalRawLogBytes bounds what is copied into the database. The full log
	// stays on disk or in the object store; the column exists so the console
	// can show why a run failed without a file download.
	evalRawLogBytes = 64 << 10

	// evalUnknownDatasetSamples sizes the wait when no limit is set. It is a
	// guess about dataset size, not a claim: the wait is the point at which
	// "still working" becomes "something is wedged".
	evalUnknownDatasetSamples = 2000

	// evalPreflightMaxWaitSeconds bounds the one-sample probe. Auth and
	// dataset failures usually surface in seconds; anything past this is a
	// hung endpoint, not a slow model.
	evalPreflightMaxWaitSeconds = 900

	evalLocalLogFile      = "evalscope.log"
	evalLocalPreflightDir = "preflight"
	evalLocalPreflightLog = "preflight.log"
)

// ---------------------------------------------------------------------------
// run task
// ---------------------------------------------------------------------------

func (task *LLMEvalRunTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	t := obj.(*models.SLLMEvalTask)
	if stoppedEval(t) {
		_, _ = t.FinishRun(ctx, nil)
		task.SetStageComplete(ctx, nil)
		return
	}
	_ = t.SetState(ctx, task.UserCred, api.LLMEvalStateQueued)
	task.SetStage("OnRunComplete", nil)
	taskman.LocalTaskRun(task, func() (jsonutils.JSONObject, error) {
		defer cleanupEvalRunner(ctx, task.UserCred, t)
		err := task.run(ctx, t)
		// Artifacts are collected even when the run failed: a partial report
		// and the log are the only evidence of what happened, and a failed
		// evaluation is exactly the run someone will want to inspect.
		persistErr := task.persistEvalArtifacts(ctx, t)
		if err == nil {
			err = persistErr
		}
		return nil, err
	})
}

func (task *LLMEvalRunTask) OnRunComplete(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	t := obj.(*models.SLLMEvalTask)
	state, err := t.FinishRun(ctx, nil)
	if err != nil {
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_RUN, err, task.UserCred, false)
		task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
		return
	}
	if state != api.LLMEvalStateCompleted {
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_STOP, nil, task.UserCred, true)
	} else {
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_RUN, nil, task.UserCred, true)
	}
	task.SetStageComplete(ctx, nil)
}

func (task *LLMEvalRunTask) OnRunCompleteFailed(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	t := obj.(*models.SLLMEvalTask)
	reason, _ := body.GetString("__reason__")
	if reason == "" {
		reason = body.String()
	}
	state, err := t.FinishRunMessage(ctx, errors.Error(reason), reason)
	if err != nil {
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_RUN, err, task.UserCred, false)
		task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
		return
	}
	if state == api.LLMEvalStateStopped {
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_STOP, nil, task.UserCred, true)
		task.SetStageComplete(ctx, nil)
		return
	}
	logclient.AddActionLogWithStartable(task, t, logclient.ACT_EVALUATION_RUN, reason, task.UserCred, false)
	task.SetStageFailed(ctx, jsonutils.NewString(reason))
}

func (task *LLMEvalRunTask) run(ctx context.Context, t *models.SLLMEvalTask) error {
	if err := os.MkdirAll(t.WorkDir, 0755); err != nil {
		return errors.Wrap(err, "create evaluation workdir")
	}
	if err := writeEvalAuditFile(t.WorkDir, "target_snapshot.json", t.TargetSnapshot); err != nil {
		return err
	}

	spec, err := t.EvalScopeSpec()
	if err != nil {
		return err
	}
	regradeOnly := jsonutils.QueryBoolean(task.GetParams(), "regrade_only", false)
	replaceRunner := jsonutils.QueryBoolean(task.GetParams(), "replace_runner", false)

	s := auth.GetSession(ctx, task.UserCred, options.Options.Region)
	var containerId string
	if !replaceRunner && t.RunnerServerId != "" {
		containerId, err = reuseEvalRunnerContainer(ctx, s, t)
		if err != nil {
			// A runner that is gone is not a failure of the evaluation; the
			// cached predictions it held are unreachable either way, so start a
			// clean one.
			log.Warningf("reuse eval runner %s: %s", t.RunnerServerId, err)
			containerId = ""
		}
	}
	if containerId == "" {
		if err := t.DeleteRunnerServer(ctx, task.UserCred); err != nil {
			return errors.Wrap(err, "release evaluation runner name")
		}
		containerId, err = task.createEvalRunner(ctx, s, t)
		if err != nil {
			return err
		}
		if regradeOnly {
			// Regrading is cheap because the generations are already in that
			// container. Without it, "regrade" would quietly become a full
			// re-inference and the target endpoint would pay for it.
			return httperrors.NewInvalidStatusError(
				"regrade_only needs the runner that produced the cached predictions; run without regrade_only to re-evaluate")
		}
	}
	if stoppedEval(t) {
		return errors.Error("evaluation stopped")
	}

	if regradeOnly {
		runDir, err := evalRemoteRunDir(s, containerId, spec.WorkDir)
		if err != nil {
			return errors.Wrap(err, "locate cached predictions for regrade")
		}
		if runDir == "" {
			return httperrors.NewInvalidStatusError("runner has no previous evaluation to re-grade")
		}
		spec.UseCache = runDir
		spec.RerunReview = true
	}
	// Persisted before the run, so the row records what actually executed --
	// including the cache path a regrade used.
	if err := t.SetEvalSpec(ctx, spec); err != nil {
		return err
	}
	specJSON, err := spec.MarshalJSONString()
	if err != nil {
		return err
	}
	if err := writeEvalAuditFile(t.WorkDir, "spec.json", specJSON); err != nil {
		return err
	}

	if err := copyEvalSecrets(s, containerId, t, spec); err != nil {
		return err
	}
	if err := t.SetRunning(ctx, task.UserCred); err != nil {
		return err
	}
	if bench.EvalScopeShouldPreflight(spec, t.SkipPreflight, regradeOnly) {
		if err := task.runEvalScopePreflight(ctx, s, containerId, t, spec); err != nil {
			return err
		}
		if stoppedEval(t) {
			return errors.Error("evaluation stopped")
		}
	}
	if err := task.startEvalScope(s, containerId, spec); err != nil {
		_ = copyEvalLog(ctx, s, containerId, t, spec)
		return err
	}
	if err := waitEvalScope(ctx, s, containerId, t, spec, 0); err != nil {
		_ = copyEvalLog(ctx, s, containerId, t, spec)
		return err
	}
	if stoppedEval(t) {
		return errors.Error("evaluation stopped")
	}
	if err := copyEvalRunArtifacts(ctx, s, containerId, t, spec); err != nil {
		return err
	}
	report, err := parseEvalRun(t.WorkDir)
	if err != nil {
		return err
	}
	if report == nil || report.DatasetNum == 0 {
		return errors.Errorf("evaluation produced no dataset report under %s", t.WorkDir)
	}
	return t.UpdateReport(ctx, task.UserCred, report)
}

func (task *LLMEvalRunTask) createEvalRunner(
	ctx context.Context,
	s *mcclient.ClientSession,
	t *models.SLLMEvalTask,
) (string, error) {
	imageObj, err := models.GetLLMImageManager().FetchById(t.LLMImageId)
	if err != nil {
		return "", errors.Wrap(err, "fetch eval image")
	}
	image := imageObj.(*models.SLLMImage)

	var podInput *computeapi.ServerCreateInput
	if t.IsExternal() {
		podInput, err = t.ExternalRunnerPodInput(image)
	} else {
		llmObj, llmErr := models.GetLLMManager().FetchById(t.LLMId)
		if llmErr != nil {
			return "", errors.Wrap(llmErr, "fetch LLM")
		}
		server, serverErr := llmObj.(*models.SLLM).GetServer(ctx)
		if serverErr != nil {
			return "", errors.Wrap(serverErr, "get target server")
		}
		podInput, err = t.RunnerPodInput(image, server)
	}
	if err != nil {
		return "", err
	}
	resp, err := computemod.Servers.Create(s, jsonutils.Marshal(podInput))
	if err != nil {
		return "", errors.Wrap(err, "create evaluation runner pod")
	}
	runnerServerId, err := resp.GetString("id")
	if err != nil {
		return "", errors.Wrap(err, "evaluation runner server id")
	}
	if err := t.SetRunner(ctx, runnerServerId); err != nil {
		return "", err
	}
	if stoppedEval(t) {
		return "", errors.Error("evaluation stopped")
	}
	server, err := llmutils.WaitServerStatus(ctx, runnerServerId, []string{computeapi.VM_RUNNING}, evalRunnerWaitSeconds)
	if err != nil {
		return "", errors.Wrap(err, "wait evaluation runner")
	}
	return runnerContainerID(server)
}

// copyEvalSecrets writes credentials into the container as 0600 files and never
// into its environment. The command line reads them back through command
// substitution, so a key appears in no argv, no pod spec, no task parameter and
// no stored evaluator spec.
func copyEvalSecrets(
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	spec bench.EvalScopeSpec,
) error {
	type secret struct {
		remote string
		value  string
	}
	secrets := make([]secret, 0, 2)

	if file := strings.TrimSpace(spec.ApiKeyFile); file != "" {
		apiKey, err := t.OpenApiKey()
		if err != nil {
			return errors.Wrap(err, "open target api key")
		}
		secrets = append(secrets, secret{remote: file, value: apiKey})
	}
	if file := strings.TrimSpace(spec.JudgeApiKeyFile()); spec.Judge != nil && file != "" {
		judgeKey, err := t.OpenJudgeApiKey()
		if err != nil {
			return errors.Wrap(err, "open judge api key")
		}
		if judgeKey == "" {
			// An unauthenticated judge grades everything as a failure and the
			// report still looks well-formed. Refuse instead.
			return errors.Errorf("judge is configured but no judge credential is stored for evaluation %s", t.Id)
		}
		secrets = append(secrets, secret{remote: file, value: judgeKey})
	}
	if len(secrets) == 0 {
		return nil
	}

	staging := filepath.Join(t.WorkDir, ".secrets")
	if err := os.MkdirAll(staging, 0700); err != nil {
		return errors.Wrap(err, "create secret staging dir")
	}
	defer os.RemoveAll(staging)

	remote := make([]string, 0, len(secrets))
	for i, entry := range secrets {
		local := filepath.Join(staging, fmt.Sprintf("secret-%d", i))
		if err := os.WriteFile(local, []byte(entry.value), 0600); err != nil {
			return errors.Wrap(err, "write secret staging file")
		}
		// WriteFile's mode is filtered by the umask; chmod makes 0600 a fact
		// rather than an intention.
		if err := os.Chmod(local, 0600); err != nil {
			return errors.Wrap(err, "chmod secret staging file")
		}
		if err := copyFileToContainer(s, containerId, local, entry.remote); err != nil {
			// The plaintext key went over the wire already; do not leave the
			// staged copy lying around on a failure.
			_ = os.Remove(local)
			return errors.Wrapf(err, "copy credential to %s", entry.remote)
		}
		if err := os.Remove(local); err != nil && !os.IsNotExist(err) {
			log.Warningf("remove staged credential %s: %s", local, err)
		}
		remote = append(remote, entry.remote)
	}
	if _, err := execContainerSync(s, containerId, bench.EvalScopeChmodSecretCommand(remote...), evalStartTimeoutSeconds); err != nil {
		return errors.Wrap(err, "harden credential permissions")
	}
	return nil
}

func (task *LLMEvalRunTask) startEvalScope(
	s *mcclient.ClientSession,
	containerId string,
	spec bench.EvalScopeSpec,
) error {
	command, err := bench.EvalScopeRunCommand(spec)
	if err != nil {
		return errors.Wrap(err, "build evalscope command")
	}
	launch, err := bench.EvalScopeBackgroundCommand(command, spec.WorkDir)
	if err != nil {
		return err
	}
	// The launcher aborts when the credential file is missing, so a non-zero
	// exit here means the container was not prepared -- not that the model is
	// slow.
	resp, err := execContainerSync(s, containerId, launch, evalStartTimeoutSeconds)
	if err != nil {
		return errors.Wrap(err, "start evalscope")
	}
	if code, _ := resp.Int("exit_code"); code != 0 {
		stderr, _ := resp.GetString("stderr")
		stdout, _ := resp.GetString("stdout")
		return fmt.Errorf("evalscope failed to start, exit %d: %s %s",
			code, strings.TrimSpace(stderr), strings.TrimSpace(stdout))
	}
	return nil
}

// runEvalScopePreflight spends one sample per subset before the full run.
// Failures here are cheap: a bad API key, an unreadable dataset path, or an
// answer format the extractor cannot parse all surface before the suite burns
// the target's tokens.
func (task *LLMEvalRunTask) runEvalScopePreflight(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	spec bench.EvalScopeSpec,
) error {
	preflight, err := bench.EvalScopePreflightSpec(spec)
	if err != nil {
		return errors.Wrap(err, "build evaluation preflight")
	}
	command, err := bench.EvalScopeRunCommand(preflight)
	if err != nil {
		return errors.Wrap(err, "build evaluation preflight command")
	}
	launch, err := bench.EvalScopeBackgroundCommand(command, preflight.WorkDir)
	if err != nil {
		return err
	}
	resp, err := execContainerSync(s, containerId, launch, evalStartTimeoutSeconds)
	if err != nil {
		return errors.Wrap(err, "start evaluation preflight")
	}
	if code, _ := resp.Int("exit_code"); code != 0 {
		stderr, _ := resp.GetString("stderr")
		stdout, _ := resp.GetString("stdout")
		_ = copyEvalPreflightLog(ctx, s, containerId, t, preflight)
		return fmt.Errorf("evaluation preflight failed to start, exit %d: %s %s",
			code, strings.TrimSpace(stderr), strings.TrimSpace(stdout))
	}
	if err := waitEvalScope(ctx, s, containerId, t, preflight, evalPreflightMaxWaitSeconds); err != nil {
		_ = copyEvalPreflightLog(ctx, s, containerId, t, preflight)
		return errors.Wrap(err, "evaluation preflight")
	}
	if stoppedEval(t) {
		return errors.Error("evaluation stopped")
	}
	if err := inspectEvalPreflight(ctx, s, containerId, t, preflight); err != nil {
		_ = copyEvalPreflightLog(ctx, s, containerId, t, preflight)
		return err
	}
	return nil
}

// inspectEvalPreflight copies the probe's report tree and refuses a full run
// when every judged sample failed extraction. That failure mode produces a
// plausible 0% score on the real suite and is almost always a prompt-template
// mismatch, not a weak model.
func inspectEvalPreflight(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	preflight bench.EvalScopeSpec,
) error {
	localRoot := filepath.Join(t.WorkDir, evalLocalPreflightDir)
	if err := os.RemoveAll(localRoot); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "reset preflight workdir")
	}
	if err := os.MkdirAll(localRoot, 0755); err != nil {
		return errors.Wrap(err, "create preflight workdir")
	}
	runDir, err := evalRemoteRunDir(s, containerId, preflight.WorkDir)
	if err != nil {
		return errors.Wrap(err, "locate preflight report")
	}
	if runDir == "" {
		return errors.Errorf("evaluation preflight produced no report under %s", preflight.WorkDir)
	}
	resp, err := execContainerSync(s, containerId, bench.EvalScopeListFilesCommand(runDir), evalListTimeoutSeconds)
	if err != nil {
		return errors.Wrap(err, "list preflight artifacts")
	}
	if code, _ := resp.Int("exit_code"); code != 0 {
		stderr, _ := resp.GetString("stderr")
		return fmt.Errorf("list preflight artifacts exited %d: %s", code, stderr)
	}
	stdout, _ := resp.GetString("stdout")
	copied := 0
	for _, line := range strings.Split(stdout, "\n") {
		rel := strings.TrimSpace(line)
		if rel == "" {
			continue
		}
		if !strings.HasPrefix(rel, "reports/") && !strings.HasPrefix(rel, "reviews/") {
			continue
		}
		local, err := evalLocalArtifactPath(localRoot, rel)
		if err != nil {
			log.Warningf("skip unexpected preflight artifact path %q: %s", rel, err)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			return errors.Wrapf(err, "create %s", filepath.Dir(local))
		}
		out, err := os.Create(local)
		if err != nil {
			return errors.Wrapf(err, "create %s", local)
		}
		err = computemod.Containers.CopyFrom(s, containerId, runDir+"/"+rel, out)
		closeErr := out.Close()
		if err != nil {
			return errors.Wrapf(err, "copy preflight %s", rel)
		}
		if closeErr != nil {
			return errors.Wrap(closeErr, "close preflight artifact")
		}
		copied++
	}
	if copied == 0 {
		return errors.Errorf("evaluation preflight report directory %s is empty", runDir)
	}
	report, err := bench.ParseEvalScopeRun(localRoot)
	if err != nil {
		return errors.Wrap(err, "parse evaluation preflight report")
	}
	if report.ExtractionBase > 0 && report.ExtractionEmpty == report.ExtractionBase {
		return httperrors.NewInvalidStatusError(
			"evaluation preflight: every sample failed answer extraction (extraction_failure_rate=1.0); " +
				"fix the prompt template or dataset_args before running the full suite")
	}
	if report.SampleTotal > 0 && report.ScoredTotal == 0 && report.StatusFailed == report.SampleTotal {
		return httperrors.NewInvalidStatusError(
			"evaluation preflight: every sample failed grading; check target auth, model name and dataset path")
	}
	return nil
}

func copyEvalPreflightLog(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	preflight bench.EvalScopeSpec,
) error {
	local := filepath.Join(t.WorkDir, evalLocalPreflightLog)
	if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	out, err := os.Create(local)
	if err != nil {
		return err
	}
	err = computemod.Containers.CopyFrom(s, containerId, bench.EvalScopeLogPath(preflight.WorkDir), out)
	closeErr := out.Close()
	if err != nil {
		return errors.Wrap(err, "copy preflight log")
	}
	if closeErr != nil {
		return closeErr
	}
	raw, err := readEvalLogTail(local)
	if err != nil {
		return err
	}
	// Surface the probe log on the row so the console shows why the full run
	// never started, without requiring a separate artifact download.
	if err := t.UpdateLogPath(ctx, local); err != nil {
		return err
	}
	return t.UpdateRawLog(ctx, raw)
}

func waitEvalScope(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	spec bench.EvalScopeSpec,
	maxWaitSeconds int,
) error {
	samples := spec.Limit
	if samples <= 0 {
		samples = evalUnknownDatasetSamples
	}
	estimate := bench.EvalScopeRequestEstimate(len(spec.Datasets), samples, spec.Repeats)
	seconds := bench.EvalScopeWaitSeconds(estimate, spec.EvalBatchSize)
	// A caller-set budget replaces the auto estimate so large suites can wait
	// longer (and smoke runs can fail faster) without changing the estimator.
	if t.MaxDurationSeconds > 0 {
		seconds = t.MaxDurationSeconds
	}
	if maxWaitSeconds > 0 && maxWaitSeconds < seconds {
		seconds = maxWaitSeconds
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	status := evalStatusCommand(spec.WorkDir)
	for {
		if stoppedEval(t) {
			_, _ = execContainerSync(s, containerId, bench.EvalScopeStopCommand(spec.WorkDir), evalPollTimeoutSeconds)
			return errors.Error("evaluation stopped")
		}
		resp, err := execContainerSync(s, containerId, status, evalPollTimeoutSeconds)
		if err == nil {
			code, _ := resp.Int("exit_code")
			stderr, _ := resp.GetString("stderr")
			if code != 0 {
				// The probe itself is a fixed script, so a failing probe is a
				// broken container or a broken probe -- either way repeating it
				// for the remaining deadline tells us nothing new.
				_ = copyEvalLog(ctx, s, containerId, t, spec)
				return fmt.Errorf("probe evaluation state: exit %d: %s", code, strings.TrimSpace(stderr))
			}
			stdout, _ := resp.GetString("stdout")
			switch state, exitCode := classifyEvalStatus(stdout); state {
			case "done":
				// The log comes out either way: it is the only account of a
				// run that died inside its own process.
				_ = copyEvalLog(ctx, s, containerId, t, spec)
				if exitCode != 0 {
					return fmt.Errorf("evalscope exited %d, see %s", exitCode, evalLocalLogFile)
				}
				return nil
			case "missing":
				_ = copyEvalLog(ctx, s, containerId, t, spec)
				return errors.Error("evalscope ended without writing its completion marker")
			case "dead":
				_ = copyEvalLog(ctx, s, containerId, t, spec)
				// The usual cause is the container hitting its memory limit,
				// which is why the runner size is a per-task knob.
				return errors.Error("evalscope process is gone without writing its completion marker")
			}
		}
		if !time.Now().Before(deadline) {
			_, _ = execContainerSync(s, containerId, bench.EvalScopeStopCommand(spec.WorkDir), evalPollTimeoutSeconds)
			return fmt.Errorf("evalscope did not finish within %d seconds", seconds)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
}

// evalStatusCommand reports the state of a detached run in one round trip: the
// marker file says whether it finished, the exit file how, and the pid file
// whether it ever started.
//
// The branches are separated by newlines because reserved words such as `then`
// and `fi` are not interchangeable with `;`: joined with spaces the script does
// not parse, and a probe that never ran must not be mistaken for a run that is
// still going.
func evalStatusCommand(workDir string) []string {
	done := shellPath(bench.EvalScopeDonePath(workDir))
	exit := shellPath(bench.ResultExitPath(bench.EvalScopeDonePath(workDir)))
	pid := shellPath(bench.ResultPidPath(bench.EvalScopeDonePath(workDir)))
	return []string{"sh", "-lc", strings.Join([]string{
		"if [ -s " + done + " ]; then",
		"  if [ -s " + exit + " ]; then",
		"    echo \"exit $(cat " + exit + ")\"",
		"  else",
		"    echo exit 1",
		"  fi",
		"elif [ -s " + pid + " ]; then",
		"  p=$(cat " + pid + " 2>/dev/null || true)",
		"  if [ -z \"$p\" ] || ! kill -0 \"$p\" 2>/dev/null; then",
		// Nothing to wait for and no marker: the launcher was killed, usually
		// by its own memory limit. Say so instead of waiting out the deadline.
		"    echo dead",
		"  elif ( set -- $(cat /proc/$p/stat 2>/dev/null || true); [ \"$3\" = \"Z\" ] ); then",
		// An unreaped zombie still answers `kill -0`, so check the state too.
		"    echo dead",
		"  else",
		"    echo running",
		"  fi",
		"else",
		"  echo pending",
		"fi",
	}, "\n")}
}

// classifyEvalStatus maps the probe to a state. "missing" means the launcher
// died before writing anything -- the image lacks the evaluator, or the work
// dir is not writable -- which is a different diagnosis from a failed run.
// "dead" is the same verdict one step later: the process is gone but never
// reached the point of recording an outcome.
func classifyEvalStatus(stdout string) (string, int) {
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "running" || line == "pending" {
			return "pending", 0
		}
		if line == "dead" {
			return "dead", 0
		}
		if line == "exit" || strings.HasPrefix(line, "exit ") {
			// A bare `exit` is an exit code that never arrived. Waiting for it
			// again would end the run at its deadline with a worse message.
			fields := strings.Fields(line)
			if len(fields) < 2 {
				return "missing", 0
			}
			code := 0
			if _, err := fmt.Sscanf(fields[1], "%d", &code); err != nil {
				return "missing", 0
			}
			return "done", code
		}
	}
	return "pending", 0
}

// copyEvalRunArtifacts pulls the run directory out of the container keeping the
// layout EvalScope wrote. Flattening it would collide files that share names by
// design: predictions/<model>/<dataset>_<subset>.jsonl and
// reviews/<model>/<dataset>_<subset>.jsonl.
func copyEvalRunArtifacts(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	spec bench.EvalScopeSpec,
) error {
	if err := copyEvalLog(ctx, s, containerId, t, spec); err != nil {
		log.Warningf("copy evalscope log of %s: %s", t.Id, err)
	}
	runDir, err := evalRemoteRunDir(s, containerId, spec.WorkDir)
	if err != nil {
		return err
	}
	if runDir == "" {
		return errors.Errorf("no evaluation report found under %s in the runner", spec.WorkDir)
	}
	resp, err := execContainerSync(s, containerId, bench.EvalScopeListFilesCommand(runDir), evalListTimeoutSeconds)
	if err != nil {
		return errors.Wrap(err, "list evaluation artifacts")
	}
	if code, _ := resp.Int("exit_code"); code != 0 {
		stderr, _ := resp.GetString("stderr")
		return fmt.Errorf("list evaluation artifacts exited %d: %s", code, stderr)
	}
	stdout, _ := resp.GetString("stdout")
	paths := make(map[string]string)
	for _, line := range strings.Split(stdout, "\n") {
		rel := strings.TrimSpace(line)
		if rel == "" {
			continue
		}
		local, err := evalLocalArtifactPath(t.WorkDir, rel)
		if err != nil {
			// A path the container invented that would escape the work dir is
			// skipped, not fatal: the rest of the report is still worth keeping.
			log.Warningf("skip unexpected evaluation artifact path %q: %s", rel, err)
			continue
		}
		paths[rel] = local
	}
	if len(paths) == 0 {
		return errors.Errorf("evaluation run directory %s is empty", runDir)
	}
	var firstErr error
	for rel, local := range paths {
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			if firstErr == nil {
				firstErr = errors.Wrapf(err, "create %s", filepath.Dir(local))
			}
			continue
		}
		out, err := os.Create(local)
		if err != nil {
			if firstErr == nil {
				firstErr = errors.Wrapf(err, "create %s", local)
			}
			continue
		}
		err = computemod.Containers.CopyFrom(s, containerId, runDir+"/"+rel, out)
		closeErr := out.Close()
		if err != nil {
			if firstErr == nil {
				firstErr = errors.Wrapf(err, "copy %s", rel)
			}
			continue
		}
		if closeErr != nil && firstErr == nil {
			firstErr = errors.Wrap(closeErr, "close evaluation artifact")
		}
	}
	return firstErr
}

func copyEvalLog(
	ctx context.Context,
	s *mcclient.ClientSession,
	containerId string,
	t *models.SLLMEvalTask,
	spec bench.EvalScopeSpec,
) error {
	local := filepath.Join(t.WorkDir, evalLocalLogFile)
	if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
		return err
	}
	out, err := os.Create(local)
	if err != nil {
		return err
	}
	err = computemod.Containers.CopyFrom(s, containerId, bench.EvalScopeLogPath(spec.WorkDir), out)
	closeErr := out.Close()
	if err != nil {
		return errors.Wrap(err, "copy evalscope log")
	}
	if closeErr != nil {
		return closeErr
	}
	if err := t.UpdateLogPath(ctx, local); err != nil {
		return err
	}
	raw, err := readEvalLogTail(local)
	if err != nil {
		return err
	}
	return t.UpdateRawLog(ctx, raw)
}

// readEvalLogTail keeps the tail of a run log for the row. A run that lasts
// hours can outgrow the column budget by far, so only the last evalRawLogBytes
// are read from disk — never the whole file — and the tail is cut on a line
// boundary so the stored fragment never starts mid-record.
func readEvalLogTail(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	size := info.Size()
	if size <= evalRawLogBytes {
		content, err := io.ReadAll(f)
		if err != nil {
			return "", err
		}
		return string(content), nil
	}
	if _, err := f.Seek(size-evalRawLogBytes, io.SeekStart); err != nil {
		return "", err
	}
	buf := make([]byte, evalRawLogBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	tail := string(buf[:n])
	if idx := strings.Index(tail, "\n"); idx >= 0 && idx+1 < len(tail) {
		tail = tail[idx+1:]
	}
	return tail, nil
}

func parseEvalRun(workDir string) (*api.LLMEvalTaskReport, error) {
	runDir, err := bench.FindEvalScopeRunDir(workDir)
	if err != nil {
		return nil, errors.Wrap(err, "locate evaluation report")
	}
	report, err := bench.ParseEvalScopeRun(runDir)
	if err != nil {
		return nil, errors.Wrap(err, "parse evaluation report")
	}
	return report, nil
}

func (task *LLMEvalRunTask) persistEvalArtifacts(ctx context.Context, t *models.SLLMEvalTask) error {
	keys, err := evalLocalArtifactKeys(t.WorkDir)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		return nil
	}
	store := bench.DefaultEvalArtifactStore()
	stored, storage, storageErr := store.PersistTree(ctx, t.ProjectId, t.Id, keys)
	message := ""
	if storageErr != nil {
		// A failed upload downgrades the row to local storage; it does not
		// discard a report that was produced successfully.
		message = storageErr.Error()
		log.Warningf("upload evaluation artifacts of %s: %s", t.Id, storageErr)
	}
	if err := t.UpdateArtifactLocations(ctx, task.UserCred, stored, storage, message); err != nil {
		if storage == api.LLMBenchmarkArtifactStorageMinio {
			_ = store.DeleteOwner(ctx, t.ProjectId, t.Id)
		}
		return err
	}
	if storage == api.LLMBenchmarkArtifactStorageMinio {
		// The reports and per-sample reviews live in the bucket now. Keeping a
		// second copy on this host would double the disk an evaluation suite
		// needs without adding anything anyone reads.
		if err := store.RemoveLocal(keys); err != nil {
			log.Warningf("remove uploaded evaluation artifacts of %s: %s", t.Id, err)
		}
	}
	return nil
}

// evalLocalArtifactKeys walks the local copy of a run and returns
// relative path -> absolute path. Keeping the relative path is what lets an
// upload and a later download agree on a name without maintaining a manifest.
func evalLocalArtifactKeys(workDir string) (map[string]string, error) {
	keys := make(map[string]string)
	if logPath := filepath.Join(workDir, evalLocalLogFile); fileExists(logPath) {
		keys[evalLocalLogFile] = logPath
	}
	for _, name := range []string{"spec.json", "target_snapshot.json"} {
		if path := filepath.Join(workDir, name); fileExists(path) {
			keys[name] = path
		}
	}
	runDir, err := bench.FindEvalScopeRunDir(workDir)
	if err != nil {
		// Nothing ran, or nothing survived: the log and the spec are still
		// worth keeping, and they are already in `keys`.
		return keys, nil
	}
	root := filepath.Clean(workDir)
	err = filepath.Walk(runDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == ".." || strings.HasPrefix(rel, "../") {
			return nil
		}
		keys[rel] = path
		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "walk evaluation artifacts")
	}
	return keys, nil
}

func evalLocalArtifactPath(workDir, rel string) (string, error) {
	rel = strings.TrimPrefix(strings.TrimSpace(rel), "./")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return "", errors.Errorf("unexpected artifact path")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.Errorf("unexpected artifact path")
		}
	}
	root := filepath.Clean(workDir)
	local := filepath.Join(root, filepath.FromSlash(rel))
	if local == root || !strings.HasPrefix(local, root+string(os.PathSeparator)) {
		return "", errors.Errorf("artifact path escapes workdir")
	}
	return local, nil
}

func writeEvalAuditFile(workDir, name, content string) error {
	if strings.TrimSpace(content) == "" {
		return nil
	}
	path := filepath.Join(workDir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return errors.Wrapf(err, "write %s", name)
	}
	return nil
}

// evalRemoteRunDir returns the newest run directory under a remote work dir.
// One find for directories named reports answers it without probing each
// candidate, so the check cannot race with a run that is still writing.
func evalRemoteRunDir(s *mcclient.ClientSession, containerId, workDir string) (string, error) {
	resp, err := execContainerSync(s, containerId, bench.EvalScopeListReportDirsCommand(workDir), evalListTimeoutSeconds)
	if err != nil {
		return "", errors.Wrap(err, "list evaluation runs")
	}
	if code, _ := resp.Int("exit_code"); code != 0 {
		stderr, _ := resp.GetString("stderr")
		return "", fmt.Errorf("list evaluation runs exited %d: %s", code, stderr)
	}
	stdout, _ := resp.GetString("stdout")
	dirs := make([]string, 0, 4)
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasSuffix(line, "/reports") {
			continue
		}
		if runDir := strings.TrimSuffix(line, "/reports"); runDir != "" {
			dirs = append(dirs, runDir)
		}
	}
	if len(dirs) == 0 {
		return "", nil
	}
	sort.Strings(dirs)
	return dirs[len(dirs)-1], nil
}

func reuseEvalRunnerContainer(ctx context.Context, s *mcclient.ClientSession, t *models.SLLMEvalTask) (string, error) {
	server, err := llmutils.GetServer(ctx, t.RunnerServerId)
	if err != nil {
		return "", err
	}
	if server.Status != computeapi.VM_RUNNING {
		return "", errors.Errorf("evaluation runner is %s", server.Status)
	}
	containerId, err := runnerContainerID(server)
	if err != nil {
		return "", err
	}
	spec, err := t.EvalScopeSpec()
	if err != nil {
		return "", err
	}
	// Anything still running from the previous attempt would double-run the
	// target and double-count its tokens.
	_, _ = execContainerSync(s, containerId, bench.EvalScopeStopCommand(spec.WorkDir), evalPollTimeoutSeconds)
	return containerId, nil
}

func stoppedEval(t *models.SLLMEvalTask) bool {
	obj, err := models.GetLLMEvalTaskManager().FetchById(t.Id)
	if err != nil {
		return t.StopRequested
	}
	current := obj.(*models.SLLMEvalTask)
	return current.StopRequested || current.State == api.LLMEvalStateStopped
}

func cleanupEvalRunner(ctx context.Context, userCred mcclient.TokenCredential, t *models.SLLMEvalTask) {
	if t.KeepRunner || t.RunnerServerId == "" {
		return
	}
	if err := t.DeleteRunnerServer(ctx, userCred); err != nil {
		log.Warningf("cleanup evaluation runner of %s: %s", t.Id, err)
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// ---------------------------------------------------------------------------
// delete task
// ---------------------------------------------------------------------------

func (task *LLMEvalDeleteTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	t := obj.(*models.SLLMEvalTask)
	taskman.LocalTaskRun(task, func() (jsonutils.JSONObject, error) {
		task.deleteEvalTask(ctx, t)
		return nil, nil
	})
}

func (task *LLMEvalDeleteTask) deleteEvalTask(ctx context.Context, t *models.SLLMEvalTask) {
	if err := t.DeleteRunnerServer(ctx, task.UserCred); err != nil {
		// A runner that will not die is a leak to chase, not a reason to keep
		// the row: its reports are still deletable.
		log.Warningf("delete evaluation runner of %s: %s", t.Id, err)
	}
	if err := t.CleanupArtifacts(ctx); err != nil {
		log.Warningf("cleanup evaluation artifacts of %s during delete: %s", t.Id, err)
	}
	if err := t.RealDelete(ctx, task.UserCred); err != nil {
		db.OpsLog.LogEvent(t, db.ACT_DELETE_FAIL, err, task.UserCred)
		logclient.AddActionLogWithStartable(task, t, logclient.ACT_DELETE, err, task.UserCred, false)
		task.SetStageFailed(ctx, jsonutils.NewString(err.Error()))
		return
	}
	logclient.AddActionLogWithStartable(task, t, logclient.ACT_DELETE, nil, task.UserCred, true)
	task.SetStageComplete(ctx, nil)
}
