/*
Copyright 2022 The Karmada Authors.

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

package testing

import (
	cmdtesting "k8s.io/kubectl/pkg/cmd/testing"
	cmdutil "k8s.io/kubectl/pkg/cmd/util"

	"github.com/karmada-io/karmada/pkg/generated/clientset/versioned"
	fakeclientset "github.com/karmada-io/karmada/pkg/generated/clientset/versioned/fake"
	"github.com/karmada-io/karmada/pkg/karmadactl/util"
)

// TestFactory extends cmdutil.Factory
type TestFactory struct {
	*cmdtesting.TestFactory

	// KarmadaClient is the fake karmada clientset returned by KarmadaClientSet.
	// Tests may replace it with a clientset pre-populated with the objects they need.
	KarmadaClient versioned.Interface

	// MemberClusterFactory is the cmdutil.Factory returned by FactoryForMemberCluster.
	// When nil, FactoryForMemberCluster falls back to the embedded TestFactory, so
	// member cluster clients share the same fake behavior as the karmada one.
	MemberClusterFactory cmdutil.Factory
}

var _ util.Factory = (*TestFactory)(nil)

// NewTestFactory returns an initialized TestFactory instance
func NewTestFactory() *TestFactory {
	return &TestFactory{
		TestFactory:   cmdtesting.NewTestFactory(),
		KarmadaClient: fakeclientset.NewSimpleClientset(),
	}
}

// KarmadaClientSet returns a fake karmada clientset. It returns the clientset
// configured on the TestFactory, creating an empty one if none has been set.
func (t *TestFactory) KarmadaClientSet() (versioned.Interface, error) {
	if t.KarmadaClient == nil {
		t.KarmadaClient = fakeclientset.NewSimpleClientset()
	}
	return t.KarmadaClient, nil
}

// FactoryForMemberCluster returns a cmdutil.Factory for the member cluster.
// It returns MemberClusterFactory when configured, otherwise it falls back to
// the embedded TestFactory so callers can reuse the same fake clients.
func (t *TestFactory) FactoryForMemberCluster(_ string) (cmdutil.Factory, error) {
	if t.MemberClusterFactory != nil {
		return t.MemberClusterFactory, nil
	}
	return t.TestFactory, nil
}
