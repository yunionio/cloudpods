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

package hp

import (
	"context"

	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/cloudcommon/types"
)

type sDriver struct{}

func init() {
	api.RegisterDriver(&sDriver{})
}

func (d *sDriver) GetName() string {
	return types.OEM_NAME_HP
}

func (d *sDriver) Match(manufacture string) bool {
	return api.MatchOem(manufacture, types.OEM_NAME_HP, types.OEM_NAME_HPE)
}

func (d *sDriver) GetConsoleJNLP(ctx context.Context, input *api.ConsoleJNLPInput) (string, error) {
	return api.NewBMCConsole(input).GetIloConsoleJNLP(ctx)
}

func (d *sDriver) GetHTML5Console(ctx context.Context, input *api.ConsoleJNLPInput) (string, error) {
	return openHTML5Proxy(ctx, input, currentHTML5Public())
}

func (d *sDriver) DetectBMCConsoles(ctx context.Context, input *api.ConsoleJNLPInput) (api.BMCConsoleSupport, error) {
	return detectBMCConsoles(ctx, input)
}
