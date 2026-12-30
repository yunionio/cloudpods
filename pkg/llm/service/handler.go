package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/appsrv/dispatcher"
	app_common "yunion.io/x/onecloud/pkg/cloudcommon/app"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
)

func handleOllamaRegistryYAML(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	yamlContent := models.GetInstantModelManager().GetOllamaRegistryYAML()
	w.Header().Set("Content-Type", "application/x-yaml; charset=utf-8")
	appsrv.Send(w, yamlContent)
}

// handleLLMModelSetList: GET /llm_model_sets
func handleLLMModelSetList(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	query, err := jsonutils.ParseQueryString(r.URL.RawQuery)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "Parse query string %q: %v", r.URL.RawQuery, err)
		return
	}
	input := api.LLMModelSetListInput{}
	if query != nil {
		_ = query.Unmarshal(&input)
	}
	sets, total := models.GetLLMModelSetManager().ListSets(input)
	if sets == nil {
		sets = []api.LLMModelSet{}
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 20
	}
	// Build the envelope as a JSONDict — jsonutils.Marshal omits zero-length
	// slices, so an explicit dict guarantees `llm_model_sets` is always present
	// (the mcclient module's list parser fails with "key not found" otherwise).
	resp := jsonutils.NewDict()
	resp.Set("llm_model_sets", jsonutils.Marshal(sets))
	resp.Set("total", jsonutils.NewInt(int64(total)))
	resp.Set("limit", jsonutils.NewInt(int64(limit)))
	resp.Set("offset", jsonutils.NewInt(int64(input.Offset)))
	appsrv.SendJSON(w, resp)
}

// handleLLMModelSetSources: GET /llm_model_sets/sources
//
// Apigateway routes this as a resource Get(id="sources") and unwraps the
// singular keyword `llm_model_set`, so the body must be wrapped that way.
func handleLLMModelSetSources(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	sources := models.GetLLMModelSetManager().AvailableSources()
	if sources == nil {
		sources = []string{}
	}
	obj := jsonutils.NewDict()
	obj.Set("id", jsonutils.NewString("sources"))
	obj.Set("name", jsonutils.NewString("sources"))
	obj.Set("sources", jsonutils.NewStringArray(sources))
	resp := jsonutils.NewDict()
	resp.Set("llm_model_set", obj)
	appsrv.SendJSON(w, resp)
}

func catalogSourceFromQuery(r *http.Request) string {
	query, err := jsonutils.ParseQueryString(r.URL.RawQuery)
	if err != nil || query == nil {
		return ""
	}
	source, _ := query.GetString("source")
	return source
}

// handleLLMModelSetShow: GET /llm_model_sets/<id>
func handleLLMModelSetShow(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	id := lastPathSegment(r.URL.Path)
	set, ok := models.GetLLMModelSetManager().GetSet(id, catalogSourceFromQuery(r))
	if !ok {
		httperrors.NotFoundError(ctx, w, "model set %s not found", id)
		return
	}
	appsrv.SendStruct(w, api.LLMModelSetShowOutput{LLMModelSet: *set})
}

// handleLLMModelSetSpecs: GET /llm_model_sets/<id>/specs
func handleLLMModelSetSpecs(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	// path is .../llm_model_sets/<id>/specs — id is the second-to-last segment.
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(segs) < 2 {
		httperrors.InvalidInputError(ctx, w, "missing model set id")
		return
	}
	id := segs[len(segs)-2]
	specs, ok := models.GetLLMModelSetManager().ListSpecs(id, catalogSourceFromQuery(r))
	if !ok {
		httperrors.NotFoundError(ctx, w, "model set %s not found", id)
		return
	}
	if specs == nil {
		specs = []api.LLMModelSpec{}
	}
	resp := jsonutils.NewDict()
	resp.Set("llm_model_specs", jsonutils.Marshal(specs))
	resp.Set("total", jsonutils.NewInt(int64(len(specs))))
	appsrv.SendJSON(w, resp)
}

