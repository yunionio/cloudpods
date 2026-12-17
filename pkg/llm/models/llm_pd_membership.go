package models

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
)

type pdWorkerEntry struct {
	URL        string `json:"url"`
	WorkerType string `json:"worker_type"`
	ID         string `json:"id"`
	ModelID    string `json:"model_id"`
}

type pdWorkersResponse struct {
	Workers []pdWorkerEntry `json:"workers"`
}

// ReconcileRouterMembership syncs the router's /workers registry with running
// prefill/decode instances (GPUStack pd_membership.reconcile semantics).
func ReconcileRouterMembership(ctx context.Context, deploy *SLLMDeployment) error {
	if deploy == nil || !deploy.IsPDEnabled() {
		return nil
	}

	router, prefills, decodes, err := listPDRoleInstances(deploy.Id)
	if err != nil {
		return errors.Wrap(err, "list PD instances")
	}
	if router == nil || router.Status != api.LLM_STATUS_RUNNING || strings.TrimSpace(router.LLMIp) == "" {
		_ = updatePDMembershipStatus(deploy, api.LLM_PD_MEMBERSHIP_PENDING)
		return nil
	}

	baseURL, err := routerBaseURL(ctx, router)
	if err != nil {
		_ = updatePDMembershipStatus(deploy, api.LLM_PD_MEMBERSHIP_FAILED)
		return errors.Wrap(err, "router base url")
	}

	desired := map[string]string{}
	for _, llm := range prefills {
		if !llm.IsPDEngineEndpoint() || llm.Status != api.LLM_STATUS_RUNNING || strings.TrimSpace(llm.LLMIp) == "" {
			continue
		}
		desired[peerURL(llm.LLMIp)] = api.LLM_PD_ROLE_PREFILL
	}
	for _, llm := range decodes {
		if !llm.IsPDEngineEndpoint() || llm.Status != api.LLM_STATUS_RUNNING || strings.TrimSpace(llm.LLMIp) == "" {
			continue
		}
		desired[peerURL(llm.LLMIp)] = api.LLM_PD_ROLE_DECODE
	}
	if len(desired) == 0 {
		_ = updatePDMembershipStatus(deploy, api.LLM_PD_MEMBERSHIP_PENDING)
		return nil
	}

	client := &http.Client{Timeout: 10 * time.Second}
	current, err := pdReadWorkersRetry(ctx, client, baseURL)
	if err != nil {
		_ = updatePDMembershipStatus(deploy, api.LLM_PD_MEMBERSHIP_FAILED)
		return errors.Wrap(err, "GET /workers")
	}

	currentByURL := map[string]pdWorkerEntry{}
	for _, w := range current {
		u := strings.TrimRight(strings.TrimSpace(w.URL), "/")
		if u != "" {
			currentByURL[u] = w
		}
	}

	modelName := pdWorkerModelID(deploy.Name, pdServedModelID(append(append([]*SLLM{}, prefills...), decodes...)))
	for wantURL, role := range desired {
		if cur, ok := currentByURL[wantURL]; ok && pdWorkerMatches(cur, role, modelName) {
			continue
		} else if ok {
			id := cur.ID
			if id == "" {
				id = wantURL
			}
			if err := pdRemoveWorker(ctx, client, baseURL, id); err != nil {
				log.Warningf("PD membership replace %s: %s", id, err)
			}
		}
		if err := pdAddWorker(ctx, client, baseURL, wantURL, role, modelName); err != nil {
			log.Warningf("PD membership add %s (%s): %s", wantURL, role, err)
		}
	}
	for haveURL, w := range currentByURL {
		if _, ok := desired[haveURL]; ok {
			continue
		}
		id := w.ID
		if id == "" {
			id = haveURL
		}
		if err := pdRemoveWorker(ctx, client, baseURL, id); err != nil {
			log.Warningf("PD membership remove %s: %s", id, err)
		}
	}

	final, err := pdReadWorkers(ctx, client, baseURL)
	if err != nil {
		_ = updatePDMembershipStatus(deploy, api.LLM_PD_MEMBERSHIP_FAILED)
		return errors.Wrap(err, "readback GET /workers")
	}
	finalSet := map[string]struct{}{}
	for _, w := range final {
		finalSet[strings.TrimRight(strings.TrimSpace(w.URL), "/")] = struct{}{}
	}
	missing := 0
	for u := range desired {
		if _, ok := finalSet[u]; !ok {
			missing++
		}
	}
	status := api.LLM_PD_MEMBERSHIP_SYNCED
	if missing > 0 {
		if missing == len(desired) {
			status = api.LLM_PD_MEMBERSHIP_FAILED
		} else {
			status = api.LLM_PD_MEMBERSHIP_PARTIAL
		}
	}
	return updatePDMembershipStatus(deploy, status)
}

func updatePDMembershipStatus(deploy *SLLMDeployment, status string) error {
	if deploy.PDMembershipStatus == status {
		return nil
	}
	_, err := db.Update(deploy, func() error {
		deploy.PDMembershipStatus = status
		return nil
	})
	return err
}

