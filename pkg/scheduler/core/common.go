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
	"fmt"
	"time"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/scheduler/core/spreadconstraint"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/scheduler/metrics"
)

// SelectClusters selects clusters based on the placement and resource binding spec.
func SelectClusters(clustersScore framework.ClusterScoreList, placement *policyv1alpha1.Placement, spec *workv1alpha2.ResourceBindingSpec, status *workv1alpha2.ResourceBindingStatus, schedulerCache schedulercache.Cache) ([]spreadconstraint.ClusterDetailInfo, error) {
	startTime := time.Now()
	defer metrics.ScheduleStep(metrics.ScheduleStepSelect, startTime)

	if schedulerCache == nil {
		return nil, fmt.Errorf("schedulerCache cannot be nil")
	}

	calAvailableReplicasFunc := func(clusters []*clusterv1alpha1.Cluster, spec *workv1alpha2.ResourceBindingSpec) []workv1alpha2.TargetCluster {
		result := calAvailableReplicas(clusters, spec, schedulerCache.AssigningResourceBindings())
		// Deduct preemption claims after estimation rather than pre-deducting in estimators
		// like assigningCache. This keeps Phase 1 simple without estimator API changes,
		// though post-estimation replica deduction has lower accuracy and can easily over-
		// or under-deduct. This is acceptable during the short preemption window, and we
		// will revisit this to explore a more accurate estimation approach.
		if features.PriorityBasedPreemptiveSchedulingEnabled() {
			return deductPreemptionClaims(result, spec, schedulerCache.PreemptionClaims())
		}
		return result
	}
	groupClustersInfo := spreadconstraint.GroupClustersWithScore(clustersScore, placement, spec, status, calAvailableReplicasFunc)
	if features.FeatureGate.Enabled(features.MultiplePodTemplatesScheduling) && isMultiTemplateSchedulingApplicable(spec) {
		// For multi-component workloads, they are scheduled as a whole and do not support replica division.
		// The scheduling unit is 1 (i.e., 1 instance of the multi-component template), so we require 1 available replica.
		return spreadconstraint.SelectBestClusters(placement, groupClustersInfo, 1)
	}
	return spreadconstraint.SelectBestClusters(placement, groupClustersInfo, spec.Replicas)
}

// AssignReplicas assigns replicas to clusters based on the placement and resource binding spec.
func AssignReplicas(clusters []spreadconstraint.ClusterDetailInfo, spec *workv1alpha2.ResourceBindingSpec, status *workv1alpha2.ResourceBindingStatus) ([]workv1alpha2.TargetCluster, error) {
	startTime := time.Now()
	defer metrics.ScheduleStep(metrics.ScheduleStepAssignReplicas, startTime)

	if len(clusters) == 0 {
		return nil, fmt.Errorf("no clusters available to schedule")
	}

	// Only workloads should participate in replica assignments.
	// Workloads with multiple components should be excluded from replica assignment because:
	//   1) They don't support replica division.
	//   2) They usually don't implement the ReviseReplica interpreter; even if replicas are assigned, the result cannot be applied by the controller.
	// For single pod template workloads (like Deployment), if the replica is 0 and no resource requirements are specified,
	// assignment is bypassed, causing the workload to be propagated to all candidate clusters. This is a known issue, and
	// a suggested fix is: when parsing replicas and requirements, set them to components. This should be addressed along with
	// the deprecation of binding.spec.replicas and binding.spec.ReplicaRequirements. After that, the check should be changed to
	// len(spec.Components) == 1.
	if (spec.Replicas > 0 || spec.ReplicaRequirements != nil) && len(spec.Components) <= 1 {
		return assignWorkloadReplicas(clusters, spec, status)
	}

	// For non-workloads (e.g., Service, Config) and multi-component workloads (e.g., FlinkDeployment), propagate to all candidate clusters.
	targetClusters := make([]workv1alpha2.TargetCluster, len(clusters))
	recordComponentResult := features.FeatureGate.Enabled(features.MultiplePodTemplatesScheduling) &&
		len(spec.Components) > 1 && isMultiTemplateSchedulingApplicable(spec)
	for i, cluster := range clusters {
		targetClusters[i] = workv1alpha2.TargetCluster{Name: cluster.Cluster.Name}
		if recordComponentResult {
			targetClusters[i].Components = buildTargetComponents(spec.Components)
		}
	}
	return targetClusters, nil
}

