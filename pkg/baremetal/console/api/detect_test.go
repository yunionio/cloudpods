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
	"sync/atomic"
	"testing"

	"yunion.io/x/onecloud/pkg/httperrors"
)

func TestDetectBMCConsolesHTML5NotImplemented(t *testing.T) {
	var jnlpCalls int32
	drv := &fakeDetectDriver{name: "detect-test-vendor", jnlp: `<?xml version="1.0"?><jnlp></jnlp>`, onJNLP: func() {
		atomic.AddInt32(&jnlpCalls, 1)
	}}
	RegisterDriver(drv)
	support, err := DetectBMCConsoles(context.Background(), "detect-test-vendor", &ConsoleJNLPInput{
		Host:     "127.0.0.1",
		Username: "admin",
		Password: "x",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !support.Jnlp || support.H5 {
		t.Fatalf("support=%+v", support)
	}
	if atomic.LoadInt32(&jnlpCalls) != 1 {
		t.Fatalf("jnlpCalls=%d", jnlpCalls)
	}
}

func TestDetectBMCConsolesDefaultDriver(t *testing.T) {
	support, err := DetectBMCConsoles(context.Background(), "no-such-oem", &ConsoleJNLPInput{Host: "127.0.0.1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if support.Jnlp || support.H5 || support.Sol {
		t.Fatalf("support=%+v, want empty", support)
	}
	if drv := GetDriver("no-such-oem"); drv.GetName() != DriverNameDefault {
		t.Fatalf("driver=%s, want %s", drv.GetName(), DriverNameDefault)
	}
}

type fakeDetectDriver struct {
	name   string
	jnlp   string
	onJNLP func()
}

func (d *fakeDetectDriver) GetName() string { return d.name }
func (d *fakeDetectDriver) Match(manufacture string) bool {
	return manufacture == d.name
}
func (d *fakeDetectDriver) GetConsoleJNLP(ctx context.Context, input *ConsoleJNLPInput) (string, error) {
	if d.onJNLP != nil {
		d.onJNLP()
	}
	return d.jnlp, nil
}
func (d *fakeDetectDriver) GetHTML5Console(ctx context.Context, input *ConsoleJNLPInput) (string, error) {
	return "", httperrors.NewNotImplementedError("HTML5 console is not implemented")
}
func (d *fakeDetectDriver) DetectBMCConsoles(ctx context.Context, input *ConsoleJNLPInput) (BMCConsoleSupport, error) {
	return DefaultDetectBMCConsoles(ctx, d, input)
}
