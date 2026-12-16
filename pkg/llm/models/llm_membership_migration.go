package models

import (
	"context"
	"strings"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/llm"
)

// legacyMembershipRow is a one-shot migration view of the pre-spec role and
// placement columns. It is deliberately not part of SLLM.
type legacyMembershipRow struct {
	Id             string
	LLMSkuId       string
	LLMSpec        string
	DistRole       string
	DistRank       int
	DistNnodes     int
	DistLeaderId   string
	DistGroup      int
	DistMasterAddr string
	DistMasterPort int
	DistDPRPCPort  int
	Role           string
	PDRole         string
}

// MigrateMembershipColumnsToSpec copies legacy role/placement columns into
// llm_spec. It is idempotent and only runs while the legacy columns exist;
// the function and the columns are removed in a later release.
func MigrateMembershipColumnsToSpec(ctx context.Context) error {
	rows, err := fetchLegacyMembershipRows()
	if err != nil {
		// A fresh install does not have any of the legacy columns.
		log.Infof("skip membership column migration: %s", err)
		return nil
	}
	updated := 0
	for i := range rows {
		row := &rows[i]
		spec, err := parseLegacySpec(row.LLMSpec)
		if err != nil {
			log.Warningf("migrate membership %s: parse llm_spec: %s", row.Id, err)
			continue
		}
		changed := false
		llmType := string(api.LLM_CONTAINER_VLLM)
		if obj, err := GetLLMSkuManager().FetchById(row.LLMSkuId); err == nil {
			if sku, ok := obj.(*SLLMSku); ok && sku.LLMType != "" {
				llmType = sku.LLMType
			}
		}
		// Distributed membership.
		dist := api.DistMembership{}
		if !(spec.Engine() != nil && !spec.Engine().Dist.IsZero()) && (row.DistNnodes >= 2 || row.DistRole != "") {
			dist = api.DistMembership{
				Role:       strings.ToLower(strings.TrimSpace(row.DistRole)),
				Rank:       row.DistRank,
				Nnodes:     row.DistNnodes,
				LeaderId:   row.DistLeaderId,
				Group:      row.DistGroup,
				MasterAddr: row.DistMasterAddr,
				MasterPort: row.DistMasterPort,
				DPRPCPort:  row.DistDPRPCPort,
			}
			if dist.Nnodes < 2 {
				dist.Nnodes = 2
			}
			if dist.Role == "" {
				if dist.Rank == 0 {
					dist.Role = api.LLM_DIST_ROLE_LEADER
				} else {
					dist.Role = api.LLM_DIST_ROLE_FOLLOWER
				}
			}
			changed = true
		}

		// PD role: production pd_role first, then the intermediate role column.
		pdRole := ""
		if spec.Engine() == nil || spec.Engine().PD.Role == "" {
			for _, role := range []string{row.PDRole, row.Role} {
				role = strings.ToLower(strings.TrimSpace(role))
				if api.IsLLMPDRole(role) {
					pdRole = role
					changed = true
					break
				}
			}
		}
		if dist.Nnodes > 0 || pdRole != "" {
			engine := spec.EnsureEngine(llmType)
			if dist.Nnodes > 0 {
				engine.Dist = dist
			}
			if pdRole != "" {
				engine.PD = api.PDPlacement{Role: pdRole}
			}
		}

		// Cache role.
		if spec.LMCache == nil || spec.LMCache.Role == "" {
			role := strings.ToLower(strings.TrimSpace(row.Role))
			if api.IsLLMCacheInstanceRole(role) {
				spec.EnsureLMCache().Role = role
				changed = true
			}
		}

		if !changed {
			continue
		}
		data := map[string]interface{}{
			"llm_spec": jsonutils.Marshal(spec).String(),
		}
		if err := GetLLMManager().TableSpec().GetTableSpec().UpdateBatch(data, map[string]interface{}{"id": row.Id}); err != nil {
			return errors.Wrapf(err, "update llm_spec for %s", row.Id)
		}
		updated++
	}
	if updated > 0 {
		log.Infof("migrated membership columns into llm_spec for %d instance(s)", updated)
	}
	return nil
}

func fetchLegacyMembershipRows() ([]legacyMembershipRow, error) {
	// The legacy column set differs between 4.0 (pd_role + dist_*), the
	// intermediate branch (role + dist_*) and a fresh install (neither).
	// Try the supersets first and fall back to narrower column sets.
	attempts := [][]string{
		{"dist_role", "dist_rank", "dist_nnodes", "dist_leader_id", "dist_group", "dist_master_addr", "dist_master_port", "dist_dp_rpc_port", "role", "pd_role"},
		{"dist_role", "dist_rank", "dist_nnodes", "dist_leader_id", "dist_group", "dist_master_addr", "dist_master_port", "dist_dp_rpc_port", "pd_role"},
		{"dist_role", "dist_rank", "dist_nnodes", "dist_leader_id", "dist_group", "dist_master_addr", "dist_master_port", "dist_dp_rpc_port", "role"},
		{"role", "pd_role"},
		{"role"},
		{"pd_role"},
		{},
	}
	var lastErr error
	for _, cols := range attempts {
		all := append([]string{"id", "llm_sku_id", "llm_spec"}, cols...)
		q := sqlchemy.NewRawQuery(
			"SELECT "+strings.Join(all, ", ")+" FROM llms_tbl WHERE deleted = 0",
			all...,
		)
		var rows []legacyMembershipRow
		if err := q.All(&rows); err != nil {
			lastErr = err
			continue
		}
		return rows, nil
	}
	return nil, lastErr
}

func parseLegacySpec(raw string) (*api.LLMSpec, error) {
	spec := &api.LLMSpec{}
	if strings.TrimSpace(raw) == "" {
		return spec, nil
	}
	obj, err := jsonutils.ParseString(raw)
	if err != nil {
		return nil, err
	}
	if err := obj.Unmarshal(spec); err != nil {
		return nil, err
	}
	return spec, nil
}
