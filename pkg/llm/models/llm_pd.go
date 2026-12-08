package models

import (
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/httperrors"
)

// IsPDPrefill reports a PD prefill engine instance.
func (llm *SLLM) IsPDPrefill() bool {
	return llm != nil && llm.PDRole == api.LLM_PD_ROLE_PREFILL
}

// IsPDDecode reports a PD decode engine instance.
func (llm *SLLM) IsPDDecode() bool {
	return llm != nil && llm.PDRole == api.LLM_PD_ROLE_DECODE
}

// IsPDRouter reports the PD group's upstream router instance.
func (llm *SLLM) IsPDRouter() bool {
	return llm != nil && llm.PDRole == api.LLM_PD_ROLE_ROUTER
}

// IsPDMember reports any PD role instance.
func (llm *SLLM) IsPDMember() bool {
	return llm != nil && api.IsLLMPDRole(llm.PDRole)
}

// IsPDEngine reports a prefill or decode engine (not the router).
func (llm *SLLM) IsPDEngine() bool {
	return llm.IsPDPrefill() || llm.IsPDDecode()
}

// IsPDEngineEndpoint reports a PD engine that exposes the OpenAI HTTP API
// (single-pod or distributed leader). Followers are headless.
func (llm *SLLM) IsPDEngineEndpoint() bool {
	return llm.IsPDEngine() && !llm.IsDistFollower()
}

// GetPDConfig returns a copy of the deployment PD config, or nil.
func (model *SLLMDeployment) GetPDConfig() *api.PDDisaggregationConfig {
	if model == nil || model.PDConfig == nil {
		return nil
	}
	cp := *model.PDConfig
	return &cp
}

// IsPDEnabled reports whether this deployment uses PD disaggregation.
func (model *SLLMDeployment) IsPDEnabled() bool {
	return model != nil && model.PDConfig.IsEnabled()
}

// CurrentPlacementMode is the deployment placement switch. An empty column on
// an older PD row falls back to pd_config.placement once; that JSON field is
// not written again.
func (model *SLLMDeployment) CurrentPlacementMode() string {
	if model == nil {
		return api.LLM_PD_PLACEMENT_AUTO
	}
	mode := strings.ToLower(strings.TrimSpace(model.PlacementMode))
	if mode == api.LLM_PD_PLACEMENT_MANUAL || mode == api.LLM_PD_PLACEMENT_AUTO {
		return mode
	}
	if cfg := model.GetPDConfig(); cfg != nil && cfg.PlacementMode() == api.LLM_PD_PLACEMENT_MANUAL {
		return api.LLM_PD_PLACEMENT_MANUAL
	}
	return api.LLM_PD_PLACEMENT_AUTO
}

// IsManualPlacement reports caller-pinned hosts for this deployment.
func (model *SLLMDeployment) IsManualPlacement() bool {
	return model.CurrentPlacementMode() == api.LLM_PD_PLACEMENT_MANUAL
}

// EffectivePDRoleNnodes returns the forced node count for one PD role unit.
// PP >= 2 wins. PP == 1 stays on one host. A legacy role nnodes is used only
// when PP is empty. Deployment nnodes is not inherited.
func (model *SLLMDeployment) EffectivePDRoleNnodes(role string) int {
	cfg := model.GetPDConfig()
	if cfg == nil {
		return 0
	}
	spec := cfg.Role(role)
	if spec.PP >= 2 {
		return spec.PP
	}
	if spec.PP == 1 {
		return 0
	}
	if spec.Nnodes >= 2 {
		return spec.Nnodes
	}
	return 0
}

// PDRoleAllowsDistributed reports whether a PD role unit spans hosts.
// The deployment distributed_inference flag does not apply to PD.
func (model *SLLMDeployment) PDRoleAllowsDistributed(role string) bool {
	return model.EffectivePDRoleNnodes(role) >= 2
}

