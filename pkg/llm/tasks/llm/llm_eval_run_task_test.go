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

package llm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	bench "yunion.io/x/onecloud/pkg/llm/benchmark"
)

// The status probe decides whether an evaluation is still running, so its two
// failure modes are the expensive ones: a script that does not parse and a
// state that never changes. Both are checked here by running the generated
// script with a real shell rather than by reading it.

func runEvalStatus(t *testing.T, workDir string) (string, int) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the probe reads /proc")
	}
	command := evalStatusCommand(workDir)
	if len(command) != 3 || command[0] != "sh" {
		t.Fatalf("probe must stay an sh -lc command: %v", command)
	}
	out, err := exec.Command("sh", "-lc", command[2]).Output()
	code := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run probe: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return string(out), code
}

func writeEvalMarkerFiles(t *testing.T, workDir string, marker string, exit string, pid string) {
	t.Helper()
	dir := filepath.Dir(bench.EvalScopeDonePath(workDir))
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// Each case starts from an empty set: a leftover from the previous one
	// would be read as this one's outcome, which is the exact bug the launcher
	// guards against in production.
	for _, name := range []string{
		bench.EvalScopeDonePath(workDir),
		bench.ResultExitPath(bench.EvalScopeDonePath(workDir)),
		bench.ResultPidPath(bench.EvalScopeDonePath(workDir)),
	} {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		bench.EvalScopeDonePath(workDir):                       marker,
		bench.ResultExitPath(bench.EvalScopeDonePath(workDir)): exit,
		bench.ResultPidPath(bench.EvalScopeDonePath(workDir)):  pid,
	} {
		if content == "" {
			continue
		}
		if err := os.WriteFile(name, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEvalStatusCommandProbe(t *testing.T) {
	workDir := filepath.Join(t.TempDir(), "eval", "task-1")

	// Nothing written yet: the launcher has not run, which is not the same as
	// running, and a task must not wait for a process that never existed.
	out, code := runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed on a fresh work dir, exit %d: %s", code, out)
	}
	if state, _ := classifyEvalStatus(out); state != "pending" {
		t.Fatalf("fresh work dir = %q (%s), want pending", state, out)
	}

	writeEvalMarkerFiles(t, workDir, "", "", "2147483646")
	out, code = runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed with a dead pid, exit %d: %s", code, out)
	}
	if state, _ := classifyEvalStatus(out); state != "dead" {
		t.Fatalf("dead launcher = %q (%s), want dead", state, out)
	}

	// This test process stands in for a running launcher: it is alive, it is
	// not a zombie, and it needs no privilege to signal.
	live := strings.TrimSpace(fmt.Sprintf("%d", os.Getpid()))
	writeEvalMarkerFiles(t, workDir, "", "", live)
	out, code = runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed with a live pid, exit %d: %s", code, out)
	}
	if state, _ := classifyEvalStatus(out); state != "pending" {
		t.Fatalf("live launcher = %q (%s), want pending", state, out)
	}

	writeEvalMarkerFiles(t, workDir, "0\n", "0\n", live)
	out, code = runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed on a finished run, exit %d: %s", code, out)
	}
	if state, exitCode := classifyEvalStatus(out); state != "done" || exitCode != 0 {
		t.Fatalf("finished run = %q/%d (%s), want done/0", state, exitCode, out)
	}

	// A marker without an exit code is a launcher that was killed between the
	// two writes. It counts as finished, and as failed: silence is not success.
	writeEvalMarkerFiles(t, workDir, "0\n", "", live)
	out, code = runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed on a marker without an exit code, exit %d: %s", code, out)
	}
	if state, exitCode := classifyEvalStatus(out); state != "done" || exitCode != 1 {
		t.Fatalf("marker without exit = %q/%d (%s), want done/1", state, exitCode, out)
	}
}

// The observed production failure: the detached shell died and was never
// reaped, so `kill -0` kept answering for a process that had already finished.
// A zombie is over, and the probe has to say so.
func TestEvalStatusCommandProbeSeesZombie(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the probe reads /proc")
	}
	zombie := exec.Command("sh", "-c", "exit 0")
	if err := zombie.Start(); err != nil {
		t.Skipf("cannot create a zombie: %v", err)
	}
	defer zombie.Wait()
	pid := zombie.Process.Pid
	state := ""
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err == nil {
			fields := strings.Fields(string(stat))
			if len(fields) > 2 {
				state = fields[2]
			}
		}
		if state == "Z" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if state != "Z" {
		t.Skipf("child never became a zombie (state %q)", state)
	}

	workDir := filepath.Join(t.TempDir(), "eval", "task-zombie")
	writeEvalMarkerFiles(t, workDir, "", "", fmt.Sprintf("%d", pid))
	out, code := runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe failed on a zombie, exit %d: %s", code, out)
	}
	if got, _ := classifyEvalStatus(out); got != "dead" {
		t.Fatalf("zombie launcher = %q (%s), want dead", got, out)
	}
}

func TestEvalStatusCommandProbeIsParseable(t *testing.T) {
	// The regression this guards: the branches used to be joined with spaces,
	// which sh rejects (`then` unexpected). A probe that never runs looks
	// exactly like a run that never ends, so the exit code is asserted too.
	workDir := filepath.Join(t.TempDir(), "eval", "task-2")
	writeEvalMarkerFiles(t, workDir, "1\n", "1\n", "1")
	out, code := runEvalStatus(t, workDir)
	if code != 0 {
		t.Fatalf("probe script must parse, exit %d: %s", code, out)
	}
	if !strings.Contains(out, "exit 1") {
		t.Fatalf("probe output %q, want the recorded exit code", out)
	}
}

func TestClassifyEvalStatusIgnoresNoise(t *testing.T) {
	if state, _ := classifyEvalStatus("  running \n"); state != "pending" {
		t.Fatalf("running = %q, want pending", state)
	}
	if state, _ := classifyEvalStatus("something\n"); state != "pending" {
		t.Fatalf("unknown output = %q, want pending", state)
	}
	if state, _ := classifyEvalStatus("exit\n"); state != "missing" {
		t.Fatalf("truncated exit line = %q, want missing", state)
	}
	if state, _ := classifyEvalStatus("dead\n"); state != "dead" {
		t.Fatalf("dead = %q, want dead", state)
	}
}
