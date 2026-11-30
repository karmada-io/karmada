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

package validation

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-openapi/jsonpointer"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/validate/content"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1validation "k8s.io/apimachinery/pkg/apis/meta/v1/validation"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation/field"
	"k8s.io/utils/ptr"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util"
)

// ValidatePropagationSpec validates a PropagationSpec before creation or update.
func ValidatePropagationSpec(spec policyv1alpha1.PropagationSpec, policyNamespace string) field.ErrorList {
	var allErrs field.ErrorList
	allErrs = append(allErrs, ValidatePlacement(spec.Placement, field.NewPath("spec").Child("placement"))...)
	if spec.Failover != nil && spec.Failover.Application != nil && !spec.PropagateDeps {
		allErrs = append(allErrs, field.Invalid(field.NewPath("spec").Child("propagateDeps"), spec.PropagateDeps, "application failover is set, propagateDeps must be true"))
	}
	allErrs = append(allErrs, ValidateFailover(spec.Failover, field.NewPath("spec").Child("failover"))...)
	allErrs = append(allErrs, validateResourceSelectors(spec.ResourceSelectors, policyNamespace, field.NewPath("spec").Child("resourceSelectors"))...)
	allErrs = append(allErrs, validateResourceSelectorsIfPreemptionEnabled(spec, field.NewPath("spec").Child("resourceSelectors"))...)
	allErrs = append(allErrs, validateSuspension(spec.Suspension, field.NewPath("spec").Child("suspension"))...)
	return allErrs
}

// ValidatePropagationSpecUpdate validates a PropagationSpec on update.
// Label selector errors that the old spec already had are ignored, so that a policy stored before its label
// selectors were validated can still be updated, e.g. to remove its finalizer when it is being deleted.
// Such errors are still reported once the invalid label selector is changed.
func ValidatePropagationSpecUpdate(newSpec, oldSpec policyv1alpha1.PropagationSpec, policyNamespace string) field.ErrorList {
	allErrs := ValidatePropagationSpec(newSpec, policyNamespace)
	if len(allErrs) == 0 {
		return nil
	}
	return ignorePreexistingLabelSelectorErrors(allErrs, ValidatePropagationSpec(oldSpec, policyNamespace))
}

// ignorePreexistingLabelSelectorErrors removes the label selector errors in errs that also exist in oldErrs.
func ignorePreexistingLabelSelectorErrors(errs, oldErrs field.ErrorList) field.ErrorList {
	preexisting := sets.New[string]()
	for _, err := range oldErrs {
		if isLabelSelectorError(err) {
			preexisting.Insert(err.Error())
		}
	}

	var allErrs field.ErrorList
	for _, err := range errs {
		if isLabelSelectorError(err) && preexisting.Has(err.Error()) {
			continue
		}
		allErrs = append(allErrs, err)
	}
	return allErrs
}

func isLabelSelectorError(err *field.Error) bool {
	return strings.Contains(err.Field, ".labelSelector")
}

// validateResourceSelectors validates ResourceSelectors before creation or update.
func validateResourceSelectors(selectors []policyv1alpha1.ResourceSelector, policyNamespace string, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for index, selector := range selectors {
		allErrs = append(allErrs, metav1validation.ValidateLabelSelector(selector.LabelSelector, metav1validation.LabelSelectorValidationOptions{
			AllowInvalidLabelValueInSelector: false,
		}, fldPath.Index(index).Child("labelSelector"))...)

		// A cluster-scoped policy (empty policyNamespace) has no namespace to compare against.
		if len(policyNamespace) != 0 && selector.Namespace != policyNamespace {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index).Child("namespace"), selector.Namespace, "namespace of resource selector must be the same as the namespace of the policy"))
		}
	}
	return allErrs
}

// validateResourceSelectorsIfPreemptionEnabled validates ResourceSelectors if Preemption is Always.
func validateResourceSelectorsIfPreemptionEnabled(spec policyv1alpha1.PropagationSpec, fldPath *field.Path) field.ErrorList {
	if spec.Preemption != policyv1alpha1.PreemptAlways {
		return nil
	}

	var allErrs field.ErrorList
	for index, resourceSelector := range spec.ResourceSelectors {
		if len(resourceSelector.Name) == 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index).Child("name"), resourceSelector.Name, "name cannot be empty if preemption is Always, the empty name may cause unexpected resources preemption"))
		}
	}
	return allErrs
}

