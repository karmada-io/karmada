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
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	estimatorclient "github.com/karmada-io/karmada/pkg/estimator/client"
	"github.com/karmada-io/karmada/pkg/features"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/helper"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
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

// PreemptionEnabled reports whether the binding's policy and scope allow preemption.
func PreemptionEnabled(spec *workv1alpha2.ResourceBindingSpec) bool {
	return isPreemptionApplicable(spec) &&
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
		perSet := perSetRequirement(spec, availableTargetClusters[i].Name)
		if perSet == nil {
			continue
		}

		totalClaimed := util.EmptyResource()
		for _, claim := range claims {
			if claim.Priority < currentPriority || claim.BindingKey == selfKey {
				continue
			}
			totalClaimed.Add(claim.ResourceNeed)
		}

		deducted := claimedReplicas(totalClaimed, perSet)
		if deducted >= availableTargetClusters[i].Replicas {
			availableTargetClusters[i].Replicas = 0
		} else {
			availableTargetClusters[i].Replicas -= deducted
		}
	}

	return availableTargetClusters
}

func perSetRequirement(spec *workv1alpha2.ResourceBindingSpec, cluster string) *util.Resource {
	components := spec.Components
	if len(components) == 0 {
		var requests corev1.ResourceList
		if spec.ReplicaRequirements != nil {
			requests = spec.ReplicaRequirements.ResourceRequest
		}
		requirement := util.NewResource(requests)
		requirement.AllowedPodNumber = 1
		return requirement
	}

	if features.FeatureGate.Enabled(features.MultiplePodTemplatesScheduling) && isMultiTemplateSchedulingApplicable(spec) {
		components = estimatorclient.GetScaleUpComponentDeltas(components, spec.Clusters, cluster)
		if len(components) == 0 {
			return nil
		}
	}
	requirement := util.NewResource(helper.AggregateComponentResources(components))
	requirement.AllowedPodNumber = 0
	for i := range components {
		requirement.AllowedPodNumber += int64(components[i].Replicas)
	}
	return requirement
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
		ceilDiv(claimed.AllowedPodNumber, perReplica.AllowedPodNumber),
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

// filterPreemptionCandidates returns the bindings on the target cluster that the
// preemptor may evict, in reprieve order: the first one is the first to be kept.
// The returned bindings are shared with the informer cache and must not be modified.
func filterPreemptionCandidates(bindingIndexer cache.Indexer, targetCluster string, preemptor *workv1alpha2.ResourceBindingSpec) ([]*workv1alpha2.ResourceBinding, error) {
	objs, err := bindingIndexer.ByIndex(indexregistry.ResourceBindingIndexByFieldCluster, targetCluster)
	if err != nil {
		return nil, fmt.Errorf("failed to list ResourceBindings on cluster %s: %w", targetCluster, err)
	}

	var candidates []*workv1alpha2.ResourceBinding
	for _, obj := range objs {
		binding, ok := obj.(*workv1alpha2.ResourceBinding)
		if !ok {
			continue
		}
		if isPreemptionCandidate(binding, targetCluster, preemptor) {
			candidates = append(candidates, binding)
		}
	}
	slices.SortFunc(candidates, compareReprieveOrder)
	return candidates, nil
}

// isPreemptionCandidate reports whether the preemptor may evict the binding from
// the target cluster. The binding must already be assigned to that cluster.
func isPreemptionCandidate(binding *workv1alpha2.ResourceBinding, targetCluster string, preemptor *workv1alpha2.ResourceBindingSpec) bool {
	// Victims are limited to the namespace of the preemptor.
	if binding.Namespace != preemptor.Resource.Namespace {
		return false
	}
	if binding.Spec.SchedulePriorityValue() >= preemptor.SchedulePriorityValue() {
		return false
	}
	// An empty selector matches every Pod in the namespace, so it can not
	// identify the Pods of the binding either.
	selector := binding.Spec.PodSelector
	if selector == nil || len(selector.MatchLabels)+len(selector.MatchExpressions) == 0 {
		return false
	}
	// The binding is being deleted, so its resources are already being released.
	if !binding.DeletionTimestamp.IsZero() {
		return false
	}
	// Evicting the binding would leave its Pods running and free no capacity.
	if ptr.Deref(binding.Spec.PreserveResourcesOnDeletion, false) {
		return false
	}
	// A suspended binding may not run elsewhere after eviction until it is resumed.
	if binding.Spec.SchedulingSuspended() || dispatchingSuspended(binding.Spec.Suspension, targetCluster) {
		return false
	}
	return !binding.Spec.ClusterInGracefulEvictionTasks(targetCluster)
}

// dispatchingSuspended reports whether dispatching to the target cluster is
// suspended, either for all clusters or for that cluster only.
func dispatchingSuspended(suspension *workv1alpha2.Suspension, targetCluster string) bool {
	if suspension == nil {
		return false
	}
	return ptr.Deref(suspension.Dispatching, false) ||
		(suspension.DispatchingOnClusters != nil && slices.Contains(suspension.DispatchingOnClusters.ClusterNames, targetCluster))
}

// compareReprieveOrder sorts higher priority first, then older first, with
// the name as the final tie-breaker to keep the order deterministic.
func compareReprieveOrder(a, b *workv1alpha2.ResourceBinding) int {
	return cmp.Or(
		cmp.Compare(b.Spec.SchedulePriorityValue(), a.Spec.SchedulePriorityValue()),
		a.CreationTimestamp.Time.Compare(b.CreationTimestamp.Time),
		cmp.Compare(a.Name, b.Name),
	)
}

// PreemptionResult identifies victims to evict and the capacity needed before retrying scheduling.
type PreemptionResult struct {
	Cluster string
	// Victims are selected informer objects; callers must not modify them.
	Victims      []*workv1alpha2.ResourceBinding
	ResourceNeed corev1.ResourceList
}

// SelectPreemptionVictims checks candidate clusters in order and selects lower-priority
// bindings to evict from the first cluster where doing so would make room for the preemptor.
// Returns an error when candidate lookup fails.
// Returns a nil result if the preemptor has an active claim on a candidatecluster, no victims are needed, or no victims could be selected, including when all
// estimator calls fail.
func SelectPreemptionVictims(ctx context.Context, preemptor *workv1alpha2.ResourceBinding, clusters []*clusterv1alpha1.Cluster, schedulerCache schedulercache.Cache) (*PreemptionResult, error) {
	spec := &preemptor.Spec
	claims := schedulerCache.PreemptionClaims()
	bindingKey := names.NamespacedKey(preemptor.Namespace, preemptor.Name)
	for _, cluster := range clusters {
		// Wait while the claimed cluster is still otherwise feasible. If it
		// becomes unfit, a selection below can replace the claim on another cluster.
		if claims.HasClaimOnCluster(bindingKey, cluster.Name) {
			return nil, nil
		}
	}
	for _, cluster := range clusters {
		demand := preemptionDemand(spec, cluster.Name)
		if demand.Replicas <= 0 {
			continue
		}
		candidates, err := filterPreemptionCandidates(schedulerCache.ResourceBindingIndexer(), cluster.Name, spec)
		if err != nil {
			return nil, err
		}
		if len(candidates) == 0 {
			continue
		}
		victims, feasible := selectVictimsWithEstimator(ctx, spec.Resource.Namespace, cluster.Name, demand, candidates)
		if !feasible {
			continue
		}
		if len(victims) == 0 {
			return nil, nil
		}
		need := corev1.ResourceList{corev1.ResourcePods: *resource.NewQuantity(int64(demand.Replicas), resource.DecimalSI)}
		if demand.ReplicaRequirements != nil {
			for name, quantity := range demand.ReplicaRequirements.ResourceRequest {
				quantity = quantity.DeepCopy()
				quantity.Mul(int64(demand.Replicas))
				need[name] = quantity
			}
		}
		return &PreemptionResult{Cluster: cluster.Name, Victims: victims, ResourceNeed: need}, nil
	}
	return nil, nil
}

// selectVictimsWithEstimator returns the first feasible result from the registered estimators.
// An empty victim list with true means the preemptor fits without eviction.
func selectVictimsWithEstimator(ctx context.Context, namespace, cluster string, demand workv1alpha2.Component, candidates []*workv1alpha2.ResourceBinding) ([]*workv1alpha2.ResourceBinding, bool) {
	request := estimatorclient.VictimSelectionRequest{
		Cluster:             cluster,
		PreemptorNamespace:  namespace,
		PreemptorComponents: []workv1alpha2.Component{demand},
	}
	byName := make(map[types.NamespacedName]*workv1alpha2.ResourceBinding, len(candidates))
	for _, candidate := range candidates {
		key := types.NamespacedName{Namespace: candidate.Namespace, Name: candidate.Name}
		byName[key] = candidate
		request.Candidates = append(request.Candidates, estimatorclient.VictimCandidate{
			Binding: key, PodSelectors: []metav1.LabelSelector{*candidate.Spec.PodSelector},
		})
	}
	for name, estimator := range estimatorclient.GetSelectVictimsEstimators() {
		response, err := estimator.SelectVictims(ctx, request)
		if err != nil {
			klog.ErrorS(err, "Failed to select preemption victims", "cluster", cluster, "estimator", name)
			continue
		}
		if !response.Feasible {
			continue
		}
		victims := make([]*workv1alpha2.ResourceBinding, len(response.SelectedVictims))
		for i, key := range response.SelectedVictims {
			victims[i] = byName[key]
		}
		return victims, true
	}
	return nil, false
}

// preemptionDemand includes only additional replicas on the target: the
// preemptor's assigned Pods are already present in the estimator's snapshot.
func preemptionDemand(spec *workv1alpha2.ResourceBindingSpec, cluster string) workv1alpha2.Component {
	if spec.Replicas > 0 || spec.ReplicaRequirements != nil {
		component := workv1alpha2.Component{Name: "default", Replicas: spec.Replicas - spec.AssignedReplicasForCluster(cluster)}
		if requirements := spec.ReplicaRequirements; requirements != nil {
			component.ReplicaRequirements = &workv1alpha2.ComponentReplicaRequirements{
				NodeClaim: requirements.NodeClaim, ResourceRequest: requirements.ResourceRequest,
				PriorityClassName: requirements.PriorityClassName,
			}
		}
		return component
	}
	component := spec.Components[0]
	for _, target := range spec.Clusters {
		if target.Name != cluster {
			continue
		}
		for _, assigned := range target.Components {
			if assigned.Name == component.Name {
				component.Replicas -= assigned.Replicas
			}
		}
	}
	return component
}
