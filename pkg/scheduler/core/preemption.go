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
	"math"

	corev1 "k8s.io/api/core/v1"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/helper"
	"github.com/karmada-io/karmada/pkg/util/names"
)

// isPreemptionApplicable reports whether a binding is a single-component workload
// with explicit single-cluster placement.
func isPreemptionApplicable(spec *workv1alpha2.ResourceBindingSpec) bool {
	if spec == nil || !spec.IsWorkload() || len(spec.Components) > 1 {
		return false
	}
	if spec.Placement == nil || spec.Placement.ClusterAffinities != nil {
		return false
	}
	for _, constraint := range spec.Placement.SpreadConstraints {
		if constraint.SpreadByField == policyv1alpha1.SpreadByFieldCluster && constraint.MaxGroups == 1 {
			return true
		}
	}
	return false
}

// preemptionEnabled reports whether the feature gates, policy and binding scope
// allow preemption. Scheduling must still fail with an insufficient-capacity error.
func preemptionEnabled(spec *workv1alpha2.ResourceBindingSpec) bool {
	return features.PriorityBasedPreemptiveSchedulingEnabled() &&
		isPreemptionApplicable(spec) &&
		spec.SchedulePriority != nil &&
		spec.SchedulePriority.PreemptionPolicy != nil &&
		*spec.SchedulePriority.PreemptionPolicy == workv1alpha2.PreemptLowerPriority
}

// deductPreemptionClaims reduces each cluster's available replicas by the capacity
// reserved by equal-or-higher priority preemption claims (excluding the binding itself).
func deductPreemptionClaims(availableTargetClusters []workv1alpha2.TargetCluster, spec *workv1alpha2.ResourceBindingSpec, claimsStore *schedulercache.PreemptionClaimStore) []workv1alpha2.TargetCluster {
	if claimsStore == nil || spec == nil || !spec.IsWorkload() {
		return availableTargetClusters
	}

	perSetReq := perSetRequirement(spec)
	if len(perSetReq) == 0 {
		return availableTargetClusters
	}
	perReplica := util.NewResource(perSetReq)

	selfKey := names.NamespacedKey(spec.Resource.Namespace, names.GenerateBindingName(spec.Resource.Kind, spec.Resource.Name))
	currentPriority := spec.SchedulePriorityValue()

	for i := range availableTargetClusters {
		if availableTargetClusters[i].Replicas <= 0 {
			continue
		}
		claims := claimsStore.ClaimsOnCluster(availableTargetClusters[i].Name)
		if len(claims) == 0 {
			continue
		}

		totalClaimed := util.EmptyResource()
		for _, claim := range claims {
			if claim.Priority < currentPriority || claim.BindingKey == selfKey {
				continue
			}
			totalClaimed.Add(claim.ResourceNeed)
		}

		deducted := claimedReplicas(totalClaimed, perReplica)
		if deducted >= availableTargetClusters[i].Replicas {
			availableTargetClusters[i].Replicas = 0
		} else {
			availableTargetClusters[i].Replicas -= deducted
		}
	}

	return availableTargetClusters
}

func perSetRequirement(spec *workv1alpha2.ResourceBindingSpec) corev1.ResourceList {
	if len(spec.Components) > 0 {
		return helper.AggregateComponentResources(spec.Components)
	}
	if spec.ReplicaRequirements == nil {
		return nil
	}
	return spec.ReplicaRequirements.ResourceRequest
}

func claimedReplicas(claimed, perReplica *util.Resource) int32 {
	ceilDiv := func(num, denom int64) int64 {
		if num <= 0 || denom <= 0 {
			return 0
		}
		res := num / denom
		if num%denom != 0 {
			res++
		}
		return res
	}

	maxDeducted := max(
		ceilDiv(claimed.MilliCPU, perReplica.MilliCPU),
		ceilDiv(claimed.Memory, perReplica.Memory),
		ceilDiv(claimed.EphemeralStorage, perReplica.EphemeralStorage),
	)
	for resName, claimedVal := range claimed.ScalarResources {
		maxDeducted = max(maxDeducted, ceilDiv(claimedVal, perReplica.ScalarResources[resName]))
	}
	if maxDeducted > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(maxDeducted) // #nosec G115: integer overflow conversion int64 -> int32
}