// validateSuspension validates no conflicts between dispatching and dispatchingOnClusters.
func validateSuspension(suspension *policyv1alpha1.Suspension, fldPath *field.Path) field.ErrorList {
	if suspension == nil {
		return nil
	}

	if (suspension.Dispatching != nil && *suspension.Dispatching) &&
		(suspension.DispatchingOnClusters != nil && len(suspension.DispatchingOnClusters.ClusterNames) > 0) {
		return field.ErrorList{
			field.Invalid(fldPath.Child("suspension"), suspension, "suspension dispatching cannot co-exist with dispatchingOnClusters.clusterNames"),
		}
	}
	return nil
}

// ValidatePlacement validates a placement before creation or update.
func ValidatePlacement(placement policyv1alpha1.Placement, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if placement.ClusterAffinity != nil && placement.ClusterAffinities != nil {
		allErrs = append(allErrs, field.Invalid(fldPath, placement, "clusterAffinities cannot co-exist with clusterAffinity"))
	}

	// OverflowAffinities can only be used with dynamic weight or aggregated scheduling.
	allowOverflowScheduling := util.IsOverflowSchedulingAllowed(placement.ReplicaScheduling)
	for index, affinity := range placement.ClusterAffinities {
		if affinity.OverflowAffinities != nil && !allowOverflowScheduling {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("clusterAffinities").Index(index).Child("overflowAffinities"), affinity.OverflowAffinities, "overflowAffinities can only be used together with dynamic weight or aggregated scheduling"))
		}
	}

	allErrs = append(allErrs, ValidateClusterAffinity(placement.ClusterAffinity, fldPath.Child("clusterAffinity"))...)
	allErrs = append(allErrs, ValidateClusterAffinities(placement.ClusterAffinities, fldPath.Child("clusterAffinities"))...)
	allErrs = append(allErrs, ValidateSpreadConstraint(placement.SpreadConstraints, fldPath.Child("spreadConstraints"))...)
	allErrs = append(allErrs, ValidateWorkloadAffinity(placement.WorkloadAffinity, fldPath.Child("workloadAffinity"))...)
	allErrs = append(allErrs, validateClusterTolerations(placement.ClusterTolerations, fldPath.Child("clusterTolerations"))...)
	return allErrs
}

// validateClusterTolerations validates clusterTolerations in a Placement.
// The Lt and Gt operators introduced by the Kubernetes TaintTolerationComparisonOperators
// feature gate (alpha, KEP-5471) are intentionally disallowed here. Karmada applies
// tolerations to clusters rather than nodes, which represents distinct semantics.
// Until the upstream feature reaches stability and Karmada defines its own cluster-level
// SLA semantics, allowing Lt/Gt would risk compatibility issues across member clusters
// with different feature gate configurations.
func validateClusterTolerations(tolerations []corev1.Toleration, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for i, toleration := range tolerations {
		if toleration.Operator == corev1.TolerationOpLt || toleration.Operator == corev1.TolerationOpGt {
			allErrs = append(allErrs, field.NotSupported(fldPath.Index(i).Child("operator"),
				toleration.Operator,
				[]string{"", string(corev1.TolerationOpExists), string(corev1.TolerationOpEqual)}))
		}
	}
	return allErrs
}

