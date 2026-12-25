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
	stderrors "errors"

	"yunion.io/x/pkg/util/httputils"

	"yunion.io/x/onecloud/pkg/aiproxy/engine"
)

// PublicErrorToHTTP converts engine public errors into onecloud HTTP errors.
func PublicErrorToHTTP(err error) error {
	if err == nil {
		return nil
	}
	var pe *engine.PublicError
	if !stderrors.As(err, &pe) {
		return err
	}
	status := engine.HTTPStatus(pe.Code)
	return httputils.NewJsonClientError(status, pe.Code, "%s", pe.Message)
}
