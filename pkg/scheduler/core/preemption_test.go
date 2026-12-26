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

package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
	"k8s.io/component-base/featuregate"
	testingclock "k8s.io/utils/clock/testing"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	estimatorclient "github.com/karmada-io/karmada/pkg/estimator/client"
	"github.com/karmada-io/karmada/pkg/features"
	clusterlister "github.com/karmada-io/karmada/pkg/generated/listers/cluster/v1alpha1"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
)

func TestIsPreemptionApplicable(t *testing.T) {
	singleCluster := &policyv1alpha1.Placement{
		SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
			SpreadByField: policyv1alpha1.SpreadByFieldCluster,
			MaxGroups:     1,
		}},
	}
	tests := []struct {
		name string
		spec *workv1alpha2.ResourceBindingSpec
		want bool
	}{
		{
			name: "nil spec",
		},
		{
			name: "non-workload",
			spec: &workv1alpha2.ResourceBindingSpec{Placement: singleCluster},
		},
		{
			name: "workload with replicas",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: singleCluster},
			want: true,
		},
		{
			name: "zero replicas with requirements",
			spec: &workv1alpha2.ResourceBindingSpec{ReplicaRequirements: &workv1alpha2.ReplicaRequirements{}, Placement: singleCluster},
			want: true,
		},
		{
			name: "single component",
			spec: &workv1alpha2.ResourceBindingSpec{Components: []workv1alpha2.Component{{Name: "worker"}}, Placement: singleCluster},
			want: true,
		},
		{
			name: "legacy workload also has one component",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Components: []workv1alpha2.Component{{Name: "worker"}}, Placement: singleCluster},
			want: true,
		},
		{
			name: "multiple components even with legacy replicas",
			spec: &workv1alpha2.ResourceBindingSpec{
				Replicas:   1,
				Components: []workv1alpha2.Component{{Name: "manager"}, {Name: "worker"}},
				Placement:  singleCluster,
			},
		},
		{
			name: "missing placement",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1},
		},
		{
			name: "cluster affinities",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				ClusterAffinities: []policyv1alpha1.ClusterAffinityTerm{{AffinityName: "preferred"}},
				SpreadConstraints: singleCluster.SpreadConstraints,
			}},
		},
		{
			name: "missing spread constraints",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{}},
		},
		{
			name: "one cluster name does not establish single-cluster intent",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				ClusterAffinity: &policyv1alpha1.ClusterAffinity{ClusterNames: []string{"member1"}},
			}},
		},
		{
			name: "unset max groups",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldCluster}},
			}},
		},
		{
			name: "multiple cluster groups",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldCluster, MaxGroups: 2}},
			}},
		},
		{
			name: "one region is not one cluster",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldRegion, MaxGroups: 1}},
			}},
		},
		{
			name: "one label group is not one cluster",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByLabel: "region", MaxGroups: 1}},
			}},
		},
		{
			name: "cluster constraint follows another spread constraint",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 1, Placement: &policyv1alpha1.Placement{
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{
					{SpreadByField: policyv1alpha1.SpreadByFieldRegion, MaxGroups: 1},
					{SpreadByField: policyv1alpha1.SpreadByFieldCluster, MaxGroups: 1},
				},
			}},
			want: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isPreemptionApplicable(test.spec); got != test.want {
				t.Errorf("isPreemptionApplicable() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestPreemptionEnabled(t *testing.T) {
	preemptLowerPriority := workv1alpha2.PreemptLowerPriority
	spec := &workv1alpha2.ResourceBindingSpec{
		Replicas: 1,
		Placement: &policyv1alpha1.Placement{
			SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
				SpreadByField: policyv1alpha1.SpreadByFieldCluster,
				MaxGroups:     1,
			}},
		},
		SchedulePriority: &workv1alpha2.SchedulePriority{PreemptionPolicy: &preemptLowerPriority},
	}
	noPriority := spec.DeepCopy()
	noPriority.SchedulePriority = nil
	noPolicy := spec.DeepCopy()
	noPolicy.SchedulePriority.PreemptionPolicy = nil
	otherPolicy := spec.DeepCopy()
	never := workv1alpha2.PreemptionPolicy("Never")
	otherPolicy.SchedulePriority.PreemptionPolicy = &never
	nonWorkload := spec.DeepCopy()
	nonWorkload.Replicas = 0

	tests := []struct {
		name string
		spec *workv1alpha2.ResourceBindingSpec
		want bool
	}{
		{name: "eligible binding", spec: spec, want: true},
		{name: "nil spec"},
		{name: "missing schedule priority", spec: noPriority},
		{name: "missing preemption policy", spec: noPolicy},
		{name: "policy is not PreemptLowerPriority", spec: otherPolicy},
		{name: "inapplicable binding", spec: nonWorkload},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := PreemptionEnabled(test.spec); got != test.want {
				t.Errorf("PreemptionEnabled() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestClaimedReplicas(t *testing.T) {
	gpuResource := corev1.ResourceName("nvidia.com/gpu")
	tests := []struct {
		name       string
		claimed    *util.Resource
		perReplica *util.Resource
		want       int32
	}{
		{
			name:       "empty claimed and perReplica",
			claimed:    util.EmptyResource(),
			perReplica: util.EmptyResource(),
			want:       0,
		},
		{
			name:       "exact CPU division",
			claimed:    util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")}),
			perReplica: util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2")}),
			want:       2,
		},
		{
			name:       "fractional CPU rounds up",
			claimed:    util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2500m")}),
			perReplica: util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}),
			want:       3,
		},
		{
			name:       "memory and ephemeral storage take maximum",
			claimed:    util.NewResource(corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("3Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("10Gi")}),
			perReplica: util.NewResource(corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("2Gi"), corev1.ResourceEphemeralStorage: resource.MustParse("3Gi")}),
			want:       4,
		},
		{
			name:       "scalar resource dominates",
			claimed:    util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), gpuResource: resource.MustParse("3")}),
			perReplica: util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), gpuResource: resource.MustParse("1")}),
			want:       3,
		},
		{
			name:       "disjoint resources yield zero",
			claimed:    util.NewResource(corev1.ResourceList{gpuResource: resource.MustParse("4")}),
			perReplica: util.NewResource(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")}),
			want:       0,
		},
		{
			name:       "clamps to MaxInt32 on overflow",
			claimed:    &util.Resource{MilliCPU: math.MaxInt64},
			perReplica: &util.Resource{MilliCPU: 1},
			want:       math.MaxInt32,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := claimedReplicas(test.claimed, test.perReplica); got != test.want {
				t.Errorf("claimedReplicas() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestPerSetRequirement(t *testing.T) {
	tests := []struct {
		name string
		spec *workv1alpha2.ResourceBindingSpec
		want corev1.ResourceList
	}{
		{
			name: "nil replica requirements",
			spec: &workv1alpha2.ResourceBindingSpec{Replicas: 2},
			want: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("1")},
		},
		{
			name: "single-template workload",
			spec: &workv1alpha2.ResourceBindingSpec{
				Replicas: 3,
				ReplicaRequirements: &workv1alpha2.ReplicaRequirements{
					ResourceRequest: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("1Gi"),
					},
				},
			},
			want: corev1.ResourceList{
				corev1.ResourcePods:   resource.MustParse("1"),
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			},
		},
		{
			name: "multi-component workload aggregates all components",
			spec: &workv1alpha2.ResourceBindingSpec{
				Components: []workv1alpha2.Component{
					{
						Name:     "jobmanager",
						Replicas: 1,
						ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
							ResourceRequest: corev1.ResourceList{
								corev1.ResourceCPU: resource.MustParse("1"),
							},
						},
					},
					{
						Name:     "taskmanager",
						Replicas: 2,
						ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
							ResourceRequest: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("2"),
								corev1.ResourceMemory: resource.MustParse("2Gi"),
							},
						},
					},
				},
			},
			want: corev1.ResourceList{
				corev1.ResourcePods:   resource.MustParse("3"),
				corev1.ResourceCPU:    resource.MustParse("5"),
				corev1.ResourceMemory: resource.MustParse("4Gi"),
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, util.NewResource(test.want), perSetRequirement(test.spec, "member1"))
		})
	}
}

