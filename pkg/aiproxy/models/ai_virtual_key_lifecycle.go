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
	"fmt"
	"strings"
	"time"

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"
	"yunion.io/x/sqlchemy"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/cloudcommon/db"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

func normalizeRotateGraceSeconds(seconds *int) (time.Duration, error) {
	value := 3600
	if seconds != nil {
		value = *seconds
	}
	if value < 0 || value > 24*3600 {
		return 0, errors.Wrapf(httperrors.ErrInputParameter, "grace_period_seconds must be between 0 and 86400, got %d", value)
	}
	return time.Duration(value) * time.Second, nil
}

// PerformRotate issues a new secret once; the old hash stays valid for the grace window.
func (m *SAiVirtualKey) PerformRotate(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiVirtualKeyRotateInput,
) (jsonutils.JSONObject, error) {
	if !m.RevokedAt.IsZero() {
		return nil, errors.Wrap(httperrors.ErrInvalidStatus, "revoked virtual key cannot be rotated")
	}
	grace, err := normalizeRotateGraceSeconds(input.GracePeriodSeconds)
	if err != nil {
		return nil, err
	}
	newKey, err := generateUniqueVirtualKey()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	oldHash := strings.TrimSpace(m.VirtualKeyHash)
	enc, err := encryptAtRest(m.Id, newKey)
	if err != nil {
		return nil, errors.Wrap(err, "encrypt rotated virtual key")
	}
	prevHash := ""
	var prevExp time.Time
	if grace > 0 && oldHash != "" {
		prevHash = oldHash
		prevExp = now.Add(grace)
	}
	_, err = db.Update(m, func() error {
		m.PreviousHash = prevHash
		m.PreviousExpiresAt = prevExp
		m.VirtualKey = enc
		m.VirtualKeyHash = virtualKeyDigest(newKey)
		m.SecretPrefix = virtualKeyPrefixOf(newKey)
		return nil
	})
	if err != nil {
		return nil, errors.Wrap(err, "rotate ai_virtual_key")
	}
	if prevHash == "" {
		// db.Update skips zero values; explicitly clear the previous grace fields.
		if _, err := sqlchemy.GetDB().Exec(
			"UPDATE "+AiVirtualKeyManager.TableSpec().Name()+" SET previous_hash = '', previous_expires_at = NULL WHERE id = ?",
			m.Id,
		); err != nil {
			return nil, errors.Wrap(err, "clear previous virtual key grace")
		}
		m.PreviousHash = ""
		m.PreviousExpiresAt = time.Time{}
	}
	return jsonutils.Marshal(api.AiVirtualKeyRotateOutput{
		Id:                m.Id,
		Name:              m.Name,
		VirtualKey:        newKey,
		SecretPrefix:      m.SecretPrefix,
		PreviousExpiresAt: prevExp,
		ExpiresAt:         m.ExpiresAt,
	}), nil
}

// CustomizeDelete clears route authorizations owned by the key before deletion.
func (m *SAiVirtualKey) CustomizeDelete(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	data jsonutils.JSONObject,
) error {
	if err := deleteApiKeyRoutesByApiKey(m.Id); err != nil {
		return errors.Wrap(err, "delete ai_api_key_routes")
	}
	return nil
}

// virtualKeySecretForReveal decrypts the stored secret and verifies it against
// the persisted digest. Error messages never include plaintext or ciphertext.
func virtualKeySecretForReveal(m *SAiVirtualKey) (string, error) {
	if m == nil {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "virtual key not found")
	}
	if !m.RevokedAt.IsZero() {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "revoked virtual key secret cannot be revealed")
	}
	plain := strings.TrimSpace(m.GetVirtualKey())
	if plain == "" {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "virtual key secret unavailable")
	}
	storedHash := strings.TrimSpace(m.VirtualKeyHash)
	if storedHash == "" || !strings.EqualFold(virtualKeyDigest(plain), storedHash) {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "virtual key secret unavailable")
	}
	return plain, nil
}

func virtualKeyRevealAuditNote(m *SAiVirtualKey) string {
	if m == nil {
		return "virtual key secret revealed"
	}
	return fmt.Sprintf("virtual key secret revealed id=%s name=%s secret_prefix=%s", strings.TrimSpace(m.Id), strings.TrimSpace(m.Name), strings.TrimSpace(m.SecretPrefix))
}

