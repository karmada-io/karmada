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
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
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