// handleLLMModelSpecShow: GET /llm_model_specs/<id> — convenience for the
// deployment-create page so it doesn't need to know which set the spec belongs to.
func handleLLMModelSpecShow(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	id := lastPathSegment(r.URL.Path)
	spec, _, ok := models.GetLLMModelSetManager().GetSpec(id, catalogSourceFromQuery(r))
	if !ok {
		httperrors.NotFoundError(ctx, w, "model spec %s not found", id)
		return
	}
	appsrv.SendStruct(w, api.LLMModelSpecShowOutput{LLMModelSpec: *spec})
}

// handleLLMModelSetRefresh: POST /llm_model_sets/refresh — admin only.
// After a successful refresh, returns the freshly loaded catalog in the same
// envelope shape as the list endpoint so the dashboard can re-render in one
// round trip.
func handleLLMModelSetRefresh(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	if !userCred.HasSystemAdminPrivilege() {
		httperrors.ForbiddenError(ctx, w, "system admin required")
		return
	}
	if err := models.GetLLMModelSetManager().Refresh(ctx); err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	sets, total := models.GetLLMModelSetManager().ListSets(api.LLMModelSetListInput{
		Source: catalogSourceFromQuery(r),
	})
	if sets == nil {
		sets = []api.LLMModelSet{}
	}
	resp := jsonutils.NewDict()
	resp.Set("llm_model_sets", jsonutils.Marshal(sets))
	resp.Set("total", jsonutils.NewInt(int64(total)))
	appsrv.SendJSON(w, resp)
}

// handleLLMImagesCatalogList: GET /llm_images_catalogs
func handleLLMImagesCatalogList(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	query, err := jsonutils.ParseQueryString(r.URL.RawQuery)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "Parse query string %q: %v", r.URL.RawQuery, err)
		return
	}
	input := api.LLMImagesCatalogListInput{}
	if query != nil {
		_ = query.Unmarshal(&input)
	}
	items, total := models.GetLLMImagesCatalogManager().ListItems(input)
	if items == nil {
		items = []api.LLMImagesCatalogItem{}
	}
	resp := jsonutils.NewDict()
	resp.Set("llm_images_catalogs", jsonutils.Marshal(items))
	resp.Set("total", jsonutils.NewInt(int64(total)))
	resp.Set("limit", jsonutils.NewInt(int64(input.Limit)))
	resp.Set("offset", jsonutils.NewInt(int64(input.Offset)))
	appsrv.SendJSON(w, resp)
}

// handleLLMImagesCatalogShow: GET /llm_images_catalogs/<id>
func handleLLMImagesCatalogShow(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	id := lastPathSegment(r.URL.Path)
	item, ok := models.GetLLMImagesCatalogManager().GetItem(id)
	if !ok {
		httperrors.NotFoundError(ctx, w, "images catalog item %s not found", id)
		return
	}
	appsrv.SendStruct(w, api.LLMImagesCatalogShowOutput{LLMImagesCatalog: *item})
}

// handleLLMImagesCatalogRefresh: POST /llm_images_catalogs/refresh — admin only.
func handleLLMImagesCatalogRefresh(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	if !userCred.HasSystemAdminPrivilege() {
		httperrors.ForbiddenError(ctx, w, "system admin required")
		return
	}
	if err := models.GetLLMImagesCatalogManager().Refresh(ctx); err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	items, total := models.GetLLMImagesCatalogManager().ListItems(api.LLMImagesCatalogListInput{})
	if items == nil {
		items = []api.LLMImagesCatalogItem{}
	}
	resp := jsonutils.NewDict()
	resp.Set("llm_images_catalogs", jsonutils.Marshal(items))
	resp.Set("total", jsonutils.NewInt(int64(total)))
	appsrv.SendJSON(w, resp)
}

