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

package api

import (
	"context"
	"strings"

	"yunion.io/x/onecloud/pkg/cloudcommon/types"
	"yunion.io/x/onecloud/pkg/httperrors"
	"yunion.io/x/onecloud/pkg/util/redfish/bmconsole"
)

// ConsoleJNLPInput is the BMC identity used to fetch a console.
type ConsoleJNLPInput struct {
	Host         string
	Username     string
	Password     string
	SerialNumber string
	Model        string
}

// BMCConsoleSupport is the detect-bmc-consoles response body.
type BMCConsoleSupport struct {
	Jnlp bool `json:"jnlp"`
	H5   bool `json:"h5"`
	// Sol is true when the BMC has IPMI and supports Serial Over LAN.
	Sol bool `json:"sol"`
}

// IBmcConsoleDriver is the BMC vendor console driver.
type IBmcConsoleDriver interface {
	GetName() string
	Match(manufacture string) bool
	GetConsoleJNLP(ctx context.Context, input *ConsoleJNLPInput) (string, error)
	GetHTML5Console(ctx context.Context, input *ConsoleJNLPInput) (string, error)
	DetectBMCConsoles(ctx context.Context, input *ConsoleJNLPInput) (BMCConsoleSupport, error)
}

const DriverNameDefault = "default"

var (
	consoleDrivers []IBmcConsoleDriver
	defaultDriver  IBmcConsoleDriver = &sDefaultDriver{}
)

func RegisterDriver(drv IBmcConsoleDriver) {
	consoleDrivers = append(consoleDrivers, drv)
}

// GetDriver returns the console driver that handles manufacture.
// When no vendor driver matches, the default driver is returned.
func GetDriver(manufacture string) IBmcConsoleDriver {
	for _, drv := range consoleDrivers {
		if drv.Match(manufacture) {
			return drv
		}
	}
	return defaultDriver
}

// GetDefaultDriver returns the fallback driver used for unmatched manufactures.
func GetDefaultDriver() IBmcConsoleDriver {
	return defaultDriver
}

// sDefaultDriver is used when manufacture does not match any vendor driver.
// JNLP/HTML5 are not implemented; Detect still succeeds so callers can report Sol.
type sDefaultDriver struct{}

func (d *sDefaultDriver) GetName() string {
	return DriverNameDefault
}

func (d *sDefaultDriver) Match(manufacture string) bool {
	return false
}

func (d *sDefaultDriver) GetConsoleJNLP(ctx context.Context, input *ConsoleJNLPInput) (string, error) {
	return "", httperrors.NewNotImplementedError("Unsupported manufacture console JNLP")
}

func (d *sDefaultDriver) GetHTML5Console(ctx context.Context, input *ConsoleJNLPInput) (string, error) {
	return "", httperrors.NewNotImplementedError("Unsupported manufacture HTML5 console")
}

func (d *sDefaultDriver) DetectBMCConsoles(ctx context.Context, input *ConsoleJNLPInput) (BMCConsoleSupport, error) {
	return BMCConsoleSupport{}, nil
}

// MatchOem reports whether manufacture maps to one of the OEM names.
func MatchOem(manufacture string, names ...string) bool {
	oem := types.ManufactureOemName(manufacture)
	for _, name := range names {
		if oem == name {
			return true
		}
	}
	return false
}

// NewBMCConsole builds the shared Redfish/BMC HTTP helper for a driver.
func NewBMCConsole(input *ConsoleJNLPInput) *bmconsole.SBMCConsole {
	return bmconsole.NewBMCConsole(input.Host, input.Username, input.Password, false)
}

// LooksLikeJNLP reports whether body looks like a Java Web Start JNLP document.
func LooksLikeJNLP(body []byte) bool {
	return strings.Contains(strings.ToLower(string(body)), "<jnlp")
}

// DefaultDetectBMCConsoles probes by calling GetConsoleJNLP and GetHTML5Console.
// Drivers that open lasting sessions (for example iLO HTML5 proxies) should
// implement DetectBMCConsoles themselves instead of calling this helper.
func DefaultDetectBMCConsoles(ctx context.Context, drv IBmcConsoleDriver, input *ConsoleJNLPInput) (BMCConsoleSupport, error) {
	out := BMCConsoleSupport{}
	if drv == nil || input == nil {
		return out, nil
	}
	if jnlp, err := drv.GetConsoleJNLP(ctx, input); err == nil && LooksLikeJNLP([]byte(jnlp)) {
		out.Jnlp = true
	}
	if url, err := drv.GetHTML5Console(ctx, input); err == nil && url != "" {
		out.H5 = true
	}
	return out, nil
}
