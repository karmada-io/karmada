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

package scheduler

import (
	"context"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/klog/v2"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/scheduler/core"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/util/helper"
	"github.com/karmada-io/karmada/pkg/util/names"
)

// preempt selects victims and initiates their eviction on one candidate cluster.
func (s *Scheduler) preempt(ctx context.Context, preemptor *workv1alpha2.ResourceBinding, candidateClusters []*clusterv1alpha1.Cluster) error {
	result, err := core.SelectPreemptionVictims(ctx, preemptor, candidateClusters, s.schedulerCache)
	if err != nil {
		return err
	}
	// No victims were selected, so there is nothing to evict.
	if result == nil {
		return nil
	}
	return s.executePreemption(ctx, preemptor, result)
}

func (s *Scheduler) executePreemption(ctx context.Context, preemptor *workv1alpha2.ResourceBinding, result *core.PreemptionResult) error {
	var errs []error
	evictionsStarted := 0
	for _, victim := range result.Victims {
		if err := s.evictPreemptionVictim(ctx, preemptor, result.Cluster, victim); err != nil {
			klog.ErrorS(err, "Failed to evict preemption victim", "victim", klog.KObj(victim), "cluster", result.Cluster)
			errs = append(errs, err)
			continue
		}
		evictionsStarted++
		s.recordEventForBindingAndResource(victim, corev1.EventTypeWarning, "Preempted", fmt.Sprintf("Preempted by ResourceBinding %s/%s (priority=%d) from cluster %s", preemptor.Namespace, preemptor.Name, preemptor.Spec.SchedulePriorityValue(), result.Cluster))
	}
	if evictionsStarted == 0 {
		s.schedulerCache.PreemptionClaims().ClearBinding(names.NamespacedKey(preemptor.Namespace, preemptor.Name))
		return fmt.Errorf("no preemption victims evicted from cluster %s: %w", result.Cluster, utilerrors.NewAggregate(errs))
	}
	s.schedulerCache.PreemptionClaims().Set(schedulercache.PreemptionClaim{
		BindingKey: names.NamespacedKey(preemptor.Namespace, preemptor.Name), Cluster: result.Cluster,
		Priority: preemptor.Spec.SchedulePriorityValue(), ResourceNeed: result.ResourceNeed,
	})
	s.recordEventForBindingAndResource(preemptor, corev1.EventTypeNormal, "PreemptionInitiated", fmt.Sprintf("Initiated preemption of %d binding(s) on cluster %s", evictionsStarted, result.Cluster))
	return &framework.PreemptingError{Cluster: result.Cluster}
}

func (s *Scheduler) recordEventForBindingAndResource(rb *workv1alpha2.ResourceBinding, eventType, reason, message string) {
	r := rb.Spec.Resource
	ref := &corev1.ObjectReference{
		APIVersion: r.APIVersion,
		Kind:       r.Kind, Namespace: r.Namespace,
		Name: r.Name,
		UID:  r.UID,
	}
	s.eventRecorder.Event(rb, eventType, reason, message)
	s.eventRecorder.Event(ref, eventType, reason, message)
}

func (s *Scheduler) evictPreemptionVictim(ctx context.Context, preemptor *workv1alpha2.ResourceBinding, cluster string, selected *workv1alpha2.ResourceBinding) error {
	updated := selected.DeepCopy()
	updated.Spec.GracefulEvictCluster(cluster, workv1alpha2.NewTaskOptions(
		workv1alpha2.WithPurgeMode(policyv1alpha1.PurgeModeGracefully),
		workv1alpha2.WithReason("BindingPreempted"),
		workv1alpha2.WithProducer("Scheduler"),
		workv1alpha2.WithMessage(fmt.Sprintf("Preempted by ResourceBinding %s/%s", preemptor.Namespace, preemptor.Name)),
		workv1alpha2.WithGracePeriodSeconds(new(int32(30))),
	))
	specPatch, err := helper.GenMergePatch(selected.Spec, updated.Spec)
	if err != nil {
		return err
	}
	// Carry the selected version explicitly so any change since victim selection
	// rejects the patch. Diffing unchanged metadata would omit this precondition.
	patch, err := json.Marshal(struct {
		Metadata map[string]string `json:"metadata"`
		Spec     json.RawMessage   `json:"spec"`
	}{Metadata: map[string]string{"resourceVersion": selected.ResourceVersion}, Spec: specPatch})
	if err != nil {
		return err
	}
	_, err = s.KarmadaClient.WorkV1alpha2().ResourceBindings(selected.Namespace).Patch(ctx, selected.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return err
	}
	if features.FeatureGate.Enabled(features.SchedulingOvercommitProtection) {
		s.schedulerCache.AssigningResourceBindings().ReleaseClusterAssumption(names.NamespacedKey(selected.Namespace, selected.Name), cluster)
	}
	return nil
}
