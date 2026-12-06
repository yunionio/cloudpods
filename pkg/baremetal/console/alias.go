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

package console

import (
	"yunion.io/x/onecloud/pkg/baremetal/console/api"
	"yunion.io/x/onecloud/pkg/util/redfish/bmconsole"
)

// Compatibility aliases so callers can keep importing console.
type (
	ConsoleJNLPInput  = api.ConsoleJNLPInput
	BMCConsoleSupport = api.BMCConsoleSupport
	IBmcConsoleDriver = api.IBmcConsoleDriver
)

const DriverNameDefault = api.DriverNameDefault

var (
	RegisterDriver           = api.RegisterDriver
	GetDriver                = api.GetDriver
	GetDefaultDriver         = api.GetDefaultDriver
	MatchOem                 = api.MatchOem
	LooksLikeJNLP            = api.LooksLikeJNLP
	DefaultDetectBMCConsoles = api.DefaultDetectBMCConsoles
	DetectBMCConsoles        = api.DetectBMCConsoles
)

func NewBMCConsole(input *ConsoleJNLPInput) *bmconsole.SBMCConsole {
	return api.NewBMCConsole(input)
}
