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
	"fmt"
	"strconv"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	monitorapi "yunion.io/x/onecloud/pkg/apis/monitor"
	"yunion.io/x/onecloud/pkg/llm/options"
	llmutil "yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	modmonitor "yunion.io/x/onecloud/pkg/mcclient/modules/monitor"
)

const (
	// llmMetricsLiveBodyLimit caps how much of the engine /metrics body we return
	// in GetDetailsMetrics. Enough for a full vLLM Omni exposition, small enough
	// for climc output.
	llmMetricsLiveBodyLimit = 256 << 10

	llmMetricsLiveTimeoutSec = 15
)

// LLMMetricsLive is the optional live scrape of the engine /metrics endpoint
// from inside the llm container (query live=true).
type LLMMetricsLive struct {
	URL        string `json:"url"`
	StatusCode int    `json:"status_code"`
	Body       string `json:"body,omitempty"`
	Error      string `json:"error,omitempty"`
}

// LLMMetricsDetails is the output of GET /llms/<id>/metrics.
type LLMMetricsDetails struct {
	// Metrics is the latest resource and engine metrics of this instance,
	// keyed by the unified monitor's res_type "llm".
	Metrics monitorapi.ResourceMetricValues `json:"metrics"`
	// Scrape is true when the instance exposes an engine metrics endpoint.
	Scrape bool `json:"scrape"`
	// Target is how the host agent scrapes this instance (backend/path/port).
	Target *api.LLMMetricsTarget `json:"target,omitempty"`
	// Live is set when the caller asked for a live container-side scrape.
	Live *LLMMetricsLive `json:"live,omitempty"`
}

// GetDetailsMetrics returns the latest monitoring metrics of one llm instance.
//
// The metrics themselves are collected by the host agent (see
// pkg/hostman/hostmetrics/llm_metrics.go) and stored in telegraf; this endpoint
// queries them through the unified monitor. With query live=true it also curls
// the engine /metrics from inside the container for on-call debugging.
func (llm *SLLM) GetDetailsMetrics(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (*LLMMetricsDetails, error) {
	ret := &LLMMetricsDetails{}
	target := llmMetricsTargetForInstance(llm)
	if target != nil {
		ret.Target = target
		ret.Scrape = target.Scrape
	}

	if llm.Id != "" {
		sess := auth.GetAdminSession(ctx, options.Options.Region)
		input := &monitorapi.ResourceMetricsQueryInput{
			ResType:   monitorapi.METRIC_RES_TYPE_LLM,
			ResIds:    []string{llm.Id},
			StartTime: time.Now().Add(-10 * time.Minute),
			EndTime:   time.Now(),
		}
		resp, err := modmonitor.UnifiedMonitorManager.PerformResourceMetrics(sess, input)
		if err != nil {
			return nil, errors.Wrap(err, "PerformResourceMetrics")
		}
		output := monitorapi.ResourceMetricsQueryOutput{}
		if err := resp.Unmarshal(&output); err != nil {
			return nil, errors.Wrap(err, "unmarshal resource metrics")
		}
		if values, ok := output.ResourceMetrics[llm.Id]; ok {
			ret.Metrics = values
		}
	}

	wantLive := false
	if query != nil {
		wantLive, _ = query.Bool("live")
	}
	if wantLive {
		ret.Live = llm.scrapeLiveEngineMetrics(ctx, target)
	}
	return ret, nil
}

func (llm *SLLM) scrapeLiveEngineMetrics(ctx context.Context, target *api.LLMMetricsTarget) *LLMMetricsLive {
	live := &LLMMetricsLive{}
	if target == nil {
		live.Error = "no metrics target for this llm"
		return live
	}
	lc, err := llm.GetLLMContainer()
	if err != nil || lc == nil || lc.CmpId == "" {
		live.Error = "llm container not found"
		if err != nil {
			live.Error = err.Error()
		}
		return live
	}

	port := target.MetricsPort
	if port <= 0 {
		port = api.DefaultLLMMetricsPort(target.Backend)
	}
	path := strings.TrimSpace(target.MetricsPath)
	if path == "" {
		path = api.DefaultLLMMetricsPath
	}
	paths := []string{path}
	if !strings.HasSuffix(path, "/") {
		paths = append(paths, path+"/")
	}

	var last *LLMMetricsLive
	for _, p := range paths {
		url := fmt.Sprintf("http://127.0.0.1:%d%s", port, p)
		attempt := curlLiveMetrics(ctx, lc.CmpId, url)
		last = attempt
		if attempt.Error == "" && attempt.StatusCode >= 200 && attempt.StatusCode < 300 {
			return attempt
		}
	}
	return last
}

func curlLiveMetrics(ctx context.Context, containerId, url string) *LLMMetricsLive {
	live := &LLMMetricsLive{URL: url}
	// Append http_code on its own line so we can split status from body even
	// when the exposition itself ends without a trailing newline.
	cmd := fmt.Sprintf(
		`curl -sS -o - -w '\n%%{http_code}' --connect-timeout 3 --max-time %d %q`,
		llmMetricsLiveTimeoutSec-1,
		url,
	)
	input := &computeapi.ContainerExecSyncInput{
		Command: []string{"sh", "-c", cmd},
		Timeout: llmMetricsLiveTimeoutSec,
	}
	resp, err := llmutil.ExecSyncContainer(ctx, containerId, input)
	if err != nil {
		live.Error = err.Error()
		return live
	}
	out := computeapi.ContainerExecSyncResponse{}
	if err := resp.Unmarshal(&out); err != nil {
		live.Error = errors.Wrap(err, "unmarshal exec-sync").Error()
		return live
	}
	if out.ExitCode != 0 && strings.TrimSpace(out.Stdout) == "" {
		errMsg := strings.TrimSpace(out.Stderr)
		if errMsg == "" {
			errMsg = fmt.Sprintf("curl exit_code=%d", out.ExitCode)
		}
		live.Error = errMsg
		return live
	}
	body, code, parseErr := splitCurlBodyAndCode(out.Stdout)
	if parseErr != "" {
		live.Error = parseErr
		if out.Stderr != "" {
			live.Error = live.Error + "; stderr=" + strings.TrimSpace(out.Stderr)
		}
		return live
	}
	live.StatusCode = code
	if len(body) > llmMetricsLiveBodyLimit {
		body = body[:llmMetricsLiveBodyLimit]
	}
	live.Body = body
	if code < 200 || code >= 300 {
		live.Error = fmt.Sprintf("http status %d", code)
	}
	return live
}

func splitCurlBodyAndCode(stdout string) (body string, code int, errMsg string) {
	stdout = strings.TrimSuffix(stdout, "\n")
	idx := strings.LastIndex(stdout, "\n")
	var codeStr string
	if idx < 0 {
		codeStr = strings.TrimSpace(stdout)
		body = ""
	} else {
		body = stdout[:idx]
		codeStr = strings.TrimSpace(stdout[idx+1:])
	}
	c, err := strconv.Atoi(codeStr)
	if err != nil {
		return stdout, 0, fmt.Sprintf("parse http_code %q: %v", codeStr, err)
	}
	return body, c, ""
}

// llmMetricsTargetForInstance rebuilds the metrics target of an instance
// without the pod create path (the metadata is only recorded on the guest).
func llmMetricsTargetForInstance(llm *SLLM) *api.LLMMetricsTarget {
	sku, err := llm.GetLLMSku(llm.LLMSkuId)
	if err != nil {
		return nil
	}
	return BuildLLMMetricsTarget(llm, sku)
}