func lastPathSegment(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func decodeLLMDeploymentLaunchPreviewInput(body []byte) (*api.LLMDeploymentLaunchPreviewInput, []string, bool, error) {
	if len(body) == 0 {
		return nil, nil, false, fmt.Errorf("empty request body")
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, nil, false, fmt.Errorf("invalid JSON body: %w", err)
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	target := json.RawMessage(body)
	wrapped := false
	for _, key := range []string{"llm_deployments", "llm_deployment"} {
		if inner, ok := raw[key]; ok && len(inner) > 0 {
			target = inner
			wrapped = true
			break
		}
	}
	input := &api.LLMDeploymentLaunchPreviewInput{}
	if err := json.Unmarshal(target, input); err != nil {
		return nil, keys, wrapped, fmt.Errorf("decode launch preview input: %w", err)
	}
	if strings.TrimSpace(input.LLMDeploymentId) == "" && strings.TrimSpace(input.LLMSkuId) == "" &&
		(input.SkuSpec == nil || strings.TrimSpace(input.SkuSpec.LLMType) == "") {
		return input, keys, wrapped, fmt.Errorf("either llm_deployment_id, llm_sku_id or sku_spec.llm_type is required")
	}
	return input, keys, wrapped, nil
}

// handleLLMDeploymentLaunchPreview resolves the effective startup arguments
// for a deployment draft without creating any resources.
func handleLLMDeploymentLaunchPreview(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "read body: %v", err)
		return
	}
	input, keys, wrapped, err := decodeLLMDeploymentLaunchPreviewInput(body)
	if err != nil {
		log.Warningf("invalid llm deployment launch preview request keys=%v: %v", keys, err)
		httperrors.InvalidInputError(ctx, w, "%v", err)
		return
	}
	out, err := models.PreviewDeploymentLaunch(ctx, userCred, input)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	resp := jsonutils.Marshal(out)
	if wrapped {
		// mcclient.PerformClassAction sends the body wrapped under the plural
		// resource keyword and unwraps the response by the same keyword.
		envelope := jsonutils.NewDict()
		envelope.Set("llm_deployments", resp)
		resp = envelope
	}
	appsrv.SendJSON(w, resp)
}

func AddAvailableNetworkHandler(prefix string, app *appsrv.Application) {
	app.AddHandler2("GET", fmt.Sprintf("%s/available-network", prefix), auth.Authenticate(handleLLMAvailableNetwork), nil, "get_llm_available_network", nil)
}

func handleLLMAvailableNetwork(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	query, err := jsonutils.ParseQueryString(r.URL.RawQuery)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "Parse query string %q: %v", r.URL.RawQuery, err)
		return
	}
	ret, err := models.GetLLMManager().GetAvailableNetwork(ctx, userCred, query)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}

	wrapped := jsonutils.NewDict()
	if ret != nil {
		wrapped.Add(ret, "llm")
	}
	appsrv.SendJSON(w, wrapped)
}

func handleLLMProviderModels(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	query, err := jsonutils.ParseQueryString(r.URL.RawQuery)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "Parse query string %q: %v", r.URL.RawQuery, err)
		return
	}
	ret, err := models.GetLLMManager().GetProviderModels(ctx, userCred, query)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	appsrv.SendStruct(w, ret)
}

func handleDefaultChatStream(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	body, err := jsonutils.Parse(bodyBytes)
	if err != nil {
		httperrors.InvalidInputError(ctx, w, "invalid body: %v", err)
		return
	}
	var input api.LLMMCPAgentRequestInput
	if body.Contains(models.GetMCPAgentManager().Keyword()) {
		agentObj, _ := body.Get(models.GetMCPAgentManager().Keyword())
		if agentObj != nil {
			body = agentObj
		}
	}
	if err := body.Unmarshal(&input); err != nil {
		httperrors.InvalidInputError(ctx, w, "invalid input: %v", err)
		return
	}
	defaultAgent, err := models.GetMCPAgentManager().GetDefaultAgent(ctx, userCred)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	if defaultAgent == nil {
		httperrors.NotFoundError(ctx, w, "no default MCP agent set (set one agent with default_agent=true)")
		return
	}
	query := jsonutils.NewDict()
	_, err = defaultAgent.PerformChatStream(ctx, userCred, query, input)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
}

