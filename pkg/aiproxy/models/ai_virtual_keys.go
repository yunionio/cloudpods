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
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"yunion.io/x/jsonutils"
	"yunion.io/x/log"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/pkg/tristate"
	"yunion.io/x/pkg/util/rbacscope"
	"yunion.io/x/sqlchemy"

	"yunion.io/x/onecloud/pkg/apis"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/stringutils2"
)

const virtualKeyPrefix = "sk-"

// SAiVirtualKey stores a client-facing virtual API key; upstream routing is resolved from project-scoped ai_routing rules.
type SAiVirtualKey struct {
	db.SVirtualResourceBase
	db.SEnabledResourceBase

	// OwnerId is the user that owns this virtual key within the project.
	OwnerId string `width:"128" charset:"ascii" index:"true" list:"user" nullable:"false" create:"optional" update:"user"`
	// VirtualKey stores the client token encrypted at rest with the row id.
	// Response serialization always overwrites it with the one-time create plaintext
	// or an empty string, so the stored ciphertext is never returned.
	VirtualKey string `width:"512" charset:"ascii" nullable:"false" list:"user" create:"optional" get:"user" log:"skip"`
	// VirtualKeyHash is SHA256 of the plaintext token for auth lookup.
	VirtualKeyHash string `width:"64" charset:"ascii" nullable:"true" unique:"true"`
	// SecretPrefix is the display-only prefix of the plaintext key; plaintext is never returned by list/get.
	SecretPrefix string `width:"16" charset:"ascii" nullable:"true" list:"user"`
	// AllowAllRoutes authorizes this key for every enabled route in its project.
	AllowAllRoutes bool      `default:"false" nullable:"false" list:"user" create:"optional" update:"user"`
	ExpiresAt      time.Time `nullable:"true" list:"user" create:"optional" update:"user"`
	RevokedAt      time.Time `nullable:"true" list:"user"`
	LastUsedAt     time.Time `nullable:"true" list:"user"`
	// PreviousHash/PreviousExpiresAt implement the rotate grace window.
	PreviousHash      string    `width:"64" charset:"ascii" nullable:"true" index:"true" log:"skip"`
	PreviousExpiresAt time.Time `nullable:"true"`
	// AuthzVersion marks keys created after the route-authorization model; 0 means legacy.
	AuthzVersion int `default:"0" nullable:"false" log:"skip"`
	// Limits constrains allowed providers, per-request max_tokens, and request rate.
	Limits *api.SAiVirtualKeyLimits `length:"medium" charset:"utf8" list:"user" create:"optional" update:"user"`
}

type SAiVirtualKeyManager struct {
	db.SVirtualResourceBaseManager
	db.SEnabledResourceBaseManager

	// pendingSecrets holds one-time plaintext secrets between create and the create response.
	pendingSecrets sync.Map
}

const pendingSecretTTL = 30 * time.Second

type pendingSecret struct {
	value     string
	expiresAt time.Time
}

var AiVirtualKeyManager *SAiVirtualKeyManager

func init() {
	AiVirtualKeyManager = &SAiVirtualKeyManager{
		SVirtualResourceBaseManager: db.NewVirtualResourceBaseManager(
			SAiVirtualKey{},
			"ai_virtual_keys_tbl",
			"ai_virtual_key",
			"ai_virtual_keys",
		),
	}
	AiVirtualKeyManager.SetVirtualObject(AiVirtualKeyManager)
}

func (manager *SAiVirtualKeyManager) InitializeData() error {
	if err := migrateAiVirtualKeys(); err != nil {
		return err
	}
	return migrateAiVirtualKeyAuthz()
}

// migrateAiVirtualKeyAuthz keeps keys created before route authorization usable
// by marking them allow_all_routes=true once. New keys are created with AuthzVersion=1.
func migrateAiVirtualKeyAuthz() error {
	rows := make([]SAiVirtualKey, 0)
	if err := AiVirtualKeyManager.Query().Equals("authz_version", 0).All(&rows); err != nil {
		return errors.Wrap(err, "list legacy ai_virtual_keys for authz migration")
	}
	for i := range rows {
		m := &rows[i]
		m.SetModelManager(AiVirtualKeyManager, m)
		_, err := db.Update(m, func() error {
			m.AllowAllRoutes = true
			m.AuthzVersion = 1
			return nil
		})
		if err != nil {
			return errors.Wrapf(err, "migrate ai_virtual_key %s authz", m.Id)
		}
	}
	return nil
}