func TestDeductPreemptionClaimsForComponentScaling(t *testing.T) {
	gate := features.MultiplePodTemplatesScheduling
	original := features.FeatureGate.Enabled(gate)
	require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=true", gate)))
	t.Cleanup(func() {
		require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", gate, original)))
	})
	spec := &workv1alpha2.ResourceBindingSpec{
		Placement: &policyv1alpha1.Placement{SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
			SpreadByField: policyv1alpha1.SpreadByFieldCluster, MinGroups: 1, MaxGroups: 1,
		}}},
		Components: []workv1alpha2.Component{{Name: "leader", Replicas: 1}, {Name: "worker", Replicas: 2}},
		Clusters: []workv1alpha2.TargetCluster{{
			Name:       "member1",
			Components: []workv1alpha2.TargetComponent{{Name: "leader", Replicas: 1}, {Name: "worker", Replicas: 4}},
		}},
	}
	store := schedulercache.NewPreemptionClaimStore(nil)
	for _, cluster := range []string{"member1", "member2"} {
		store.Set(schedulercache.PreemptionClaim{
			BindingKey:   "default/high-" + cluster,
			Cluster:      cluster,
			Priority:     100,
			ResourceNeed: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("1")},
		})
	}
	available := []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 1}, {Name: "member2", Replicas: 1}}
	got := deductPreemptionClaims(available, spec, store)
	require.Equal(t, int32(1), got[0].Replicas, "scaling down in place requires no additional capacity")
	require.Zero(t, got[1].Replicas, "moving to another cluster requires the full set")

	// The total Pod count still decreases, but one component needs an additional Pod.
	spec.Components[0].Replicas = 2
	got = deductPreemptionClaims(available, spec, store)
	require.Zero(t, got[0].Replicas, "a growing component still competes for capacity")

	// Scaling workers from four to six needs two Pods in place, but moving
	// the workload requires all seven Pods, including the leader.
	spec.Components[0].Replicas = 1
	spec.Components[1].Replicas = 6
	spec.Components[1].ReplicaRequirements = &workv1alpha2.ComponentReplicaRequirements{
		ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")},
	}
	require.Equal(t, &util.Resource{AllowedPodNumber: 2, MilliCPU: 1000}, perSetRequirement(spec, "member1"))
	require.Equal(t, &util.Resource{AllowedPodNumber: 7, MilliCPU: 3000}, perSetRequirement(spec, "member2"))
	for _, cluster := range []string{"member1", "member2"} {
		store.Set(schedulercache.PreemptionClaim{
			BindingKey:   "default/high-" + cluster,
			Cluster:      cluster,
			Priority:     100,
			ResourceNeed: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("3")},
		})
	}
	available = []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}, {Name: "member2", Replicas: 3}}
	got = deductPreemptionClaims(available, spec, store)
	require.Equal(t, int32(1), got[0].Replicas)
	require.Equal(t, int32(2), got[1].Replicas)
}