// validatePDCreateInput normalizes and validates PDConfig on create.
// PD host count lives on each role's pp. Deployment distributed fields are rejected.
func validatePDCreateInput(input *api.LLMDeploymentCreateInput, llmType string, skuGPUs int) error {
	if input == nil || !input.PDConfig.IsEnabled() {
		return nil
	}
	if err := input.PDConfig.Validate(); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	requestedPlacement := strings.ToLower(strings.TrimSpace(input.PDConfig.Placement))
	input.PDConfig.Normalize()
	if err := validateDeploymentPlacement(input, skuGPUs, requestedPlacement); err != nil {
		return err
	}
	if input.DistributedInference != nil && *input.DistributedInference {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config cannot set distributed_inference; set pd_config.prefill/decode.pp")
	}
	if input.Nnodes >= 2 {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config cannot set nnodes; set pd_config.prefill/decode.pp")
	}
	if input.PipelineParallelSize >= 2 {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config cannot set pipeline_parallel_size; set pd_config.prefill/decode.pp")
	}
	if input.ManualUnits != nil && len(*input.ManualUnits) > 0 {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config cannot set manual_units; pin hosts on prefill and decode units")
	}

	switch api.LLMContainerType(llmType) {
	case api.LLM_CONTAINER_VLLM:
	default:
		return errors.Wrapf(httperrors.ErrInputParameter,
			"pd_config is only supported for vllm in this release, got %q", llmType)
	}

	if input.ExtendedKVCache != nil && input.ExtendedKVCache.Enabled {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config and extended_kv_cache are mutually exclusive")
	}
	if input.SpeculativeConfig != nil && input.SpeculativeConfig.Enabled {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config and speculative_config are mutually exclusive")
	}

	// PD deployments expose one logical service; Replicas is an on/off switch.
	if input.Replicas <= 0 {
		input.Replicas = 1
	} else if input.Replicas > 1 {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config deployments use pd_config.prefill/decode.replicas; set replicas to 0 or 1")
	}
	return nil
}

// validatePDUpdateInput validates PDConfig changes on update.
func validatePDUpdateInput(model *SLLMDeployment, input *api.LLMDeploymentUpdateInput, skuGPUs int) error {
	if input == nil || input.PDConfig == nil {
		return nil
	}
	if !input.PDConfig.Enabled {
		return errors.Wrap(httperrors.ErrInputParameter,
			"disabling pd_config on an existing deployment is not supported; delete and recreate")
	}
	if err := input.PDConfig.Validate(); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	requestedPlacement := strings.ToLower(strings.TrimSpace(input.PDConfig.Placement))
	input.PDConfig.Normalize()
	if model != nil && model.IsPDEnabled() {
		mode := model.CurrentPlacementMode()
		if requestedPlacement != "" && requestedPlacement != mode {
			return errors.Wrap(httperrors.ErrInputParameter,
				"pd_config.placement must match placement_mode")
		}
		if err := validatePDParallelAndPlacement(input.PDConfig, skuGPUs, mode == api.LLM_PD_PLACEMENT_MANUAL); err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
	} else if err := validatePDParallelAndPlacement(input.PDConfig, skuGPUs, requestedPlacement == api.LLM_PD_PLACEMENT_MANUAL); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}

	if model != nil && model.IsPDEnabled() {
		if model.PDConfig.Mode != "" && input.PDConfig.Mode != model.PDConfig.Mode {
			return errors.Wrap(httperrors.ErrInputParameter, "pd_config.mode is immutable after create")
		}
		if model.PDConfig.KVLoadFailurePolicy != "" &&
			input.PDConfig.KVLoadFailurePolicy != model.PDConfig.KVLoadFailurePolicy {
			return errors.Wrap(httperrors.ErrInputParameter, "pd_config.kv_load_failure_policy is immutable after create")
		}
		if err := validatePDShapeUnchanged(model.PDConfig, input.PDConfig); err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
	}

	if input.ExtendedKVCache != nil && input.ExtendedKVCache.Enabled {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config and extended_kv_cache are mutually exclusive")
	}
	if input.SpeculativeConfig != nil && input.SpeculativeConfig.Enabled {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config and speculative_config are mutually exclusive")
	}
	if input.Replicas != nil && *input.Replicas > 1 {
		return errors.Wrap(httperrors.ErrInputParameter,
			"pd_config deployments use pd_config.prefill/decode.replicas; set replicas to 0 or 1")
	}
	return nil
}

