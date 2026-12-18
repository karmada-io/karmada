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

package workloadantiaffinity

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
	"github.com/karmada-io/karmada/pkg/util/names"
)

func newAntiAffinityIndexer(t *testing.T, bindings ...*workv1alpha2.ResourceBinding) cache.Indexer {
	t.Helper()
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{
		indexregistry.ResourceBindingIndexByAntiAffinityGroup: func(obj any) ([]string, error) {
			rb, ok := obj.(*workv1alpha2.ResourceBinding)
			if !ok {
				return nil, nil
			}
			if rb.Spec.WorkloadAffinityGroups == nil || rb.Spec.WorkloadAffinityGroups.AntiAffinityGroup == "" {
				return nil, nil
			}
			return []string{rb.Spec.WorkloadAffinityGroups.AntiAffinityGroup}, nil
		},
	})
	for _, rb := range bindings {
		require.NoError(t, indexer.Add(rb))
	}
	return indexer
}

func makeAntiAffinityRB(ns, name, rv, group string, clusters ...string) *workv1alpha2.ResourceBinding {
	targets := make([]workv1alpha2.TargetCluster, 0, len(clusters))
	for _, c := range clusters {
		targets = append(targets, workv1alpha2.TargetCluster{Name: c})
	}
	return &workv1alpha2.ResourceBinding{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       ns,
			Name:            name,
			ResourceVersion: rv,
		},
		Spec: workv1alpha2.ResourceBindingSpec{
			WorkloadAffinityGroups: &workv1alpha2.WorkloadAffinityGroups{AntiAffinityGroup: group},
			Clusters:               targets,
		},
	}
}

func TestNew(t *testing.T) {
	plugin, err := New()
	assert.NoError(t, err)
	assert.NotNil(t, plugin)
	_, ok := plugin.(*WorkloadAntiAffinity)
	assert.True(t, ok)
}

func TestWorkloadAntiAffinity_Name(t *testing.T) {
	p := &WorkloadAntiAffinity{}
	assert.Equal(t, Name, p.Name())
}

func TestWorkloadAntiAffinity_Filter(t *testing.T) {
	p := &WorkloadAntiAffinity{}
	res := p.Filter(context.Background(), &workv1alpha2.ResourceBindingSpec{}, &workv1alpha2.ResourceBindingStatus{}, &clusterv1alpha1.Cluster{})
	assert.Equal(t, framework.Unschedulable, res.Code())
	assert.Contains(t, res.AsError().Error(), "plugin should use FilterWithContext method")
}