func (m *SAiVirtualKey) BeforeInsert() {
	if len(m.Id) == 0 {
		m.Id = db.DefaultUUIDGenerator()
	}
	m.AuthzVersion = 1
	if err := m.sealVirtualKey(); err != nil {
		log.Errorf("ai_virtual_key sealVirtualKey: %v", err)
	}
	m.SVirtualResourceBase.BeforeInsert()
}

func (m *SAiVirtualKey) BeforeUpdate() {
	// Never reseal here: DB-loaded virtual_key is already ciphertext. Only
	// refresh hash from the current stored value (plaintext or aescfb64).
	plain := strings.TrimSpace(decryptAtRest(m.Id, m.VirtualKey))
	if plain != "" {
		m.VirtualKeyHash = virtualKeyDigest(plain)
		if m.SecretPrefix == "" {
			m.SecretPrefix = virtualKeyPrefixOf(plain)
		}
	}
}

func (m *SAiVirtualKey) GetVirtualKey() string {
	return decryptAtRest(m.Id, m.VirtualKey)
}

func virtualKeyPrefixOf(plain string) string {
	plain = strings.TrimSpace(plain)
	if len(plain) <= 8 {
		return plain
	}
	return plain[:8]
}

// sealVirtualKey encrypts VirtualKey as plaintext and sets VirtualKeyHash.
// Callers must only pass unencrypted material (create / migrate of unprefixed rows).
func (m *SAiVirtualKey) sealVirtualKey() error {
	if len(m.Id) == 0 {
		m.Id = db.DefaultUUIDGenerator()
	}
	plain := strings.TrimSpace(m.VirtualKey)
	if plain == "" {
		return nil
	}
	m.VirtualKeyHash = virtualKeyDigest(plain)
	if m.SecretPrefix == "" {
		m.SecretPrefix = virtualKeyPrefixOf(plain)
	}
	enc, err := encryptAtRest(m.Id, plain)
	if err != nil {
		return err
	}
	m.VirtualKey = enc
	return nil
}

func migrateAiVirtualKeys() error {
	keys := make([]SAiVirtualKey, 0)
	q := AiVirtualKeyManager.Query().IsNotEmpty("virtual_key")
	q = q.Filter(sqlchemy.OR(
		sqlchemy.NOT(sqlchemy.Startswith(q.Field("virtual_key"), atRestPrefix)),
		sqlchemy.IsNullOrEmpty(q.Field("virtual_key_hash")),
		sqlchemy.IsNullOrEmpty(q.Field("secret_prefix")),
	))
	if err := q.All(&keys); err != nil {
		return errors.Wrap(err, "list ai_virtual_keys for migrate")
	}
	for i := range keys {
		m := &keys[i]
		m.SetModelManager(AiVirtualKeyManager, m)
		_, err := db.Update(m, func() error {
			if secretLooksEncrypted(m.VirtualKey) {
				plain := strings.TrimSpace(decryptAtRest(m.Id, m.VirtualKey))
				if plain != "" {
					m.VirtualKeyHash = virtualKeyDigest(plain)
					if m.SecretPrefix == "" {
						m.SecretPrefix = virtualKeyPrefixOf(plain)
					}
				}
				return nil
			}
			return m.sealVirtualKey()
		})
		if err != nil {
			return errors.Wrapf(err, "encrypt ai_virtual_key %s", m.Id)
		}
	}
	return nil
}

// OnCreateComplete keeps the plaintext only for the immediate create response.
// Subsequent list/get reads return SecretPrefix instead of the plaintext.
func (manager *SAiVirtualKeyManager) OnCreateComplete(
	ctx context.Context,
	items []db.IModel,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	data []jsonutils.JSONObject,
) {
	now := time.Now()
	manager.cleanupPendingSecrets(now)
	for _, item := range items {
		vk, ok := item.(*SAiVirtualKey)
		if !ok {
			continue
		}
		if plain := strings.TrimSpace(vk.GetVirtualKey()); plain != "" {
			manager.pendingSecrets.Store(vk.Id, pendingSecret{
				value:     plain,
				expiresAt: now.Add(pendingSecretTTL),
			})
		}
	}
}

