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

package scheduler

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-base/featuregate"

	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	karmadafake "github.com/karmada-io/karmada/pkg/generated/clientset/versioned/fake"
	informerfactory "github.com/karmada-io/karmada/pkg/generated/informers/externalversions"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
)

// setFeatureGatesDuringTest sets the feature gates and restores their previous values when the test ends.
func setFeatureGatesDuringTest(t *testing.T, gates map[featuregate.Feature]bool) {
	t.Helper()
	for gate, enabled := range gates {
		previous := features.FeatureGate.Enabled(gate)
		require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", gate, enabled)))
		t.Cleanup(func() {
			require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", gate, previous)))
		})
	}
}

func newBindingWithClusters(name string, clusters ...string) *workv1alpha2.ResourceBinding {
	rb := &workv1alpha2.ResourceBinding{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}}
	for _, cluster := range clusters {
		rb.Spec.Clusters = append(rb.Spec.Clusters, workv1alpha2.TargetCluster{Name: cluster, Replicas: 1})
	}
	return rb
}

func TestResourceBindingClusterIndexer(t *testing.T) {
	tests := []struct {
		name      string
		obj       any
		wantKeys  []string
		wantError bool
	}{
		{
			name:     "binding scheduled to multiple clusters",
			obj:      newBindingWithClusters("rb", "member1", "member2"),
			wantKeys: []string{"member1", "member2"},
		},
		{
			name:     "binding not scheduled yet",
			obj:      newBindingWithClusters("rb"),
			wantKeys: nil,
		},
		{
			name: "cluster only in graceful eviction tasks is not indexed",
			obj: func() *workv1alpha2.ResourceBinding {
				rb := newBindingWithClusters("rb", "member1")
				rb.Spec.GracefulEvictionTasks = []workv1alpha2.GracefulEvictionTask{{FromCluster: "member2"}}
				return rb
			}(),
			wantKeys: []string{"member1"},
		},
		{
			name:      "object is not a ResourceBinding",
			obj:       &workv1alpha2.ClusterResourceBinding{},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys, err := resourceBindingClusterIndexer(tt.obj)
			if tt.wantError {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.wantKeys, keys)
		})
	}
}

func TestAddIndexers_ClusterIndex(t *testing.T) {
	tests := []struct {
		name                     string
		priorityBasedScheduling  bool
		preemptiveScheduling     bool
		expectClusterIndexExists bool
	}{
		{
			name:                     "preemptive scheduling enabled",
			priorityBasedScheduling:  true,
			preemptiveScheduling:     true,
			expectClusterIndexExists: true,
		},
		{
			name:                     "preemptive scheduling disabled",
			priorityBasedScheduling:  true,
			preemptiveScheduling:     false,
			expectClusterIndexExists: false,
		},
		{
			name:                     "preemptive scheduling enabled without priority based scheduling",
			priorityBasedScheduling:  false,
			preemptiveScheduling:     true,
			expectClusterIndexExists: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setFeatureGatesDuringTest(t, map[featuregate.Feature]bool{
				features.PriorityBasedScheduling:           tt.priorityBasedScheduling,
				features.PriorityBasedPreemptiveScheduling: tt.preemptiveScheduling,
			})

			s := &Scheduler{informerFactory: informerfactory.NewSharedInformerFactory(karmadafake.NewClientset(), 0)}
			s.addIndexers()

			indexers := s.informerFactory.Work().V1alpha2().ResourceBindings().Informer().GetIndexer().GetIndexers()
			_, exists := indexers[indexregistry.ResourceBindingIndexByFieldCluster]
			assert.Equal(t, tt.expectClusterIndexExists, exists)
		})
	}
}

func TestAddIndexers_ListBindingsByCluster(t *testing.T) {
	setFeatureGatesDuringTest(t, map[featuregate.Feature]bool{
		features.PriorityBasedScheduling:           true,
		features.PriorityBasedPreemptiveScheduling: true,
	})

	s := &Scheduler{informerFactory: informerfactory.NewSharedInformerFactory(karmadafake.NewClientset(), 0)}
	s.addIndexers()
	indexer := s.informerFactory.Work().V1alpha2().ResourceBindings().Informer().GetIndexer()

	require.NoError(t, indexer.Add(newBindingWithClusters("rb-1", "member1")))
	require.NoError(t, indexer.Add(newBindingWithClusters("rb-2", "member1", "member2")))
	require.NoError(t, indexer.Add(newBindingWithClusters("rb-3")))

	bindingNames := func(cluster string) []string {
		objs, err := indexer.ByIndex(indexregistry.ResourceBindingIndexByFieldCluster, cluster)
		require.NoError(t, err)
		var names []string
		for _, obj := range objs {
			names = append(names, obj.(*workv1alpha2.ResourceBinding).Name)
		}
		return names
	}

	assert.ElementsMatch(t, []string{"rb-1", "rb-2"}, bindingNames("member1"))
	assert.ElementsMatch(t, []string{"rb-2"}, bindingNames("member2"))
	assert.Empty(t, bindingNames("member3"))

	// The index follows spec.clusters when a binding is rescheduled.
	require.NoError(t, indexer.Update(newBindingWithClusters("rb-1", "member3")))
	assert.ElementsMatch(t, []string{"rb-2"}, bindingNames("member1"))
	assert.ElementsMatch(t, []string{"rb-1"}, bindingNames("member3"))
}