// ValidateWorkloadAffinity validates a workloadAffinity before creation or update.
func ValidateWorkloadAffinity(workloadAffinity *policyv1alpha1.WorkloadAffinity, fldPath *field.Path) field.ErrorList {
	if workloadAffinity == nil {
		return nil
	}

	var allErrs field.ErrorList

	if workloadAffinity.Affinity != nil {
		for _, msg := range content.IsLabelKey(workloadAffinity.Affinity.GroupByLabelKey) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("affinity").Child("groupByLabelKey"), workloadAffinity.Affinity.GroupByLabelKey, msg))
		}
	}
	if workloadAffinity.AntiAffinity != nil {
		for _, msg := range content.IsLabelKey(workloadAffinity.AntiAffinity.GroupByLabelKey) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("antiAffinity").Child("groupByLabelKey"), workloadAffinity.AntiAffinity.GroupByLabelKey, msg))
		}
	}

	if workloadAffinity.Affinity != nil && workloadAffinity.AntiAffinity != nil &&
		workloadAffinity.Affinity.GroupByLabelKey == workloadAffinity.AntiAffinity.GroupByLabelKey {
		allErrs = append(allErrs, field.Invalid(fldPath, workloadAffinity,
			"affinity and antiAffinity must not use the same groupByLabelKey"))
	}
	return allErrs
}

// ValidateClusterAffinity validates a clusterAffinity before creation or update.
func ValidateClusterAffinity(affinity *policyv1alpha1.ClusterAffinity, fldPath *field.Path) field.ErrorList {
	if affinity == nil {
		return nil
	}

	var allErrs field.ErrorList
	allErrs = append(allErrs, metav1validation.ValidateLabelSelector(affinity.LabelSelector, metav1validation.LabelSelectorValidationOptions{
		AllowInvalidLabelValueInSelector: false,
	}, fldPath.Child("labelSelector"))...)
	err := ValidatePolicyFieldSelector(affinity.FieldSelector)
	if err != nil {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("fieldSelector"), affinity.FieldSelector, err.Error()))
	}
	return allErrs
}

// ValidateClusterAffinities validates clusterAffinities before creation or update.
func ValidateClusterAffinities(affinities []policyv1alpha1.ClusterAffinityTerm, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	affinityNames := make(map[string]bool)
	for index := range affinities {
		for _, err := range content.IsLabelKey(affinities[index].AffinityName) {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index), affinities[index].AffinityName, err))
		}
		if _, exist := affinityNames[affinities[index].AffinityName]; exist {
			allErrs = append(allErrs, field.Invalid(fldPath, affinities, "each affinity term in a policy must have a unique name"))
		} else {
			affinityNames[affinities[index].AffinityName] = true
		}

		allErrs = append(allErrs, ValidateClusterAffinity(&affinities[index].ClusterAffinity, fldPath.Index(index))...)
		allErrs = append(allErrs, ValidateOverflowAffinities(affinities[index], fldPath.Index(index))...)
	}
	return allErrs
}

// ValidateOverflowAffinities validates the overflowAffinities of a ClusterAffinityTerm.
// It checks:
// 1. OverflowAffinities can only be set when the inline ClusterAffinity is non-empty.
// 2. Each overflow affinity name must be a valid label key.
// 3. Overflow affinity names must be unique and must not duplicate the primary group's affinityName.
// 4. Each overflow affinity's ClusterAffinity is validated recursively.
func ValidateOverflowAffinities(affinity policyv1alpha1.ClusterAffinityTerm, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if affinity.OverflowAffinities == nil {
		return nil
	}

	// OverflowAffinities can only be set when ClusterAffinity is specified.
	if emptyClusterAffinity(affinity.ClusterAffinity) {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("overflowAffinities"), affinity.OverflowAffinities, "overflowAffinities can only be used together with the inline ClusterAffinity"))
	}

	// Validate overflow affinity names are unique.
	overflowNames := sets.New[string](affinity.AffinityName)
	for oi, oa := range affinity.OverflowAffinities {
		for _, err := range content.IsLabelKey(oa.AffinityName) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("overflowAffinities").Index(oi).Child("affinityName"), oa.AffinityName, err))
		}
		if overflowNames.Has(oa.AffinityName) {
			allErrs = append(allErrs, field.Invalid(fldPath.Child("overflowAffinities").Index(oi).Child("affinityName"), oa.AffinityName, "overflow affinity name must be unique and must not duplicate the primary group's affinityName"))
		} else {
			overflowNames.Insert(oa.AffinityName)
		}

		allErrs = append(allErrs, ValidateClusterAffinity(&affinity.OverflowAffinities[oi].ClusterAffinity, fldPath.Child("overflowAffinities").Index(oi))...)
	}

	return allErrs
}