func TestWorkloadAntiAffinity_FilterWithContext(t *testing.T) {
	baseSpec := func(group string, clusters ...string) *workv1alpha2.ResourceBindingSpec {
		targets := make([]workv1alpha2.TargetCluster, 0, len(clusters))
		for _, c := range clusters {
			targets = append(targets, workv1alpha2.TargetCluster{Name: c})
		}
		return &workv1alpha2.ResourceBindingSpec{
			Resource:               workv1alpha2.ObjectReference{Kind: "Deployment", Namespace: "default", Name: "app"},
			WorkloadAffinityGroups: &workv1alpha2.WorkloadAffinityGroups{AntiAffinityGroup: group},
			Clusters:               targets,
		}
	}

	tests := []struct {
		name           string
		filterCtx      *framework.FilterContext
		expectedCode   framework.Code
		expectedReason string
	}{
		{
			name: "cluster already in target clusters bypasses check",
			filterCtx: &framework.FilterContext{
				Context:     context.Background(),
				BindingSpec: baseSpec("g1", "c1"),
				Cluster:     &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
			},
			expectedCode: framework.Success,
		},
		{
			name: "nil WorkloadAffinityGroups skips filter",
			filterCtx: &framework.FilterContext{
				Context:     context.Background(),
				BindingSpec: &workv1alpha2.ResourceBindingSpec{},
				Cluster:     &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
			},
			expectedCode: framework.Success,
		},
		{
			name: "empty AntiAffinityGroup skips filter",
			filterCtx: &framework.FilterContext{
				Context: context.Background(),
				BindingSpec: &workv1alpha2.ResourceBindingSpec{
					WorkloadAffinityGroups: &workv1alpha2.WorkloadAffinityGroups{AffinityGroup: "aff-1"},
				},
				Cluster: &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
			},
			expectedCode: framework.Success,
		},
		{
			name: "nil ResourceBindingIndexer returns Unschedulable",
			filterCtx: &framework.FilterContext{
				Context:     context.Background(),
				BindingSpec: baseSpec("g1"),
				Cluster:     &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "ResourceBindingIndexer is nil",
		},
		{
			name: "missing index in ResourceBindingIndexer returns Unschedulable",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{}),
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "failed to list ResourceBindings",
		},
		{
			name: "no existing group bindings allows scheduling",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t),
			},
			expectedCode: framework.Success,
		},
		{
			name: "existing group sibling on this cluster rejects scheduling",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c1")),
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "cluster already has workload with the same anti-affinity group",
		},
		{
			name: "existing group sibling on different cluster allows scheduling",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c2")),
			},
			expectedCode: framework.Success,
		},
		{
			name: "unscheduled group sibling does not block",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1")),
			},
			expectedCode: framework.Success,
		},
		{
			name: "same binding in indexer is ignored",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "app-deployment", "1", "g1", "c1")),
			},
			expectedCode: framework.Success,
		},
		{
			name: "different namespace sibling on same cluster is ignored",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("other-ns", "other-deployment", "1", "g1", "c1")),
			},
			expectedCode: framework.Success,
		},
		{
			name: "newer AssigningBindings entry overrides stale indexer binding to reject",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c2")),
				AssigningBindings: map[string]*workv1alpha2.ResourceBinding{
					names.NamespacedKey("default", "other-deployment"): makeAntiAffinityRB("default", "other-deployment", "2", "g1", "c1"),
				},
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "cluster already has workload with the same anti-affinity group",
		},
		{
			name: "newer AssigningBindings entry overrides stale indexer binding to allow",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c1")),
				AssigningBindings: map[string]*workv1alpha2.ResourceBinding{
					names.NamespacedKey("default", "other-deployment"): makeAntiAffinityRB("default", "other-deployment", "2", "g1", "c2"),
				},
			},
			expectedCode: framework.Success,
		},
		{
			name: "older AssigningBindings entry does not override newer indexer binding",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "2", "g1", "c1")),
				AssigningBindings: map[string]*workv1alpha2.ResourceBinding{
					names.NamespacedKey("default", "other-deployment"): makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c2"),
				},
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "cluster already has workload with the same anti-affinity group",
		},
		{
			name: "invalid ResourceVersion in AssigningBindings returns Unschedulable",
			filterCtx: &framework.FilterContext{
				Context:                context.Background(),
				BindingSpec:            baseSpec("g1"),
				Cluster:                &clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: "c1"}},
				ResourceBindingIndexer: newAntiAffinityIndexer(t, makeAntiAffinityRB("default", "other-deployment", "1", "g1", "c2")),
				AssigningBindings: map[string]*workv1alpha2.ResourceBinding{
					names.NamespacedKey("default", "other-deployment"): makeAntiAffinityRB("default", "other-deployment", "invalid-rv", "g1", "c1"),
				},
			},
			expectedCode:   framework.Unschedulable,
			expectedReason: "failed to compare resource versions",
		},
	}

	p := &WorkloadAntiAffinity{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := p.FilterWithContext(tt.filterCtx)
			assert.Equal(t, tt.expectedCode, res.Code())
			if tt.expectedReason != "" {
				assert.Contains(t, res.AsError().Error(), tt.expectedReason)
			}
		})
	}
}
