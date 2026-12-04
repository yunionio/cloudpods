package handler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/appctx"
	"yunion.io/x/pkg/errors"

	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	llmmodules "yunion.io/x/onecloud/pkg/mcclient/modules/llm"
)

func llmEvalArtifactsHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	proxyLLMEvalArtifact(ctx, w, r, "")
}

func llmEvalArtifactHandler(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	kind := appctx.AppContextParams(ctx)["<type>"]
	if kind == "" {
		httperrors.MissingParameterError(ctx, w, "type")
		return
	}
	proxyLLMEvalArtifact(ctx, w, r, kind)
}

func proxyLLMEvalArtifact(ctx context.Context, w http.ResponseWriter, r *http.Request, kind string) {
	id := appctx.AppContextParams(ctx)["<id>"]
	path := llmEvalArtifactsBackendPath(id)
	if kind != "" {
		path = llmEvalArtifactBackendPath(id, kind)
	}
	if raw := strings.TrimSpace(r.URL.RawQuery); raw != "" {
		path = path + "?" + raw
	}

	s := auth.GetSession(ctx, AppContextToken(ctx), FetchRegion(r))
	resp, err := s.RawVersionRequest(
		llmmodules.LLMEvalTasks.ServiceType(),
		llmmodules.LLMEvalTasks.EndpointType(),
		"GET",
		path,
		nil,
		nil,
	)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, errors.Wrap(err, "request backend"))
		return
	}
	defer resp.Body.Close()

	copyHTTPHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Errorf("copy evaluation artifact response: %v", err)
	}
}

func llmEvalArtifactsBackendPath(id string) string {
	return fmt.Sprintf("/llm_eval_tasks/%s/artifacts", url.PathEscape(id))
}

func llmEvalArtifactBackendPath(id string, kind string) string {
	return fmt.Sprintf("%s/%s", llmEvalArtifactsBackendPath(id), url.PathEscape(kind))
}