// ValidatePolicyFieldSelector tests if the fieldSelector of propagation policy or override policy is valid.
func ValidatePolicyFieldSelector(fieldSelector *policyv1alpha1.FieldSelector) error {
	if fieldSelector == nil {
		return nil
	}

	for _, matchExpression := range fieldSelector.MatchExpressions {
		switch matchExpression.Key {
		case util.ProviderField, util.RegionField, util.ZoneField:
		default:
			return fmt.Errorf("unsupported key %q, must be provider, region, or zone", matchExpression.Key)
		}

		switch matchExpression.Operator {
		case corev1.NodeSelectorOpIn, corev1.NodeSelectorOpNotIn:
		default:
			return fmt.Errorf("unsupported operator %q, must be In or NotIn", matchExpression.Operator)
		}
	}

	return nil
}

// ValidateSpreadConstraint tests if the constraints is valid.
func ValidateSpreadConstraint(spreadConstraints []policyv1alpha1.SpreadConstraint, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	spreadByFieldsWithErrorMark := make(map[policyv1alpha1.SpreadFieldValue]*bool)
	for index, constraint := range spreadConstraints {
		// SpreadByField and SpreadByLabel should not co-exist
		if len(constraint.SpreadByField) > 0 && len(constraint.SpreadByLabel) > 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index), constraint, "spreadByLabel should not co-exist with spreadByField"))
		}

		// If MinGroups provided, it should not be lower than 0.
		if constraint.MinGroups < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index), constraint, "minGroups lower than 0 is not allowed"))
		}

		// If MaxGroups provided, it should not be lower than 0.
		if constraint.MaxGroups < 0 {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index), constraint, "maxGroups lower than 0 is not allowed"))
		}

		// If MaxGroups provided, it should greater or equal than MinGroups.
		if constraint.MaxGroups > 0 && constraint.MaxGroups < constraint.MinGroups {
			allErrs = append(allErrs, field.Invalid(fldPath.Index(index), constraint, "maxGroups lower than minGroups is not allowed"))
		}

		if len(constraint.SpreadByField) > 0 {
			marked := spreadByFieldsWithErrorMark[constraint.SpreadByField]
			if !ptr.Deref[bool](marked, true) {
				allErrs = append(allErrs, field.Invalid(fldPath, spreadConstraints, fmt.Sprintf("multiple %s spread constraints are not allowed", constraint.SpreadByField)))
				*marked = true
			}
			if marked == nil {
				spreadByFieldsWithErrorMark[constraint.SpreadByField] = new(false)
			}
		}
	}

	if len(spreadByFieldsWithErrorMark) > 0 {
		// If one of spread constraints are using 'SpreadByField', the 'SpreadByFieldCluster' must be included.
		// For example, when using 'SpreadByFieldRegion' to specify region groups, at the meantime, you must use
		// 'SpreadByFieldCluster' to specify how many clusters should be selected.
		if _, ok := spreadByFieldsWithErrorMark[policyv1alpha1.SpreadByFieldCluster]; !ok {
			allErrs = append(allErrs, field.Invalid(fldPath, spreadConstraints, "the cluster spread constraint must be enabled in one of the constraints in case of SpreadByField is enabled"))
		}
	}

	return allErrs
}

// ValidateFailover validates that the failoverBehavior is correctly defined.
func ValidateFailover(failoverBehavior *policyv1alpha1.FailoverBehavior, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if failoverBehavior == nil {
		return nil
	}

	allErrs = append(allErrs, ValidateApplicationFailover(failoverBehavior.Application, fldPath.Child("application"))...)
	allErrs = append(allErrs, validateClusterFailover(failoverBehavior.Cluster, fldPath.Child("cluster"))...)
	return allErrs
}