func listPDRoleInstances(deploymentId string) (router *SLLM, prefills []*SLLM, decodes []*SLLM, err error) {
	q := GetLLMManager().Query().Equals("llm_deployment_id", deploymentId)
	var rows []SLLM
	if err = db.FetchModelObjects(GetLLMManager(), q, &rows); err != nil {
		return nil, nil, nil, err
	}
	for i := range rows {
		llm := &rows[i]
		switch llm.GetPDRole() {
		case api.LLM_PD_ROLE_ROUTER:
			router = llm
		case api.LLM_PD_ROLE_PREFILL:
			prefills = append(prefills, llm)
		case api.LLM_PD_ROLE_DECODE:
			decodes = append(decodes, llm)
		}
	}
	return router, prefills, decodes, nil
}

func peerURL(ip string) string {
	return "http://" + net.JoinHostPort(strings.TrimSpace(ip), strconv.Itoa(api.LLM_VLLM_DEFAULT_PORT))
}

// pdWorkerModelID is the OpenAI model id stored on the router. It has to be
// the name the engine serves; the deployment name is only a fallback.
func pdWorkerModelID(deploymentName, servedModel string) string {
	if id := strings.TrimSpace(servedModel); id != "" {
		return id
	}
	return strings.TrimSpace(deploymentName)
}

func pdServedModelID(engines []*SLLM) string {
	for _, llm := range engines {
		if llm == nil || !llm.IsPDEngineEndpoint() {
			continue
		}
		if key := servedModelIDForLLM(llm); key != "" {
			return key
		}
	}
	return ""
}

func servedModelIDForLLM(llm *SLLM) string {
	if llm == nil {
		return ""
	}
	if strings.TrimSpace(llm.LLMSkuId) != "" {
		if sku, err := llm.GetLLMSku(""); err == nil && sku != nil {
			if key := llmMetricsServedModel(llm, sku); key != "" {
				return key
			}
		}
	}
	return servedModelIDFromSpec(llm.LLMSpec)
}

func servedModelIDFromSpec(spec *api.LLMSpec) string {
	if spec == nil {
		return ""
	}
	preferred := ""
	if spec.Vllm != nil {
		preferred = spec.Vllm.PreferredModel
	}
	if preferred == "" && spec.SGLang != nil {
		preferred = spec.SGLang.PreferredModel
	}
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		return ""
	}
	return path.Base(preferred)
}

func pdWorkerMatches(w pdWorkerEntry, role, modelID string) bool {
	if !strings.EqualFold(strings.TrimSpace(w.WorkerType), strings.TrimSpace(role)) {
		return false
	}
	return strings.TrimSpace(w.ModelID) == strings.TrimSpace(modelID)
}

// pdReadWorkersRetry covers the window where the router process is up but the
// host port mapping is not accepting connections yet.
func pdReadWorkersRetry(ctx context.Context, client *http.Client, baseURL string) ([]pdWorkerEntry, error) {
	const attempts = 8
	var last error
	for attempt := 0; attempt < attempts; attempt++ {
		workers, err := pdReadWorkers(ctx, client, baseURL)
		if err == nil {
			return workers, nil
		}
		last = err
		if attempt+1 == attempts {
			break
		}
		timer := time.NewTimer(3 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, last
}

func routerBaseURL(ctx context.Context, router *SLLM) (string, error) {
	info, err := router.GetLLMAccessUrlInfo(ctx, nil, jsonutils.NewDict())
	if err == nil && info != nil {
		for _, candidate := range []string{info.InternalUrl, info.PublicUrl, info.LoginUrl} {
			u := strings.TrimRight(strings.TrimSpace(candidate), "/")
			if u != "" {
				return u, nil
			}
		}
	}
	ip := strings.TrimSpace(router.LLMIp)
	if ip == "" {
		return "", errors.Error("router has empty LLMIp")
	}
	return "http://" + net.JoinHostPort(ip, strconv.Itoa(api.LLM_VLLM_DEFAULT_PORT)), nil
}

func pdReadWorkers(ctx context.Context, client *http.Client, baseURL string) ([]pdWorkerEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/workers", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET /workers status %d: %s", resp.StatusCode, string(body))
	}
	var out pdWorkersResponse
	if err := json.Unmarshal(body, &out); err != nil {
		// Some builds return a bare list.
		var list []pdWorkerEntry
		if err2 := json.Unmarshal(body, &list); err2 != nil {
			return nil, err
		}
		return list, nil
	}
	return out.Workers, nil
}

func pdAddWorker(ctx context.Context, client *http.Client, baseURL, workerURL, role, modelID string) error {
	payload := map[string]string{
		"url":         workerURL,
		"worker_type": role,
		"model_id":    modelID,
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/workers", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST /workers status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

func pdRemoveWorker(ctx context.Context, client *http.Client, baseURL, id string) error {
	u := baseURL + "/workers/" + url.PathEscape(id)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, u, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("DELETE /workers status %d: %s", resp.StatusCode, string(body))
	}
	return nil
}