// validateDeploymentPlacement checks the shared auto/manual switch. requestedPlacement
// is the pd_config.placement value from the request, captured before Normalize clears it.
func validateDeploymentPlacement(input *api.LLMDeploymentCreateInput, skuGPUs int, requestedPlacement string) error {
	if input == nil {
		return nil
	}
	if input.GpuSelector != nil {
		return errors.Wrap(httperrors.ErrInputParameter, "gpu_selector is not supported")
	}
	mode, err := normalizePlacementMode(input.PlacementMode)
	if err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	input.PlacementMode = mode
	if input.PDConfig.IsEnabled() {
		if requestedPlacement != "" && requestedPlacement != mode {
			return errors.Wrap(httperrors.ErrInputParameter, "pd_config.placement must match placement_mode")
		}
		input.PDConfig.Placement = ""
		if input.ManualUnits != nil && len(*input.ManualUnits) > 0 && mode == api.LLM_PD_PLACEMENT_MANUAL {
			return errors.Wrap(httperrors.ErrInputParameter,
				"pd_config cannot set manual_units; pin hosts on prefill and decode units")
		}
		if err := validatePDParallelAndPlacement(input.PDConfig, skuGPUs, mode == api.LLM_PD_PLACEMENT_MANUAL); err != nil {
			return errors.Wrap(httperrors.ErrInputParameter, err.Error())
		}
		return nil
	}
	if err := validateNonPDManual(input, skuGPUs, mode); err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	return nil
}

func normalizePlacementMode(mode string) (string, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		return api.LLM_PD_PLACEMENT_AUTO, nil
	}
	if !api.LLM_PD_PLACEMENTS.Has(mode) {
		return "", errors.Errorf("placement_mode must be one of %s", strings.Join(api.LLM_PD_PLACEMENTS.List(), ", "))
	}
	return mode, nil
}

func validateNonPDManual(input *api.LLMDeploymentCreateInput, skuGPUs int, mode string) error {
	units := manualUnitList(input.ManualUnits)
	if mode != api.LLM_PD_PLACEMENT_MANUAL {
		if len(units) > 0 {
			return errors.Error("manual_units require placement_mode=manual")
		}
		return nil
	}
	replicas := input.Replicas
	if replicas <= 0 {
		replicas = 1
	}
	if len(units) != replicas {
		return errors.Errorf("manual_units length %d must equal replicas %d", len(units), replicas)
	}
	distributed := input.DistributedInference != nil && *input.DistributedInference
	nodes := 1
	gpus := skuGPUs
	if distributed {
		if input.Nnodes < 2 {
			return errors.Error("manual distributed placement requires nnodes >= 2")
		}
		nodes = input.Nnodes
		if skuGPUs > 0 {
			if skuGPUs%nodes != 0 {
				return errors.Errorf("cannot split %d GPUs evenly into %d nodes", skuGPUs, nodes)
			}
			gpus = skuGPUs / nodes
		}
	}
	allowed := map[string]struct{}{}
	for _, host := range input.PreferHosts {
		if id := strings.TrimSpace(host); id != "" {
			allowed[id] = struct{}{}
		}
	}
	seen := map[string]struct{}{}
	for i, unit := range units {
		if err := validatePinnedRank(i, "host_id", unit.HostId, unit.DeviceIds, gpus, seen, allowed); err != nil {
			return errors.Wrapf(err, "manual_units[%d]", i)
		}
		if !distributed {
			if len(unit.Followers) > 0 {
				return errors.Errorf("manual_units[%d].followers are only valid when nnodes >= 2", i)
			}
			continue
		}
		if len(unit.Followers) != nodes-1 {
			return errors.Errorf("manual_units[%d].followers length %d must equal %d", i, len(unit.Followers), nodes-1)
		}
		hosts := map[string]struct{}{strings.TrimSpace(unit.HostId): {}}
		for j, follower := range unit.Followers {
			if err := validatePinnedRank(i, "followers.host_id", follower.HostId, follower.DeviceIds, gpus, seen, allowed); err != nil {
				return errors.Wrapf(err, "manual_units[%d].followers[%d]", i, j)
			}
			host := strings.TrimSpace(follower.HostId)
			if _, ok := hosts[host]; ok {
				return errors.Errorf("manual_units[%d] repeats host %s", i, host)
			}
			hosts[host] = struct{}{}
		}
	}
	return nil
}

func manualUnitList(units *api.ManualUnits) []api.PDUnitPin {
	if units == nil {
		return nil
	}
	return []api.PDUnitPin(*units)
}