func TestDeductPreemptionClaims(t *testing.T) {
	newWorkloadSpec := func(namespace, name string, priority int32, cpu string) *workv1alpha2.ResourceBindingSpec {
		return &workv1alpha2.ResourceBindingSpec{
			Resource: workv1alpha2.ObjectReference{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
				Namespace:  namespace,
				Name:       name,
			},
			Replicas: 2,
			ReplicaRequirements: &workv1alpha2.ReplicaRequirements{
				ResourceRequest: corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse(cpu),
				},
			},
			SchedulePriority: &workv1alpha2.SchedulePriority{
				Priority: priority,
			},
		}
	}

	tests := []struct {
		name        string
		spec        *workv1alpha2.ResourceBindingSpec
		available   []workv1alpha2.TargetCluster
		claims      []schedulercache.PreemptionClaim
		nilStore    bool
		advanceTime time.Duration
		want        []workv1alpha2.TargetCluster
	}{
		{
			name:      "nil claim store returns input unchanged",
			spec:      newWorkloadSpec("default", "low", 10, "1"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			nilStore:  true,
			want:      []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name:      "nil spec returns input unchanged",
			spec:      nil,
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name:      "non-workload is not deducted",
			spec:      &workv1alpha2.ResourceBindingSpec{Resource: workv1alpha2.ObjectReference{Kind: "ConfigMap", Namespace: "default", Name: "cm"}},
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name: "best-effort workload ignores CPU-only claims",
			spec: &workv1alpha2.ResourceBindingSpec{
				Resource: workv1alpha2.ObjectReference{Kind: "Deployment", Namespace: "default", Name: "be"},
				Replicas: 2,
			},
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name:      "best-effort workload accounts for reserved Pod slots",
			spec:      &workv1alpha2.ResourceBindingSpec{Replicas: 2},
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("3")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 2}},
		},
		{
			name:      "Pod count dominates CPU without double counting",
			spec:      newWorkloadSpec("default", "low", 10, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey: "default/high-deployment",
				Cluster:    "member1",
				Priority:   100,
				ResourceNeed: corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("2"),
					corev1.ResourcePods: resource.MustParse("3"),
				},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 2}},
		},
		{
			name: "four reserved Pod slots deduct two sets of three Pods",
			spec: &workv1alpha2.ResourceBindingSpec{
				Components: []workv1alpha2.Component{{Name: "leader", Replicas: 1}, {Name: "worker", Replicas: 2}},
			},
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("4")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}},
		},
		{
			name:      "lower priority binding sees deduction on claimed cluster only",
			spec:      newWorkloadSpec("default", "low", 10, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}, {Name: "member2", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}, {Name: "member2", Replicas: 5}},
		},
		{
			name:      "equal priority binding sees deduction",
			spec:      newWorkloadSpec("default", "peer", 100, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("3")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}},
		},
		{
			name:      "higher priority binding ignores lower priority claim",
			spec:      newWorkloadSpec("default", "critical", 200, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name:      "preemptor ignores its own claim",
			spec:      newWorkloadSpec("default", "high", 100, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")},
			}},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name:      "multiple claims on same cluster are summed and clamped at zero",
			spec:      newWorkloadSpec("default", "low", 10, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}, {Name: "member2", Replicas: 0}},
			claims: []schedulercache.PreemptionClaim{
				{
					BindingKey:   "default/high1-deployment",
					Cluster:      "member1",
					Priority:     100,
					ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("3")},
				},
				{
					BindingKey:   "default/high2-deployment",
					Cluster:      "member1",
					Priority:     100,
					ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("5")},
				},
			},
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 0}, {Name: "member2", Replicas: 0}},
		},
		{
			name:      "expired claim is ignored",
			spec:      newWorkloadSpec("default", "low", 10, "2"),
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("6")},
			}},
			advanceTime: schedulercache.DefaultPreemptionClaimTTL + time.Second,
			want:        []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 5}},
		},
		{
			name: "multi-component workload deducts based on per-set requirement",
			spec: &workv1alpha2.ResourceBindingSpec{
				Resource: workv1alpha2.ObjectReference{Kind: "FlinkDeployment", Namespace: "default", Name: "flink"},
				Components: []workv1alpha2.Component{
					{
						Name:     "jobmanager",
						Replicas: 1,
						ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
							ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
						},
					},
					{
						Name:     "taskmanager",
						Replicas: 2,
						ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
							ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
						},
					},
				},
				SchedulePriority: &workv1alpha2.SchedulePriority{Priority: 10},
			},
			available: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 4}},
			claims: []schedulercache.PreemptionClaim{{
				BindingKey:   "default/high-deployment",
				Cluster:      "member1",
				Priority:     100,
				ResourceNeed: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("4")},
			}},
			// per-set demand = 3 CPU; 4 CPU claimed -> ceil(4/3) = 2 sets deducted -> 4 - 2 = 2.
			want: []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 2}},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var store *schedulercache.PreemptionClaimStore
			if !test.nilStore {
				fakeClock := testingclock.NewFakeClock(time.Now())
				store = schedulercache.NewPreemptionClaimStore(fakeClock)
				for _, claim := range test.claims {
					store.Set(claim)
				}
				if test.advanceTime > 0 {
					fakeClock.Step(test.advanceTime)
				}
			}

			got := deductPreemptionClaims(test.available, test.spec, store)
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("deductPreemptionClaims() = %+v, want %+v", got, test.want)
			}
		})
	}
}

