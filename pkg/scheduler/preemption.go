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

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/scheduler/core"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/util/helper"
	"github.com/karmada-io/karmada/pkg/util/names"
)

// preempt returns nil when no victims are selected so the caller can keep the original capacity error.
func (s *Scheduler) preempt(preemptor *workv1alpha2.ResourceBinding, capacityErr *framework.InsufficientCapacityError) error {
	result := core.SelectPreemptionVictims(context.TODO(), preemptor, capacityErr.CandidateClusters, s.schedulerCache)
	if result == nil {
		return nil
	}
	return s.executePreemption(preemptor, result)
}

func (s *Scheduler) executePreemption(preemptor *workv1alpha2.ResourceBinding, result *core.PreemptionResult) error {
	var errs []error
	evictionsStarted := 0
	for _, victim := range result.Victims {
		if err := s.evictPreemptionVictim(preemptor, result.Cluster, victim); err != nil {
			klog.ErrorS(err, "Failed to evict preemption victim", "victim", klog.KObj(victim), "cluster", result.Cluster)
			errs = append(errs, err)
			continue
		}
		evictionsStarted++
		s.eventRecorder.Eventf(victim, corev1.EventTypeWarning, "Preempted", "Preempted by ResourceBinding %s/%s (priority=%d) from cluster %s", preemptor.Namespace, preemptor.Name, preemptor.Spec.SchedulePriorityValue(), result.Cluster)
	}
	if evictionsStarted == 0 {
		s.schedulerCache.PreemptionClaims().ClearBinding(names.NamespacedKey(preemptor.Namespace, preemptor.Name))
		return fmt.Errorf("no preemption victims evicted from cluster %s: %w", result.Cluster, utilerrors.NewAggregate(errs))
	}
	s.schedulerCache.PreemptionClaims().Set(schedulercache.PreemptionClaim{
		BindingKey: names.NamespacedKey(preemptor.Namespace, preemptor.Name), Cluster: result.Cluster,
		Priority: preemptor.Spec.SchedulePriorityValue(), ResourceNeed: result.ResourceNeed,
	})
	s.eventRecorder.Eventf(preemptor, corev1.EventTypeNormal, "PreemptionInitiated", "Initiated preemption of %d binding(s) on cluster %s", evictionsStarted, result.Cluster)
	return &framework.PreemptingError{Cluster: result.Cluster}
}

func (s *Scheduler) evictPreemptionVictim(preemptor *workv1alpha2.ResourceBinding, cluster string, selected *workv1alpha2.ResourceBinding) error {
	bindings := s.KarmadaClient.WorkV1alpha2().ResourceBindings(selected.Namespace)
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
	_, err = bindings.Patch(context.TODO(), selected.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return err
	}
	if features.FeatureGate.Enabled(features.SchedulingOvercommitProtection) {
		s.schedulerCache.AssigningResourceBindings().ReleaseClusterAssumption(names.NamespacedKey(selected.Namespace, selected.Name), cluster)
	}
	return nil
}