func (manager *SAiVirtualKeyManager) cleanupPendingSecrets(now time.Time) {
	manager.pendingSecrets.Range(func(key, value interface{}) bool {
		entry, ok := value.(pendingSecret)
		if !ok || now.After(entry.expiresAt) {
			manager.pendingSecrets.CompareAndDelete(key, value)
		}
		return true
	})
}

func (m *SAiVirtualKey) GetOwnerId() mcclient.IIdentityProvider {
	owner := db.SOwnerId{
		UserId:    m.OwnerId,
		DomainId:  m.DomainId,
		ProjectId: m.ProjectId,
	}
	return &owner
}

func (manager *SAiVirtualKeyManager) NamespaceScope() rbacscope.TRbacScope {
	return rbacscope.ScopeUser
}

func (m *SAiVirtualKey) IsOwner(userCred mcclient.TokenCredential) bool {
	return userCred.GetUserId() == m.OwnerId
}

func (manager *SAiVirtualKeyManager) ResourceScope() rbacscope.TRbacScope {
	return rbacscope.ScopeUser
}

func (manager *SAiVirtualKeyManager) FetchOwnerId(ctx context.Context, data jsonutils.JSONObject) (mcclient.IIdentityProvider, error) {
	return db.FetchUserInfo(ctx, data)
}

func (manager *SAiVirtualKeyManager) FilterByOwner(
	ctx context.Context,
	q *sqlchemy.SQuery,
	man db.FilterByOwnerProvider,
	userCred mcclient.TokenCredential,
	owner mcclient.IIdentityProvider,
	scope rbacscope.TRbacScope,
) *sqlchemy.SQuery {
	if owner != nil && scope == rbacscope.ScopeUser {
		if uid := strings.TrimSpace(owner.GetUserId()); uid != "" {
			q = q.Equals("owner_id", uid)
		}
	}
	return q
}

func (manager *SAiVirtualKeyManager) ListItemFilter(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiVirtualKeyListInput,
) (*sqlchemy.SQuery, error) {
	var err error
	q, err = manager.SVirtualResourceBaseManager.ListItemFilter(ctx, q, userCred, query.VirtualResourceListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SVirtualResourceBaseManager.ListItemFilter")
	}
	q, err = manager.SEnabledResourceBaseManager.ListItemFilter(ctx, q, userCred, query.EnabledResourceBaseListInput)
	if err != nil {
		return nil, errors.Wrap(err, "SEnabledResourceBaseManager.ListItemFilter")
	}
	if v := strings.TrimSpace(query.VirtualKey); v != "" {
		q = q.Equals("virtual_key_hash", virtualKeyDigest(v))
	}
	userId := strings.TrimSpace(query.UserId)
	if userId != "" {
		if !db.IsAdminAllowList(userCred, manager).Result.IsAllow() {
			return nil, httperrors.NewForbiddenError("only admin may filter by user_id")
		}
		uc, err := db.UserCacheManager.FetchUserByIdOrName(ctx, userId)
		if err != nil {
			return nil, errors.Wrap(err, "fetch user")
		}
		q = q.Equals("owner_id", uc.Id)
	} else if !db.IsAdminAllowList(userCred, manager).Result.IsAllow() {
		q = q.Equals("owner_id", userCred.GetUserId())
	}
	return q, nil
}

func (manager *SAiVirtualKeyManager) OrderByExtraFields(
	ctx context.Context,
	q *sqlchemy.SQuery,
	userCred mcclient.TokenCredential,
	query api.AiVirtualKeyListInput,
) (*sqlchemy.SQuery, error) {
	return manager.SVirtualResourceBaseManager.OrderByExtraFields(ctx, q, userCred, query.VirtualResourceListInput)
}

func (manager *SAiVirtualKeyManager) QueryDistinctExtraField(q *sqlchemy.SQuery, field string) (*sqlchemy.SQuery, error) {
	q, err := manager.SVirtualResourceBaseManager.QueryDistinctExtraField(q, field)
	if err == nil {
		return q, nil
	}
	return q, httperrors.ErrNotFound
}