// newCandidateBinding returns a binding in namespace "team-a" that a preemptor
// with priority 100 may evict from "member1".
func newCandidateBinding(name string, mutators ...func(*workv1alpha2.ResourceBinding)) *workv1alpha2.ResourceBinding {
	binding := &workv1alpha2.ResourceBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: name},
		Spec: workv1alpha2.ResourceBindingSpec{
			Replicas:         1,
			Clusters:         []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 1}},
			SchedulePriority: &workv1alpha2.SchedulePriority{Priority: 10},
			PodSelector:      &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
		},
	}
	for _, mutate := range mutators {
		mutate(binding)
	}
	return binding
}

func newBindingClusterIndexer(t *testing.T, bindings ...*workv1alpha2.ResourceBinding) cache.Indexer {
	t.Helper()
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{
		indexregistry.ResourceBindingIndexByFieldCluster: func(obj any) ([]string, error) {
			return util.GetBindingClusterNames(&obj.(*workv1alpha2.ResourceBinding).Spec), nil
		},
	})
	for _, binding := range bindings {
		if err := indexer.Add(binding); err != nil {
			t.Fatalf("failed to add binding %s/%s: %v", binding.Namespace, binding.Name, err)
		}
	}
	return indexer
}

func TestFilterPreemptionCandidates_Eligibility(t *testing.T) {
	preemptor := &workv1alpha2.ResourceBindingSpec{
		Resource:         workv1alpha2.ObjectReference{Namespace: "team-a"},
		SchedulePriority: &workv1alpha2.SchedulePriority{Priority: 100},
	}
	negativePriority := preemptor.DeepCopy()
	negativePriority.SchedulePriority.Priority = -1

	tests := []struct {
		name      string
		preemptor *workv1alpha2.ResourceBindingSpec
		mutate    func(*workv1alpha2.ResourceBinding)
		want      bool
	}{
		{
			name:   "eligible",
			mutate: func(*workv1alpha2.ResourceBinding) {},
			want:   true,
		},
		{
			name: "assigned to another cluster",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Clusters = []workv1alpha2.TargetCluster{{Name: "member2", Replicas: 1}}
			},
		},
		{
			name: "target cluster is one of several",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Clusters = []workv1alpha2.TargetCluster{{Name: "member2", Replicas: 1}, {Name: "member1", Replicas: 1}}
			},
			want: true,
		},
		{
			name:   "another namespace",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Namespace = "team-b" },
		},
		{
			name:   "just below the preemptor priority",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.SchedulePriority.Priority = 99 },
			want:   true,
		},
		{
			name:   "equal priority",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.SchedulePriority.Priority = 100 },
		},
		{
			name:   "higher priority",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.SchedulePriority.Priority = 101 },
		},
		{
			name:   "unset priority counts as zero",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.SchedulePriority = nil },
			want:   true,
		},
		{
			name:      "unset priority is higher than a negative preemptor priority",
			preemptor: negativePriority,
			mutate:    func(rb *workv1alpha2.ResourceBinding) { rb.Spec.SchedulePriority = nil },
		},
		{
			name: "own preemption policy does not protect the binding",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.SchedulePriority.PreemptionPolicy = new(workv1alpha2.PreemptLowerPriority)
			},
			want: true,
		},
		{
			name:   "missing Pod selector",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.PodSelector = nil },
		},
		{
			name:   "empty Pod selector",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.PodSelector = &metav1.LabelSelector{} },
		},
		{
			name: "Pod selector with only expressions",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.PodSelector = &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: "app", Operator: metav1.LabelSelectorOpExists},
				}}
			},
			want: true,
		},
		{
			name:   "being deleted",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.DeletionTimestamp = new(metav1.Now()) },
		},
		{
			name:   "resources preserved on deletion",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.PreserveResourcesOnDeletion = new(true) },
		},
		{
			name:   "resources explicitly not preserved on deletion",
			mutate: func(rb *workv1alpha2.ResourceBinding) { rb.Spec.PreserveResourcesOnDeletion = new(false) },
			want:   true,
		},
		{
			name: "scheduling suspended",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Suspension = &workv1alpha2.Suspension{Scheduling: new(true)}
			},
		},
		{
			name: "dispatching suspended",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Suspension = &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{Dispatching: new(true)}}
			},
		},
		{
			name: "dispatching suspended on the target cluster",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Suspension = &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{
					DispatchingOnClusters: &policyv1alpha1.SuspendClusters{ClusterNames: []string{"member1"}},
				}}
			},
		},
		{
			name: "dispatching suspended on another cluster",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Suspension = &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{
					DispatchingOnClusters: &policyv1alpha1.SuspendClusters{ClusterNames: []string{"member2"}},
				}}
			},
			want: true,
		},
		{
			name: "being evicted from the target cluster",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.GracefulEvictionTasks = []workv1alpha2.GracefulEvictionTask{{FromCluster: "member1"}}
			},
		},
		{
			name: "being evicted from another cluster",
			mutate: func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.GracefulEvictionTasks = []workv1alpha2.GracefulEvictionTask{{FromCluster: "member2"}}
			},
			want: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			spec := preemptor
			if test.preemptor != nil {
				spec = test.preemptor
			}
			indexer := newBindingClusterIndexer(t, newCandidateBinding("binding", test.mutate))
			got, err := filterPreemptionCandidates(indexer, "member1", spec)
			if err != nil {
				t.Fatalf("filterPreemptionCandidates() unexpected error: %v", err)
			}
			if (len(got) == 1) != test.want {
				t.Errorf("filterPreemptionCandidates() returned %d candidates, want eligible = %t", len(got), test.want)
			}
		})
	}
}

