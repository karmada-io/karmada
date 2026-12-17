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
	"fmt"
	"slices"

	"k8s.io/client-go/tools/cache"
	"k8s.io/utils/ptr"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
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

// filterPreemptionCandidates returns the bindings on the target cluster that the
// preemptor may evict, in reprieve order: the first one is the first to be kept.
// The returned bindings are shared with the informer cache and must not be modified.
func filterPreemptionCandidates(
	bindingIndexer cache.Indexer,
	targetCluster string,
	preemptor *workv1alpha2.ResourceBindingSpec,
) ([]*workv1alpha2.ResourceBinding, error) {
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
	// Evicting the binding would leave its Pods running and free no capacity.
	if ptr.Deref(binding.Spec.PreserveResourcesOnDeletion, false) {
		return false
	}
	// The scheduler would not place a suspended binding again after eviction.
	if binding.Spec.SchedulingSuspended() {
		return false
	}
	return !binding.Spec.ClusterInGracefulEvictionTasks(targetCluster)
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
