package llm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"

	computeapi "yunion.io/x/onecloud/pkg/apis/compute"
	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/llm/models"
	"yunion.io/x/onecloud/pkg/llm/scheduler"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// LLMPDGroupCreateTask creates one PD disaggregation group:
// prefill×N + decode×M (each unit may itself be multi-host) → router×1 → membership.
type LLMPDGroupCreateTask struct {
	taskman.STask
}

func init() {
	taskman.RegisterTask(LLMPDGroupCreateTask{})
}

func (task *LLMPDGroupCreateTask) taskFailed(ctx context.Context, deploy *models.SLLMDeployment, err error) {
	log.Errorf("LLMPDGroupCreateTask failed for %s: %s", deploy.Name, err)
	reason := models.NormalizeLLMFailureReason(err.Error())
	if reason == "" {
		reason = err.Error()
	}
	db.OpsLog.LogEvent(deploy, db.ACT_CREATE, reason, task.UserCred)
	models.RecordDeploymentGroupFailure(ctx, task.UserCred, deploy, err)
	_, _ = db.Update(deploy, func() error {
		deploy.PDMembershipStatus = api.LLM_PD_MEMBERSHIP_FAILED
		return nil
	})
	task.SetStageFailed(ctx, jsonutils.NewString(reason))
}

func (task *LLMPDGroupCreateTask) OnInit(ctx context.Context, obj db.IStandaloneModel, body jsonutils.JSONObject) {
	deploy := obj.(*models.SLLMDeployment)
	cfg := deploy.GetPDConfig()
	if !cfg.IsEnabled() {
		task.taskFailed(ctx, deploy, errors.Error("deployment has no enabled pd_config"))
		return
	}
	cfg.Normalize()

	skuObj, err := models.GetLLMSkuManager().FetchById(deploy.LLMSkuId)
	if err != nil {
		task.taskFailed(ctx, deploy, errors.Wrap(err, "fetch sku"))
		return
	}
	sku := skuObj.(*models.SLLMSku)
	if deploy.Nets == nil || len(*deploy.Nets) == 0 {
		task.taskFailed(ctx, deploy, errors.Error("deployment has no nets template"))
		return
	}

	llmSpec, err := models.BuildDeploymentResolvedGpuMemoryLLMSpec(ctx, task.UserCred, deploy, sku)
	if err != nil {
		task.taskFailed(ctx, deploy, errors.Wrap(err, "resolve GPU memory utilization"))
		return
	}

	reserved := make(map[string]int)
	hostRoles := map[string]map[string]bool{}
	endpointIds := make([]string, 0, cfg.Prefill.Replicas+cfg.Decode.Replicas)
	nextGroup := 0

	for i := 0; i < cfg.Prefill.Replicas; i++ {
		leader, err := task.createPDEngineUnit(ctx, deploy, sku, llmSpec, api.LLM_PD_ROLE_PREFILL, i, &nextGroup, reserved, hostRoles)
		if err != nil {
			task.taskFailed(ctx, deploy, errors.Wrapf(err, "create prefill unit %d", i))
			return
		}
		endpointIds = append(endpointIds, leader.Id)
	}
	for i := 0; i < cfg.Decode.Replicas; i++ {
		leader, err := task.createPDEngineUnit(ctx, deploy, sku, llmSpec, api.LLM_PD_ROLE_DECODE, i, &nextGroup, reserved, hostRoles)
		if err != nil {
			task.taskFailed(ctx, deploy, errors.Wrapf(err, "create decode unit %d", i))
			return
		}
		endpointIds = append(endpointIds, leader.Id)
	}

	if err := task.persistPDIds(endpointIds, ""); err != nil {
		log.Warningf("persist pd engine ids: %s", err)
	}

	routerName := pdInstanceName(deploy.Name, api.LLM_PD_ROLE_ROUTER, 0)
	routerPrefer := models.SelectPreferHostForInstanceIndex(deploy.PreferHosts, 0)
	routerInput := buildPDMemberCreateInput(deploy, sku, api.LLM_PD_ROLE_ROUTER, routerPrefer, true)
	router, err := createLLMInstanceSync(ctx, task.UserCred, routerName, routerInput)
	if err != nil {
		task.taskFailed(ctx, deploy, errors.Wrapf(err, "create router %s", routerName))
		return
	}
	if err := task.persistPDIds(endpointIds, router.Id); err != nil {
		log.Warningf("persist pd router id: %s", err)
	}
	if err := waitLLMRunningWithIP(ctx, task.UserCred, router, 600); err != nil {
		task.taskFailed(ctx, deploy, errors.Wrap(err, "wait router ready"))
		return
	}

	_, _ = db.Update(deploy, func() error {
		deploy.PDMembershipStatus = api.LLM_PD_MEMBERSHIP_PENDING
		return nil
	})
	if err := models.ReconcileRouterMembership(ctx, deploy); err != nil {
		log.Warningf("initial PD membership reconcile for %s: %s", deploy.Name, err)
	}

	deploy.ResetReconcileFailures()
	task.SetStageComplete(ctx, nil)
}

