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
	"database/sql"
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

const (
	// AiKeyDefaultPriority is the default credential priority tier within one provider.
	AiKeyDefaultPriority = 100
	aiKeyMinPriority     = 1
	aiKeyMaxPriority     = 1000
)

// SAiKey stores a named upstream API key (or other secret material) for reuse by routing or providers.
type SAiKey struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	// AiProviderId optionally associates this key with a catalog provider row.
	AiProviderId string `width:"128" charset:"ascii" nullable:"true" list:"user" create:"optional" update:"user"`
	// Secret holds key material (encrypted at rest). Not exposed via get/list.
	Secret string `width:"4096" charset:"ascii" nullable:"false" create:"required"`
	// Weight is used for weighted random load balancing among keys in the same priority tier (default 1).
	Weight int `default:"1" nullable:"false" list:"user" create:"optional" update:"user"`
	// Priority is the key failover tier within one provider (smaller = higher priority, default 100).
	Priority int `default:"100" nullable:"false" list:"user" create:"optional" update:"user"`
	// Source records how this credential was created (manual/provider_create).
	Source string `width:"24" charset:"ascii" nullable:"true" list:"user" create:"optional"`
	// AllowedModelKeys restricts which upstream model_key values may use this key; empty means no extra restriction.
	AllowedModelKeys []string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	// BlockedModelKeys denies matching upstream model_key values; evaluated after AllowedModelKeys.
	BlockedModelKeys []string `charset:"utf8" length:"medium" nullable:"true" list:"user" create:"optional" update:"user"`
	// Persisted credential health (shared by all replicas; replaces in-memory health).
	ConsecutiveFailures int       `default:"0" nullable:"false" list:"user"`
	CooldownUntil       time.Time `nullable:"true" list:"user"`
	LastStatusCode      int       `default:"0" nullable:"false" list:"user"`
	LastError           string    `width:"512" charset:"utf8" nullable:"true" list:"user"`
	LastSuccessAt       time.Time `nullable:"true" list:"user"`
	LastFailureAt       time.Time `nullable:"true" list:"user"`
	// HealthStatus is the persisted derived status: "" (active), cooldown, invalid, quota_exhausted.
	HealthStatus      string `width:"24" charset:"ascii" nullable:"true" list:"user"`
	HealthReasonClass string `width:"24" charset:"ascii" nullable:"true" list:"user"`
}

type SAiKeyManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager
}

var AiKeyManager *SAiKeyManager

func init() {
	AiKeyManager = &SAiKeyManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiKey{},
			"ai_keys_tbl",
			"ai_key",
			"ai_keys",
		),
	}
	AiKeyManager.SetVirtualObject(AiKeyManager)
}

func (manager *SAiKeyManager) InitializeData() error {
	if err := backfillEmptyTenantId(manager); err != nil {
		return err
	}
	if err := migrateAiKeySecrets(); err != nil {
		return err
	}
	if err := migrateAiKeyModelLists(); err != nil {
		return err
	}
	return migrateAiKeyPriority()
}

func migrateAiKeyPriority() error {
	return runAiKeyPriorityMigration(func(query string, args ...interface{}) (sql.Result, error) {
		return sqlchemy.GetDB().Exec(query, args...)
	})
}

func runAiKeyPriorityMigration(exec func(query string, args ...interface{}) (sql.Result, error)) error {
	table := AiKeyManager.TableSpec().Name()
	res, err := exec(
		fmt.Sprintf("update %s set priority = ? where priority is null or priority <= 0", table),
		AiKeyDefaultPriority,
	)
	if err != nil {
		return errors.Wrap(err, "migrate ai_key priority")
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Warningf("ai_key migration: backfilled priority=%d for %d legacy keys", AiKeyDefaultPriority, n)
	}
	return nil
}

// normalizeAiKeyPriority defaults omitted/zero create input to 100 and rejects out-of-range values.
func normalizeAiKeyPriority(priority int) (int, error) {
	if priority == 0 {
		return AiKeyDefaultPriority, nil
	}
	if priority < aiKeyMinPriority || priority > aiKeyMaxPriority {
		return 0, errors.Wrapf(httperrors.ErrInputParameter, "priority must be between %d and %d, got %d", aiKeyMinPriority, aiKeyMaxPriority, priority)
	}
	return priority, nil
}