func (manager *SAiVirtualKeyManager) FetchCustomizeColumns(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	objs []interface{},
	fields stringutils2.SSortedStrings,
	isList bool,
) []api.AiVirtualKeyDetails {
	rows := make([]api.AiVirtualKeyDetails, len(objs))
	virtRows := manager.SVirtualResourceBaseManager.FetchCustomizeColumns(ctx, userCred, query, objs, fields, isList)
	userIds := make([]string, len(objs))
	for i := range objs {
		rows[i].VirtualResourceDetails = virtRows[i]
		vk := objs[i].(*SAiVirtualKey)
		rows[i].SecretPrefix = vk.SecretPrefix
		rows[i].AllowAllRoutes = vk.AllowAllRoutes
		rows[i].ExpiresAt = vk.ExpiresAt
		rows[i].RevokedAt = vk.RevokedAt
		rows[i].LastUsedAt = vk.LastUsedAt
		rows[i].VirtualKey = manager.virtualKeyForResponse(vk, isList)
		if strings.TrimSpace(vk.OwnerId) != "" {
			userIds[i] = vk.OwnerId
		}
		if healthDBReady() {
			if routeIDs, rerr := ApiKeyAuthorizedRouteIds(ctx, vk.Id); rerr == nil {
				rows[i].AuthorizedRouteIds = routeIDs
			}
			if used, amount, resetAt, qerr := VirtualKeyQuotaUsage(vk, time.Now().UTC()); qerr == nil && amount > 0 {
				rows[i].QuotaUsed = used
				rows[i].QuotaAmount = amount
				if amount > used {
					rows[i].QuotaRemaining = amount - used
				}
				rows[i].QuotaResetAt = resetAt
			}
		}
	}
	userMaps, err := db.FetchIdNameMap2(db.UserCacheManager, userIds)
	if err != nil {
		log.Errorf("FetchIdNameMap2 fail: %v", err)
		return rows
	}
	for i := range rows {
		rows[i].OwnerName, _ = userMaps[userIds[i]]
	}
	return rows
}

// virtualKeyForResponse returns the plaintext once for create, empty otherwise,
// and clears the in-memory model field so the framework's model merge cannot leak ciphertext.
func (manager *SAiVirtualKeyManager) virtualKeyForResponse(vk *SAiVirtualKey, isList bool) string {
	secret := manager.createResponseSecret(vk.Id, isList)
	vk.VirtualKey = secret
	return secret
}

// createResponseSecret returns the plaintext only once, for the create response.
// Entries expire so an unexpected serialization path cannot retain secrets in memory.
func (manager *SAiVirtualKeyManager) createResponseSecret(id string, isList bool) string {
	if isList || id == "" {
		return ""
	}
	v, ok := manager.pendingSecrets.LoadAndDelete(id)
	if !ok {
		return ""
	}
	entry, ok := v.(pendingSecret)
	if !ok || time.Now().After(entry.expiresAt) {
		return ""
	}
	return entry.value
}

func (m *SAiVirtualKey) PerformEnable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformEnableInput) (jsonutils.JSONObject, error) {
	if err := db.EnabledPerformEnable(m, ctx, userCred, true); err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	return nil, nil
}

func (m *SAiVirtualKey) PerformDisable(ctx context.Context, userCred mcclient.TokenCredential, query jsonutils.JSONObject, input apis.PerformDisableInput) (jsonutils.JSONObject, error) {
	if err := db.EnabledPerformEnable(m, ctx, userCred, false); err != nil {
		return nil, errors.Wrap(err, "EnabledPerformEnable")
	}
	return nil, nil
}

func (manager *SAiVirtualKeyManager) ValidateCreateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	ownerId mcclient.IIdentityProvider,
	query jsonutils.JSONObject,
	input api.AiVirtualKeyCreateInput,
) (api.AiVirtualKeyCreateInput, error) {
	var err error
	input.VirtualResourceCreateInput, err = manager.SVirtualResourceBaseManager.ValidateCreateData(ctx, userCred, ownerId, query, input.VirtualResourceCreateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBaseManager.ValidateCreateData")
	}

	if strings.TrimSpace(input.OwnerId) == "" {
		input.OwnerId = userCred.GetUserId()
	} else if !db.IsAdminAllowList(userCred, manager).Result.IsAllow() && input.OwnerId != userCred.GetUserId() {
		return input, httperrors.NewForbiddenError("cannot create virtual key for another user")
	}

	if err := validateAiVirtualKeyLimits(ctx, userCred, input.Limits); err != nil {
		return input, err
	}

	vk := strings.TrimSpace(input.VirtualKey)
	if vk != "" {
		if !strings.HasPrefix(vk, virtualKeyPrefix) {
			return input, errors.Wrapf(httperrors.ErrInputParameter, "virtual_key must start with %q", virtualKeyPrefix)
		}
		if len(vk) > 128 {
			return input, errors.Wrap(httperrors.ErrInputParameter, "virtual_key too long")
		}
		exists, err := aiVirtualKeyExists(vk)
		if err != nil {
			return input, err
		}
		if exists {
			return input, errors.Wrap(httperrors.ErrConflict, "virtual_key already exists")
		}
		input.VirtualKey = vk
	} else {
		input.VirtualKey, err = generateUniqueVirtualKey()
		if err != nil {
			return input, err
		}
	}

	if input.Enabled.IsNone() {
		input.Enabled = tristate.True
	}

	return input, nil
}

