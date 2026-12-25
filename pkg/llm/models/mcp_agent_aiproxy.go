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
	"os"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/util/httputils"

	"yunion.io/x/onecloud/pkg/apis"
	identityapi "yunion.io/x/onecloud/pkg/apis/identity"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/llm/options"
	"yunion.io/x/onecloud/pkg/llm/utils"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/mcclient/auth"
	apmodules "yunion.io/x/onecloud/pkg/mcclient/modules/aiproxy"
)

func aiproxyUserSession(ctx context.Context, userCred mcclient.TokenCredential) *mcclient.ClientSession {
	if userCred == nil {
		return nil
	}
	return auth.GetSession(ctx, userCred, options.Options.Region)
}

func jsonResourceProjectId(obj jsonutils.JSONObject) string {
	if obj == nil {
		return ""
	}
	for _, key := range []string{"tenant_id", "project_id"} {
		if v, _ := obj.GetString(key); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func jsonResourceRevoked(obj jsonutils.JSONObject) bool {
	if obj == nil || !obj.Contains("revoked_at") {
		return false
	}
	v, err := obj.GetString("revoked_at")
	if err != nil {
		return false
	}
	v = strings.TrimSpace(v)
	return v != "" && !strings.HasPrefix(v, "0001-01-01")
}

func virtualKeyFromRevealResponse(resp jsonutils.JSONObject) string {
	if resp == nil {
		return ""
	}
	if key, _ := resp.GetString("virtual_key"); strings.TrimSpace(key) != "" {
		return strings.TrimSpace(key)
	}
	if nested, err := resp.Get("ai_virtual_key"); err == nil {
		if key, _ := nested.GetString("virtual_key"); strings.TrimSpace(key) != "" {
			return strings.TrimSpace(key)
		}
	}
	return ""
}

func appendGatewayURL(dst []string, raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return dst
	}
	for _, existing := range dst {
		if existing == raw {
			return dst
		}
	}
	return append(dst, raw)
}

func collectAiproxyGatewayURLs(ctx context.Context) ([]string, error) {
	urls := make([]string, 0)
	if env := strings.TrimSpace(os.Getenv("AIPROXY_URL")); env != "" {
		urls = appendGatewayURL(urls, env)
	}

	session := aiproxyAdminSession(ctx)
	if session == nil {
		if len(urls) == 0 {
			return nil, errors.Wrap(httperrors.ErrInvalidStatus, "aiproxy admin session is nil")
		}
		return urls, nil
	}

	for _, service := range []string{apis.SERVICE_TYPE_AIPROXY, "apigateway"} {
		for _, iface := range []string{
			identityapi.EndpointInterfaceInternal,
			identityapi.EndpointInterfacePublic,
			identityapi.EndpointInterfaceAdmin,
			identityapi.EndpointInterfaceApigateway,
			"",
		} {
			found, err := session.GetServiceURLs(service, iface, httputils.GET)
			if err != nil {
				continue
			}
			for _, u := range found {
				urls = appendGatewayURL(urls, u)
			}
		}
	}

	rows, err := listAiproxyResources(session, &apmodules.AiProxyNodes, jsonutils.NewDict())
	if err == nil {
		for _, row := range rows {
			if addr, _ := row.GetString("access_address"); strings.TrimSpace(addr) != "" {
				urls = appendGatewayURL(urls, addr)
			}
			if addr, _ := row.GetString("address"); strings.TrimSpace(addr) != "" {
				urls = appendGatewayURL(urls, addr)
			}
		}
	}

	if len(urls) == 0 {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "cannot resolve AI gateway address")
	}
	return urls, nil
}

func validateMCPAgentLLMURL(ctx context.Context, llmURL string) error {
	allowed, err := collectAiproxyGatewayURLs(ctx)
	if err != nil {
		return err
	}
	if err := utils.ValidateLLMURLAgainstGateway(llmURL, allowed); err != nil {
		return httperrors.NewInputParameterError("%s", err.Error())
	}
	return nil
}