func migrateAiKeyModelLists() error {
	table := AiKeyManager.TableSpec().Name()
	rows, err := sqlchemy.GetDB().Query(
		fmt.Sprintf("select id, allowed_model_keys, blocked_model_keys, routing from %s where routing is not null and routing <> ''", table),
	)
	if err != nil {
		// Fresh databases do not have the removed legacy routing column.
		log.Warningf("ai_key legacy routing migration skipped: %v", err)
		return nil
	}
	defer rows.Close()
	type legacyKey struct {
		id, allowed, blocked, routing sql.NullString
	}
	legacy := make([]legacyKey, 0, 8)
	for rows.Next() {
		var r legacyKey
		if err := rows.Scan(&r.id, &r.allowed, &r.blocked, &r.routing); err != nil {
			return errors.Wrap(err, "scan ai_key routing migrate")
		}
		legacy = append(legacy, r)
	}
	if err := rows.Err(); err != nil {
		return errors.Wrap(err, "iterate ai_key routing migrate")
	}
	for _, r := range legacy {
		if !r.routing.Valid || strings.TrimSpace(r.routing.String) == "" {
			continue
		}
		existingAllowed := parseJSONStringList(r.allowed)
		existingBlocked := parseJSONStringList(r.blocked)
		allowed, blocked := existingAllowed, existingBlocked
		if len(allowed) == 0 || len(blocked) == 0 {
			legacyAllowed, legacyBlocked := parseLegacyAiKeyRouting(r.routing.String)
			if len(allowed) == 0 {
				allowed = legacyAllowed
			}
			if len(blocked) == 0 {
				blocked = legacyBlocked
			}
		}
		normalizedAllowed := normalizeModelKeyList(allowed)
		normalizedBlocked := normalizeModelKeyList(blocked)
		if len(normalizedAllowed) == 0 && len(normalizedBlocked) == 0 {
			continue
		}
		if stringSlicesEqualFold(normalizedAllowed, normalizeModelKeyList(existingAllowed)) &&
			stringSlicesEqualFold(normalizedBlocked, normalizeModelKeyList(existingBlocked)) {
			continue
		}
		_, err := sqlchemy.GetDB().Exec(
			fmt.Sprintf("update %s set allowed_model_keys = ?, blocked_model_keys = ? where id = ?", table),
			jsonutils.Marshal(normalizedAllowed).String(),
			jsonutils.Marshal(normalizedBlocked).String(),
			r.id.String,
		)
		if err != nil {
			return errors.Wrapf(err, "migrate ai_key %s routing model lists", r.id.String)
		}
		log.Warningf("ai_key migration: id=%s backfilled allowed_model_keys/blocked_model_keys from legacy routing JSON", r.id.String)
	}
	return nil
}

func parseJSONStringList(n sql.NullString) []string {
	if !n.Valid || strings.TrimSpace(n.String) == "" {
		return nil
	}
	var out []string
	if obj, err := jsonutils.ParseString(n.String); err == nil {
		_ = obj.Unmarshal(&out)
	}
	return out
}

// parseLegacyAiKeyRouting extracts explicit model-key lists from the removed
// ai_key.routing JSON wrapper for one-time migration only. routing.weight is ignored.
func parseLegacyAiKeyRouting(raw string) (allowed, blocked []string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var legacy struct {
		AllowedModelKeys []string `json:"allowed_model_keys"`
		BlockedModelKeys []string `json:"blocked_model_keys"`
	}
	obj, err := jsonutils.ParseString(raw)
	if err != nil || obj.Unmarshal(&legacy) != nil {
		return nil, nil
	}
	return legacy.AllowedModelKeys, legacy.BlockedModelKeys
}

func stringSlicesEqualFold(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(strings.TrimSpace(a[i]), strings.TrimSpace(b[i])) {
			return false
		}
	}
	return true
}

func normalizeModelKeyList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (k *SAiKey) BeforeInsert() {
	if len(k.Id) == 0 {
		k.Id = db.DefaultUUIDGenerator()
	}
	if k.Priority == 0 {
		k.Priority = AiKeyDefaultPriority
	}
	if strings.TrimSpace(k.Source) == "" {
		k.Source = api.AiKeySourceManual
	}
	if err := k.sealSecret(); err != nil {
		log.Errorf("ai_key sealSecret: %v", err)
	}
	k.SVirtualResourceBase.BeforeInsert()
}

func (k *SAiKey) GetSecret() string {
	return decryptAtRest(k.Id, k.Secret)
}