func (task *LLMPDGroupCreateTask) createPDEngineUnit(
	ctx context.Context,
	deploy *models.SLLMDeployment,
	sku *models.SLLMSku,
	llmSpec *api.LLMSpec,
	role string,
	unitIndex int,
	nextGroup *int,
	reserved map[string]int,
	hostRoles map[string]map[string]bool,
) (*models.SLLM, error) {
	cfg := deploy.GetPDConfig()
	spec := cfg.Role(role)
	var roleBackend []string
	if len(spec.BackendParameters) > 0 {
		roleBackend = spec.BackendParameters
	}
	forceNNodes := deploy.EffectivePDRoleNnodes(role)

	plan, err := planPDRoleUnit(ctx, task.UserCred, deploy, sku, spec, role, unitIndex, reserved, hostRoles, forceNNodes, roleBackend)
	if err != nil {
		return nil, errors.Wrap(err, "plan PD role unit")
	}
	models.ReservePlanGPUs(reserved, plan)
	notePDRoleHosts(hostRoles, role, plan)

	if !plan.Distributed || len(plan.Members) < 2 {
		name := pdInstanceName(deploy.Name, role, unitIndex)
		prefer := ""
		var devices *api.Devices
		if len(plan.Members) > 0 {
			prefer = plan.Members[0].HostId
			if len(plan.Members[0].Devices) > 0 {
				devs := plan.Members[0].Devices
				devices = &devs
			}
		}
		if prefer == "" {
			prefer = models.SelectPreferHostForInstanceIndex(deploy.PreferHosts, unitIndex)
		}
		if role == api.LLM_PD_ROLE_PREFILL {
			if cfg := deploy.GetExtendedKVCache(); cfg != nil {
				if err := models.EnsureCacheServersOnHosts(ctx, task.UserCred, cfg.CacheServiceId, []string{prefer}); err != nil {
					return nil, err
				}
				if err := models.WaitForRunningCacheServerOnHost(ctx, cfg.CacheServiceId, prefer, models.CacheServerAttachWaitTimeout); err != nil {
					return nil, err
				}
			}
		}
		input := buildPDMemberCreateInput(deploy, sku, role, prefer, false)
		input.LLMSpec = llmSpec
		input.Devices = devices
		inst, err := createLLMInstanceSync(ctx, task.UserCred, name, input)
		if err != nil {
			return nil, err
		}
		if err := waitLLMRunningWithIP(ctx, task.UserCred, inst, 1800); err != nil {
			return nil, err
		}
		if err := models.RequireLLMOnPreferHosts(ctx, inst, models.GetDeploymentPreferHosts(deploy, sku)); err != nil {
			return nil, err
		}
		// Inventory already reflects this pod's GPUs; drop the soft reservation
		// so the next PD role is not double-charged on the same host.
		models.ReleasePlanGPUs(reserved, plan)
		return inst, nil
	}

	group := *nextGroup
	*nextGroup = group + 1
	if role == api.LLM_PD_ROLE_PREFILL {
		if cfg := deploy.GetExtendedKVCache(); cfg != nil {
			hostIds := make([]string, 0, len(plan.Members))
			for _, m := range plan.Members {
				hostIds = append(hostIds, m.HostId)
			}
			if err := models.EnsureCacheServersOnHosts(ctx, task.UserCred, cfg.CacheServiceId, hostIds); err != nil {
				return nil, err
			}
			for _, h := range hostIds {
				if err := models.WaitForRunningCacheServerOnHost(ctx, cfg.CacheServiceId, h, models.CacheServerAttachWaitTimeout); err != nil {
					return nil, err
				}
			}
		}
	}
	inst, err := task.createPDDistributedUnit(ctx, deploy, sku, llmSpec, role, unitIndex, group, plan)
	if err != nil {
		return nil, err
	}
	models.ReleasePlanGPUs(reserved, plan)
	return inst, nil
}

