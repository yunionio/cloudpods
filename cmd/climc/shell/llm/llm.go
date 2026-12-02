package llm

import (
	"fmt"
	"os"
	"strings"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/cmd/climc/shell"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/llm"
	options "yunion.io/x/onecloud/pkg/mcclient/options/llm"
)

func init() {
	cmd := shell.NewResourceCmd(&modules.LLMs)
	cmd.BatchCreate(new(options.LLMCreateOptions))
	cmd.List(new(options.LLMListOptions))
	cmd.Show(new(options.LLMShowOptions))
	cmd.Update(new(options.LLMUpdateOptions))
	cmd.Delete(new(options.LLMDeleteOptions))
	// cmd.Perform("change-model", new(options.LLMChangeModelOptions))
	cmd.Perform("syncstatus", new(options.LLMIdOptions))
	cmd.BatchPerform("stop", new(options.LLMStopOptions))
	cmd.BatchPerform("start", new(options.LLMStartOptions))
	cmd.BatchPerform("restart", new(options.LLMRestartOptions))
	cmd.Get("probed-models", new(options.LLMIdOptions))
	cmd.Get("url", new(options.LLMIdOptions))
	cmd.Get("login-info", new(options.LLMIdOptions))
	cmd.GetWithCustomOptionShow("metrics", printLLMMetrics, new(options.LLMMetricsOptions))
	cmd.Custom(shell.CustomActionGet, "available-network", new(options.LLMAvailableNetworkOptions))
	cmd.PerformClass("provider-models", new(options.LLMProviderModelsOptions))
	cmd.Perform("save-instant-model", new(options.LLMSaveInstantModelOptions))
	cmd.Perform("quick-models", new(options.LLMQuickModelsOptions))
}

func printLLMMetrics(data jsonutils.JSONObject, args shell.IGetOpt) {
	opts := args.(*options.LLMMetricsOptions)
	if opts.RawLive {
		printLLMMetricsRawLive(data)
		return
	}
	if opts.Format != "" {
		restore := shell.PushOutput(os.Stdout, opts.Format)
		defer restore()
	}
	shell.PrintObject(data)
}

func printLLMMetricsRawLive(data jsonutils.JSONObject) {
	live, err := data.Get("live")
	if err != nil || live == nil || live == jsonutils.JSONNull {
		fmt.Fprintln(os.Stderr, "llm-metrics --raw-live: no live field in response (is the llm container up?)")
		return
	}
	url, _ := live.GetString("url")
	statusCode, _ := live.Int("status_code")
	liveErr, _ := live.GetString("error")
	meta := fmt.Sprintf("# url=%s status_code=%d", url, statusCode)
	if liveErr != "" {
		meta += " error=" + liveErr
	}
	fmt.Fprintln(os.Stderr, meta)

	body, _ := live.GetString("body")
	if body == "" {
		fmt.Fprintln(os.Stderr, "llm-metrics --raw-live: live.body is empty")
		return
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	fmt.Fprint(os.Stdout, body)
}
