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

package status

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
)

// After karmada-controller-manager restarts, the in-memory cache is empty but
// the Cluster still reports the condition written before the restart.
func TestThresholdAdjustedReadyConditionAfterControllerRestart(t *testing.T) {
	store := clusterConditionStore{
		successThreshold: 30 * time.Second,
		failureThreshold: 30 * time.Second,
	}
	cluster := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "member1"},
		Status: clusterv1alpha1.ClusterStatus{
			Conditions: []metav1.Condition{{Type: clusterv1alpha1.ClusterConditionReady, Status: metav1.ConditionTrue}},
		},
	}
	failedProbe := &metav1.Condition{Type: clusterv1alpha1.ClusterConditionReady, Status: metav1.ConditionFalse}

	got := store.thresholdAdjustedReadyCondition(cluster, failedProbe)
	if got.Status != metav1.ConditionTrue {
		t.Fatalf("first failed probe after restart set Ready=%s; want Ready=True until --cluster-failure-threshold (%s) has passed",
			got.Status, store.failureThreshold)
	}
}
