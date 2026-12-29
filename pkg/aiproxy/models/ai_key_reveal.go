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

	"yunion.io/x/jsonutils"
	"yunion.io/x/pkg/errors"

	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/mcclient"
	"yunion.io/x/onecloud/pkg/util/logclient"
)

// aiKeySecretForReveal decrypts the stored credential secret. Error messages
// never include plaintext or ciphertext.
func aiKeySecretForReveal(k *SAiKey) (string, error) {
	if k == nil {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_key secret unavailable")
	}
	plain := strings.TrimSpace(k.GetSecret())
	if plain == "" {
		return "", errors.Wrap(httperrors.ErrInvalidStatus, "ai_key secret unavailable")
	}
	return plain, nil
}

func aiKeyRevealAuditNote(k *SAiKey) string {
	if k == nil {
		return "ai_key secret revealed"
	}
	return fmt.Sprintf(
		"ai_key secret revealed id=%s name=%s ai_provider_id=%s",
		strings.TrimSpace(k.Id),
		strings.TrimSpace(k.Name),
		strings.TrimSpace(k.AiProviderId),
	)
}

// PerformReveal returns the decrypted upstream API key secret to an authorized
// caller and records an audit event that never contains the secret.
func (k *SAiKey) PerformReveal(
	ctx context.Context,
	userCred mcclient.TokenCredential,
	query jsonutils.JSONObject,
	input api.AiKeyRevealInput,
) (jsonutils.JSONObject, error) {
	_ = query
	_ = input
	plain, err := aiKeySecretForReveal(k)
	if err != nil {
		return nil, err
	}
	logclient.AddActionLogWithContext(ctx, k, "reveal", aiKeyRevealAuditNote(k), userCred, true)
	return jsonutils.Marshal(api.AiKeyRevealOutput{
		Id:           strings.TrimSpace(k.Id),
		Name:         strings.TrimSpace(k.Name),
		AiProviderId: strings.TrimSpace(k.AiProviderId),
		Secret:       plain,
	}), nil
}