func TestFilterPreemptionCandidates_ReprieveOrder(t *testing.T) {
	now := time.Now()
	withOrder := func(priority int32, age time.Duration) func(*workv1alpha2.ResourceBinding) {
		return func(rb *workv1alpha2.ResourceBinding) {
			rb.Spec.SchedulePriority.Priority = priority
			rb.CreationTimestamp = metav1.NewTime(now.Add(-age))
		}
	}
	indexer := newBindingClusterIndexer(t,
		newCandidateBinding("low-oldest", withOrder(1, 3*time.Hour)),
		newCandidateBinding("a-mid-newer", withOrder(10, time.Hour)),
		newCandidateBinding("mid-same-age-b", withOrder(10, 2*time.Hour)),
		newCandidateBinding("mid-same-age-a", withOrder(10, 2*time.Hour)),
		newCandidateBinding("high-newest", withOrder(50, time.Minute)),
		newCandidateBinding("not-eligible", withOrder(100, time.Hour)),
	)
	preemptor := &workv1alpha2.ResourceBindingSpec{
		Resource:         workv1alpha2.ObjectReference{Namespace: "team-a"},
		SchedulePriority: &workv1alpha2.SchedulePriority{Priority: 100},
	}
	want := []string{"high-newest", "mid-same-age-a", "mid-same-age-b", "a-mid-newer", "low-oldest"}

	// The index returns bindings in random order, so repeat to catch an unstable result.
	for range 20 {
		candidates, err := filterPreemptionCandidates(indexer, "member1", preemptor)
		if err != nil {
			t.Fatalf("filterPreemptionCandidates() unexpected error: %v", err)
		}
		var got []string
		for _, candidate := range candidates {
			got = append(got, candidate.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("filterPreemptionCandidates() = %v, want %v", got, want)
		}
	}
}

func TestFilterPreemptionCandidates_MissingIndex(t *testing.T) {
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	if _, err := filterPreemptionCandidates(indexer, "member1", &workv1alpha2.ResourceBindingSpec{}); err == nil {
		t.Error("filterPreemptionCandidates() expected an error when the cluster index is not registered")
	}
}

type victimSelectionFunc func(context.Context, estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error)

func (f victimSelectionFunc) SelectVictims(ctx context.Context, req estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error) {
	return f(ctx, req)
}

func TestSelectPreemptionVictims(t *testing.T) {
	estimators := estimatorclient.GetSelectVictimsEstimators()
	original := maps.Clone(estimators)
	clear(estimators)
	t.Cleanup(func() { clear(estimators); maps.Copy(estimators, original) })
	clusters := []*clusterv1alpha1.Cluster{{ObjectMeta: metav1.ObjectMeta{Name: "member1"}}, {ObjectMeta: metav1.ObjectMeta{Name: "member2"}}}
	for _, tt := range []struct {
		name                     string
		activeClaim, noEstimator bool
		missingIndex             bool
		response                 estimatorclient.VictimSelectionResponse
		firstClusterErr          error
		rpcErr                   error
		wantCalls                int
		wantPreemption           bool
	}{
		{name: "selects on the next feasible cluster", response: estimatorclient.VictimSelectionResponse{Feasible: true, SelectedVictims: []types.NamespacedName{{Namespace: "team-a", Name: "low"}}}, wantCalls: 2, wantPreemption: true},
		{name: "active claim prevents repeating the RPC", activeClaim: true},
		{name: "estimator unavailable", noEstimator: true},
		{name: "missing cluster index fails on the first lookup", missingIndex: true},
		{name: "estimator error", rpcErr: errors.New("timeout"), wantCalls: 2},
		{name: "next cluster succeeds after timeout", firstClusterErr: context.DeadlineExceeded, response: estimatorclient.VictimSelectionResponse{Feasible: true, SelectedVictims: []types.NamespacedName{{Namespace: "team-a", Name: "low"}}}, wantCalls: 2, wantPreemption: true},
		{name: "infeasible", wantCalls: 2},
		{name: "feasible without victims", response: estimatorclient.VictimSelectionResponse{Feasible: true}, wantCalls: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clear(estimators)
			preemptor := &workv1alpha2.ResourceBinding{
				ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "preemptor"},
				Spec: workv1alpha2.ResourceBindingSpec{
					Resource: workv1alpha2.ObjectReference{Namespace: "team-a"}, Replicas: 3,
					ReplicaRequirements: &workv1alpha2.ReplicaRequirements{ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}},
					Placement:           &policyv1alpha1.Placement{SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldCluster, MaxGroups: 1}}},
					SchedulePriority:    &workv1alpha2.SchedulePriority{Priority: 100, PreemptionPolicy: new(workv1alpha2.PreemptLowerPriority)},
				},
			}
			low := newCandidateBinding("low", func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.Clusters = append(rb.Spec.Clusters, workv1alpha2.TargetCluster{Name: "member2", Replicas: 1})
			})
			high := newCandidateBinding("high", func(rb *workv1alpha2.ResourceBinding) {
				rb.Spec.SchedulePriority.Priority = 50
				rb.Spec.Clusters = low.Spec.Clusters
			})
			indexer := newBindingClusterIndexer(t, low, high)
			if tt.missingIndex {
				indexer = cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
			}
			schedulerCache := schedulercache.NewCache(nil, indexer, 0)
			claims := schedulerCache.PreemptionClaims()
			if tt.activeClaim {
				claims.Set(schedulercache.PreemptionClaim{BindingKey: "team-a/preemptor", Cluster: "member1"})
			}
			beforeFirst, beforeSecond := claims.ClaimsOnCluster("member1"), claims.ClaimsOnCluster("member2")
			calls := 0
			if !tt.noEstimator {
				estimators["test"] = victimSelectionFunc(func(_ context.Context, req estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error) {
					calls++
					require.Equal(t, "team-a", req.PreemptorNamespace)
					require.Len(t, req.PreemptorComponents, 1)
					require.EqualValues(t, 3, req.PreemptorComponents[0].Replicas)
					require.Len(t, req.Candidates, 2)
					require.Equal(t, "high", req.Candidates[0].Binding.Name)
					require.Equal(t, []metav1.LabelSelector{*high.Spec.PodSelector}, req.Candidates[0].PodSelectors)
					if tt.wantPreemption && req.Cluster == "member1" {
						return estimatorclient.VictimSelectionResponse{}, tt.firstClusterErr
					}
					return tt.response, tt.rpcErr
				})
			}
			result, err := SelectPreemptionVictims(t.Context(), preemptor, clusters, schedulerCache)
			if tt.missingIndex {
				require.ErrorContains(t, err, "member1")
				require.NotContains(t, err.Error(), "member2")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.wantCalls, calls)
			require.Equal(t, beforeFirst, claims.ClaimsOnCluster("member1"), "selection must not change claims")
			require.Equal(t, beforeSecond, claims.ClaimsOnCluster("member2"), "selection must not create a claim")
			if !tt.wantPreemption {
				require.Nil(t, result)
				return
			}
			require.NotNil(t, result)
			require.Equal(t, "member2", result.Cluster)
			require.Equal(t, []*workv1alpha2.ResourceBinding{low}, result.Victims)
			want := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1500m"), corev1.ResourcePods: resource.MustParse("3")}
			for name, quantity := range want {
				got := result.ResourceNeed[name]
				require.Zero(t, got.Cmp(quantity), "resource need %s = %s, want %s", name, got.String(), quantity.String())
			}
		})
	}
}