func (task *LLMPDGroupCreateTask) createPDDistributedUnit(
	ctx context.Context,
	deploy *models.SLLMDeployment,
	sku *models.SLLMSku,
	llmSpec *api.LLMSpec,
	role string,
	unitIndex, group int,
	plan *scheduler.ReplicaPlan,
) (*models.SLLM, error) {
	params := distributedGroupCreateParams{
		DeploymentId: deploy.Id,
		Group:        group,
		Plan:         plan,
		LLMSpec:      llmSpec,
	}

	leaderMember := plan.Members[0]
	leaderName := pdDistributedLeaderName(deploy.Name, role, unitIndex)
	leaderInput := buildDistributedMemberCreateInput(deploy, sku, params, leaderMember, "", api.LLM_DIST_ROLE_LEADER)
	models.PatchCreateInputEngine(&leaderInput, sku.LLMType, func(e *api.LLMEngineSpec) {
		e.PD.Role = role
	})
	leader, err := createLLMInstanceSync(ctx, task.UserCred, leaderName, leaderInput)
	if err != nil {
		return nil, errors.Wrapf(err, "create PD distributed leader %s", leaderName)
	}
	if err := waitLLMHasIP(ctx, leader, 600); err != nil {
		return nil, errors.Wrap(err, "wait PD leader IP")
	}
	leader, err = refetchLLM(leader.Id)
	if err != nil {
		return nil, err
	}

	masterAddr, masterPort, dpRPCPort, err := resolveDistributedLeaderAddress(ctx, deploy, sku, params, leader)
	if err != nil {
		return nil, err
	}

	followers := make([]*models.SLLM, 0, len(plan.Members)-1)
	for _, member := range plan.Members[1:] {
		fname := pdDistributedFollowerName(deploy.Name, role, unitIndex, member.Rank)
		fInput := buildDistributedMemberCreateInput(deploy, sku, params, member, leader.Id, api.LLM_DIST_ROLE_FOLLOWER)
		models.PatchCreateInputEngine(&fInput, sku.LLMType, func(e *api.LLMEngineSpec) {
			e.PD.Role = role
			e.Dist.MasterAddr = masterAddr
			e.Dist.MasterPort = masterPort
			e.Dist.DPRPCPort = dpRPCPort
		})
		follower, err := createLLMInstanceSync(ctx, task.UserCred, fname, fInput)
		if err != nil {
			return nil, errors.Wrapf(err, "create PD follower %s", fname)
		}
		followers = append(followers, follower)
	}

	if err := leader.StartStartTask(ctx, task.UserCred, ""); err != nil {
		return nil, errors.Wrap(err, "start PD leader")
	}
	if err := waitLLMRunningWithIP(ctx, task.UserCred, leader, 1800); err != nil {
		return nil, errors.Wrap(err, "wait PD leader running")
	}
	allowed := models.GetDeploymentPreferHosts(deploy, sku)
	if err := models.RequireLLMOnPreferHosts(ctx, leader, allowed); err != nil {
		return nil, err
	}
	for _, f := range followers {
		if err := f.StartStartTask(ctx, task.UserCred, ""); err != nil {
			return nil, errors.Wrapf(err, "start PD follower %s", f.Id)
		}
		if err := waitLLMRunningWithIP(ctx, task.UserCred, f, 1800); err != nil {
			return nil, errors.Wrapf(err, "wait PD follower %s", f.Id)
		}
		if err := models.RequireLLMOnPreferHosts(ctx, f, allowed); err != nil {
			return nil, err
		}
	}
	return leader, nil
}

func (task *LLMPDGroupCreateTask) persistPDIds(engineIds []string, routerId string) error {
	extra := jsonutils.NewDict()
	extra.Set("engine_ids", jsonutils.NewStringArray(engineIds))
	if routerId != "" {
		extra.Set("router_id", jsonutils.NewString(routerId))
	}
	return task.SaveParams(extra)
}

func planPDRoleUnit(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	deploy *models.SLLMDeployment,
	sku *models.SLLMSku,
	spec api.PDRoleSpec,
	role string,
	unitIndex int,
	reserved map[string]int,
	hostRoles map[string]map[string]bool,
	forceNNodes int,
	roleBackend []string,
) (*scheduler.ReplicaPlan, error) {
	skuGPUs := 0
	if sku != nil && sku.Devices != nil {
		skuGPUs = len(*sku.Devices)
	}
	perRank := spec.TP
	if perRank <= 0 {
		perRank = skuGPUs
	}
	nodes := forceNNodes
	if spec.PP >= 2 {
		nodes = spec.PP
	}
	if deploy.IsManualPlacement() {
		if unitIndex < 0 || unitIndex >= len(spec.Units) {
			return nil, errors.Errorf("manual PD role %s has no unit %d", role, unitIndex)
		}
		return models.ManualPDReplicaPlan(sku, spec.Units[unitIndex], perRank, nodes)
	}
	if nodes >= 2 {
		total := 0
		pipeline := 0
		if spec.PP >= 2 || spec.TP > 0 {
			if perRank <= 0 {
				return nil, errors.Errorf("PD role %s has no GPU count", role)
			}
			total = perRank * nodes
			pipeline = nodes
		}
		return models.PlanPDRoleUnitWithReserved(
			ctx, userCred, deploy, sku, reserved, nodes, true, roleBackend, total, pipeline,
		)
	}
	if perRank <= 0 {
		return nil, errors.Errorf("PD role %s has no GPU count", role)
	}
	return models.PlanPDPreferredHost(ctx, userCred, deploy, sku, reserved, hostRoles, role, perRank)
}