// sealSecret encrypts k.Secret as plaintext. Callers must only pass unencrypted
// material (create / migrate of unprefixed rows). Do not run on DB-loaded ciphertext.
func (k *SAiKey) sealSecret() error {
	if len(k.Id) == 0 {
		k.Id = db.DefaultUUIDGenerator()
	}
	enc, err := encryptAtRest(k.Id, k.Secret)
	if err != nil {
		return err
	}
	if enc != "" {
		k.Secret = enc
	}
	return nil
}

func migrateAiKeySecrets() error {
	keys := make([]SAiKey, 0)
	q := queryUnprefixedSecret(AiKeyManager.Query(), "secret")
	if err := q.All(&keys); err != nil {
		return errors.Wrap(err, "list ai_keys for secret migrate")
	}
	for i := range keys {
		k := &keys[i]
		k.SetModelManager(AiKeyManager, k)
		_, err := db.Update(k, func() error {
			return k.sealSecret()
		})
		if err != nil {
			return errors.Wrapf(err, "encrypt ai_key %s secret", k.Id)
		}
	}
	return nil
}

func (manager *SAiKeyManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiKeyListInput,
) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	q, err = manager.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, query.EnabledResourceBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}
	if id := strings.TrimSpace(query.AiProviderId); id != "" {
		q = q.Equals("ai_provider_id", id)
	}
	if query.Priority > 0 {
		q = q.Equals("priority", query.Priority)
	}
	if query.Weight > 0 {
		q = q.Equals("weight", query.Weight)
	}
	return q, nil
}

func (manager *SAiKeyManager) OrderByExtraFields(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiKeyListInput,
) (*sqlchemy.SQuery, error) {
	return manager.SVirtualResourceBaseManager.OrderByExtraFields(ctx, q, userCred, query.VirtualResourceListInput)
}

func (manager *SAiKeyManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	return q, httperrors.ErrNotFound
}

func (k *SAiKey) PerformEnable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformEnableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, k, HealthScopeKey, k.Id, true)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordKeyEnabledHealthEvent(k, true, healthActionID("en-key", userCred)); err != nil {
			log.Errorf("record enabled health event for ai_key %s: %v", k.Id, err)
		}
	}
	return nil, nil
}

func (k *SAiKey) PerformDisable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformDisableInput) (jsonutils.JSONObject, error) {
	changed, err := setResourceEnabled(ctx, userCred, k, HealthScopeKey, k.Id, false)
	if err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	if changed {
		if err := recordKeyEnabledHealthEvent(k, false, healthActionID("dis-key", userCred)); err != nil {
			log.Errorf("record disabled health event for ai_key %s: %v", k.Id, err)
		}
	}
	return nil, nil
}

func (k *SAiKey) PreUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	k.SVirtualResourceBase.PreUpdate(ctx, userCred, query, data)
	if data != nil && data.Contains("enabled") {
		rememberResourceEnabledBeforeUpdate(HealthScopeKey, k.Id)
	}
}

func (k *SAiKey) PostUpdate(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, data jsonutils.JSONObject) {
	k.SVirtualResourceBase.PostUpdate(ctx, userCred, query, data)
	if data == nil || !data.Contains("enabled") {
		return
	}
	before, ok := takeResourceEnabledBeforeUpdate(HealthScopeKey, k.Id)
	if !ok || before == k.GetEnabled() {
		return
	}
	if err := recordKeyEnabledHealthEvent(k, k.GetEnabled(), healthActionID("upd-key", userCred)); err != nil {
		log.Errorf("record updated health event for ai_key %s: %v", k.Id, err)
	}
}

