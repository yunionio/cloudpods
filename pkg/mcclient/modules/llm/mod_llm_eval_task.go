package llm

import (
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/modulebase"
	"yunion.io/x/onecloud/pkg/mcclient/modules"
)

type LLMEvalTaskManager struct {
	modulebase.ResourceManager
}

var (
	LLMEvalTasks LLMEvalTaskManager
)

// ListArtifacts returns what a run actually stored. Unlike a benchmark, whose
// artifacts are a fixed set of kinds, an evaluation writes one report and one
// per-sample review file per subset, so the set is only known per run.
//
// The llm service wraps the body under the singular keyword so apigateway's
// generic GetSpecific unwrap succeeds without a custom artifacts proxy.
func (m *LLMEvalTaskManager) ListArtifacts(s *mcclient.ClientSession, id string) (jsonutils.JSONObject, error) {
	return m.GetSpecific(s, id, "artifacts", nil)
}

// Artifact opens one artifact by its run-relative path. A subset file name
// contains slashes, which a path parameter cannot carry, so such a path is
// passed through the query instead while a short name stays in the URL.
func (m *LLMEvalTaskManager) Artifact(s *mcclient.ClientSession, id string, relPath string) (io.ReadCloser, int64, error) {
	relPath = strings.TrimPrefix(strings.TrimSpace(relPath), "./")
	if relPath == "" {
		return nil, -1, fmt.Errorf("empty artifact path")
	}
	kind := relPath
	query := ""
	if strings.Contains(relPath, "/") {
		kind = "file"
		query = "?path=" + url.QueryEscape(relPath)
	}
	path := fmt.Sprintf("/%s/%s/artifacts/%s%s", m.URLPath(), url.PathEscape(id), url.PathEscape(kind), query)
	resp, err := modulebase.RawRequest(m.ResourceManager, s, "GET", path, nil, nil)
	if err == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		sizeBytes, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
		if err != nil {
			log.Errorf("download evaluation artifact unknown size")
			sizeBytes = -1
		}
		return resp.Body, sizeBytes, nil
	}
	_, _, err = s.ParseJSONResponse("", resp, err)
	return nil, -1, err
}

func init() {
	LLMEvalTasks = LLMEvalTaskManager{
		ResourceManager: modules.NewLLMManager("llm_eval_task", "llm_eval_tasks",
			[]string{
				"ID",
				"Name",
				"LLMId",
				"LLMDeploymentId",
				"Model",
				"Backend",
				"Datasets",
				"Limit",
				"State",
				"AverageScore",
				"SampleTotal",
				"ScoredTotal",
				"StatusFailed",
				"ExtractionFailureRate",
				"ReportedDatasetCount",
			},
			[]string{},
		),
	}
	modules.Register(&LLMEvalTasks)
}