func (m *SAiVirtualKey) ValidateUpdateData(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input *api.AiVirtualKeyUpdateInput,
) (*api.AiVirtualKeyUpdateInput, error) {
	var err error
	input.VirtualResourceBaseUpdateInput, err = m.SVirtualResourceBase.ValidateUpdateData(ctx, userCred, query, input.VirtualResourceBaseUpdateInput)
	if err != nil {
		return input, errors.Wrap(err, "SVirtualResourceBase.ValidateUpdateData")
	}
	if err := validateAiVirtualKeyLimits(ctx, userCred, input.Limits); err != nil {
		return input, err
	}
	// Secret material is immutable after creation; rotation is a separate action.
	if vk := strings.TrimSpace(input.VirtualKey); vk != "" {
		return input, errors.Wrap(httperrors.ErrInputParameter, "virtual_key cannot be updated; create a new key or rotate")
	}
	return input, nil
}

func validateAiVirtualKeyLimits(ctx context.Context, userCred mcclient.TokenCredential, lim *api.SAiVirtualKeyLimits) error {
	if lim == nil {
		return nil
	}
	if lim.MaxTokensPerRequest < 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "limits.max_tokens_per_request must be >= 0")
	}
	if lim.RequestsPerMinute < 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "limits.requests_per_minute must be >= 0")
	}
	if lim.TokensPerMinute < 0 {
		return errors.Wrap(httperrors.ErrInputParameter, "limits.tokens_per_minute must be >= 0")
	}
	quota, err := api.NormalizeVirtualKeyQuota(lim.Quota)
	if err != nil {
		return errors.Wrap(httperrors.ErrInputParameter, err.Error())
	}
	lim.Quota = quota
	if len(lim.AllowedAiProviderIds) == 0 {
		return nil
	}
	resolved := make([]string, 0, len(lim.AllowedAiProviderIds))
	for _, idOrName := range lim.AllowedAiProviderIds {
		idOrName = strings.TrimSpace(idOrName)
		if idOrName == "" {
			continue
		}
		pObj, err := AiProviderManager.FetchByIdOrName(ctx, userCred, idOrName)
		if err != nil {
			return errors.Wrapf(err, "limits.allowed_ai_provider_ids: fetch %q", idOrName)
		}
		prov := pObj.(*SAiProvider)
		if !prov.GetEnabled() {
			return errors.Wrapf(httperrors.ErrInvalidStatus, "limits.allowed_ai_provider_ids: ai_provider %q disabled", idOrName)
		}
		resolved = append(resolved, prov.Id)
	}
	lim.AllowedAiProviderIds = resolved
	return nil
}

func aiVirtualKeyExists(virtualKey string) (bool, error) {
	digest := virtualKeyDigest(virtualKey)
	if digest == "" {
		return false, nil
	}
	cnt, err := AiVirtualKeyManager.Query().Equals("virtual_key_hash", digest).CountWithError()
	if err != nil {
		return false, errors.Wrap(err, "count ai_virtual_key")
	}
	return cnt > 0, nil
}

func generateUniqueVirtualKey() (string, error) {
	const maxAttempts = 8
	for i := 0; i < maxAttempts; i++ {
		vk := virtualKeyPrefix + strings.ReplaceAll(uuid.New().String(), "-", "")
		exists, err := aiVirtualKeyExists(vk)
		if err != nil {
			return "", err
		}
		if !exists {
			return vk, nil
		}
	}
	return "", errors.Wrap(httperrors.ErrConflict, "failed to generate unique virtual_key")
}
