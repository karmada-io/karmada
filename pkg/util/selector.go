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

package util

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/klog/v2"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util/lifted"
)

// ImplicitPriority describes the extent to which a ResourceSelector or a set of
// ResourceSelectors match resources.
type ImplicitPriority int

const (
	// PriorityMisMatch means the ResourceSelector does not match the resource.
	PriorityMisMatch ImplicitPriority = iota
	// PriorityMatchAll means the ResourceSelector whose Name and LabelSelector is empty
	// matches the resource.
	PriorityMatchAll
	// PriorityMatchLabelSelector means the LabelSelector of ResourceSelector matches the resource.
	PriorityMatchLabelSelector
	// PriorityMatchName means the Name of ResourceSelector matches the resource.
	PriorityMatchName
)

// ResourceMatches tells if the specific resource matches the selector.
func ResourceMatches(resource *unstructured.Unstructured, rs policyv1alpha1.ResourceSelector) bool {
	return ResourceSelectorPriority(resource, rs) > PriorityMisMatch
}

// ResourceSelectorMatcher is a compiled matcher for one or more
// ResourceSelectors that share the same APIVersion, Kind and namespace scope.
// Its zero value matches nothing.
type ResourceSelectorMatcher struct {
	matchAll bool
	names    map[string]struct{}
	labels   []labels.Selector
}

// CompileResourceSelector compiles a single ResourceSelector into a matcher.
// It returns an error if the label selector is invalid.
func CompileResourceSelector(rs policyv1alpha1.ResourceSelector) (ResourceSelectorMatcher, error) {
	var matcher ResourceSelectorMatcher
	// case 1, 2: name not empty, don't need to consult selector.
	if len(rs.Name) > 0 {
		matcher.names = map[string]struct{}{rs.Name: {}}
		return matcher, nil
	}

	// case 4: short path, both name and selector empty, matches all
	if rs.LabelSelector == nil {
		matcher.matchAll = true
		return matcher, nil
	}

	// case 3: matches with selector
	labelSelector, err := metav1.LabelSelectorAsSelector(rs.LabelSelector)
	if err != nil {
		return ResourceSelectorMatcher{}, err
	}
	if labelSelector.Empty() {
		matcher.matchAll = true
		return matcher, nil
	}
	matcher.labels = []labels.Selector{labelSelector}
	return matcher, nil
}

// Add merges the selectors of another matcher of the same scope into m. A
// match-all selector, including one with an empty label selector, absorbs all
// other selectors because it already selects every resource in the scope.
func (m *ResourceSelectorMatcher) Add(other ResourceSelectorMatcher) {
	if m.MatchesAll() || other.MatchesAll() {
		m.matchAll = true
		m.names = nil
		m.labels = nil
		return
	}

	if len(other.names) > 0 {
		if m.names == nil {
			m.names = make(map[string]struct{}, len(other.names))
		}
		for name := range other.names {
			m.names[name] = struct{}{}
		}
	}

	for _, labelSelector := range other.labels {
		if !slices.ContainsFunc(m.labels, func(existing labels.Selector) bool {
			return existing.String() == labelSelector.String()
		}) {
			m.labels = append(m.labels, labelSelector)
		}
	}
}

// MatchesAll reports whether the matcher selects every resource in its scope,
// either through an empty selector or an empty label selector.
func (m ResourceSelectorMatcher) MatchesAll() bool {
	return m.matchAll
}

// Names returns the exact names selected by the name rules of the matcher. It
// exposes index structure only: callers may use the names as lookup keys,
// while match decisions stay in Matches. The order is unspecified.
func (m ResourceSelectorMatcher) Names() []string {
	if len(m.names) == 0 {
		return nil
	}
	names := make([]string, 0, len(m.names))
	for name := range m.names {
		names = append(names, name)
	}
	return names
}

// NeedsScan reports whether the matcher has rules beyond exact names, so that
// looking up Names alone cannot enumerate every match. It is structural
// information for index-based callers, not a match predicate.
func (m ResourceSelectorMatcher) NeedsScan() bool {
	return m.matchAll || len(m.labels) > 0
}

// Matches reports whether the matcher selects a resource with the given name
// and labels.
func (m ResourceSelectorMatcher) Matches(name string, objectLabels labels.Set) bool {
	return m.Priority(name, objectLabels) > PriorityMisMatch
}

// Priority returns the implicit priority between the compiled matching rule
// and a resource with the given name and labels.
func (m ResourceSelectorMatcher) Priority(name string, objectLabels labels.Set) ImplicitPriority {
	if _, exists := m.names[name]; exists {
		return PriorityMatchName
	}
	if m.matchAll {
		return PriorityMatchAll
	}
	for _, selector := range m.labels {
		if selector.Matches(objectLabels) {
			return PriorityMatchLabelSelector
		}
	}
	return PriorityMisMatch
}

// ResourceSelectorPriority tells the priority between the specific resource and the selector.
func ResourceSelectorPriority(resource *unstructured.Unstructured, rs policyv1alpha1.ResourceSelector) ImplicitPriority {
	if resource.GetAPIVersion() != rs.APIVersion ||
		resource.GetKind() != rs.Kind ||
		(len(rs.Namespace) > 0 && resource.GetNamespace() != rs.Namespace) {
		return PriorityMisMatch
	}

	compiled, err := CompileResourceSelector(rs)
	if err != nil {
		// should not happen because all resource selector should be fully validated by webhook.
		return PriorityMisMatch
	}
	return compiled.Priority(resource.GetName(), resource.GetLabels())
}