func fetchAiproxyVirtualKey(session *mcclient.ClientSession, id string) (jsonutils.JSONObject, error) {
	if session == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "aiproxy session is nil")
	}
	resp, err := apmodules.AiVirtualKeys.Get(session, id, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "get ai_virtual_key %s", id)
	}
	return resp, nil
}

func fetchAiproxyRouting(session *mcclient.ClientSession, id string) (jsonutils.JSONObject, error) {
	if session == nil {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "aiproxy session is nil")
	}
	resp, err := apmodules.AiRoutings.Get(session, id, nil)
	if err != nil {
		return nil, errors.Wrapf(err, "get ai_routing %s", id)
	}
	return resp, nil
}

// validateCallerCanBindAiproxyResources checks the caller can read the key/routing
// and that both belong to the agent project.
func validateCallerCanBindAiproxyResources(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	projectId string,
	routingId string,
	virtualKeyId string,
) error {
	session := aiproxyUserSession(ctx, userCred)
	if session == nil {
		return errors.Wrap(httperrors.ErrForbidden, "missing user session")
	}

	if routingId != "" {
		routing, err := fetchAiproxyRouting(session, routingId)
		if err != nil {
			return httperrors.NewForbiddenError("cannot access aiproxy_routing_id")
		}
		if projectId != "" {
			if got := jsonResourceProjectId(routing); got != "" && got != projectId {
				return httperrors.NewForbiddenError("aiproxy_routing_id belongs to another project")
			}
		}
	}

	if virtualKeyId != "" {
		key, err := fetchAiproxyVirtualKey(session, virtualKeyId)
		if err != nil {
			return httperrors.NewForbiddenError("cannot access aiproxy_virtual_key_id")
		}
		if jsonResourceRevoked(key) {
			return httperrors.NewForbiddenError("aiproxy_virtual_key_id is revoked")
		}
		if projectId != "" {
			if got := jsonResourceProjectId(key); got != "" && got != projectId {
				return httperrors.NewForbiddenError("aiproxy_virtual_key_id belongs to another project")
			}
		}
	}
	return nil
}

func (mcp *SMCPAgent) validateBoundAiproxyResources(ctx context.Context) error {
	session := aiproxyAdminSession(ctx)
	if session == nil {
		return errors.Wrap(httperrors.ErrInvalidStatus, "aiproxy admin session is nil")
	}

	routingId := strings.TrimSpace(mcp.AiproxyRoutingId)
	if routingId == "" {
		return errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent has no aiproxy_routing_id; update the agent to bind an AI gateway routing rule")
	}
	routing, err := fetchAiproxyRouting(session, routingId)
	if err != nil {
		return errors.Wrapf(err, "get ai_routing %s", routingId)
	}
	if got := jsonResourceProjectId(routing); got != "" && mcp.ProjectId != "" && got != mcp.ProjectId {
		return errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent aiproxy_routing_id is not owned by the agent project")
	}

	keyId := strings.TrimSpace(mcp.AiproxyVirtualKeyId)
	if keyId == "" {
		return errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent has no aiproxy_virtual_key_id; update the agent to bind an AI gateway API key")
	}
	key, err := fetchAiproxyVirtualKey(session, keyId)
	if err != nil {
		return errors.Wrapf(err, "get ai_virtual_key %s", keyId)
	}
	if jsonResourceRevoked(key) {
		return errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent aiproxy_virtual_key_id is revoked")
	}
	if got := jsonResourceProjectId(key); got != "" && mcp.ProjectId != "" && got != mcp.ProjectId {
		return errors.Wrap(httperrors.ErrInvalidStatus, "mcp agent aiproxy_virtual_key_id is not owned by the agent project")
	}
	return nil
}

func (mcp *SMCPAgent) ValidateLLMGatewayURL(ctx context.Context) error {
	return validateMCPAgentLLMURL(ctx, mcp.LLMUrl)
}

func mcpAgentCanViewVirtualKeyId(ctx context.Context, userCred mcclient.TokenCredential, mcp *SMCPAgent) bool {
	if userCred == nil || mcp == nil {
		return false
	}
	if mcp.IsOwner(userCred) {
		return true
	}
	return db.IsAdminAllowGet(ctx, userCred, mcp)
}
