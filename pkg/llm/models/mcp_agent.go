package models

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/appsrv"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/policy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	apmodules "yunion.io/x/onecloud/pkg/mcclient/modules/aiproxy"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

func init() {
	GetMCPAgentManager()
}

var mcpAgentManager *SMCPAgentManager

var mcpAgentWorkerMan *appsrv.SWorkerManager

func GetMCPAgentWorkerManager() *appsrv.SWorkerManager {
	return mcpAgentWorkerMan
}

func GetMCPAgentManager() *SMCPAgentManager {
	if mcpAgentManager != nil {
		return mcpAgentManager
	}
	mcpAgentManager = &SMCPAgentManager{
		SSharableVirtualResourceBaseManager: db.NewSharableVirtualResourceBaseManager(
			SMCPAgent{},
			"mcp_agents_tbl",
			"mcp_agent",
			"mcp_agents",
		),
	}
	mcpAgentManager.SetVirtualObject(mcpAgentManager)
	return mcpAgentManager
}

type SMCPAgentManager struct {
	db.SSharableVirtualResourceBaseManager
}

// unsetOtherDefaultAgents 将除 excludeId 外所有条目的 default_agent 置为 false，保证全局唯一
func (man *SMCPAgentManager) unsetOtherDefaultAgents(ctx context.Context, excludeId string) error {
	q := man.Query().IsTrue("default_agent")
	if len(excludeId) > 0 {
		q = q.NotEquals("id", excludeId)
	}
	agents := make([]SMCPAgent, 0)
	err := db.FetchModelObjects(man, q, &agents)
	if err != nil {
		return errors.Wrap(err, "FetchModelObjects")
	}
	for i := range agents {
		_, err := db.Update(&agents[i], func() error {
			agents[i].DefaultAgent = false
			return nil
		})
		if err != nil {
			return errors.Wrapf(err, "Update agent %s", agents[i].Id)
		}
	}
	return nil
}

// GetDefaultAgent 返回当前用户可见的、default_agent=true 的那条 MCP Agent（仅一条）
func (man *SMCPAgentManager) GetDefaultAgent(ctx context.Context, userCred mcclient.TokenCredential) (*SMCPAgent, error) {
	query := jsonutils.NewDict()
	query.Set("default_agent", jsonutils.JSONTrue)
	ownerId, scope, err, _ := db.FetchCheckQueryOwnerScope(ctx, userCred, query, man, policy.PolicyActionList, true)
	if err != nil {
		return nil, errors.Wrap(err, "FetchCheckQueryOwnerScope")
	}
	q := man.Query()
	q = man.FilterByOwner(ctx, q, man, userCred, ownerId, scope)
	q = q.IsTrue("default_agent")
	var agent SMCPAgent
	err = q.First(&agent)
	if err != nil {
		if errors.Cause(err) == sql.ErrNoRows {
			return nil, nil
		}
		return nil, errors.Wrap(err, "First default agent")
	}
	return &agent, nil
}

// GetDefaultMcpServerTools 返回默认 MCP 服务器（options.Options.MCPServerURL）的 tools，不依赖任何 mcp_agent 记录
func (man *SMCPAgentManager) GetDefaultMcpServerTools(ctx context.Context, userCred mcclient.TokenCredential) (jsonutils.JSONObject, error) {
	timeout := time.Duration(options.Options.MCPAgentTimeout) * time.Second
	mcpClient := utils.NewMCPClient(options.Options.MCPServerURL, timeout, userCred)
	defer mcpClient.Close()

	tools, err := mcpClient.ListTools(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "list default MCP tools")
	}
	return jsonutils.Marshal(tools), nil
}

