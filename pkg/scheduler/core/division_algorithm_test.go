/*
Copyright 2021 The Karmada Authors.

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

package core

import (
	"testing"

	"github.com/stretchr/testify/assert"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/scheduler/core/spreadconstraint"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/test/helper"
)

const (
	ClusterMember1 = "member1"
	ClusterMember2 = "member2"
	ClusterMember3 = "member3"
	ClusterMember4 = "member4"
)

func Test_dynamicDivideReplicas(t *testing.T) {
	tests := []struct {
		name    string
		state   *assignState
		want    []workv1alpha2.TargetCluster
		wantErr bool
	}{
		{
			name: "replica 12, dynamic weight 18:12:6",
			state: &assignState{
				availableClusters: TargetClustersList{
					workv1alpha2.TargetCluster{Name: ClusterMember1, Replicas: 18},
					workv1alpha2.TargetCluster{Name: ClusterMember2, Replicas: 12},
					workv1alpha2.TargetCluster{Name: ClusterMember3, Replicas: 6},
				},
				targetReplicas:    12,
				availableReplicas: 36,
				strategyType:      DynamicWeightStrategy,
				spec:              &workv1alpha2.ResourceBindingSpec{},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: ClusterMember1, Replicas: 6},
				{Name: ClusterMember2, Replicas: 4},
				{Name: ClusterMember3, Replicas: 2},
			},
			wantErr: false,
		},
		{
			name: "replica 12, dynamic weight 20:12:6",
			state: &assignState{
				availableClusters: TargetClustersList{
					workv1alpha2.TargetCluster{Name: ClusterMember1, Replicas: 20},
					workv1alpha2.TargetCluster{Name: ClusterMember2, Replicas: 12},
					workv1alpha2.TargetCluster{Name: ClusterMember3, Replicas: 6},
				},
				targetReplicas:    12,
				availableReplicas: 38,
				strategyType:      DynamicWeightStrategy,
				spec:              &workv1alpha2.ResourceBindingSpec{},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: ClusterMember1, Replicas: 6},
				{Name: ClusterMember2, Replicas: 4},
				{Name: ClusterMember3, Replicas: 2},
			},
			wantErr: false,
		},
		{
			name: "replica 12, dynamic weight 6:12:6",
			state: &assignState{
				availableClusters: TargetClustersList{
					workv1alpha2.TargetCluster{Name: ClusterMember1, Replicas: 6},
					workv1alpha2.TargetCluster{Name: ClusterMember2, Replicas: 12},
					workv1alpha2.TargetCluster{Name: ClusterMember3, Replicas: 6},
				},
				targetReplicas:    12,
				availableReplicas: 24,
				strategyType:      DynamicWeightStrategy,
				spec:              &workv1alpha2.ResourceBindingSpec{},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: ClusterMember1, Replicas: 3},
				{Name: ClusterMember2, Replicas: 6},
				{Name: ClusterMember3, Replicas: 3},
			},
			wantErr: false,
		},
		{
			name: "replica 12, aggregated 12:6:6",
			state: &assignState{
				availableClusters: TargetClustersList{
					workv1alpha2.TargetCluster{Name: ClusterMember2, Replicas: 12},
					workv1alpha2.TargetCluster{Name: ClusterMember1, Replicas: 6},
					workv1alpha2.TargetCluster{Name: ClusterMember3, Replicas: 6},
				},
				targetReplicas:    12,
				availableReplicas: 24,
				strategyType:      AggregatedStrategy,
				spec:              &workv1alpha2.ResourceBindingSpec{},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: ClusterMember2, Replicas: 12},
			},
			wantErr: false,
		},
		{
			name: "replica 12, aggregated 6:6:6",
			state: &assignState{
				availableClusters: TargetClustersList{
					workv1alpha2.TargetCluster{Name: ClusterMember1, Replicas: 6},
					workv1alpha2.TargetCluster{Name: ClusterMember2, Replicas: 6},
					workv1alpha2.TargetCluster{Name: ClusterMember3, Replicas: 6},
				},
				targetReplicas:    12,
				availableReplicas: 18,
				strategyType:      AggregatedStrategy,
				spec:              &workv1alpha2.ResourceBindingSpec{},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: ClusterMember1, Replicas: 6},
				{Name: ClusterMember2, Replicas: 6},
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dynamicDivideReplicas(tt.state)
			if (err != nil) != tt.wantErr {
				t.Errorf("dynamicDivideReplicas() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !helper.IsScheduleResultEqual(got, tt.want) {
				t.Errorf("dynamicDivideReplicas() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_dynamicDivideReplicas_InsufficientCapacity(t *testing.T) {
	candidates := []spreadconstraint.ClusterDetailInfo{
		{Name: ClusterMember2, Cluster: helper.NewCluster(ClusterMember2), AllocatableReplicas: 1},
		{Name: ClusterMember1, Cluster: helper.NewCluster(ClusterMember1)},
		{Name: ClusterMember3, Cluster: helper.NewCluster(ClusterMember3), AllocatableReplicas: 2},
	}
	result, err := dynamicDivideReplicas(&assignState{
		candidates:        candidates,
		availableReplicas: 3,
		targetReplicas:    4,
		strategyType:      DynamicWeightStrategy,
	})
	if result != nil {
		t.Fatalf("dynamicDivideReplicas() result = %v, want nil", result)
	}
	var capacityErr *framework.InsufficientCapacityError
	if assert.ErrorAs(t, err, &capacityErr) {
		assert.Equal(t, []*clusterv1alpha1.Cluster{candidates[0].Cluster, candidates[1].Cluster, candidates[2].Cluster}, capacityErr.CandidateClusters)
	}
}