// PerformReveal returns the current virtual key plaintext to an authorized
// caller and records an audit event that never contains the secret.
func (m *SAiVirtualKey) PerformReveal(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiVirtualKeyRevealInput,
) (jsonutils.JSONObject, error) {
	_ = query
	_ = input
	plain, err := virtualKeySecretForReveal(m)
	if err != nil {
		return nil, err
	}
	prefix := strings.TrimSpace(m.SecretPrefix)
	if prefix == "" {
		prefix = virtualKeyPrefixOf(plain)
	}
	logclient.AddActionLogWithContext(ctx, m, "reveal", virtualKeyRevealAuditNote(m), userCred, true)
	return jsonutils.Marshal(api.AiVirtualKeyRevealOutput{
		Id:           m.Id,
		Name:         m.Name,
		VirtualKey:   plain,
		SecretPrefix: prefix,
		ExpiresAt:    m.ExpiresAt,
	}), nil
}

// PerformRevoke permanently disables the key while keeping the row for history.
func (m *SAiVirtualKey) PerformRevoke(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiVirtualKeyRevokeInput,
) (jsonutils.JSONObject, error) {
	now := time.Now().UTC()
	if m.RevokedAt.IsZero() {
		_, err := db.Update(m, func() error {
			m.RevokedAt = now
			return nil
		})
		if err != nil {
			return nil, errors.Wrap(err, "revoke ai_virtual_key")
		}
	} else {
		now = m.RevokedAt
	}
	return jsonutils.Marshal(api.AiVirtualKeyRevokeOutput{Id: m.Id, RevokedAt: now}), nil
}

// PerformSetRoutes replaces explicit route authorizations for this key.
func (m *SAiVirtualKey) PerformSetRoutes(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiVirtualKeySetRoutesInput,
) (jsonutils.JSONObject, error) {
	routeIds := make([]string, 0, len(input.Routes))
	seen := make(map[string]struct{}, len(input.Routes))
	for _, ref := range input.Routes {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		route, err := fetchRouteInProject(ref, m.ProjectId)
		if err != nil {
			return nil, errors.Wrapf(err, "resolve route %q", ref)
		}
		if _, ok := seen[route.Id]; ok {
			continue
		}
		seen[route.Id] = struct{}{}
		routeIds = append(routeIds, route.Id)
	}
	tx, err := sqlchemy.GetDB().Begin()
	if err != nil {
		return nil, errors.Wrap(err, "begin set routes transaction")
	}
	table := AiApiKeyRouteManager.TableSpec().Name()
	if _, err := tx.Exec("DELETE FROM "+table+" WHERE api_key_id = ?", m.Id); err != nil {
		_ = tx.Rollback()
		return nil, errors.Wrap(err, "clear ai_api_key_routes")
	}
	for _, rid := range routeIds {
		if _, err := tx.Exec("INSERT INTO "+table+" (api_key_id, route_id) VALUES (?, ?)", m.Id, rid); err != nil {
			_ = tx.Rollback()
			return nil, errors.Wrap(err, "insert ai_api_key_route")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.Wrap(err, "commit set routes transaction")
	}
	return jsonutils.Marshal(api.AiVirtualKeySetRoutesOutput{Id: m.Id, RouteIds: routeIds}), nil
}

func fetchRouteInProject(idOrName, projectId string) (*SAiRouting, error) {
	route := SAiRouting{}
	q := AiRoutingManager.Query().Equals("tenant_id", projectId).Equals("name", idOrName)
	if err := q.First(&route); err == nil {
		return &route, nil
	}
	obj, err := AiRoutingManager.FetchById(idOrName)
	if err != nil {
		return nil, errors.Wrap(err, "fetch ai_routing")
	}
	route = *obj.(*SAiRouting)
	if strings.TrimSpace(route.ProjectId) != strings.TrimSpace(projectId) {
		return nil, errors.Wrap(httperrors.ErrForbidden, "ai_routing belongs to another project")
	}
	return &route, nil
}

// validateVirtualKeyUsable enforces expiry/revocation/tenant invariants.
func validateVirtualKeyUsable(vk *SAiVirtualKey, now time.Time) error {
	if vk == nil {
		return errors.Wrap(httperrors.ErrInvalidStatus, "virtual key not found or disabled")
	}
	if !vk.RevokedAt.IsZero() {
		return errors.Wrap(httperrors.ErrInvalidStatus, "virtual key revoked")
	}
	if !vk.ExpiresAt.IsZero() && !now.Before(vk.ExpiresAt) {
		return errors.Wrap(httperrors.ErrInvalidStatus, "virtual key expired")
	}
	if strings.TrimSpace(vk.ProjectId) == "" {
		return errors.Wrap(httperrors.ErrInvalidStatus, "virtual key has no project")
	}
	return nil
}

// virtualKeyAllowsRoute enforces explicit route authorization (deny by default for new keys).
func virtualKeyAllowsRoute(vk *SAiVirtualKey, routeID string) (bool, error) {
	if vk == nil {
		return false, nil
	}
	if vk.AllowAllRoutes {
		return true, nil
	}
	return ApiKeyHasRoute(context.Background(), vk.Id, routeID)
}