// ClusterMatches tells if specific cluster matches the affinity.
func ClusterMatches(cluster *clusterv1alpha1.Cluster, affinity policyv1alpha1.ClusterAffinity) bool {
	if slices.Contains(affinity.ExcludeClusters, cluster.Name) {
		return false
	}

	// match rules:
	// case LabelSelector   ClusterNames   	FieldSelector       Rule
	// 1    not-empty        not-empty       not-empty          match selector, name and field
	// 2    not-empty        empty           empty              match selector only
	// 3    not-empty        not-empty       empty              match selector, name
	// 4    not-empty        empty       	 not-empty          match selector, filed
	// 5    empty            not-empty       not-empty          match name, filed
	// 6    empty            not-empty       empty              match name only
	// 7    empty            empty       	 not-empty          match field only
	// 8    empty            empty           empty              match all

	if affinity.LabelSelector != nil {
		var s labels.Selector
		var err error
		if s, err = metav1.LabelSelectorAsSelector(affinity.LabelSelector); err != nil {
			return false
		}

		if !s.Matches(labels.Set(cluster.GetLabels())) {
			return false
		}
	}

	if affinity.FieldSelector != nil {
		var clusterFieldsMatchExpressions []corev1.NodeSelectorRequirement
		for i := range affinity.FieldSelector.MatchExpressions {
			matchExpression := &affinity.FieldSelector.MatchExpressions[i]
			if matchExpression.Key != ZoneField {
				clusterFieldsMatchExpressions = append(clusterFieldsMatchExpressions, *matchExpression)
				continue
			}

			// First, match zones field.
			if !matchZones(matchExpression, cluster.Spec.Zones) {
				return false
			}
		}

		if len(clusterFieldsMatchExpressions) > 0 {
			// Second, match other fields.
			var matchFields labels.Selector
			var errs []error
			if matchFields, errs = lifted.NodeSelectorRequirementsAsSelector(clusterFieldsMatchExpressions); errs != nil {
				return false
			}
			clusterFields := extractClusterFields(cluster)
			if matchFields != nil && !matchFields.Matches(clusterFields) {
				return false
			}
		}
	}

	return ClusterNamesMatches(cluster, affinity.ClusterNames)
}

// ClusterNamesMatches tells if specific cluster matches the clusterNames affinity.
func ClusterNamesMatches(cluster *clusterv1alpha1.Cluster, clusterNames []string) bool {
	if len(clusterNames) == 0 {
		return true
	}

	return slices.Contains(clusterNames, cluster.Name)
}

// ResourceMatchSelectors tells if the specific resource matches the selectors.
func ResourceMatchSelectors(resource *unstructured.Unstructured, selectors ...policyv1alpha1.ResourceSelector) bool {
	for _, rs := range selectors {
		if ResourceMatches(resource, rs) {
			return true
		}
	}
	return false
}

// ResourceMatchSelectorsPriority returns the highest priority between specific resource and the selectors.
func ResourceMatchSelectorsPriority(resource *unstructured.Unstructured, selectors ...policyv1alpha1.ResourceSelector) ImplicitPriority {
	var priority ImplicitPriority
	for _, rs := range selectors {
		if p := ResourceSelectorPriority(resource, rs); p > priority {
			priority = p
		}
	}
	return priority
}

func extractClusterFields(cluster *clusterv1alpha1.Cluster) labels.Set {
	clusterFieldsMap := make(labels.Set)

	if cluster.Spec.Provider != "" {
		clusterFieldsMap[ProviderField] = cluster.Spec.Provider
	}

	if cluster.Spec.Region != "" {
		clusterFieldsMap[RegionField] = cluster.Spec.Region
	}

	return clusterFieldsMap
}

// matchZones checks whether the zone selector matches the cluster zones.
// For unknown operators, matchZones always returns false.
// The matching rules are as follows:
// 1. When the operator is "In", any overlapping zone is enough for a match.
// 2. When the operator is "NotIn", none of the cluster zones can appear in the expression values.
// 3. When the operator is "Exists", zones mustn't be empty, otherwise it doesn't match.
// 4. When the operator is "DoesNotExist", zones must be empty, otherwise it doesn't match.
func matchZones(zoneMatchExpression *corev1.NodeSelectorRequirement, zones []string) bool {
	switch zoneMatchExpression.Operator {
	case corev1.NodeSelectorOpIn:
		if len(zones) == 0 {
			return false
		}
		for _, zone := range zones {
			if slices.Contains(zoneMatchExpression.Values, zone) {
				return true
			}
		}
		return false
	case corev1.NodeSelectorOpNotIn:
		for _, zone := range zones {
			if slices.Contains(zoneMatchExpression.Values, zone) {
				return false
			}
		}
		return true
	case corev1.NodeSelectorOpExists:
		return len(zones) > 0
	case corev1.NodeSelectorOpDoesNotExist:
		return len(zones) == 0
	default:
		klog.V(5).Infof("Unsupported %q operator for zones requirement", zoneMatchExpression.Operator)
		return false
	}
}

// ExtractUniqueNamespacedSelectors returns a new slice of ResourceSelector deduplicated by
// APIVersion, Kind and Namespace. The returned selectors only contain APIVersion, Kind and Namespace;
// other fields (e.g. Name, LabelSelector) are intentionally discarded.
func ExtractUniqueNamespacedSelectors(selectors []policyv1alpha1.ResourceSelector) []policyv1alpha1.ResourceSelector {
	var results []policyv1alpha1.ResourceSelector
	handled := make(map[string]bool)
	for _, selector := range selectors {
		key := selector.APIVersion + "|" + selector.Kind + "|" + selector.Namespace
		if handled[key] {
			continue
		}
		results = append(results, policyv1alpha1.ResourceSelector{
			APIVersion: selector.APIVersion,
			Kind:       selector.Kind,
			Namespace:  selector.Namespace,
		})
		handled[key] = true
	}
	return results
}