func notePDRoleHosts(hostRoles map[string]map[string]bool, role string, plan *scheduler.ReplicaPlan) {
	if plan == nil {
		return
	}
	for _, member := range plan.Members {
		hostID := strings.TrimSpace(member.HostId)
		if hostID == "" {
			continue
		}
		if hostRoles[hostID] == nil {
			hostRoles[hostID] = map[string]bool{}
		}
		hostRoles[hostID][role] = true
	}
}

func pdMemberImageID(deploy *models.SLLMDeployment, sku *models.SLLMSku, router bool) string {
	skuImage := ""
	if sku != nil {
		skuImage = sku.GetLLMImageId()
	}
	role := ""
	requested := ""
	if router {
		role = api.LLM_PD_ROLE_ROUTER
		if cfg := deploy.GetPDConfig(); cfg != nil {
			requested = cfg.RouterImageId
		}
	}
	return models.PDRouterImageID(role, requested, skuImage)
}

func pdInstanceName(deploymentName, role string, index int) string {
	return fmt.Sprintf("%s-%s-%d", deploymentName, role, index)
}

func pdDistributedLeaderName(deploymentName, role string, unitIndex int) string {
	return fmt.Sprintf("%s-%s-%d", deploymentName, role, unitIndex)
}

func pdDistributedFollowerName(deploymentName, role string, unitIndex, rank int) string {
	return fmt.Sprintf("%s-%s-%d-f%d", deploymentName, role, unitIndex, rank)
}

func buildPDMemberCreateInput(
	deploy *models.SLLMDeployment,
	sku *models.SLLMSku,
	role string,
	preferHost string,
	router bool,
) api.LLMCreateInput {
	input := api.LLMCreateInput{
		LLMBaseCreateInput: api.LLMBaseCreateInput{
			AutoStart:  true,
			Nets:       []*computeapi.NetworkConfig(*deploy.Nets),
			PreferHost: preferHost,
		},
		LLMSkuId:   deploy.LLMSkuId,
		LLMImageId: pdMemberImageID(deploy, sku, router),
		HostPaths:  deploy.HostPaths,
	}
	models.PatchCreateInputEngine(&input, sku.LLMType, func(e *api.LLMEngineSpec) {
		e.PD.Role = role
	})
	models.ApplyOwner(&input, deploy)
	if router {
		empty := api.Devices{}
		input.Devices = &empty
		input.MountedModels = []string{}
	}
	return input
}

func waitLLMRunningWithIP(ctx context.Context, userCred mcclient.TokenCredential, llm *models.SLLM, timeoutSecs int) error {
	deadline := time.Now().Add(time.Duration(timeoutSecs) * time.Second)
	for {
		cur, err := refetchLLM(llm.Id)
		if err != nil {
			return err
		}
		switch cur.Status {
		case api.LLM_STATUS_RUNNING:
			if cur.LLMIp != "" || cur.IsDistFollower() {
				if cur.IsDistFollower() {
					*llm = *cur
					return nil
				}
				if _, err := cur.WaitServiceReady(ctx, userCred, 0); err != nil {
					return errors.Wrap(err, "WaitServiceReady")
				}
				*llm = *cur
				return nil
			}
		case api.LLM_STATUS_CREATE_FAIL, api.LLM_STATUS_START_FAIL:
			return fmt.Errorf("instance %s entered %s", cur.Id, cur.Status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for instance %s running with IP (status=%s)", llm.Id, cur.Status)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// resolveDistributedLeaderAddress is shared by PD and ordinary distributed group tasks.
func resolveDistributedLeaderAddress(
	ctx context.Context,
	deploy *models.SLLMDeployment,
	sku *models.SLLMSku,
	params distributedGroupCreateParams,
	leader *models.SLLM,
) (addr string, masterPort, dpRPCPort int, err error) {
	task := &LLMDistributedGroupCreateTask{}
	return task.resolveLeaderAddress(ctx, deploy, sku, params, leader)
}