func (manager *SAiKeyManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiKeyDetails {
	rows := make([]api.AiKeyDetails, len(objs))
	baseRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	providerIds := make([]string, len(objs))
	for i := range objs {
		rows[i].VirtualResourceDetails = baseRows[i]
		k := objs[i].(*SAiKey)
		providerIds[i] = k.AiProviderId
		rows[i].Weight = baseAiKeyWeight(k)
		rows[i].Priority = baseAiKeyPriority(k)
		source := strings.TrimSpace(k.Source)
		if source == "" {
			source = api.AiKeySourceManual
		}
		rows[i].Source = source
		rows[i].AllowedModelKeys = k.AllowedModelKeys
		rows[i].BlockedModelKeys = k.BlockedModelKeys
	}
	providerNames, err := db.FetchIdNameMap2(AiProviderManager, providerIds)
	if err != nil {
		log.Errorf("FetchIdNameMap2 ai_provider: %v", err)
		return rows
	}
	for i := range rows {
		rows[i].AiProviderName, _ = providerNames[providerIds[i]]
		k := objs[i].(*SAiKey)
		health := deriveAiKeyHealth(k)
		rows[i].HealthStatus = health.Status
		rows[i].HealthReasonClass = health.ReasonClass
		rows[i].CooldownUntil = health.CooldownUntil
		rows[i].LastStatusCode = health.LastStatusCode
		rows[i].LastError = health.LastError
		rows[i].LastSuccessAt = health.LastSuccessAt
		rows[i].LastFailureAt = health.LastFailureAt
		rows[i].ConsecutiveFailed = health.ConsecutiveFailed
	}
	return rows
}

// PerformRecover clears persisted invalid/quota/cooldown health for an ai_key.
func (k *SAiKey) PerformRecover(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input api.AiKeyRecoverInput) (jsonutils.JSONObject, error) {
	actor := ""
	if userCred != nil {
		actor = userCred.GetUserId()
	}
	if err := RecoverAiKey(k.Id, "recover-"+actor+"-"+db.DefaultUUIDGenerator()); err != nil {
		return nil, errors.Wrap(err, "RecoverAiKey")
	}
	return jsonutils.Marshal(api.AiKeyRecoverOutput{Id: k.Id, HealthStatus: HealthStatusActive}), nil
}

func (manager *SAiKeyManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiKeyCreateInput,
) (api.AiKeyCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}
	if input.Weight < 0 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "weight must be >= 0")
	}
	if input.Weight == 0 {
		input.Weight = 1
	}
	if input.Weight > 100 {
		return input, errors.Wrap(httperrors.ErrInputParameter, "weight must be <= 100")
	}
	priority, err := normalizeAiKeyPriority(input.Priority)
	if err != nil {
		return input, err
	}
	input.Priority = priority
	input.AllowedModelKeys = normalizeModelKeyList(input.AllowedModelKeys)
	input.BlockedModelKeys = normalizeModelKeyList(input.BlockedModelKeys)
	source := strings.ToLower(strings.TrimSpace(input.Source))
	if source == "" {
		source = api.AiKeySourceManual
	}
	switch source {
	case api.AiKeySourceManual, api.AiKeySourceProviderCreate:
		input.Source = source
	default:
		return input, errors.Wrapf(httperrors.ErrInputParameter, "invalid source %q", input.Source)
	}
	if strings.TrimSpace(input.Secret) == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "secret is required")
	}
	if strings.TrimSpace(input.AiProviderId) == "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "ai_provider_id is required")
	}
	prov, err := fetchEnabledAiProvider(ctx, userCred, input.AiProviderId)
	if err != nil {
		return input, err
	}
	input.AiProviderId = prov.Id
	if input.Enabled == nil && input.Disabled == nil {
		input.SetEnabled()
	}
	return input, nil
}

func (k *SAiKey) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiKeyUpdateInput,
) (*api.AiKeyUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = k.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}
	if input.Weight != nil && (*input.Weight < 1 || *input.Weight > 100) {
		return input, errors.Wrapf(httperrors.ErrInputParameter, "weight must be between 1 and 100, got %d", *input.Weight)
	}
	if input.Priority != nil && (*input.Priority < aiKeyMinPriority || *input.Priority > aiKeyMaxPriority) {
		return input, errors.Wrapf(httperrors.ErrInputParameter, "priority must be between %d and %d, got %d", aiKeyMinPriority, aiKeyMaxPriority, *input.Priority)
	}
	if query != nil && (query.Contains("allowed_model_keys") || query.Contains("blocked_model_keys")) {
		input.AllowedModelKeys = normalizeModelKeyList(input.AllowedModelKeys)
		input.BlockedModelKeys = normalizeModelKeyList(input.BlockedModelKeys)
	}
	if pid := strings.TrimSpace(input.AiProviderId); pid != "" {
		prov, err := fetchEnabledAiProvider(ctx, userCred, pid)
		if err != nil {
			return input, err
		}
		input.AiProviderId = prov.Id
	}
	// Update payload secret is always plaintext from the client; encrypt here
	// (BeforeUpdate must not reseal DB ciphertext).
	if s := strings.TrimSpace(input.Secret); s != "" {
		enc, err := encryptAtRest(k.Id, s)
		if err != nil {
			return input, err
		}
		input.Secret = enc
		_ = RecoverAiKey(k.Id, "secret-rotate-"+db.DefaultUUIDGenerator())
	}
	return input, nil
}