// ValidateApplicationFailover validates that the application failover is correctly defined.
func ValidateApplicationFailover(applicationFailoverBehavior *policyv1alpha1.ApplicationFailoverBehavior, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if applicationFailoverBehavior == nil {
		return nil
	}

	if *applicationFailoverBehavior.DecisionConditions.TolerationSeconds < 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("decisionConditions").Child("tolerationSeconds"), *applicationFailoverBehavior.DecisionConditions.TolerationSeconds, "must be greater than or equal to 0"))
	}

	if applicationFailoverBehavior.PurgeMode != policyv1alpha1.PurgeModeGracefully &&
		applicationFailoverBehavior.GracePeriodSeconds != nil {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("gracePeriodSeconds"), *applicationFailoverBehavior.GracePeriodSeconds, "only takes effect when purgeMode is gracefully"))
	}

	if applicationFailoverBehavior.PurgeMode == policyv1alpha1.PurgeModeGracefully &&
		applicationFailoverBehavior.GracePeriodSeconds == nil {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("gracePeriodSeconds"), applicationFailoverBehavior.GracePeriodSeconds, "should not be empty when purgeMode is gracefully"))
	}

	if applicationFailoverBehavior.GracePeriodSeconds != nil && *applicationFailoverBehavior.GracePeriodSeconds <= 0 {
		allErrs = append(allErrs, field.Invalid(fldPath.Child("gracePeriodSeconds"), *applicationFailoverBehavior.GracePeriodSeconds, "must be greater than 0"))
	}

	if applicationFailoverBehavior.StatePreservation != nil {
		allErrs = append(allErrs, validateStatePreservation(applicationFailoverBehavior.StatePreservation, fldPath.Child("statePreservation"))...)
	}

	return allErrs
}

func validateClusterFailover(clusterFailoverBehavior *policyv1alpha1.ClusterFailoverBehavior, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if clusterFailoverBehavior == nil {
		return nil
	}

	if clusterFailoverBehavior.StatePreservation != nil {
		allErrs = append(allErrs, validateStatePreservation(clusterFailoverBehavior.StatePreservation, fldPath.Child("statePreservation"))...)
	}

	return allErrs
}

func validateStatePreservation(statePreservation *policyv1alpha1.StatePreservation, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList

	if statePreservation == nil {
		return nil
	}

	for index, rule := range statePreservation.Rules {
		allErrs = append(allErrs, validateStatePreservationRule(rule, fldPath.Child("rules").Index(index))...)
	}

	return allErrs
}

func validateStatePreservationRule(rule policyv1alpha1.StatePreservationRule, fldPath *field.Path) field.ErrorList {
	return metav1validation.ValidateLabelName(rule.AliasLabelName, fldPath.Child("aliasLabelName"))
}

// ValidateOverrideSpec validates that the overrider specification is correctly defined.
func ValidateOverrideSpec(overrideSpec *policyv1alpha1.OverrideSpec, policyNamespace string) field.ErrorList {
	var allErrs field.ErrorList
	if overrideSpec == nil {
		return nil
	}
	specPath := field.NewPath("spec")
	//nolint:staticcheck
	// disable `deprecation` check for backward compatibility.
	if overrideSpec.TargetCluster != nil {
		allErrs = append(allErrs, ValidateClusterAffinity(overrideSpec.TargetCluster, specPath.Child("targetCluster"))...)
	}
	//nolint:staticcheck
	// disable `deprecation` check for backward compatibility.
	if overrideSpec.TargetCluster != nil && overrideSpec.OverrideRules != nil {
		allErrs = append(allErrs, field.Invalid(specPath.Child("targetCluster"), overrideSpec.TargetCluster, "overrideRules and targetCluster can't co-exist"))
	}
	//nolint:staticcheck
	// disable `deprecation` check for backward compatibility.
	if !emptyOverrides(overrideSpec.Overriders) && overrideSpec.OverrideRules != nil {
		allErrs = append(allErrs, field.Invalid(specPath.Child("overriders"), overrideSpec.Overriders, "overrideRules and overriders can't co-exist"))
	}
	allErrs = append(allErrs, ValidateOverrideRules(overrideSpec.OverrideRules, specPath)...)
	allErrs = append(allErrs, validateResourceSelectors(overrideSpec.ResourceSelectors, policyNamespace, specPath.Child("resourceSelectors"))...)
	return allErrs
}

