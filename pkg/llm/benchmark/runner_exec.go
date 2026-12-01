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
	"fmt"
	"path"
	"strings"
)

// Detached execution inside a runner container.
//
// A benchmark or evaluation run outlives any sane exec-sync request: a GuideLLM
// run takes minutes, an evaluation over a full benchmark suite takes hours. The
// task layer therefore starts the script in its own session, returns at once,
// and polls the marker files afterwards. This is the whole contract, shared by
// every long-running in-container command, so the launcher is written once.

// ResultExitPath is the file holding the exit code of a detached run.
func ResultExitPath(markerPath string) string {
	return markerPath + ".exit"
}

// ResultPidPath is the file holding the pid of a detached run.
func ResultPidPath(markerPath string) string {
	return markerPath + ".pid"
}

// BackgroundCommand starts command in its own session and records its pid and
// exit code next to markerPath. removeFiles are deleted, together with anything
// left over from a previous detached run, so a stale result can never be read
// as the outcome of this one.
//
// The marker itself belongs to the command: a GuideLLM run marks itself done by
// writing the result JSON that markerPath names. Callers whose command produces
// no such file want BackgroundCommandWithMarker instead, otherwise the run
// finishes and still looks like it is running.
func BackgroundCommand(command []string, markerPath string, removeFiles ...string) ([]string, error) {
	return backgroundCommand(command, markerPath, false, removeFiles...)
}

// BackgroundCommandWithMarker is BackgroundCommand for a run that leaves no
// completion file of its own: the launcher writes markerPath once the command
// returns, holding its exit code. A finished run then always differs from one
// that never started, and neither state depends on the command behaving.
func BackgroundCommandWithMarker(command []string, markerPath string, removeFiles ...string) ([]string, error) {
	return backgroundCommand(command, markerPath, true, removeFiles...)
}

func backgroundCommand(command []string, markerPath string, writeMarker bool, removeFiles ...string) ([]string, error) {
	script, err := commandScript(command)
	if err != nil {
		return nil, err
	}
	exitPath := ResultExitPath(markerPath)
	pidPath := ResultPidPath(markerPath)
	body := strings.TrimSpace(script)
	if !strings.HasSuffix(body, ";") {
		body += ";"
	}
	inner := "{ " + body + " }; echo $? > " + shellQuote(exitPath)
	if writeMarker {
		// The exit code is recorded first and the marker second: a reader that
		// sees the marker can always find a code behind it.
		inner = "{ " + body + " }; __rc=$?; echo \"$__rc\" > " + shellQuote(exitPath) +
			"; echo \"$__rc\" > " + shellQuote(markerPath) + "; exit \"$__rc\""
	}
	quotedInner := shellQuote(inner)
	start := "setsid sh -c " + quotedInner + " </dev/null >/dev/null 2>&1 & echo $! > " + shellQuote(pidPath)
	fallback := "nohup sh -c " + quotedInner + " </dev/null >/dev/null 2>&1 & echo $! > " + shellQuote(pidPath)

	dirs := []string{path.Dir(markerPath)}
	removes := []string{exitPath, pidPath, markerPath}
	for _, remove := range removeFiles {
		if remove == "" {
			continue
		}
		dirs = append(dirs, path.Dir(remove))
		removes = append(removes, remove)
	}
	quotedDirs := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		quotedDirs = append(quotedDirs, shellQuote(dir))
	}
	quotedRemoves := make([]string, 0, len(removes))
	for _, remove := range removes {
		quotedRemoves = append(quotedRemoves, shellQuote(remove))
	}

	launcher := strings.Join([]string{
		"mkdir -p " + strings.Join(quotedDirs, " "),
		"rm -f " + strings.Join(quotedRemoves, " "),
		"if command -v setsid >/dev/null 2>&1; then " + start + "; else " + fallback + "; fi",
		"test -s " + shellQuote(pidPath),
	}, "; ")
	return []string{"sh", "-lc", launcher}, nil
}

// commandScript unwraps a command that already went through the sh -lc
// convention used by every runner command, so wrapping it again cannot change
// what runs.
func commandScript(command []string) (string, error) {
	if len(command) == 3 && command[0] == "sh" && (command[1] == "-lc" || command[1] == "-c") && strings.TrimSpace(command[2]) != "" {
		return command[2], nil
	}
	return "", fmt.Errorf("runner command must be sh -lc")
}

// shellQuote quotes a single shell word for POSIX sh.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