type SMCPAgent struct {
	db.SSharableVirtualResourceBase

	// LLMId 旧字段，新建不再写入
	LLMId string `width:"128" charset:"ascii" nullable:"true" list:"user"`
	// AiproxyRoutingId 关联的 AI 网关路由规则 ID
	AiproxyRoutingId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"required" update:"user" json:"aiproxy_routing_id"`
	// AiproxyVirtualKeyId 关联的 AI 网关 API Key ID（密钥只存在 aiproxy，聊天时按 ID 读取）
	AiproxyVirtualKeyId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"required" update:"user" json:"aiproxy_virtual_key_id"`

	// LLMUrl 对应 aiproxy OpenAI 兼容 base 请求地址
	LLMUrl string `width:"512" charset:"utf8" nullable:"false" list:"user" create:"required" update:"user"`
	// LLMDriver 固定为 openai（走 AI 网关）
	LLMDriver string `width:"64" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	// Model 使用的模型名称（可为 aiproxy 扁平或层级 client model id）
	Model string `width:"256" charset:"ascii" nullable:"false" list:"user" create:"required" update:"user"`
	// ApiKey 旧字段，新建不再写入
	ApiKey string `width:"512" charset:"utf8" nullable:"true"`
	// McpServer 即 mcp 服务器的后端地址
	McpServer string `width:"512" charset:"utf8" nullable:"false" list:"user" create:"optional" update:"user"`
	// DefaultAgent 是否为默认 Agent，全局仅允许一条为 true
	DefaultAgent bool `default:"false" list:"user" create:"optional" update:"user"`
}

func (mcp *SMCPAgent) BeforeInsert() {
	if len(mcp.Id) == 0 {
		mcp.Id = db.DefaultUUIDGenerator()
	}
	mcp.ApiKey = ""
	mcp.LLMId = ""
	mcp.SSharableVirtualResourceBase.BeforeInsert()
}

func (mcp *SMCPAgent) PostCreate(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	mcp.SSharableVirtualResourceBase.PostCreate(ctx, userCred, ownerId, query, data)
	if mcp.DefaultAgent {
		if err := GetMCPAgentManager().unsetOtherDefaultAgents(ctx, mcp.Id); err != nil {
			log.Errorf("unsetOtherDefaultAgents after create: %v", err)
		}
	}
}

func (mcp *SMCPAgent) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	mcp.SSharableVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if mcp.DefaultAgent {
		if err := GetMCPAgentManager().unsetOtherDefaultAgents(ctx, mcp.Id); err != nil {
			log.Errorf("unsetOtherDefaultAgents after update: %v", err)
		}
	}
	if strings.TrimSpace(mcp.ApiKey) != "" || strings.TrimSpace(mcp.LLMId) != "" {
		if _, err := db.Update(mcp, func() error {
			mcp.ApiKey = ""
			mcp.LLMId = ""
			return nil
		}); err != nil {
			log.Errorf("clear mcp agent llm_id/api_key: %v", err)
		}
	}
}

func (mcp *SMCPAgent) GetAiproxyVirtualKey(ctx context.Context) (string, error) {
	if err := mcp.ValidateLLMGatewayURL(ctx); err != nil {
		return "", errors.Wrap(err, "validate llm_url")
	}
	if err := mcp.validateBoundAiproxyResources(ctx); err != nil {
		return "", err
	}
	id := strings.TrimSpace(mcp.AiproxyVirtualKeyId)
	session := aiproxyAdminSession(ctx)
	if session == nil {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "aiproxy admin session is nil")
	}
	resp, err := apmodules.AiVirtualKeys.PerformAction(session, id, "reveal", nil)
	if err != nil {
		return "", errors.Wrapf(err, "reveal ai_virtual_key %s", id)
	}
	key := virtualKeyFromRevealResponse(resp)
	if key == "" {
		return "", errors.Wrapf(httperrors.ErrInvalidStatus, "ai_virtual_key %s has empty virtual_key", id)
	}
	return key, nil
}

func (man *SMCPAgentManager) CustomizeHandlerInfo(info *appsrv.SHandlerInfo) {
	man.SSharableVirtualResourceBaseManager.CustomizeHandlerInfo(info)
	// chat-stream / tool-request 等长耗时接口：显式抬高 processTimeout。
	// 仅靠 callback 时，若路径未命中仍会落回 default_process_timeout_seconds=60，
	// 导致 climc_server_create 等待公有云部署时被提前取消（表现为 SSE timeout）。
	info.SetProcessTimeout(time.Hour * 4).SetWorkerManager(mcpAgentWorkerMan)
}

// mcpToolCallTimeout 单次 tools/call 等待上限；至少 10 分钟以覆盖公有云创建。
func mcpToolCallTimeout() time.Duration {
	sec := options.Options.MCPAgentTimeout
	if sec < 600 {
		sec = 600
	}
	return time.Duration(sec) * time.Second
}

func (man *SMCPAgentManager) SetHandlerProcessTimeout(info *appsrv.SHandlerInfo, r *http.Request) time.Duration {
	// 仅 llm 侧 mcp_agents/*/chat-stream
	if r.Method == http.MethodPost && strings.Contains(r.URL.Path, "chat-stream") {
		return 4 * time.Hour
	}
	return man.SSharableVirtualResourceBaseManager.SetHandlerProcessTimeout(info, r)
}

func (man *SMCPAgentManager) ValidateCreateData(ctx context.Context, userCred mcclient.TokenCredential, ownerId mcclient.IIdentityProvider, query jsonutils.JSONObject, input *api.MCPAgentCreateInput) (*api.MCPAgentCreateInput, error) {
	var err error
	input.SharableVirtualResourceCreateInput, err = man.SSharableVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.SharableVirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "validate SharableVirtualResourceCreateInput")
	}

	input.LLMId = ""
	input.ApiKey = ""
	input.AiProxyRoutingId = strings.TrimSpace(input.AiProxyRoutingId)
	input.AiproxyVirtualKeyId = strings.TrimSpace(input.AiproxyVirtualKeyId)
	if input.AiProxyRoutingId == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "aiproxy_routing_id is required")
	}
	if input.AiproxyVirtualKeyId == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "aiproxy_virtual_key_id is required")
	}

	input.LLMUrl = strings.TrimSpace(input.LLMUrl)
	if len(input.LLMUrl) == 0 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "llm_url is required")
	}
	if err := validateMCPAgentLLMURL(ctx, input.LLMUrl); err != nil {
		return input, err
	}

	projectId := ""
	if ownerId != nil {
		projectId = ownerId.GetProjectId()
	}
	if err := validateCallerCanBindAiproxyResources(ctx, userCred, projectId, input.AiProxyRoutingId, input.AiproxyVirtualKeyId); err != nil {
		return input, err
	}

	input.LLMDriver = strings.ToLower(strings.TrimSpace(input.LLMDriver))
	if input.LLMDriver == "" {
		input.LLMDriver = string(api.LLM_CLIENT_OPENAI)
	}
	if input.LLMDriver != string(api.LLM_CLIENT_OPENAI) {
		return input, errors.Wrapf(httperrors.ErrInputParameter, "llm_driver must be %s", api.LLM_CLIENT_OPENAI)
	}

	if len(input.Model) == 0 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "model is required")
	}

	if len(input.McpServer) == 0 {
		input.McpServer = options.Options.MCPServerURL
	}
	if err := utils.ValidateMCPServerURL(input.McpServer); err != nil {
		return input, httperrors.NewInputParameterError("%s", err.Error())
	}

	input.Status = api.STATUS_READY
	return input, nil
}

func validateMCPAgentUpdateInput(ctx context.Context, userCred mcclient.TokenCredential, projectId string, input *api.MCPAgentUpdateInput) (*api.MCPAgentUpdateInput, error) {
	input.LLMId = nil
	input.ApiKey = nil

	routingId := ""
	virtualKeyId := ""
	if input.AiProxyRoutingId != nil {
		trimmed := strings.TrimSpace(*input.AiProxyRoutingId)
		if trimmed == "" {
			return input, errors.Wrap(httperrors.ErrInputParameter, "aiproxy_routing_id is required")
		}
		input.AiProxyRoutingId = &trimmed
		routingId = trimmed
	}
	if input.AiproxyVirtualKeyId != nil {
		trimmed := strings.TrimSpace(*input.AiproxyVirtualKeyId)
		if trimmed == "" {
			return input, errors.Wrap(httperrors.ErrInputParameter, "aiproxy_virtual_key_id is required")
		}
		input.AiproxyVirtualKeyId = &trimmed
		virtualKeyId = trimmed
	}

	if input.LLMUrl != nil {
		trimmed := strings.TrimSpace(*input.LLMUrl)
		if trimmed == "" {
			return input, errors.Wrap(httperrors.ErrInputParameter, "llm_url is required")
		}
		if err := validateMCPAgentLLMURL(ctx, trimmed); err != nil {
			return input, err
		}
		input.LLMUrl = &trimmed
	}

	if routingId != "" || virtualKeyId != "" {
		if err := validateCallerCanBindAiproxyResources(ctx, userCred, projectId, routingId, virtualKeyId); err != nil {
			return input, err
		}
	}

	if input.LLMDriver != nil {
		*input.LLMDriver = strings.ToLower(strings.TrimSpace(*input.LLMDriver))
		if *input.LLMDriver == "" {
			openai := string(api.LLM_CLIENT_OPENAI)
			input.LLMDriver = &openai
		}
		if *input.LLMDriver != string(api.LLM_CLIENT_OPENAI) {
			return input, errors.Wrapf(httperrors.ErrInputParameter, "llm_driver must be %s", api.LLM_CLIENT_OPENAI)
		}
	}

	if input.McpServer != nil {
		if len(*input.McpServer) == 0 {
			def := options.Options.MCPServerURL
			input.McpServer = &def
		}
		if err := utils.ValidateMCPServerURL(*input.McpServer); err != nil {
			return input, httperrors.NewInputParameterError("%s", err.Error())
		}
	}

	return input, nil
}

func (mcp *SMCPAgent) ValidateUpdateData(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.MCPAgentUpdateInput) (api.MCPAgentUpdateInput, error) {
	validated, err := validateMCPAgentUpdateInput(ctx, userCred, mcp.ProjectId, &input)
	if err != nil {
		return input, err
	}
	return *validated, nil
}

func (man *SMCPAgentManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	input api.MCPAgentListInput,
) (*sqlchemy.SQuery, error) {
	q, err := man.SSharableVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, input.SharableVirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrapf(err, "SSharableVirtualResourceBaseManager.ListItemFilter")
	}

	if len(input.LLMDriver) > 0 {
		q = q.Equals("llm_driver", strings.ToLower(strings.TrimSpace(input.LLMDriver)))
	}
	if input.DefaultAgent != nil && *input.DefaultAgent {
		q = q.IsTrue("default_agent")
	}

	return q, nil
}

func (manager *SMCPAgentManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.MCPAgentDetails {
	rows := make([]api.MCPAgentDetails, len(objs))
	vrows := manager.SSharableVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	agents := []SMCPAgent{}
	jsonutils.Update(&agents, objs)

	for i := range rows {
		rows[i].SharableVirtualResourceDetails = vrows[i]
		if i < len(agents) {
			rows[i].AiProxyRoutingId = agents[i].AiproxyRoutingId
			rows[i].DefaultAgent = agents[i].DefaultAgent
			keyId := agents[i].AiproxyVirtualKeyId
			agent := &agents[i]
			if i < len(objs) {
				if obj, ok := objs[i].(*SMCPAgent); ok {
					agent = obj
					keyId = obj.AiproxyVirtualKeyId
				}
			}
			if !mcpAgentCanViewVirtualKeyId(ctx, userCred, agent) {
				keyId = ""
				agent.AiproxyVirtualKeyId = ""
			}
			rows[i].AiproxyVirtualKeyId = keyId
		}
	}

	return rows
}

func (mcp *SMCPAgent) GetLLMClientDriver() ILLMClient {
	return GetLLMClientDriver(api.LLMClientType(mcp.LLMDriver))
}

func (mcp *SMCPAgent) GetMcpServerUrl(ctx context.Context, userCred mcclient.TokenCredential) (string, error) {
	serverURL := mcp.McpServer
	if len(serverURL) == 0 {
		serverURL = options.Options.MCPServerURL
	}
	if err := utils.ValidateMCPServerURL(serverURL); err != nil {
		return "", err
	}
	return serverURL, nil
}

func (mcp *SMCPAgent) GetDetailsMcpTools(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject) (jsonutils.JSONObject, error) {
	// 创建 MCP 客户端
	timeout := time.Duration(options.Options.MCPAgentTimeout) * time.Second
	mcpServerUrl, err := mcp.GetMcpServerUrl(ctx, userCred)
	if err != nil {
		return nil, errors.Wrap(err, "GetMcpServerUrl")
	}
	mcpClient := utils.NewMCPClient(mcpServerUrl, timeout, userCred)

	// 获取工具列表
	tools, err := mcpClient.ListTools(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "list MCP tools")
	}

	return jsonutils.Marshal(tools), nil
}

func (mcp *SMCPAgent) GetDetailsToolRequest(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	input api.LLMToolRequestInput,
) (jsonutils.JSONObject, error) {
	// 创建 MCP 客户端
	timeout := time.Duration(options.Options.MCPAgentTimeout) * time.Second
	mcpServerUrl, err := mcp.GetMcpServerUrl(ctx, userCred)
	if err != nil {
		return nil, errors.Wrap(err, "GetMcpServerUrl")
	}
	mcpClient := utils.NewMCPClient(mcpServerUrl, timeout, userCred)
	defer mcpClient.Close()

	// 调用工具
	result, err := mcpClient.CallTool(ctx, input.ToolName, input.Arguments)
	if err != nil {
		return nil, errors.Wrapf(err, "call tool %s", input.ToolName)
	}

	return jsonutils.Marshal(result), nil
}

// func (mcp *SMCPAgent) GetDetailsChatTest(
// 	ctx context.Context,
// 	userCred mcclient.TokenCredential,
// 	input api.LLMChatTestInput,
// ) (jsonutils.JSONObject, error) {
// 	llmClient := mcp.GetLLMClientDriver()
// 	if llmClient == nil {
// 		return nil, errors.Error("failed to get LLM client driver")
// 	}

// 	message := llmClient.NewUserMessage(input.Message)

// 	result, err := llmClient.Chat(ctx, mcp, []ILLMChatMessage{message}, nil)
// 	if err != nil {
// 		return nil, errors.Wrap(err, "chat with LLM")
// 	}

// 	return jsonutils.Marshal(result), nil
// }

func (mcp *SMCPAgent) PerformChatStream(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.LLMMCPAgentRequestInput,
) (jsonutils.JSONObject, error) {
	appParams := appsrv.AppContextGetParams(ctx)
	if appParams == nil {
		return nil, errors.Error("failed to get app params")
	}

	w := appParams.Response
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Content-Encoding", "identity")
	appParams.OverrideResponseBodyWrapper = true

	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	} else {
		return nil, errors.Error("Streaming unsupported!")
	}

	// 立刻推一条注释帧，避免 ListTools/首轮推理期间前端只看到「思考中」
	if _, err := fmt.Fprintf(w, ": connected\n\n"); err == nil {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}

	_, err := mcp.process(ctx, userCred, &input, func(content string) error {
		if len(content) == 0 {
			return nil
		}
		// 单个 SSE 事件：多行 content 用多条 data: 表示（前端按事件拼接为 \n）
		content = strings.ReplaceAll(content, "\r\n", "\n")
		content = strings.ReplaceAll(content, "\r", "\n")
		for _, line := range strings.Split(content, "\n") {
			if _, err := fmt.Fprintf(w, "data: %s\n", line); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(w, "\n"); err != nil {
			return err
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		return nil
	})

	if err != nil {
		// 单行推送，避免换行 JSON 被 SSE 截断；去掉冗长 wrap 前缀
		msg := friendlyChatStreamError(err)
		fmt.Fprintf(w, "data: Error: %s\n\n", msg)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}

	return nil, nil
}

// friendlyChatStreamError 面向用户的短错误文案（单行，适合 SSE）。
func friendlyChatStreamError(err error) string {
	if err == nil {
		return "未知错误"
	}
	msg := err.Error()
	// 去掉 "chat stream round N: " 包装，突出真正原因
	const wrap = "chat stream round "
	if i := strings.Index(msg, wrap); i >= 0 {
		rest := msg[i+len(wrap):]
		if j := strings.Index(rest, ": "); j >= 0 {
			msg = rest[j+2:]
		}
	}
	msg = strings.ReplaceAll(msg, "\r\n", " ")
	msg = strings.ReplaceAll(msg, "\n", " ")
	return strings.Join(strings.Fields(msg), " ")
}

// process 处理用户请求（多轮工具调用，直到模型不再发 tool_calls 或达到上限）
func (mcp *SMCPAgent) process(ctx context.Context, userCred mcclient.TokenCredential, req *api.LLMMCPAgentRequestInput, onStream func(string) error) (*api.MCPAgentResponse, error) {
	if strings.TrimSpace(mcp.AiproxyRoutingId) == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent has no aiproxy_routing_id; update the agent to bind an AI gateway routing rule")
	}
	if strings.TrimSpace(mcp.AiproxyVirtualKeyId) == "" {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent has no aiproxy_virtual_key_id; update the agent to bind an AI gateway API key")
	}
	mcpServerUrl, err := mcp.GetMcpServerUrl(ctx, userCred)
	if err != nil {
		return nil, errors.Wrap(err, "GetMcpServerUrl")
	}
	mcpClient := utils.NewMCPClient(mcpServerUrl, mcpToolCallTimeout(), userCred)
	defer mcpClient.Close()
	mcpTools, err := mcpClient.ListTools(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "list MCP tools")
	}
	log.Infof("Got %d tools from MCP Server", len(mcpTools))
	if onStream != nil {
		_ = onStream("正在准备…\n")
	}

	llmClient := mcp.GetLLMClientDriver()
	if llmClient == nil {
		return nil, errors.Error("failed to get LLM client driver")
	}
	tools := llmClient.ConvertMCPTools(mcpTools)

	messages := make([]ILLMChatMessage, 0)
	messages = append(messages, llmClient.NewSystemMessage(buildSystemPrompt()))
	if len(req.History) > 0 {
		messages = append(messages, processHistoryMessages(
			req.History,
			llmClient,
			options.Options.MCPAgentUserCharLimit,
			options.Options.MCPAgentAssistantCharLimit,
		)...)
	}
	messages = append(messages, llmClient.NewUserMessage(req.Message))

	maxRounds := options.Options.MCPAgentMaxToolRounds
	if maxRounds <= 0 {
		maxRounds = 8
	}

	var toolCallRecords []api.MCPAgentToolCallRecord
	var finalAnswer strings.Builder
	nudged := false
	resourceOp := looksLikeResourceOperation(req.Message)
	labels := newProgressLabelCache()

	for round := 1; round <= maxRounds; round++ {
		log.Infof("MCP agent tool round %d/%d", round, maxRounds)

		type accumToolCall struct {
			Id           string
			Name         string
			RawArguments strings.Builder
		}
		accToolCalls := make(map[int]*accumToolCall)
		var accumulatedContent strings.Builder
		var accumulatedReasoning strings.Builder
		hasToolCalls := false
		// 首轮资源操作可能被 nudge：先不流式，避免把「计划文案」推给用户
		optimisticStream := !(round == 1 && resourceOp && !nudged && len(tools) > 0)
		streamedAnswer := false

		// 有 tool_calls 时不推送中间文案；纯文本最终答复边生成边推送
		err = llmClient.ChatStream(ctx, mcp, messages, tools, func(chunk ILLMChatResponse) error {
			if chunk.HasToolCalls() {
				hasToolCalls = true
				for _, tc := range chunk.GetToolCalls() {
					idx := tc.GetIndex()
					if _, exists := accToolCalls[idx]; !exists {
						accToolCalls[idx] = &accumToolCall{Id: tc.GetId()}
					}
					atc := accToolCalls[idx]
					if id := tc.GetId(); id != "" {
						atc.Id = id
					}
					if name := tc.GetFunction().GetName(); name != "" {
						atc.Name = name
					}
					if args := tc.GetFunction().GetRawArguments(); args != "" {
						atc.RawArguments.WriteString(args)
					}
				}
			}
			if r := chunk.GetReasoningContent(); len(r) > 0 {
				accumulatedReasoning.WriteString(r)
			}
			if content := chunk.GetContent(); len(content) > 0 {
				accumulatedContent.WriteString(content)
				// 尚未出现 tool_calls 时按 token 增量推送，避免最终结果整段一次性返回
				if onStream != nil && optimisticStream && !hasToolCalls {
					streamedAnswer = true
					if err := onStream(content); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, errors.Wrapf(err, "chat stream round %d", round)
		}

		if !hasToolCalls {
			answer := accumulatedContent.String()
			// 首轮对资源操作却不调工具：强制再试一轮，要求发 tool_calls
			if round == 1 && resourceOp && !nudged && len(tools) > 0 {
				nudged = true
				log.Warningf("MCP agent round1 returned no tool_calls for resource op; nudging model")
				if answer != "" {
					messages = append(messages, llmClient.NewAssistantMessage(answer))
				}
				messages = append(messages, llmClient.NewUserMessage(
					"请立刻调用合适的 climc_* 工具完成我的请求，不要只描述计划或编造查询结果。若要创建虚拟机，请从 climc_cloud_region_list 开始连续调用直到 climc_server_create。",
				))
				continue
			}
			// 未走增量推送时的兜底（例如首轮 nudge 关闭了 optimisticStream）
			if onStream != nil && !streamedAnswer && answer != "" {
				if err := onStream(answer); err != nil {
					return nil, err
				}
			}
			finalAnswer.WriteString(answer)
			return &api.MCPAgentResponse{
				Success:   true,
				Answer:    finalAnswer.String(),
				ToolCalls: toolCallRecords,
			}, nil
		}

		toolCalls := make([]ILLMToolCall, 0)
		maxIdx := -1
		for idx := range accToolCalls {
			if idx > maxIdx {
				maxIdx = idx
			}
		}
		for i := 0; i <= maxIdx; i++ {
			atc, ok := accToolCalls[i]
			if !ok {
				continue
			}
			args := make(map[string]interface{})
			rawArgs := atc.RawArguments.String()
			if len(rawArgs) > 0 {
				if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
					log.Errorf("Failed to unmarshal arguments for tool %s: %v. Raw: %s", atc.Name, err, rawArgs)
					args = make(map[string]interface{})
				}
			}
			toolCalls = append(toolCalls, &SLLMToolCall{
				Id: atc.Id,
				Function: SLLMFunctionCall{
					Name:      atc.Name,
					Arguments: args,
				},
			})
		}
		log.Infof("Round %d got %d tool calls", round, len(toolCalls))

		records, toolMessages, err := processToolCalls(ctx, toolCalls, accumulatedReasoning.String(), accumulatedContent.String(), mcpClient, llmClient, onStream, labels)
		if err != nil {
			return nil, errors.Wrap(err, "process tool calls")
		}
		toolCallRecords = append(toolCallRecords, records...)
		messages = append(messages, toolMessages...)
	}

	// 工具轮次用尽后，再给模型一轮纯文本总结（不再传 tools），避免只回“达到上限”而不解释最后一次工具错误
	log.Infof("MCP agent tool rounds exhausted (%d); requesting final summary without tools", maxRounds)
	messages = append(messages, llmClient.NewUserMessage(
		"工具调用轮次已用尽。请根据上述工具返回结果，用中文向用户总结成功或失败原因；若创建失败请说明关键错误（如 sched_fail）与建议，不要再调用工具。",
	))
	var summary strings.Builder
	err = llmClient.ChatStream(ctx, mcp, messages, nil, func(chunk ILLMChatResponse) error {
		if content := chunk.GetContent(); len(content) > 0 {
			summary.WriteString(content)
			if onStream != nil {
				return onStream(content)
			}
		}
		return nil
	})
	if err != nil {
		log.Warningf("MCP agent final summary failed: %v", err)
		msg := fmt.Sprintf("已达到最大工具调用轮次(%d)，请根据已有结果继续或缩小请求范围。", maxRounds)
		if onStream != nil {
			_ = onStream(msg)
		}
		return &api.MCPAgentResponse{
			Success:   true,
			Answer:    msg,
			ToolCalls: toolCallRecords,
		}, nil
	}
	answer := strings.TrimSpace(summary.String())
	if answer == "" {
		answer = fmt.Sprintf("已达到最大工具调用轮次(%d)，请根据已有结果继续或缩小请求范围。", maxRounds)
		if onStream != nil {
			_ = onStream(answer)
		}
	}
	return &api.MCPAgentResponse{
		Success:   true,
		Answer:    answer,
		ToolCalls: toolCallRecords,
	}, nil
}

func looksLikeResourceOperation(msg string) bool {
	m := strings.ToLower(msg)
	keys := []string{
		"创建", "查询", "列出", "列表", "启动", "停止", "重启", "删除", "销毁",
		"虚拟机", "主机", "镜像", "网络", "区域", "套餐", "规格", "密码",
		"create", "list", "start", "stop", "restart", "delete", "server", "vm",
	}
	for _, k := range keys {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

// buildSystemPrompt 构建系统提示词（平台名来自 BaseOptions.PlatformName，支持热更新）
func buildSystemPrompt() string {
	return fmt.Sprintf(api.MCP_AGENT_SYSTEM_PROMPT, options.ResolvedPlatformName())
}

func processHistoryMessages(
	history []api.MCPAgentChatMessage,
	llmClient ILLMClient,
	maxUserChars int,
	maxAssistantChars int,
) []ILLMChatMessage {
	if len(history) == 0 {
		return []ILLMChatMessage{}
	}

	var userChars, assistantChars int
	processedMessages := make([]ILLMChatMessage, 0)

	// 从最新的消息开始遍历，保留最新消息，丢弃最旧消息
	for i := len(history) - 1; i >= 0; i-- {
		msg := history[i]
		msgChars := len(msg.Content)

		switch msg.Role {
		case "user":
			if userChars+msgChars > maxUserChars {
				break
			}
			userChars += msgChars
			processedMessages = append(processedMessages, llmClient.NewUserMessage(msg.Content))
		case "assistant":
			if assistantChars+msgChars > maxAssistantChars {
				break
			}
			assistantChars += msgChars

			if len(msg.Content) > 0 {
				processedMessages = append(processedMessages, llmClient.NewAssistantMessage(msg.Content))
			}
		}
	}

	for i, j := 0, len(processedMessages)-1; i < j; i, j = i+1, j-1 {
		processedMessages[i], processedMessages[j] = processedMessages[j], processedMessages[i]
	}

	return processedMessages
}

// processToolCalls 处理工具调用
func processToolCalls(
	ctx context.Context,
	toolCalls []ILLMToolCall,
	reasoningContent, content string,
	mcpClient *utils.MCPClient,
	llmClient ILLMClient,
	onStream func(string) error,
	labels *progressLabelCache,
) ([]api.MCPAgentToolCallRecord, []ILLMChatMessage, error) {
	toolCallRecords := make([]api.MCPAgentToolCallRecord, 0)
	messagesToAdd := make([]ILLMChatMessage, 0)

	// 使用带 reasoning_content 的 assistant 消息，满足 DeepSeek thinking mode + tool calls 要求
	messagesToAdd = append(messagesToAdd, llmClient.NewAssistantMessageWithToolCallsAndReasoning(reasoningContent, content, toolCalls))

	// 执行每个工具调用
	for _, tc := range toolCalls {
		fc := tc.GetFunction()
		toolName := fc.GetName()
		arguments := fc.GetArguments()

		if arguments == nil {
			arguments = make(map[string]interface{})
		}

		log.Infof("Calling tool: %s", toolName)

		// 独立超时 + WithoutCancel：避免父请求短 deadline（如 60s）掐断公有云 create 等待
		toolCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpToolCallTimeout())
		result, err := mcpClient.CallTool(toolCtx, toolName, arguments)
		cancel()
		resultText := utils.FormatToolResult(toolName, result, err)
		log.Infoln("Get result from mcp query", resultText)

		toolCallRecords = append(toolCallRecords, api.MCPAgentToolCallRecord{
			Id:        tc.GetId(),
			ToolName:  toolName,
			Arguments: arguments,
			Result:    resultText,
		})

		labels.rememberFromTool(toolName, resultText)

		// 向用户流式展示资源选择/查询摘要，而不是工具名
		if onStream != nil {
			if progress := summarizeToolProgress(toolName, arguments, resultText, labels); progress != "" {
				_ = onStream(progress)
			}
		}

		// 将工具执行结果加入历史
		messagesToAdd = append(messagesToAdd, llmClient.NewToolMessage(tc.GetId(), toolName, resultText))
	}

	return toolCallRecords, messagesToAdd, nil
}