func TestScheduleReturnsCapacityErrorWithoutPreemption(t *testing.T) {
	for _, gate := range []featuregate.Feature{features.PriorityBasedScheduling, features.PriorityBasedPreemptiveScheduling} {
		original := features.FeatureGate.Enabled(gate)
		require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=true", gate)))
		t.Cleanup(func() { require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", gate, original))) })
	}
	replicaEstimators := estimatorclient.GetReplicaEstimators()
	originalReplicas := maps.Clone(replicaEstimators)
	clear(replicaEstimators)
	replicaEstimators["general-estimator"] = estimatorclient.NewGeneralEstimator()
	t.Cleanup(func() { clear(replicaEstimators); maps.Copy(replicaEstimators, originalReplicas) })
	victimEstimators := estimatorclient.GetSelectVictimsEstimators()
	originalVictims := maps.Clone(victimEstimators)
	clear(victimEstimators)
	t.Cleanup(func() { clear(victimEstimators); maps.Copy(victimEstimators, originalVictims) })
	calls := 0
	victimEstimators["test"] = victimSelectionFunc(func(context.Context, estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error) {
		calls++
		return estimatorclient.VictimSelectionResponse{Feasible: true, SelectedVictims: []types.NamespacedName{{Namespace: "team-a", Name: "low"}}}, nil
	})
	cluster := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "member1"},
		Status: clusterv1alpha1.ClusterStatus{ResourceSummary: &clusterv1alpha1.ResourceSummary{
			Allocatable: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("0"), corev1.ResourcePods: resource.MustParse("10")},
		}},
	}
	clusterIndexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	require.NoError(t, clusterIndexer.Add(cluster))
	schedulerCache := schedulercache.NewCache(clusterlister.NewClusterLister(clusterIndexer), newBindingClusterIndexer(t, newCandidateBinding("low")), 0)
	algorithm, err := NewGenericScheduler(schedulerCache, nil)
	require.NoError(t, err)
	spec := &workv1alpha2.ResourceBindingSpec{
		Resource: workv1alpha2.ObjectReference{Namespace: "team-a"}, Replicas: 3,
		ReplicaRequirements: &workv1alpha2.ReplicaRequirements{ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}},
		Placement: &policyv1alpha1.Placement{
			SpreadConstraints: []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldCluster, MaxGroups: 1}},
			ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{ReplicaSchedulingType: policyv1alpha1.ReplicaSchedulingTypeDivided},
		},
		SchedulePriority: &workv1alpha2.SchedulePriority{Priority: 100, PreemptionPolicy: new(workv1alpha2.PreemptLowerPriority)},
	}
	result, err := algorithm.Schedule(context.Background(), spec, &workv1alpha2.ResourceBindingStatus{}, &ScheduleAlgorithmOption{})
	var capacityErr *framework.InsufficientCapacityError
	require.ErrorAs(t, err, &capacityErr)
	require.Equal(t, []*clusterv1alpha1.Cluster{cluster}, capacityErr.CandidateClusters)
	require.Empty(t, result.SuggestedClusters)
	require.Zero(t, calls)
	require.Empty(t, schedulerCache.PreemptionClaims().ClaimsOnCluster("member1"))
}

