/*
Copyright 2026 The Karmada Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package get

import (
	"errors"
	"strings"
	"testing"

	"k8s.io/client-go/rest"
	cmdutil "k8s.io/kubectl/pkg/cmd/util"

	"github.com/karmada-io/karmada/pkg/karmadactl/options"
	"github.com/karmada-io/karmada/pkg/karmadactl/util"
)

type failingFactory struct {
	util.Factory
}

func (failingFactory) RESTClient() (*rest.RESTClient, error) {
	return nil, errors.New("boom")
}

var _ cmdutil.Factory = failingFactory{}

func TestRunReturnsErrorsForStructuredOutput(t *testing.T) {
	g := &CommandGetOptions{
		OperationScope:         options.KarmadaControlPlane,
		IsHumanReadablePrinter: false,
	}
	err := g.Run(failingFactory{}, []string{"deployments"})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("expected error containing boom, got %v", err)
	}
}
