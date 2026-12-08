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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeEvalTargetURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"http://10.0.0.5:8000", "http://10.0.0.5:8000/v1"},
		{"http://10.0.0.5:8000/", "http://10.0.0.5:8000/v1"},
		{"http://10.0.0.5:8000/v1", "http://10.0.0.5:8000/v1"},
		{"http://10.0.0.5:8000/v1/", "http://10.0.0.5:8000/v1"},
		{"http://10.0.0.5:8000/v1/chat/completions", "http://10.0.0.5:8000/v1"},
		{"https://gw.example.com/tenant/aiproxy/v1", "https://gw.example.com/tenant/aiproxy/v1"},
		{"http://h:8000/V1", "http://h:8000/v1"},
		{"http://h:8000/apiv1", "http://h:8000/apiv1/v1"},
	}
	for _, item := range cases {
		got, err := NormalizeEvalTargetURL(item.in)
		if err != nil {
			t.Fatalf("%s: %v", item.in, err)
		}
		if got != item.want {
			t.Fatalf("%s -> %s, want %s", item.in, got, item.want)
		}
	}
	for _, bad := range []string{"", "not a url", "ftp://h/v1", "h:8000"} {
		if _, err := NormalizeEvalTargetURL(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestEvalScopeRunCommandBasic(t *testing.T) {
	spec := testEvalScopeSpec()
	command, err := EvalScopeRunCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(command) != 3 || command[0] != "sh" || command[1] != "-lc" {
		t.Fatalf("command = %v, want sh -lc", command)
	}
	script := command[2]
	for _, want := range []string{
		"evalscope eval",
		"--model " + shellQuote("qwen2.5-7b-instruct"),
		"--api-url " + shellQuote("http://10.0.0.5:8000/v1"),
		"--eval-type " + shellQuote("openai_api"),
		"--datasets " + shellQuote("mmlu") + " " + shellQuote("gsm8k"),
		"--eval-batch-size 16",
		"--seed 42",
		"--collect-perf",
		"--work-dir " + shellQuote("/workdir/eval/task-1"),
		"> " + shellQuote("/workdir/eval/task-1.log"),
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q:\n%s", want, script)
		}
	}
}

// TestEvalScopeRunCommandKeepsApiKeyOutOfScriptText is the reason the key is
// passed through a file. The script text is what the compute exec API records
// and what ends up in task logs; a key interpolated there leaks through every
// log aggregation between here and the dashboard.
func TestEvalScopeRunCommandKeepsApiKeyOutOfScriptText(t *testing.T) {
	spec := testEvalScopeSpec()
	spec.ApiKey = "sk-super-secret"
	spec.ApiKeyFile = "/workdir/.eval-api-key"
	command, err := EvalScopeRunCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	script := command[2]
	if strings.Contains(script, "sk-super-secret") {
		t.Fatalf("script leaks the api key:\n%s", script)
	}
	if !strings.Contains(script, `--api-key "$(cat '/workdir/.eval-api-key')"`) {
		t.Fatalf("script does not read the key from the file:\n%s", script)
	}
	// A missing or empty key file must abort the run: EvalScope otherwise
	// authenticates with its EMPTY sentinel and reports a legitimate-looking
	// zero for every sample.
	if !strings.Contains(script, "test -s "+shellQuote("/workdir/.eval-api-key")) {
		t.Fatalf("script does not guard the key file:\n%s", script)
	}
}

func TestEvalScopeRunCommandRejectsSentinelKey(t *testing.T) {
	spec := testEvalScopeSpec()
	spec.ApiKeyFile = ""
	spec.ApiKey = "EMPTY"
	if _, err := EvalScopeRunCommand(spec); err == nil {
		t.Fatal("the evaluator's EMPTY sentinel must not be accepted as a key")
	}
}

func TestEvalScopeRunCommandValidation(t *testing.T) {
	base := testEvalScopeSpec()
	cases := []struct {
		name   string
		mutate func(*EvalScopeSpec)
	}{
		{"no model", func(s *EvalScopeSpec) { s.Model = " " }},
		{"no datasets", func(s *EvalScopeSpec) { s.Datasets = nil }},
		{"empty dataset", func(s *EvalScopeSpec) { s.Datasets = []string{"mmlu", " "} }},
		{"control char in dataset", func(s *EvalScopeSpec) { s.Datasets = []string{"mmlu\n--debug"} }},
		{"no work dir", func(s *EvalScopeSpec) { s.WorkDir = "" }},
		{"no api key", func(s *EvalScopeSpec) { s.ApiKeyFile = ""; s.ApiKey = "" }},
		{"bad api url", func(s *EvalScopeSpec) { s.APIURL = "10.0.0.5:8000" }},
		{"judge without models", func(s *EvalScopeSpec) { s.Judge = &EvalScopeJudgeSpec{} }},
		{"judge without key", func(s *EvalScopeSpec) {
			s.Judge = &EvalScopeJudgeSpec{Models: []EvalScopeJudgeModel{{ModelID: "judge", APIURL: "http://j:8000/v1"}}}
		}},
		{"secret placeholder injection", func(s *EvalScopeSpec) {
			s.DatasetArgs = map[string]map[string]interface{}{
				"mmlu": {"local_path": evalScopeSecretTokenPrefix + "/etc/shadow" + evalScopeSecretTokenSuffix},
			}
		}},
		{"secret placeholder in generation config", func(s *EvalScopeSpec) {
			s.GenerationConfig = map[string]interface{}{
				"stop": evalScopeSecretTokenPrefix + "/etc/shadow" + evalScopeSecretTokenSuffix,
			}
		}},
		{"secret placeholder in model args", func(s *EvalScopeSpec) {
			s.ModelArgs = map[string]interface{}{
				"path": evalScopeSecretTokenPrefix + "/etc/shadow" + evalScopeSecretTokenSuffix,
			}
		}},
	}
	for _, item := range cases {
		spec := base
		item.mutate(&spec)
		if _, err := EvalScopeRunCommand(spec); err == nil {
			t.Fatalf("%s accepted", item.name)
		}
	}
}

// TestEvalScopeRunCommandQuotingIsShellSafe runs the generated script against a
// stand-in evalscope binary, so the quoting is checked by an actual POSIX shell
// rather than by reading it.
func TestEvalScopeRunCommandQuotingIsShellSafe(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "argv")
	shimDir := writeEvalScopeShim(t, argsFile)

	spec := testEvalScopeSpec()
	spec.WorkDir = filepath.Join(t.TempDir(), "outputs", "task-1")
	spec.ApiKeyFile = filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(spec.ApiKeyFile, []byte("sk-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A dataset name that would be a command injection if quoting were wrong.
	// No spaces: the validator rejects those outright, so this exercises the
	// quoting path only. $IFS expands to a space if the shell ever sees it
	// unquoted, which is exactly the breakout being tested.
	spec.Datasets = []string{"mmlu", "evil';touch$IFS/tmp/pwned;#"}
	spec.DatasetArgs = map[string]map[string]interface{}{
		"mmlu": {"local_path": "/data/mmlu.jsonl", "few_shot_num": 0},
	}
	command, err := EvalScopeRunCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	output := runEvalScopeScript(t, command, shimDir)
	if strings.Contains(output, "pwned") {
		t.Fatalf("script executed injected command: %s", output)
	}

	argv := readEvalScopeArgs(t, argsFile)
	assertArg(t, argv, "--model", "qwen2.5-7b-instruct")
	assertArg(t, argv, "--api-url", "http://10.0.0.5:8000/v1")
	assertArg(t, argv, "--api-key", "sk-from-file")
	assertArg(t, argv, "--datasets", "mmlu")
	assertArgAfter(t, argv, "mmlu", "evil';touch$IFS/tmp/pwned;#")
	assertArg(t, argv, "--dataset-args", `{"mmlu":{"few_shot_num":0,"local_path":"/data/mmlu.jsonl"}}`)
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Fatal("injected command created /tmp/pwned")
	}
}

// TestEvalScopeRunCommandJudgeSecretStaysOutOfScript checks the judge path,
// where the secret sits inside a JSON document rather than in its own flag.
func TestEvalScopeRunCommandJudgeSecretStaysOutOfScript(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "argv")
	shimDir := writeEvalScopeShim(t, argsFile)

	judgeKeyFile := filepath.Join(t.TempDir(), "judge-key")
	if err := os.WriteFile(judgeKeyFile, []byte("sk-judge"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := testEvalScopeSpec()
	spec.WorkDir = filepath.Join(t.TempDir(), "outputs", "task-2")
	spec.ApiKeyFile = filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(spec.ApiKeyFile, []byte("sk-target"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec.Judge = &EvalScopeJudgeSpec{
		Strategy:    "llm",
		Aggregation: "mean",
		Models: []EvalScopeJudgeModel{{
			ModelID:          "deepseek-r1",
			APIURL:           "http://judge:8000/v1",
			ApiKeyFile:       judgeKeyFile,
			GenerationConfig: map[string]interface{}{"temperature": 0},
		}},
	}
	command, err := EvalScopeRunCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(command[2], "sk-judge") {
		t.Fatalf("script leaks the judge key:\n%s", command[2])
	}
	runEvalScopeScript(t, command, shimDir)

	argv := readEvalScopeArgs(t, argsFile)
	raw := argValue(t, argv, "--judge")
	var judge map[string]interface{}
	if err := json.Unmarshal([]byte(raw), &judge); err != nil {
		t.Fatalf("--judge is not valid JSON after substitution: %v\n%s", err, raw)
	}
	models, _ := judge["models"].([]interface{})
	if len(models) != 1 {
		t.Fatalf("judge models = %v, want one", judge["models"])
	}
	model := models[0].(map[string]interface{})
	if model["api_key"] != "sk-judge" {
		t.Fatalf("judge api_key = %v, want the substituted secret", model["api_key"])
	}
	if model["api_url"] != "http://judge:8000/v1" || model["eval_type"] != "openai_api" {
		t.Fatalf("judge transport = %v", model)
	}
	if judge["strategy"] != "llm" || judge["aggregation"] != "mean" {
		t.Fatalf("judge contract = %v", judge)
	}
}

func TestEvalScopeRunCommandMissingKeyFileAborts(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "argv")
	shimDir := writeEvalScopeShim(t, argsFile)
	spec := testEvalScopeSpec()
	spec.WorkDir = filepath.Join(t.TempDir(), "outputs", "task-3")
	spec.ApiKeyFile = filepath.Join(t.TempDir(), "absent-key")
	command, err := EvalScopeRunCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(spec.WorkDir); err == nil {
		// mkdir runs before the guard; what matters is that evalscope never
		// starts, asserted below via the empty argv file.
		_ = err
	}
	out, err := runEvalScopeScriptAllowFailure(t, command, shimDir)
	if err == nil {
		t.Fatalf("script succeeded without a key file: %s", out)
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Fatal("evalscope was executed without a key file")
	}
}

func TestEvalScopePreflightCommand(t *testing.T) {
	spec := testEvalScopeSpec()
	spec.Datasets = []string{"mmlu", "general_mcq", "ceval"}
	spec.DatasetArgs = map[string]map[string]interface{}{
		"general_mcq": {"local_path": "/opt/evalscope/datasets/general_mcq.jsonl"},
		"ceval":       {"few_shot_num": 0},
	}
	spec.Judge = &EvalScopeJudgeSpec{Models: []EvalScopeJudgeModel{{ModelID: "j", ApiKey: "k"}}}
	spec.Repeats = 3
	preflight, err := EvalScopePreflightSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	if preflight.WorkDir != "/workdir/eval/task-1-preflight" {
		t.Fatalf("preflight work dir = %q", preflight.WorkDir)
	}
	if preflight.Limit != 1 || preflight.Repeats != 0 || preflight.Judge != nil {
		t.Fatalf("preflight spec not narrowed: %+v", preflight)
	}
	if len(preflight.Datasets) != 1 || preflight.Datasets[0] != "general_mcq" {
		t.Fatalf("preflight must prefer a local_path dataset, got %v", preflight.Datasets)
	}
	if _, ok := preflight.DatasetArgs["ceval"]; ok {
		t.Fatalf("preflight must drop unused dataset_args: %+v", preflight.DatasetArgs)
	}
	if path, _ := preflight.DatasetArgs["general_mcq"]["local_path"].(string); path == "" {
		t.Fatalf("preflight must keep the probe dataset_args: %+v", preflight.DatasetArgs)
	}
	command, err := EvalScopePreflightCommand(spec)
	if err != nil {
		t.Fatal(err)
	}
	script := command[2]
	if !strings.Contains(script, "--limit 1") {
		t.Fatalf("preflight must sample one item per subset:\n%s", script)
	}
	if !strings.Contains(script, "'general_mcq'") || strings.Contains(script, "'ceval'") {
		t.Fatalf("preflight command must run only the probe dataset:\n%s", script)
	}
	if strings.Contains(script, "--repeats") {
		t.Fatalf("preflight must not repeat samples:\n%s", script)
	}
	if strings.Contains(script, "--judge") {
		t.Fatalf("preflight must not spend judge calls:\n%s", script)
	}
	if !strings.Contains(script, shellQuote("/workdir/eval/task-1-preflight")) {
		t.Fatalf("preflight must write to its own work dir:\n%s", script)
	}

	noLocal := testEvalScopeSpec()
	noLocal.Datasets = []string{"mmlu", "gsm8k"}
	narrowed, err := EvalScopePreflightSpec(noLocal)
	if err != nil {
		t.Fatal(err)
	}
	if len(narrowed.Datasets) != 1 || narrowed.Datasets[0] != "mmlu" {
		t.Fatalf("without local_path, preflight should use the first dataset, got %v", narrowed.Datasets)
	}
}

func TestEvalScopeShouldPreflight(t *testing.T) {
	spec := testEvalScopeSpec()
	if !EvalScopeShouldPreflight(spec, false, false) {
		t.Fatal("a normal full run should preflight")
	}
	if EvalScopeShouldPreflight(spec, true, false) {
		t.Fatal("skip_preflight must disable the probe")
	}
	if EvalScopeShouldPreflight(spec, false, true) {
		t.Fatal("regrade_only must not re-probe the target")
	}
	spec.Limit = 1
	if EvalScopeShouldPreflight(spec, false, false) {
		t.Fatal("limit=1 is already the probe")
	}
}

func TestEvalScopeBackgroundCommandClearsPreviousAttempt(t *testing.T) {
	workDir := "/workdir/eval/task-1"
	command := []string{"sh", "-lc", "evalscope eval --model x"}
	got, err := EvalScopeBackgroundCommand(command, workDir)
	if err != nil {
		t.Fatal(err)
	}
	launcher := got[2]
	for _, want := range []string{
		shellQuote(EvalScopeDonePath(workDir) + ".exit"),
		shellQuote(EvalScopeDonePath(workDir) + ".pid"),
		shellQuote(EvalScopeLogPath(workDir)),
		"setsid sh -c",
		"test -s " + shellQuote(EvalScopeDonePath(workDir)+".pid"),
	} {
		if !strings.Contains(launcher, want) {
			t.Fatalf("launcher missing %q:\n%s", want, launcher)
		}
	}
	if !strings.Contains(launcher, "rm -f") {
		t.Fatal("launcher must clear stale markers")
	}
}

// EvalScope leaves no completion file behind, so the launcher has to write one:
// without it a finished run and a run that never started look identical from
// the outside, and the task waits for its whole deadline on both.
func TestEvalScopeBackgroundCommandMarksCompletion(t *testing.T) {
	workDir := "/workdir/eval/task-1"
	command := []string{"sh", "-lc", "evalscope eval --model x"}
	got, err := EvalScopeBackgroundCommand(command, workDir)
	if err != nil {
		t.Fatal(err)
	}
	// Undo the quote nesting of the inner `sh -c` so the recorded statements
	// can be compared as written.
	plain := strings.ReplaceAll(got[2], `'"'"'`, "'")
	donePath := EvalScopeDonePath(workDir)
	want := `{ evalscope eval --model x; }; __rc=$?; echo "$__rc" > '` + donePath +
		`.exit'; echo "$__rc" > '` + donePath + `'; exit "$__rc"`
	if !strings.Contains(plain, want) {
		// The exit code is recorded first: a reader that sees the marker can
		// always find a code behind it.
		t.Fatalf("launcher must finish the run in one order:\n%s\nwant: %s", plain, want)
	}

	// GuideLLM names its marker with the result file it writes itself; having
	// the launcher create that file would fabricate a result.
	guide, err := GuideLLMBackgroundCommand(
		[]string{"sh", "-lc", "guidellm run"}, "/workdir/benchmarks.json", "/workdir/benchmarks.csv")
	if err != nil {
		t.Fatal(err)
	}
	guideScript := strings.ReplaceAll(guide[2], `'"'"'`, "'")
	if strings.Contains(guideScript, `> '/workdir/benchmarks.json'`) {
		t.Fatalf("guidellm launcher must not create its result file:\n%s", guideScript)
	}
	if !strings.Contains(guideScript, `> '/workdir/benchmarks.json.exit'`) {
		t.Fatalf("guidellm launcher still has to record its exit code:\n%s", guideScript)
	}
}

func TestEvalScopeWaitSeconds(t *testing.T) {
	if got := EvalScopeWaitSeconds(0, 0); got <= 0 {
		t.Fatalf("wait = %d, want positive", got)
	}
	small := EvalScopeWaitSeconds(100, 8)
	large := EvalScopeWaitSeconds(10000, 8)
	if large <= small {
		t.Fatalf("wait must grow with the sample count: %d <= %d", large, small)
	}
	wide := EvalScopeWaitSeconds(10000, 64)
	if wide >= large {
		t.Fatalf("wait must shrink with concurrency: %d >= %d", wide, large)
	}
	if got := EvalScopeWaitSeconds(1<<30, 1); got != evalScopeMaxWaitSeconds {
		t.Fatalf("wait = %d, want the cap %d", got, evalScopeMaxWaitSeconds)
	}
	if got := EvalScopeRequestEstimate(2, 100, 3); got != 600 {
		t.Fatalf("request estimate = %d, want 600", got)
	}
	if got := EvalScopeRequestEstimate(0, 0, 0); got != 1 {
		t.Fatalf("request estimate = %d, want 1", got)
	}
}

func testEvalScopeSpec() EvalScopeSpec {
	return EvalScopeSpec{
		Model:         "qwen2.5-7b-instruct",
		APIURL:        "http://10.0.0.5:8000",
		ApiKeyFile:    "/workdir/.eval-api-key",
		Datasets:      []string{"mmlu", "gsm8k"},
		Seed:          42,
		EvalBatchSize: 16,
		WorkDir:       "/workdir/eval/task-1",
		CollectPerf:   true,
	}
}

// writeEvalScopeShim installs a stand-in evalscope that records its argv. The
// real quoting guarantees can only be checked by a shell, not by string
// comparison.
func writeEvalScopeShim(t *testing.T, argsFile string) string {
	t.Helper()
	dir := t.TempDir()
	shim := filepath.Join(dir, "evalscope")
	body := "" +
		"#!/bin/sh\n" +
		": > \"$EVALSCOPE_ARGS_FILE\"\n" +
		"for arg in \"$@\"; do printf '%s\\n' \"$arg\" >> \"$EVALSCOPE_ARGS_FILE\"; done\n" +
		"echo shim-ok\n"
	if err := os.WriteFile(shim, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EVALSCOPE_ARGS_FILE", argsFile)
	return dir
}

func runEvalScopeScript(t *testing.T, command []string, shimDir string) string {
	t.Helper()
	out, err := runEvalScopeScriptAllowFailure(t, command, shimDir)
	if err != nil {
		t.Fatalf("script failed: %v\n%s\n%s", err, strings.Join(command, " "), out)
	}
	return out
}

func runEvalScopeScriptAllowFailure(t *testing.T, command []string, shimDir string) (string, error) {
	t.Helper()
	if len(command) != 3 {
		t.Fatalf("command = %v", command)
	}
	cmd := exec.Command(command[0], command[1], command[2])
	cmd.Env = append(os.Environ(),
		"PATH="+shimDir+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readEvalScopeArgs(t *testing.T, argsFile string) []string {
	t.Helper()
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("evalscope shim was not executed: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		t.Fatal("evalscope shim received no arguments")
	}
	return lines
}

func argValue(t *testing.T, argv []string, flag string) string {
	t.Helper()
	for i, arg := range argv {
		if arg == flag {
			if i+1 >= len(argv) {
				t.Fatalf("%s has no value: %v", flag, argv)
			}
			return argv[i+1]
		}
	}
	t.Fatalf("%s missing from %v", flag, argv)
	return ""
}

func assertArg(t *testing.T, argv []string, flag, want string) {
	t.Helper()
	if got := argValue(t, argv, flag); got != want {
		t.Fatalf("%s = %q, want %q", flag, got, want)
	}
}

// assertArgAfter checks that a positional list really is two separate words:
// "--datasets a b" must not arrive as one argument holding "a b".
func assertArgAfter(t *testing.T, argv []string, before, want string) {
	t.Helper()
	for i, arg := range argv {
		if arg == before {
			if i+1 >= len(argv) || argv[i+1] != want {
				t.Fatalf("argument after %q = %v, want %q", before, argv, want)
			}
			return
		}
	}
	t.Fatalf("%q missing from %v", before, argv)
}