func TestPreemptionDemand(t *testing.T) {
	spec := &workv1alpha2.ResourceBindingSpec{Replicas: 5,
		ReplicaRequirements: &workv1alpha2.ReplicaRequirements{PriorityClassName: "important", NodeClaim: &workv1alpha2.NodeClaim{NodeSelector: map[string]string{"pool": "gpu"}}},
		Clusters:            []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 3}},
	}
	demand := preemptionDemand(spec, "member1")
	require.EqualValues(t, 2, demand.Replicas, "scale-up demand")
	require.Equal(t, "important", demand.ReplicaRequirements.PriorityClassName)
	require.Equal(t, spec.ReplicaRequirements.NodeClaim, demand.ReplicaRequirements.NodeClaim)
	require.EqualValues(t, 5, preemptionDemand(spec, "member2").Replicas, "new target demand")
	spec.Replicas = 2
	require.LessOrEqual(t, preemptionDemand(spec, "member1").Replicas, int32(0), "scale-down demand")
	spec.Replicas, spec.ReplicaRequirements = 0, nil
	spec.Components = []workv1alpha2.Component{{Name: "worker", Replicas: 4}}
	spec.Clusters[0].Components = []workv1alpha2.TargetComponent{{Name: "worker", Replicas: 1}}
	require.EqualValues(t, 3, preemptionDemand(spec, "member1").Replicas, "component demand")
	require.EqualValues(t, 4, spec.Components[0].Replicas, "modified the binding's component")
}
