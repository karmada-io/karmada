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

package native

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/klog/v2"

	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	"github.com/karmada-io/karmada/pkg/util/lifted"
)

const (
	// These annotations are experimental; neither is an accepted Karmada API contract.
	// The new key accepts CPU, memory, and extended resource quantities.
	anticipatedResourceRequestsAnnotation = "scheduling.karmada.io/anticipated-resource-requests"

	// Retained for compatibility with the initial native-interpreter PoC.
	// This key accepts extended resources only.
	anticipatedExtendedResourcesAnnotation = "scheduling.karmada.io/anticipated-extended-resources"
)

// Match the unsigned, decimal Kubernetes quantity subset accepted by the
// existing ARC Lua interpreter for job CPU/memory (no sign or exponent).
var anticipatedComputeQuantityPattern = regexp.MustCompile(`^[0-9]+\.?[0-9]*(m|k|M|G|T|P|E|Ki|Mi|Gi|Ti|Pi|Ei)?$`)

// applyAnticipatedResourceRequests augments placement estimates, not Pod.spec.
// It does not reserve devices on a member cluster. Invalid entries are ignored
// individually, matching the Lua interpreter's best-effort behavior.
func applyAnticipatedResourceRequests(pod *corev1.Pod, requirements *workv1alpha2.ReplicaRequirements) *workv1alpha2.ReplicaRequirements {
	if pod == nil {
		return requirements
	}

	annotation := anticipatedResourceRequestsAnnotation
	raw, present := pod.Annotations[annotation]
	if !present {
		annotation = anticipatedExtendedResourcesAnnotation
		raw, present = pod.Annotations[annotation]
	}
	if !present {
		return requirements
	}

	warn := func(name string, err error) {
		klog.Warningf("Ignoring %s entry %q on Pod %s/%s: %v", annotation, name, pod.Namespace, pod.Name, err)
	}

	var entries map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		warn("", err)
		return requirements
	}
	if len(entries) == 0 {
		warn("", fmt.Errorf("annotation must be a nonempty JSON object"))
		return requirements
	}

	// Work on a copy so malformed entries cannot modify the original object.
	requests := make(corev1.ResourceList)
	if requirements != nil {
		for name, quantity := range requirements.ResourceRequest {
			requests[name] = quantity
		}
	}

	// Deterministic order also makes warning output reproducible.
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	changed := false
	for _, name := range names {
		var decoded *string
		if err := json.Unmarshal(entries[name], &decoded); err != nil {
			warn(name, fmt.Errorf("expected a string value: %w", err))
			continue
		}
		if decoded == nil {
			warn(name, fmt.Errorf("expected a string value"))
			continue
		}
		value := *decoded
		resourceName := corev1.ResourceName(name)
		isCompute := resourceName == corev1.ResourceCPU || resourceName == corev1.ResourceMemory

		if isCompute {
			if annotation == anticipatedExtendedResourcesAnnotation {
				warn(name, fmt.Errorf("the legacy annotation accepts extended resources only"))
				continue
			}
			if !anticipatedComputeQuantityPattern.MatchString(value) {
				warn(name, fmt.Errorf("invalid CPU/memory quantity %q", value))
				continue
			}
		} else if !lifted.IsExtendedResourceName(resourceName) {
			warn(name, fmt.Errorf("not a qualified extended resource name"))
			continue
		}

		quantity, err := resource.ParseQuantity(value)
		if err != nil {
			warn(name, fmt.Errorf("invalid quantity %q: %w", value, err))
			continue
		}
		if isCompute {
			if quantity.Sign() < 0 {
				warn(name, fmt.Errorf("CPU/memory quantity must be non-negative"))
				continue
			}
		} else {
			count := quantity.Value()
			if count <= 0 || quantity.CmpInt64(count) != 0 {
				warn(name, fmt.Errorf("extended resource quantity must be a positive integer"))
				continue
			}
		}

		// Never reduce real Pod requests. For CPU/memory this mirrors Lua's
		// setMax; applying max to extended resources is additionally safe.
		if existing, found := requests[resourceName]; !found || quantity.Cmp(existing) > 0 {
			requests[resourceName] = quantity
			changed = true
		}
	}

	// Preserve the exact baseline representation when nothing was added.
	if !changed {
		return requirements
	}
	if requirements == nil {
		result := &workv1alpha2.ReplicaRequirements{ResourceRequest: requests}
		if features.FeatureGate.Enabled(features.ResourceQuotaEstimate) {
			result.PriorityClassName = pod.Spec.PriorityClassName
		}
		return result
	}
	result := *requirements
	result.ResourceRequest = requests
	return &result
}