func validatePinnedRank(index int, field, hostID string, deviceIDs []string, gpus int, seen, allowed map[string]struct{}) error {
	hostID = strings.TrimSpace(hostID)
	if hostID == "" {
		return errors.Errorf("%s is required", field)
	}
	if len(allowed) > 0 {
		if _, ok := allowed[hostID]; !ok {
			return errors.Errorf("host %s is not in prefer_hosts", hostID)
		}
	}
	ids := compactIDs(deviceIDs)
	if len(deviceIDs) > 0 && len(ids) != len(deviceIDs) {
		return errors.Errorf("manual_units[%d] has an empty device id", index)
	}
	if len(ids) == 0 {
		return nil
	}
	if gpus <= 0 {
		return errors.Error("device_ids require a SKU with GPUs")
	}
	if len(ids) != gpus {
		return errors.Errorf("device_ids length %d must equal %d", len(ids), gpus)
	}
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			return errors.Errorf("isolated device %s is pinned more than once", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// validatePDParallelAndPlacement checks vllm-nixl TP direction (using the SKU
// device count when a role leaves tp empty) and manual unit pins.
func validatePDParallelAndPlacement(cfg *api.PDDisaggregationConfig, skuGPUs int, manual bool) error {
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	prefillTP := effectiveRoleTP(cfg.Prefill.TP, skuGPUs)
	decodeTP := effectiveRoleTP(cfg.Decode.TP, skuGPUs)
	if cfg.Prefill.Replicas > 0 && cfg.Decode.Replicas > 0 && prefillTP > 0 && decodeTP > 0 && decodeTP < prefillTP {
		return errors.Errorf("pd_config.decode.tp %d must be >= prefill.tp %d", decodeTP, prefillTP)
	}
	if !manual {
		for _, role := range []struct {
			name string
			spec api.PDRoleSpec
		}{
			{"prefill", cfg.Prefill},
			{"decode", cfg.Decode},
		} {
			if len(role.spec.Units) > 0 {
				return errors.Errorf("pd_config.%s.units require placement_mode=manual", role.name)
			}
		}
		return nil
	}
	seen := map[string]struct{}{}
	for _, role := range []struct {
		name string
		spec api.PDRoleSpec
	}{
		{"prefill", cfg.Prefill},
		{"decode", cfg.Decode},
	} {
		if err := validateManualRole(role.name, role.spec, skuGPUs, seen); err != nil {
			return err
		}
	}
	return nil
}

func effectiveRoleTP(explicit, skuGPUs int) int {
	if explicit > 0 {
		return explicit
	}
	if skuGPUs > 0 {
		return skuGPUs
	}
	return 0
}

func validateManualRole(name string, spec api.PDRoleSpec, skuGPUs int, seen map[string]struct{}) error {
	replicas := spec.Replicas
	if replicas <= 0 {
		replicas = 1
	}
	if len(spec.Units) != replicas {
		return errors.Errorf("pd_config.%s.units length %d must equal replicas %d", name, len(spec.Units), replicas)
	}
	gpus := effectiveRoleTP(spec.TP, skuGPUs)
	nodes := spec.EffectiveNodes()
	for i, unit := range spec.Units {
		if err := validateManualRank(name, i, "host_id", unit.HostId, unit.DeviceIds, gpus, seen); err != nil {
			return err
		}
		if nodes < 2 {
			if len(unit.Followers) > 0 {
				return errors.Errorf("pd_config.%s.units[%d].followers are only valid when pp >= 2", name, i)
			}
			continue
		}
		if len(unit.Followers) != nodes-1 {
			return errors.Errorf("pd_config.%s.units[%d].followers length %d must equal %d", name, i, len(unit.Followers), nodes-1)
		}
		hosts := map[string]struct{}{strings.TrimSpace(unit.HostId): {}}
		for j, follower := range unit.Followers {
			if err := validateManualRank(name, i, "followers.host_id", follower.HostId, follower.DeviceIds, gpus, seen); err != nil {
				return errors.Wrapf(err, "follower %d", j)
			}
			host := strings.TrimSpace(follower.HostId)
			if _, ok := hosts[host]; ok {
				return errors.Errorf("pd_config.%s.units[%d] repeats host %s", name, i, host)
			}
			hosts[host] = struct{}{}
		}
	}
	return nil
}

func validateManualRank(role string, index int, field, hostID string, deviceIDs []string, gpus int, seen map[string]struct{}) error {
	if strings.TrimSpace(hostID) == "" {
		return errors.Errorf("pd_config.%s.units[%d].%s is required", role, index, field)
	}
	ids := compactIDs(deviceIDs)
	if len(deviceIDs) > 0 && len(ids) != len(deviceIDs) {
		return errors.Errorf("pd_config.%s.units[%d] has an empty device id", role, index)
	}
	if len(ids) == 0 {
		return nil
	}
	if gpus <= 0 {
		return errors.Errorf("pd_config.%s.tp is required when device_ids are set", role)
	}
	if len(ids) != gpus {
		return errors.Errorf("pd_config.%s.units[%d] device_ids length %d must equal tp %d", role, index, len(ids), gpus)
	}
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			return errors.Errorf("isolated device %s is pinned more than once", id)
		}
		seen[id] = struct{}{}
	}
	return nil
}

func compactIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

func validatePDShapeUnchanged(old, next *api.PDDisaggregationConfig) error {
	if old == nil || next == nil {
		return nil
	}
	if err := roleShapeUnchanged("prefill", old.Prefill, next.Prefill); err != nil {
		return err
	}
	return roleShapeUnchanged("decode", old.Decode, next.Decode)
}

func effectiveStoredPP(spec api.PDRoleSpec) int {
	if spec.PP >= 2 {
		return spec.PP
	}
	if spec.PP == 1 {
		return 1
	}
	if spec.Nnodes >= 2 {
		return spec.Nnodes
	}
	return 0
}

func roleShapeUnchanged(name string, old, next api.PDRoleSpec) error {
	if old.TP != next.TP {
		return errors.Errorf("pd_config.%s.tp is immutable after create", name)
	}
	if effectiveStoredPP(old) != effectiveStoredPP(next) {
		return errors.Errorf("pd_config.%s.pp is immutable after create", name)
	}
	if jsonutils.Marshal(unitsOrEmpty(old.Units)).String() != jsonutils.Marshal(unitsOrEmpty(next.Units)).String() {
		return errors.Errorf("pd_config.%s.units is immutable after create", name)
	}
	return nil
}

func unitsOrEmpty(units []api.PDUnitPin) []api.PDUnitPin {
	if units == nil {
		return []api.PDUnitPin{}
	}
	return units
}

// summarizePDReplicaGroups treats a PD deployment as one logical replica:
// ready when the router is running and at least one prefill endpoint and one
// decode endpoint are running (followers are ignored).
func summarizePDReplicaGroups(rows []distReplicaMemberRow) deploymentReplicaStatusSummary {
	summary := deploymentReplicaStatusSummary{}
	// Any remaining row keeps a scale-to-zero deployment in deploying until
	// the last member is deleted. Running alone drops to 0 as soon as one
	// role leaves running, which would mark the deployment stopped early.
	summary.HasMembers = len(rows) > 0
	var routerOK, prefillOK, decodeOK bool
	for _, r := range rows {
		switch r.Status {
		case api.LLM_STATUS_CREATE_FAIL:
			summary.HasCreateFailure = true
		case api.LLM_STATUS_START_FAIL:
			summary.HasStartFailure = true
		case api.LLM_STATUS_PROBING:
			summary.HasProbing = true
		}
		if r.Status != api.LLM_STATUS_RUNNING {
			continue
		}
		if r.DistRole == api.LLM_DIST_ROLE_FOLLOWER {
			continue
		}
		switch r.PDRole {
		case api.LLM_PD_ROLE_ROUTER:
			routerOK = true
		case api.LLM_PD_ROLE_PREFILL:
			prefillOK = true
		case api.LLM_PD_ROLE_DECODE:
			decodeOK = true
		}
	}
	if routerOK && prefillOK && decodeOK {
		summary.Running = 1
	}
	return summary
}

// PDRouterImageID picks the container image for one PD member. A router may
// use a dedicated llm_image; engine roles always stay on the SKU image.
func PDRouterImageID(role, requested, skuImage string) string {
	if strings.EqualFold(strings.TrimSpace(role), api.LLM_PD_ROLE_ROUTER) {
		if id := strings.TrimSpace(requested); id != "" {
			return id
		}
	}
	return skuImage
}

// validatePDRoleCreateInput validates pd_role on SLLM create.
// pd_role may coexist with dist_role when the unit is a multi-host PD engine.
func validatePDRoleCreateInput(input *api.LLMCreateInput) error {
	if input == nil || input.PDRole == "" {
		return nil
	}
	role := strings.ToLower(strings.TrimSpace(input.PDRole))
	if !api.IsLLMPDRole(role) {
		return httperrors.NewInputParameterError("invalid pd_role %q", input.PDRole)
	}
	input.PDRole = role
	if input.LLMDeploymentId == "" {
		return httperrors.NewInputParameterError("pd_role requires llm_deployment_id")
	}
	if role == api.LLM_PD_ROLE_ROUTER && input.DistRole != "" {
		return httperrors.NewInputParameterError("pd_role=router cannot set dist_role")
	}
	return nil
}