func buildTargetComponents(components []workv1alpha2.Component) []workv1alpha2.TargetComponent {
	result := make([]workv1alpha2.TargetComponent, len(components))
	for i := range components {
		result[i] = workv1alpha2.TargetComponent{
			Name:     components[i].Name,
			Replicas: components[i].Replicas,
		}
	}
	return result
}

// assignWorkloadReplicas assigns replicas to clusters for workloads, supporting overflow if enabled.
func assignWorkloadReplicas(clusters []spreadconstraint.ClusterDetailInfo, spec *workv1alpha2.ResourceBindingSpec, status *workv1alpha2.ResourceBindingStatus) ([]workv1alpha2.TargetCluster, error) {
	if enableOverflow(spec, status) {
		clusterTiers := make(map[int][]spreadconstraint.ClusterDetailInfo)
		availableReplicasPerTier := make(map[int]int64)
		var maxOverflowOrder int
		for _, cluster := range clusters {
			clusterTiers[int(cluster.OverflowOrder)] = append(clusterTiers[int(cluster.OverflowOrder)], cluster)
			availableReplicasPerTier[int(cluster.OverflowOrder)] += cluster.AvailableReplicas
			if int(cluster.OverflowOrder) > maxOverflowOrder {
				maxOverflowOrder = int(cluster.OverflowOrder)
			}
		}

		var finalResults []workv1alpha2.TargetCluster
		remaining := spec.Replicas
		specCopy := spec.DeepCopy()
		for i := 0; i <= maxOverflowOrder; i++ {
			if len(clusterTiers[i]) == 0 {
				continue
			}

			// Safe conversion int64 -> int32: min(...) is always bounded by remaining, which is int32.
			specCopy.Replicas = int32(min(int64(remaining), availableReplicasPerTier[i])) // #nosec G115: integer overflow conversion int64 -> int32
			results, err := assignReplicasToClusters(clusterTiers[i], specCopy, status)
			if err != nil {
				return nil, err
			}
			finalResults = append(finalResults, results...)
			remaining -= specCopy.Replicas

			if remaining <= 0 {
				break
			}
		}

		if remaining > 0 {
			candidates := make([]*clusterv1alpha1.Cluster, len(clusters))
			for i, cluster := range clusters {
				candidates[i] = cluster.Cluster
			}
			return nil, &framework.InsufficientCapacityError{
				Message:           "Clusters available replicas are not enough to schedule.",
				CandidateClusters: candidates,
			}
		}
		return finalResults, nil
	}

	return assignReplicasToClusters(clusters, spec, status)
}

func assignReplicasToClusters(clusters []spreadconstraint.ClusterDetailInfo, spec *workv1alpha2.ResourceBindingSpec, status *workv1alpha2.ResourceBindingStatus) ([]workv1alpha2.TargetCluster, error) {
	state := newAssignState(clusters, spec, status)
	assignFunc, ok := assignFuncMap[state.strategyType]
	if !ok {
		// should never happen at present
		return nil, fmt.Errorf("unsupported replica scheduling strategy, replicaSchedulingType: %s, replicaDivisionPreference: %s, "+
			"please try another scheduling strategy", spec.Placement.ReplicaSchedulingType(), spec.Placement.ReplicaScheduling.ReplicaDivisionPreference)
	}
	assignResults, err := assignFunc(state)
	if err != nil {
		return nil, err
	}
	return removeZeroReplicasCluster(assignResults), nil
}

func enableOverflow(spec *workv1alpha2.ResourceBindingSpec, status *workv1alpha2.ResourceBindingStatus) bool {
	if spec.Placement.ClusterAffinity != nil || spec.Placement.ClusterAffinities == nil || len(status.SchedulerObservedAffinityName) == 0 {
		return false
	}

	for _, affinity := range spec.Placement.ClusterAffinities {
		if affinity.AffinityName == status.SchedulerObservedAffinityName {
			if affinity.OverflowAffinities != nil {
				return true
			}
		}
	}

	return false
}
