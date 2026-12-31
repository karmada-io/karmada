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

package testing

import (
	"testing"

	cmdtesting "k8s.io/kubectl/pkg/cmd/testing"
	cmdutil "k8s.io/kubectl/pkg/cmd/util"

	"github.com/karmada-io/karmada/pkg/generated/clientset/versioned/fake"
)

func TestKarmadaClientSet(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(tf *TestFactory)
		wantSame  bool
		wantEmpty bool
	}{
		{
			name:     "returns the configured clientset",
			setup:    func(tf *TestFactory) {},
			wantSame: true,
		},
		{
			name: "returns the clientset replaced by test",
			setup: func(tf *TestFactory) {
				tf.KarmadaClient = fake.NewSimpleClientset()
			},
			wantSame: true,
		},
		{
			name: "creates an empty clientset when none is set",
			setup: func(tf *TestFactory) {
				tf.KarmadaClient = nil
			},
			wantSame:  true,
			wantEmpty: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tf := NewTestFactory()
			defer tf.Cleanup()
			tt.setup(tf)

			client, err := tf.KarmadaClientSet()
			if err != nil {
				t.Fatalf("KarmadaClientSet() unexpected error: %v", err)
			}
			if client == nil {
				t.Fatal("KarmadaClientSet() returned a nil clientset")
			}
			if client != tf.KarmadaClient {
				t.Fatalf("KarmadaClientSet() = %v, want the clientset configured on the factory", client)
			}
			if tt.wantEmpty && tf.KarmadaClient == nil {
				t.Fatal("KarmadaClientSet() did not initialize the clientset")
			}

			// calling it again must return the very same clientset
			again, err := tf.KarmadaClientSet()
			if err != nil {
				t.Fatalf("KarmadaClientSet() unexpected error on second call: %v", err)
			}
			if again != client {
				t.Fatal("KarmadaClientSet() returned different clientsets on subsequent calls")
			}
		})
	}
}

func TestFactoryForMemberCluster(t *testing.T) {
	t.Run("falls back to the embedded test factory", func(t *testing.T) {
		tf := NewTestFactory()
		defer tf.Cleanup()

		f, err := tf.FactoryForMemberCluster("member1")
		if err != nil {
			t.Fatalf("FactoryForMemberCluster() unexpected error: %v", err)
		}
		if f != tf.TestFactory {
			t.Fatal("FactoryForMemberCluster() should return the embedded TestFactory when no member factory is configured")
		}
	})

	t.Run("returns the configured member factory", func(t *testing.T) {
		tf := NewTestFactory()
		defer tf.Cleanup()
		member := cmdutil.Factory(cmdtesting.NewTestFactory())
		tf.MemberClusterFactory = member

		f, err := tf.FactoryForMemberCluster("member2")
		if err != nil {
			t.Fatalf("FactoryForMemberCluster() unexpected error: %v", err)
		}
		if f != member {
			t.Fatal("FactoryForMemberCluster() should return the configured MemberClusterFactory")
		}
	})
}