func handleDefaultMcpTools(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	result, err := models.GetMCPAgentManager().GetDefaultMcpServerTools(ctx, userCred)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	appsrv.SendJSON(w, result)
}

func registerLLMRouterAgentRoute(app *appsrv.Application) {
	app.AddHandler2("POST", "/llm_router_agents/<id>/route", auth.Authenticate(handleLLMRouterAgentRoute), nil, "llm_router_agent_route", nil)
}

func handleLLMRouterAgentRoute(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	userCred := auth.FetchUserCredential(ctx, policy.FilterPolicyCredential)
	if userCred == nil {
		httperrors.UnauthorizedError(ctx, w, "Unauthorized")
		return
	}
	params, _, body := appsrv.FetchEnv(ctx, w, r)
	id := ""
	if params != nil {
		id = params["<id>"]
	}
	if id == "" {
		httperrors.MissingParameterError(ctx, w, "id")
		return
	}
	if body == nil {
		body = jsonutils.NewDict()
	}
	if body.Contains(models.GetLLMRouterAgentManager().Keyword()) {
		agentObj, _ := body.Get(models.GetLLMRouterAgentManager().Keyword())
		if agentObj != nil {
			body = agentObj
		}
	}
	input := api.LLMRouterRouteRequest{}
	if err := body.Unmarshal(&input); err != nil {
		httperrors.InvalidInputError(ctx, w, "invalid input: %v", err)
		return
	}
	obj, err := models.GetLLMRouterAgentManager().FetchByIdOrName(ctx, userCred, id)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	agent := obj.(*models.SLLMRouterAgent)
	if err := db.IsObjectRbacAllowed(ctx, agent, userCred, policy.PolicyActionPerform, "route"); err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	out, err := agent.Route(ctx, input)
	if err != nil {
		httperrors.GeneralServerError(ctx, w, err)
		return
	}
	// Wrap with keyword so mcclient/apigateway PerformAction can parse the response.
	wrapped := jsonutils.NewDict()
	wrapped.Set(models.GetLLMRouterAgentManager().Keyword(), jsonutils.Marshal(out))
	appsrv.SendJSON(w, wrapped)
}

