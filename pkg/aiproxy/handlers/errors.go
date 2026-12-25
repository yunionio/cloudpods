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

package handlers

import (
	"context"
	stderrors "errors"
	"net/http"
	"strconv"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/models"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/pkg/util/httputils"
)

func aiProxyErrorStatus(err error) int {
	var le *models.ApiKeyLimitError
	if stderrors.As(err, &le) {
		return le.HTTPStatus
	}
	return http.StatusInternalServerError
}

func aiProxyErrorCode(err error) string {
	var le *models.ApiKeyLimitError
	if stderrors.As(err, &le) {
		return le.Code
	}
	return "internal_error"
}

// writeAIProxyError renders typed admission errors with proper HTTP status/headers.
func writeAIProxyError(ctx context.Context, w http.ResponseWriter, err error) {
	var le *models.ApiKeyLimitError
	if stderrors.As(err, &le) {
		if le.RetryAfterSeconds > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(le.RetryAfterSeconds))
		}
		if !le.ResetAt.IsZero() {
			w.Header().Set("X-Ai-Reset-At", le.ResetAt.UTC().Format(time.RFC3339))
		}
		httperrors.HTTPError(ctx, w, le.Message, le.HTTPStatus, le.Code, httputils.Error{})
		return
	}
	httperrors.GeneralServerError(ctx, w, err)
}