// emptyOverrides check if the overriders of override policy is empty.
func emptyOverrides(overriders policyv1alpha1.Overriders) bool {
	if len(overriders.Plaintext) != 0 {
		return false
	}
	if len(overriders.ImageOverrider) != 0 {
		return false
	}
	if len(overriders.CommandOverrider) != 0 {
		return false
	}
	if len(overriders.ArgsOverrider) != 0 {
		return false
	}
	if len(overriders.LabelsOverrider) != 0 {
		return false
	}
	if len(overriders.AnnotationsOverrider) != 0 {
		return false
	}
	return true
}

// emptyClusterAffinity checks if the cluster affinity is empty. An empty cluster affinity means it doesn't have any selection criteria.
func emptyClusterAffinity(affinity policyv1alpha1.ClusterAffinity) bool {
	if affinity.LabelSelector != nil {
		return false
	}
	if affinity.FieldSelector != nil {
		return false
	}
	if len(affinity.ClusterNames) != 0 {
		return false
	}
	return len(affinity.ExcludeClusters) == 0
}

// ValidateOverrideRules validates the overrideRules of override policy.
func ValidateOverrideRules(overrideRules []policyv1alpha1.RuleWithCluster, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for overrideRuleIndex, rule := range overrideRules {
		rulePath := fldPath.Child("overrideRules").Index(overrideRuleIndex)

		// validates provided annotations.
		for annotationIndex, annotation := range rule.Overriders.AnnotationsOverrider {
			annotationPath := rulePath.Child("overriders").Child("annotationsOverrider").Index(annotationIndex)
			allErrs = append(allErrs, apivalidation.ValidateAnnotations(annotation.Value, annotationPath.Child("value"))...)
		}

		// validates provided labels.
		for labelIndex, label := range rule.Overriders.LabelsOverrider {
			labelPath := rulePath.Child("overriders").Child("labelsOverrider").Index(labelIndex)
			allErrs = append(allErrs, metav1validation.ValidateLabels(label.Value, labelPath.Child("value"))...)
		}

		// validates predicate path.
		for imageIndex, image := range rule.Overriders.ImageOverrider {
			imagePath := rulePath.Child("overriders").Child("imageOverrider").Index(imageIndex)
			if image.Predicate != nil {
				if _, err := jsonpointer.New(image.Predicate.Path); err != nil {
					allErrs = append(allErrs, field.Invalid(imagePath.Child("predicate").Child("path"), image.Predicate.Path, err.Error()))
				}
			}
		}

		for fieldIndex, fieldOverrider := range rule.Overriders.FieldOverrider {
			fieldPath := rulePath.Child("overriders").Child("fieldOverrider").Index(fieldIndex)
			// validates that either YAML or JSON is selected for each field overrider.
			if len(fieldOverrider.YAML) > 0 && len(fieldOverrider.JSON) > 0 {
				allErrs = append(allErrs, field.Invalid(fieldPath, fieldOverrider, "FieldOverrider has both YAML and JSON set. Only one is allowed"))
			}
			if len(fieldOverrider.YAML) == 0 && len(fieldOverrider.JSON) == 0 {
				allErrs = append(allErrs, field.Required(fieldPath, "FieldOverrider must have either JSON or YAML set"))
			}
			// validates the field path.
			if _, err := jsonpointer.New(fieldOverrider.FieldPath); err != nil {
				allErrs = append(allErrs, field.Invalid(fieldPath.Child("fieldPath"), fieldOverrider.FieldPath, err.Error()))
			}
			// validates the JSON patch operations sub path.
			allErrs = append(allErrs, validateJSONPatchSubPaths(fieldOverrider.JSON, fieldPath.Child("json"))...)
			// validates the YAML patch operations sub path.
			allErrs = append(allErrs, validateYAMLPatchSubPaths(fieldOverrider.YAML, fieldPath.Child("yaml"))...)
		}

		// validates the targetCluster.
		allErrs = append(allErrs, ValidateClusterAffinity(rule.TargetCluster, rulePath.Child("targetCluster"))...)
	}
	return allErrs
}

