package models

import (
	"context"
	"strings"

	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/llm"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/cloudcommon/db/taskman"
	"yunion.io/x/onecloud/pkg/mcclient"
)

// SLLMServiceBase holds the columns every LLM parent service shares:
// inference deployments and cache services.
type SLLMServiceBase struct {
	db.SVirtualResourceBase

	// Default SKU used to create child instances.
	LLMSkuId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional"`

	// SKU automatically created and owned by this service's lifecycle.
	ManagedLLMSkuId string `width:"128" charset:"ascii" nullable:"true" list:"admin"`

	// Host placement seed.
	PreferHosts []string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`

	// Instance template (network config captured at create time).
	Nets *api.LLMDeploymentNets `charset:"utf8" length:"medium" nullable:"true" list:"user" update:"user"`
}

type SLLMServiceBaseManager struct {
	db.SVirtualResourceBaseManager
}

// ILLMService is implemented by every parent service that owns SLLM children.
// It is the only thing SLLM / tasks / shared helpers need to know about a
// parent, so a new service type just implements this interface.
type ILLMService interface {
	db.IStandaloneModel

	// OwnerKind is the manager keyword used in SLLM.OwnerKind.
	OwnerKind() string
	// ManagedSkuId is the SKU cascaded on delete (may be empty).
	ManagedSkuId() string
	// SyncChildren reconciles child instances with the desired state.
	SyncChildren(ctx context.Context, userCred mcclient.TokenCredential) error
	// OnChildStatusChanged reacts to a child instance status transition.
	OnChildStatusChanged(ctx context.Context, userCred mcclient.TokenCredential, child *SLLM, oldStatus string) error
	// BeforeDelete runs service-specific teardown before the delete task.
	BeforeDelete(ctx context.Context, userCred mcclient.TokenCredential) error
	// RealDelete removes the service row.
	RealDelete(ctx context.Context, userCred mcclient.TokenCredential) error
	SetStatus(ctx context.Context, userCred mcclient.TokenCredential, status string, reason string) error
}

// ResolveLLMOwner fetches the parent service of an instance.
func ResolveLLMOwner(kind, id string) (ILLMService, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = api.LLMOwnerKindDeployment
	}
	man := db.GetModelManager(kind)
	if man == nil {
		return nil, errors.Errorf("unknown llm owner kind %q", kind)
	}
	obj, err := man.FetchById(id)
	if err != nil {
		return nil, errors.Wrapf(err, "fetch %s %s", kind, id)
	}
	svc, ok := obj.(ILLMService)
	if !ok {
		return nil, errors.Errorf("%s is not an llm service", kind)
	}
	return svc, nil
}

// EffectiveOwner returns the owner pair, falling back to the legacy deployment
// column for rows created before owner_kind/owner_id existed.
func (llm *SLLM) EffectiveOwner() (string, string) {
	if llm == nil {
		return "", ""
	}
	if strings.TrimSpace(llm.OwnerId) != "" {
		kind := strings.TrimSpace(llm.OwnerKind)
		if kind == "" {
			kind = api.LLMOwnerKindDeployment
		}
		return kind, strings.TrimSpace(llm.OwnerId)
	}
	if strings.TrimSpace(llm.LLMDeploymentId) != "" {
		return api.LLMOwnerKindDeployment, strings.TrimSpace(llm.LLMDeploymentId)
	}
	return "", ""
}

// Owner resolves the parent service of this instance.
func (llm *SLLM) Owner() (ILLMService, error) {
	kind, id := llm.EffectiveOwner()
	if id == "" {
		return nil, nil
	}
	return ResolveLLMOwner(kind, id)
}

// DeploymentId returns the owning deployment id, or "" for cache pods.
func (llm *SLLM) DeploymentId() string {
	kind, id := llm.EffectiveOwner()
	if kind == api.LLMOwnerKindDeployment {
		return id
	}
	return ""
}

// IsCacheOwner reports whether the instance belongs to a cache service.
func (llm *SLLM) IsCacheOwner() bool {
	kind, id := llm.EffectiveOwner()
	return kind == api.LLMOwnerKindCacheService && id != ""
}

// ApplyOwner stamps the parent ownership on a child create input. The legacy
// deployment column is dual-written during the rollout window.
func ApplyOwner(input *api.LLMCreateInput, svc ILLMService) {
	if input == nil || svc == nil {
		return
	}
	kind := svc.OwnerKind()
	input.OwnerKind = kind
	input.OwnerId = svc.GetId()
	if kind == api.LLMOwnerKindDeployment {
		input.LLMDeploymentId = svc.GetId()
	}
}

// FilterServiceChildren scopes a query to the children of svc. It also matches
// legacy rows that only carry llm_deployment_id for one release.
func FilterServiceChildren(q *sqlchemy.SQuery, svc ILLMService) *sqlchemy.SQuery {
	if svc == nil {
		return q
	}
	return filterByOwner(q, svc.OwnerKind(), svc.GetId())
}

// BackfillLLMServiceOwner copies the legacy llm_deployment_id column into
// owner_kind/owner_id. Idempotent; safe to run on every start.
func BackfillLLMServiceOwner(ctx context.Context) error {
	_, err := sqlchemy.GetDB().Exec(
		"UPDATE llms_tbl SET owner_id = llm_deployment_id, owner_kind = ? "+
			"WHERE deleted = 0 AND (owner_id IS NULL OR owner_id = '') "+
			"AND llm_deployment_id IS NOT NULL AND llm_deployment_id != ''",
		api.LLMOwnerKindDeployment,
	)
	return err
}

// filterByOwner scopes a query to children of the given owner. Deployment
// children also match the legacy llm_deployment_id column for one release.
func filterByOwner(q *sqlchemy.SQuery, kind, id string) *sqlchemy.SQuery {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = api.LLMOwnerKindDeployment
	}
	if kind == api.LLMOwnerKindDeployment {
		return q.Filter(sqlchemy.OR(
			sqlchemy.AND(
				sqlchemy.Equals(q.Field("owner_kind"), kind),
				sqlchemy.Equals(q.Field("owner_id"), id),
			),
			sqlchemy.AND(
				sqlchemy.IsNullOrEmpty(q.Field("owner_id")),
				sqlchemy.Equals(q.Field("llm_deployment_id"), id),
			),
		))
	}
	return q.Filter(sqlchemy.AND(
		sqlchemy.Equals(q.Field("owner_kind"), kind),
		sqlchemy.Equals(q.Field("owner_id"), id),
	))
}

// ListServiceChildren loads the child instances of one service.
func ListServiceChildren(svc ILLMService) ([]SLLM, error) {
	if svc == nil {
		return nil, nil
	}
	q := FilterServiceChildren(GetLLMManager().Query(), svc)
	var rows []SLLM
	if err := db.FetchModelObjects(GetLLMManager(), q, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// TriggerLLMServiceReconcile is called after a child instance is deleted, so
// the owning service can replace it when the desired state still needs it.
func TriggerLLMServiceReconcile(ctx context.Context, userCred mcclient.TokenCredential, kind, id string) {
	if strings.TrimSpace(id) == "" {
		return
	}
	if kind == "" || kind == api.LLMOwnerKindDeployment {
		TriggerLLMDeploymentReconcile(ctx, userCred, id)
		return
	}
	owner, err := ResolveLLMOwner(kind, id)
	if err != nil {
		return
	}
	if err := owner.SyncChildren(ctx, userCred); err != nil {
		log.Warningf("reconcile %s %s after child delete: %s", kind, id, err)
	}
}

// startLLMServiceDeleteTask runs service-specific teardown, then cascades child
// deletion through LLMServiceDeleteTask.
func startLLMServiceDeleteTask(ctx context.Context, userCred mcclient.TokenCredential, svc ILLMService) error {
	if svc == nil {
		return nil
	}
	if err := svc.BeforeDelete(ctx, userCred); err != nil {
		return err
	}
	if err := svc.SetStatus(ctx, userCred, api.LLM_STATUS_DELETING, ""); err != nil {
		return err
	}
	task, err := taskman.TaskManager.NewTask(ctx, "LLMServiceDeleteTask", svc, userCred, nil, "", "", nil)
	if err != nil {
		return errors.Wrap(err, "NewTask LLMServiceDeleteTask")
	}
	return task.ScheduleRun(nil)
}
