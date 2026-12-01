package llm

import (
	"io"
	"os"

	"github.com/cheggaaa/pb/v3"

	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/printutils"

	"yunion.io/x/onecloud/cmd/climc/shell"
	"yunion.io/x/onecloud/pkg/mcclient"
	modules "yunion.io/x/onecloud/pkg/mcclient/modules/llm"
	options "yunion.io/x/onecloud/pkg/mcclient/options/llm"
)

func init() {
	cmd := shell.NewResourceCmd(&modules.LLMEvalTasks)
	cmd.List(new(options.LLMEvalTaskListOptions))
	cmd.Show(new(options.LLMEvalTaskShowOptions))
	cmd.Create(new(options.LLMEvalTaskCreateOptions))
	cmd.Update(new(options.LLMEvalTaskUpdateOptions))
	cmd.Delete(new(options.LLMEvalTaskDeleteOptions))
	cmd.Perform("retry", new(options.LLMEvalTaskRetryOptions))
	cmd.Perform("stop", new(options.LLMEvalTaskStopOptions))

	shell.R(new(options.LLMEvalTaskArtifactOptions), "llm-eval-task-artifacts", "List artifacts of an evaluation task", func(s *mcclient.ClientSession, args *options.LLMEvalTaskArtifactOptions) error {
		body, err := modules.LLMEvalTasks.ListArtifacts(s, args.ID)
		if err != nil {
			return errors.Wrap(err, "list artifacts")
		}
		printutils.PrintJSONObject(body)
		return nil
	})

	shell.R(new(options.LLMEvalTaskArtifactOptions), "llm-eval-task-artifact", "Download one artifact of an evaluation task", func(s *mcclient.ClientSession, args *options.LLMEvalTaskArtifactOptions) error {
		src, size, err := modules.LLMEvalTasks.Artifact(s, args.ID, args.Path)
		if err != nil {
			return errors.Wrap(err, "download artifact")
		}
		defer src.Close()
		return writeEvalArtifact(src, size, args.Output)
	})
}

func writeEvalArtifact(src io.Reader, size int64, output string) error {
	if output == "" {
		_, err := io.Copy(os.Stdout, src)
		return err
	}
	f, err := os.Create(output)
	if err != nil {
		return err
	}
	defer f.Close()
	if size < 0 {
		_, err = io.Copy(f, src)
		return err
	}
	bar := pb.Full.Start64(size)
	_, err = io.Copy(f, bar.NewProxyReader(src))
	return err
}