func validateJSONPatchSubPaths(patches []policyv1alpha1.JSONPatchOperation, fieldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for index, patch := range patches {
		patchPath := fieldPath.Index(index)
		if _, err := jsonpointer.New(patch.SubPath); err != nil {
			allErrs = append(allErrs, field.Invalid(patchPath.Child("subPath"), patch.SubPath, err.Error()))
		}
		allErrs = append(allErrs, validateOverrideOperator(patch.Operator, patch.Value, patchPath.Child("value"))...)
	}
	return allErrs
}

func validateYAMLPatchSubPaths(patches []policyv1alpha1.YAMLPatchOperation, fieldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	for index, patch := range patches {
		patchPath := fieldPath.Index(index)
		if _, err := jsonpointer.New(patch.SubPath); err != nil {
			allErrs = append(allErrs, field.Invalid(patchPath.Child("subPath"), patch.SubPath, err.Error()))
		}
		allErrs = append(allErrs, validateOverrideOperator(patch.Operator, patch.Value, patchPath.Child("value"))...)
	}
	return allErrs
}

func validateOverrideOperator(operator policyv1alpha1.OverriderOperator, value apiextensionsv1.JSON, fldPath *field.Path) field.ErrorList {
	var allErrs field.ErrorList
	switch operator {
	case policyv1alpha1.OverriderOpAdd, policyv1alpha1.OverriderOpReplace:
		if value.Size() == 0 {
			allErrs = append(allErrs, field.Invalid(fldPath, value, "value is required for add or replace operation"))
		}
	case policyv1alpha1.OverriderOpRemove:
		if value.Size() != 0 {
			allErrs = append(allErrs, field.Invalid(fldPath, value, "value is not allowed for remove operation"))
		}
	}
	return allErrs
}

// CrdsArchive defines the expected tar archive.
var CrdsArchive = []string{"crds", "crds/bases", "crds/patches"}

// ValidateTarball opens a .tar.gz file, and validates each
// entry in the tar archive using a provided validate function.
func ValidateTarball(tarball string, validate func(*tar.Header) error) error {
	r, err := os.Open(tarball)
	if err != nil {
		return err
	}
	defer r.Close()

	gr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("new reader failed. %v", err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	for {
		header, err := tr.Next()
		if err != nil {
			if err == io.EOF {
				break
			}
			return err
		}

		if err = validate(header); err != nil {
			return err
		}
	}

	return nil
}

// ValidateCrdsTarBall checks if the CRDs package complies with file specifications.
// It verifies the following:
// 1. Whether the path is clean.
// 2. Whether the file directory structure meets expectations.
func ValidateCrdsTarBall(header *tar.Header) error {
	switch header.Typeflag {
	case tar.TypeDir:
		// in Unix-like systems, directory paths in tar archives end with a slash (/) to distinguish them from file paths.
		if strings.HasSuffix(header.Name, "/") && len(header.Name) > 1 {
			if !isCleanPath(header.Name[:len(header.Name)-1]) {
				return fmt.Errorf("the given file contains unclean file dir: %s", header.Name)
			}
		} else {
			if !isCleanPath(header.Name) {
				return fmt.Errorf("the given file contains unclean file dir: %s", header.Name)
			}
		}
		if !isExpectedPath(header.Name, CrdsArchive) {
			return fmt.Errorf("the given file contains unexpected file dir: %s", header.Name)
		}
	case tar.TypeReg:
		if !isCleanPath(header.Name) {
			return fmt.Errorf("the given file contains unclean file path: %s", header.Name)
		}
		if !isExpectedPath(header.Name, CrdsArchive) {
			return fmt.Errorf("the given file contains unexpected file path: %s", header.Name)
		}
	default:
		return fmt.Errorf("unknown type: %v in %s", header.Typeflag, header.Name)
	}
	return nil
}

func isExpectedPath(path string, expectedDirs []string) bool {
	for _, dir := range expectedDirs {
		if path == dir || strings.HasPrefix(path, dir+"/") {
			return true
		}
	}
	return false
}

func isCleanPath(path string) bool {
	return path == filepath.Clean(path)
}