func InitHandlers(app *appsrv.Application, isSlave bool) {
	db.InitAllManagers()
	db.RegistUserCredCacheUpdater()
	if !isSlave {
		db.AddHistoryDataCleanHandler("", app)
	}

	app_common.ExportOptionsHandler(app, &options.Options)

	taskman.AddTaskHandler("", app, isSlave)

	app.AddHandler("GET", "/ollama-registry.yaml", handleOllamaRegistryYAML)

	// Catalog endpoints — backed by an in-memory store fed by an external YAML.
	// Two-level structure: sets (browsable cards) + specs
	// (deployable variants under one set).
	app.AddHandler2("GET", "/llm_model_sets", auth.Authenticate(handleLLMModelSetList), nil, "llm_model_set_list", nil)
	app.AddHandler2("GET", "/llm_model_sets/sources", auth.Authenticate(handleLLMModelSetSources), nil, "llm_model_set_sources", nil)
	app.AddHandler2("POST", "/llm_model_sets/refresh", auth.Authenticate(handleLLMModelSetRefresh), nil, "llm_model_set_refresh", nil)
	app.AddHandler2("GET", "/llm_model_sets/<id>/specs", auth.Authenticate(handleLLMModelSetSpecs), nil, "llm_model_set_specs", nil)
	app.AddHandler2("GET", "/llm_model_sets/<id>", auth.Authenticate(handleLLMModelSetShow), nil, "llm_model_set_show", nil)
	app.AddHandler2("GET", "/llm_model_specs/<id>", auth.Authenticate(handleLLMModelSpecShow), nil, "llm_model_spec_show", nil)

	app.AddHandler2("GET", "/llm_images_catalogs", auth.Authenticate(handleLLMImagesCatalogList), nil, "llm_images_catalog_list", nil)
	app.AddHandler2("POST", "/llm_images_catalogs/refresh", auth.Authenticate(handleLLMImagesCatalogRefresh), nil, "llm_images_catalog_refresh", nil)
	app.AddHandler2("POST", "/llm_deployments/launch-preview", auth.Authenticate(handleLLMDeploymentLaunchPreview), nil, "llm_deployment_launch_preview", nil)
	app.AddHandler2("GET", "/llm_images_catalogs/<id>", auth.Authenticate(handleLLMImagesCatalogShow), nil, "llm_images_catalog_show", nil)

	AddAvailableNetworkHandler(models.GetLLMManager().KeywordPlural(), app)
	AddBenchmarkArtifactHandlers(app)
	AddLLMEvalArtifactHandlers(app)

	// 默认 Agent 聊天流：优先于 dispatcher 注册，避免被 performClassAction 的 sendJSON 覆盖。
	// 注册两种路径：default-chat-stream（apigateway 转发用）与 default/chat-stream（climc 直连 region 时用，否则会被当作 resid=default 的 perform 导致 404）
	defaultChatStream := app.AddHandler2("POST", "/mcp_agents/default-chat-stream", auth.Authenticate(handleDefaultChatStream), nil, "default_chat_stream", nil)
	defaultChatStream.SetProcessTimeout(time.Hour * 4).SetWorkerManager(models.GetMCPAgentWorkerManager())
	defaultChatStreamSlash := app.AddHandler2("POST", "/mcp_agents/default/chat-stream", auth.Authenticate(handleDefaultChatStream), nil, "default_chat_stream_slash", nil)
	defaultChatStreamSlash.SetProcessTimeout(time.Hour * 4).SetWorkerManager(models.GetMCPAgentWorkerManager())

	// 默认 MCP 服务器 tools：仅使用 options.MCPServerURL，不依赖 mcp_agent 条目
	app.AddHandler2("GET", "/mcp_agents/default-mcp-tools", auth.Authenticate(handleDefaultMcpTools), nil, "default_mcp_tools", nil)

	registerLLMRouterAgentRoute(app)
	registerDashboardPanelHandlers(app)

	for _, manager := range []db.IModelManager{
		taskman.TaskManager,
		taskman.SubTaskManager,
		taskman.TaskObjectManager,
		taskman.ArchivedTaskManager,

		db.SharedResourceManager,
		db.UserCacheManager,
		db.TenantCacheManager,

		// Internal spec index table: registered for schema sync only, no API
		// dispatcher is added for it.
		models.GetLLMSpecIndexManager(),
	} {
		db.RegisterModelManager(manager)
	}

	for _, manager := range []db.IModelManager{
		db.OpsLog,
		db.Metadata,

		models.GetLLMImageManager(),
		models.GetLLMSkuManager(),
		// models.GetDifySkuManager(),
		models.GetVolumeManager(),
		models.GetLLMBackupManager(),
		models.GetAccessInfoManager(),
		models.GetLLMContainerManager(),
		models.GetLLMDeploymentManager(),
		models.GetLLMCacheServiceManager(),
		models.GetLLMManager(),
		models.GetLLMBenchmarkManager(),
		models.GetLLMBenchmarkPackageManager(),
		models.GetLLMEvalTaskManager(),
		// models.GetDifyManager(),
		models.GetInstantModelManager(),
		models.GetLLMInstantModelManager(),
		models.GetMCPAgentManager(),
		models.GetLLMRouterAgentManager(),
	} {
		db.RegisterModelManager(manager)
		handler := db.NewModelHandler(manager)
		dispatcher.AddModelDispatcher("", app, handler, isSlave)
	}
}
