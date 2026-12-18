/*
Copyright 2022 The Karmada Authors.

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
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"

	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/util/helper"
)

func TestAggregateDeploymentStatus(t *testing.T) {
	statusMap := map[string]any{
		"replicas":            1,
		"readyReplicas":       1,
		"updatedReplicas":     1,
		"availableReplicas":   1,
		"unavailableReplicas": 0,
	}
	raw, _ := helper.BuildStatusRawExtension(statusMap)
	aggregatedStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
		{ClusterName: "member2", Status: raw, Applied: true},
	}

	oldDeploy := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Deployment",
			APIVersion: appsv1.SchemeGroupVersion.String(),
		},
	}
	newDeploy := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Deployment",
			APIVersion: appsv1.SchemeGroupVersion.String(),
		},
		Status: appsv1.DeploymentStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2, UnavailableReplicas: 0},
	}
	oldObj, _ := helper.ToUnstructured(oldDeploy)
	newObj, _ := helper.ToUnstructured(newDeploy)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update deployment status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
		{
			name:                  "ignore update deployment status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregateDeploymentStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregateServiceStatus(t *testing.T) {
	statusMapNotLB := map[string]any{}
	rawNotLB, _ := helper.BuildStatusRawExtension(statusMapNotLB)
	aggregatedStatusItemsNotLB := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: rawNotLB, Applied: true},
	}

	statusMapLB := map[string]any{
		"loadBalancer": corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{{IP: "8.8.8.8"}}},
	}
	rawLB, _ := helper.BuildStatusRawExtension(statusMapLB)
	aggregatedStatusItemsLB := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: rawLB, Applied: true},
	}

	serviceClusterIP := &corev1.Service{
		TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: corev1.SchemeGroupVersion.String()},
		Spec:     corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP},
	}
	serviceNodePort := &corev1.Service{
		TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: corev1.SchemeGroupVersion.String()},
		Spec:     corev1.ServiceSpec{Type: corev1.ServiceTypeNodePort},
	}
	serviceExternalName := &corev1.Service{
		TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: corev1.SchemeGroupVersion.String()},
		Spec:     corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName},
	}
	objServiceClusterIP, _ := helper.ToUnstructured(serviceClusterIP)
	objServiceNodePort, _ := helper.ToUnstructured(serviceNodePort)
	objServiceExternalName, _ := helper.ToUnstructured(serviceExternalName)

	oldServiceLoadBalancer := &corev1.Service{
		TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: corev1.SchemeGroupVersion.String()},
		Spec:     corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	newServiceLoadBalancer := &corev1.Service{
		TypeMeta: metav1.TypeMeta{Kind: "Service", APIVersion: corev1.SchemeGroupVersion.String()},
		Spec:     corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		Status:   corev1.ServiceStatus{LoadBalancer: corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{{IP: "8.8.8.8"}}}},
	}
	oldObjServiceLoadBalancer, _ := helper.ToUnstructured(oldServiceLoadBalancer)
	newObjServiceLoadBalancer, _ := helper.ToUnstructured(newServiceLoadBalancer)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "ignore update service status when type is ClusterIP",
			curObj:                objServiceClusterIP,
			aggregatedStatusItems: aggregatedStatusItemsNotLB,
			expectedObj:           objServiceClusterIP,
		},
		{
			name:                  "ignore update service status when type is NodePort",
			curObj:                objServiceNodePort,
			aggregatedStatusItems: aggregatedStatusItemsNotLB,
			expectedObj:           objServiceNodePort,
		},
		{
			name:                  "ignore update service status when type is ExternalName",
			curObj:                objServiceExternalName,
			aggregatedStatusItems: aggregatedStatusItemsNotLB,
			expectedObj:           objServiceExternalName,
		},
		{
			name:                  "update service status when type is LoadBalancer",
			curObj:                oldObjServiceLoadBalancer,
			aggregatedStatusItems: aggregatedStatusItemsLB,
			expectedObj:           newObjServiceLoadBalancer,
		},
		{
			name:                  "ignore update service status as up to date when type is LoadBalancer",
			curObj:                newObjServiceLoadBalancer,
			aggregatedStatusItems: aggregatedStatusItemsLB,
			expectedObj:           newObjServiceLoadBalancer,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregateServiceStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregateIngressStatus(t *testing.T) {
	statusMap := map[string]any{
		"loadBalancer": corev1.LoadBalancerStatus{Ingress: []corev1.LoadBalancerIngress{{IP: "8.8.8.8"}}},
	}
	raw, _ := helper.BuildStatusRawExtension(statusMap)
	aggregatedStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
	}

	oldIngress := &networkingv1.Ingress{
		TypeMeta: metav1.TypeMeta{Kind: "Ingress", APIVersion: networkingv1.SchemeGroupVersion.String()},
	}
	newIngress := &networkingv1.Ingress{
		TypeMeta: metav1.TypeMeta{Kind: "Ingress", APIVersion: networkingv1.SchemeGroupVersion.String()},
		Status:   networkingv1.IngressStatus{LoadBalancer: networkingv1.IngressLoadBalancerStatus{Ingress: []networkingv1.IngressLoadBalancerIngress{{IP: "8.8.8.8"}}}},
	}
	oldObj, _ := helper.ToUnstructured(oldIngress)
	newObj, _ := helper.ToUnstructured(newIngress)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update ingress status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
		{
			name:                  "ignore update ingress status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregateIngressStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregateJobStatus(t *testing.T) {
	startTime := metav1.Now()
	completionTime := startTime
	statusMap := map[string]any{
		"active":         0,
		"succeeded":      1,
		"failed":         0,
		"startTime":      startTime,
		"completionTime": completionTime,
		"conditions": []batchv1.JobCondition{
			{Type: batchv1.JobComplete, Status: corev1.ConditionTrue},
			{Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue},
		},
	}
	raw, _ := helper.BuildStatusRawExtension(statusMap)
	aggregatedStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
		{ClusterName: "member2", Status: raw, Applied: true},
	}

	statusMapWithJobfailed := map[string]any{
		"active":         0,
		"succeeded":      0,
		"failed":         1,
		"startTime":      startTime,
		"completionTime": completionTime,
		"conditions":     []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}},
	}
	rawWithJobFailed, _ := helper.BuildStatusRawExtension(statusMapWithJobfailed)
	aggregatedStatusItemsWithJobFailed := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
		{ClusterName: "member2", Status: rawWithJobFailed, Applied: true},
	}

	oldJob := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{Kind: "Job", APIVersion: batchv1.SchemeGroupVersion.String()},
	}
	newJob := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{Kind: "Job", APIVersion: batchv1.SchemeGroupVersion.String()},
		Status:   batchv1.JobStatus{Active: 0, Succeeded: 2, Failed: 0, StartTime: &startTime, CompletionTime: &completionTime, Conditions: []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue, Reason: "Completed", Message: "Job completed"}, {Type: batchv1.JobSuccessCriteriaMet, Status: corev1.ConditionTrue, Reason: "CompletionsReached", Message: "All member clusters have met success criteria"}}},
	}
	oldObj, _ := helper.ToUnstructured(oldJob)
	newObj, _ := helper.ToUnstructured(newJob)

	newJobWithJobFailed := &batchv1.Job{
		TypeMeta: metav1.TypeMeta{Kind: "Job", APIVersion: batchv1.SchemeGroupVersion.String()},
		Status:   batchv1.JobStatus{Active: 0, Succeeded: 1, Failed: 1, StartTime: &startTime, CompletionTime: &completionTime, Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue, Reason: "JobFailed", Message: "Job executed failed in member clusters member2"}}},
	}
	newObjWithJobFailed, _ := helper.ToUnstructured(newJobWithJobFailed)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update job status without job failed",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
		{
			name:                  "update job status with job failed",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItemsWithJobFailed,
			expectedObj:           newObjWithJobFailed,
		},
		{
			name:                  "ignore update job status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actualObj, _ := aggregateJobStatus(tt.curObj, tt.aggregatedStatusItems)
			// Clean condition time before compare, due to issue: https://github.com/karmada-io/karmada/issues/1767
			actualObj = cleanUnstructuredJobConditionTime(actualObj)
			assert.Equal(t, tt.expectedObj, actualObj)
		})
	}
}

func TestAggregateDaemonSetStatus(t *testing.T) {
	statusMap := map[string]any{
		"currentNumberScheduled": 1,
		"numberMisscheduled":     0,
		"desiredNumberScheduled": 1,
		"numberReady":            1,
		"updatedNumberScheduled": 1,
		"numberAvailable":        1,
		"numberUnavailable":      0,
	}
	raw, _ := helper.BuildStatusRawExtension(statusMap)
	aggregatedStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
		{ClusterName: "member2", Status: raw, Applied: true},
	}

	oldDaemonSet := &appsv1.DaemonSet{
		TypeMeta: metav1.TypeMeta{Kind: "DaemonSet", APIVersion: appsv1.SchemeGroupVersion.String()},
	}
	newDaemonSet := &appsv1.DaemonSet{
		TypeMeta: metav1.TypeMeta{Kind: "DaemonSet", APIVersion: appsv1.SchemeGroupVersion.String()},
		Status:   appsv1.DaemonSetStatus{CurrentNumberScheduled: 2, NumberMisscheduled: 0, DesiredNumberScheduled: 2, NumberReady: 2, UpdatedNumberScheduled: 2, NumberAvailable: 2, NumberUnavailable: 0},
	}
	oldObj, _ := helper.ToUnstructured(oldDaemonSet)
	newObj, _ := helper.ToUnstructured(newDaemonSet)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update daemonSet status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
		{
			name:                  "ignore update daemonSet status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregateDaemonSetStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregateStatefulSetStatus(t *testing.T) {
	statusMap := map[string]any{
		"replicas":          1,
		"readyReplicas":     1,
		"currentReplicas":   1,
		"updatedReplicas":   1,
		"availableReplicas": 1,
	}
	raw, _ := helper.BuildStatusRawExtension(statusMap)
	aggregatedStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw, Applied: true},
		{ClusterName: "member2", Status: raw, Applied: true},
	}

	oldStatefulSet := &appsv1.StatefulSet{
		TypeMeta: metav1.TypeMeta{Kind: "StatefulSet", APIVersion: appsv1.SchemeGroupVersion.String()},
	}
	newStatefulSet := &appsv1.StatefulSet{
		TypeMeta: metav1.TypeMeta{Kind: "StatefulSet", APIVersion: appsv1.SchemeGroupVersion.String()},
		Status:   appsv1.StatefulSetStatus{Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2, AvailableReplicas: 2, CurrentReplicas: 2},
	}
	oldObj, _ := helper.ToUnstructured(oldStatefulSet)
	newObj, _ := helper.ToUnstructured(newStatefulSet)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update statefulSet status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
		{
			name:                  "ignore update statefulSet status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems,
			expectedObj:           newObj,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregateStatefulSetStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func cleanUnstructuredJobConditionTime(object *unstructured.Unstructured) *unstructured.Unstructured {
	job := &batchv1.Job{}
	_ = helper.ConvertToTypedObject(object, job)
	for i := range job.Status.Conditions {
		cond := &job.Status.Conditions[i]
		cond.LastProbeTime = metav1.Time{}
		cond.LastTransitionTime = metav1.Time{}
	}
	ret, _ := helper.ToUnstructured(job)
	return ret
}

func TestAggregatePodStatus(t *testing.T) {
	startedTrue := true
	timeNow := time.Now()

	containerStatuses1 := []corev1.ContainerStatus{
		{
			ContainerID:  "containerd://6cee0afa333472f672341352e0d",
			Image:        "nginx:latest",
			ImageID:      "docker.io/library/import-2022-06-05@sha256:dfb593",
			Name:         "busybox-2",
			Ready:        true,
			RestartCount: 0,
			Started:      &startedTrue,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
		{
			ContainerID:  "containerd://b373fb05ebf57020573cdf4a4518a3b2a8",
			Image:        "nginx:latest",
			ImageID:      "docker.io/library/import-2022-06-05@sha256:a29d07a75",
			Name:         "busybox-2",
			Ready:        true,
			RestartCount: 0,
			Started:      &startedTrue,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
	}

	newContainerStatuses1 := []corev1.ContainerStatus{
		{
			Ready: true,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
		{
			Ready: true,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
	}
	newInitContainerStatuses1 := []corev1.ContainerStatus{
		{
			Ready: false,
			State: corev1.ContainerState{
				Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"},
			},
		},
		{
			Ready: false,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
	}
	newInitContainerObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			InitContainerStatuses: newInitContainerStatuses1,
			Phase:                 corev1.PodPending,
		}})
	initContainerStatusMap1 := map[string]any{
		"initContainerStatuses": []corev1.ContainerStatus{newInitContainerStatuses1[0], newInitContainerStatuses1[1]},
		"phase":                 corev1.PodPending,
	}
	initContainerRaw1, _ := helper.BuildStatusRawExtension(initContainerStatusMap1)
	aggregatedInitContainerStatusItems1 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: initContainerRaw1, Applied: true},
	}

	curObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
	})
	newObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			ContainerStatuses: newContainerStatuses1,
			Phase:             corev1.PodRunning,
		}})

	statusMap1 := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{containerStatuses1[0]},
		"phase":             corev1.PodRunning,
	}
	raw1, _ := helper.BuildStatusRawExtension(statusMap1)
	statusMap2 := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{containerStatuses1[1]},
		"phase":             corev1.PodRunning,
	}
	raw2, _ := helper.BuildStatusRawExtension(statusMap2)
	aggregatedStatusItems1 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw1, Applied: true},
		{ClusterName: "member2", Status: raw2, Applied: true},
	}

	containerStatuses2 := []corev1.ContainerStatus{
		{
			ContainerID:  "containerd://6cee0afa333472f672341352e0d",
			Image:        "nginx:latest",
			ImageID:      "docker.io/library/import-2022-06-05@sha256:dfb593",
			Name:         "busybox-2",
			Ready:        true,
			RestartCount: 0,
			Started:      &startedTrue,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
		{
			ContainerID:  "containerd://b373fb05ebf57020573cdf4a4518a3b2a8",
			Image:        "nginx:latest",
			ImageID:      "docker.io/library/import-2022-06-05@sha256:a29d07a75",
			Name:         "busybox-2",
			Ready:        false,
			RestartCount: 0,
			Started:      &startedTrue,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
	}

	statusMap3 := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{containerStatuses2[0]},
		"phase":             corev1.PodRunning,
	}
	raw3, _ := helper.BuildStatusRawExtension(statusMap3)
	statusMap4 := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{containerStatuses2[1]},
		"phase":             corev1.PodPending,
	}
	raw4, _ := helper.BuildStatusRawExtension(statusMap4)
	aggregatedStatusItems2 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: raw3, Applied: true},
		{ClusterName: "member2", Status: raw4, Applied: true},
	}

	newContainerStatuses2 := []corev1.ContainerStatus{
		{
			Ready: true,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
		{
			Ready: false,
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{
					StartedAt: metav1.Time{
						Time: timeNow,
					},
				},
			},
		},
	}

	newPodFailed := &corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			ContainerStatuses: newContainerStatuses2,
			Phase:             corev1.PodPending,
		}}
	newObjFailed, _ := helper.ToUnstructured(newPodFailed)

	containerStatusesRunning := []corev1.ContainerStatus{
		{
			Ready: true,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.Time{Time: time.Now()}}},
		},
	}
	newContainerStatusesFail := []corev1.ContainerStatus{
		{
			Ready: false,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 125}},
		},
	}
	newContainerStatusesSucceeded := []corev1.ContainerStatus{
		{
			Ready: false,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}},
		},
	}
	statusMapRunning := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{containerStatusesRunning[0]},
		"phase":             corev1.PodRunning,
	}
	statusMapFailed := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{newContainerStatusesFail[0]},
		"phase":             corev1.PodFailed,
	}
	statusMapSucceeded := map[string]any{
		"containerStatuses": []corev1.ContainerStatus{newContainerStatusesSucceeded[0]},
		"phase":             corev1.PodSucceeded,
	}

	rawRunning, _ := helper.BuildStatusRawExtension(statusMapRunning)

	// test failed
	rawFail, _ := helper.BuildStatusRawExtension(statusMapFailed)
	aggregatedStatusItemsFail := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: rawRunning, Applied: true},
		{ClusterName: "member2", Status: rawFail, Applied: true},
	}
	aggregatedStatusItemsPending := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: rawRunning, Applied: true},
		{ClusterName: "member2", Status: nil, Applied: true},
	}

	failObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{containerStatusesRunning[0], newContainerStatusesFail[0]},
			Phase:             corev1.PodFailed,
		}})

	// test succeeded
	rawSucceeded, _ := helper.BuildStatusRawExtension(statusMapSucceeded)
	aggregatedStatusItemsSucceeded := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: rawRunning, Applied: true},
		{ClusterName: "member2", Status: rawSucceeded, Applied: true},
	}

	succeededObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{containerStatusesRunning[0], newContainerStatusesSucceeded[0]},
			Phase:             corev1.PodRunning,
		}})

	pendingObj, _ := helper.ToUnstructured(&corev1.Pod{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Pod",
			APIVersion: corev1.SchemeGroupVersion.String(),
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{containerStatusesRunning[0]},
			Phase:             corev1.PodPending,
		}})

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update initContainer status",
			curObj:                curObj,
			aggregatedStatusItems: aggregatedInitContainerStatusItems1,
			expectedObj:           newInitContainerObj,
		},
		{
			name:                  "update pod status",
			curObj:                curObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newObj,
		},
		{
			name:                  "ignore update pod status as up to date",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newObj,
		},
		{
			name:                  "update pod status as one Pod failed",
			curObj:                newObj,
			aggregatedStatusItems: aggregatedStatusItems2,
			expectedObj:           newObjFailed,
		},
		// More details please refer to: https://github.com/karmada-io/karmada/issues/2137
		{
			name:                  "failed pod status",
			curObj:                curObj,
			aggregatedStatusItems: aggregatedStatusItemsFail, //  Running + Failed => Failed
			expectedObj:           failObj,
		},
		{
			name:                  "succeeded pod status",
			curObj:                curObj,
			aggregatedStatusItems: aggregatedStatusItemsSucceeded, //  Running + Succeeded => Running
			expectedObj:           succeededObj,
		},
		{
			name:                  "pending pod status",
			curObj:                curObj,
			aggregatedStatusItems: aggregatedStatusItemsPending, //  Running + nil => Pending
			expectedObj:           pendingObj,
		},
	}

	for _, tt := range tests {
		actualObj, _ := aggregatePodStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregatePVCStatus(t *testing.T) {
	statusBoundMap := map[string]any{
		"phase": corev1.ClaimBound,
	}
	// Bound status
	boundRaw1, _ := helper.BuildStatusRawExtension(statusBoundMap)
	boundRaw2, _ := helper.BuildStatusRawExtension(statusBoundMap)

	aggregatedStatusItems1 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: boundRaw1, Applied: true},
		{ClusterName: "member2", Status: boundRaw2, Applied: true},
	}

	// Lost status
	statusLostMap := map[string]any{
		"phase": corev1.ClaimLost,
	}
	lostRaw1, _ := helper.BuildStatusRawExtension(statusBoundMap)
	lostRaw2, _ := helper.BuildStatusRawExtension(statusLostMap)

	aggregatedStatusItems2 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: lostRaw1, Applied: true},
		{ClusterName: "member2", Status: lostRaw2, Applied: true},
	}

	// Pending status
	statusPendingMap := map[string]any{
		"phase": corev1.ClaimPending,
	}
	pendingRaw1, _ := helper.BuildStatusRawExtension(statusBoundMap)
	pendingRaw2, _ := helper.BuildStatusRawExtension(statusPendingMap)

	aggregatedStatusItems3 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: pendingRaw1, Applied: true},
		{ClusterName: "member2", Status: pendingRaw2, Applied: true},
	}

	// test aggregatePersistentVolumeClaimStatus function
	oldPVC := &corev1.PersistentVolumeClaim{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolumeClaim", APIVersion: corev1.SchemeGroupVersion.String()},
	}
	oldObj, _ := helper.ToUnstructured(oldPVC)

	boundNewPVC := &corev1.PersistentVolumeClaim{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolumeClaim", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	newBoundPVCObj, _ := helper.ToUnstructured(boundNewPVC)

	lostNewPVC := &corev1.PersistentVolumeClaim{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolumeClaim", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimLost},
	}
	newLostPVCObj, _ := helper.ToUnstructured(lostNewPVC)

	pendingNewPVC := &corev1.PersistentVolumeClaim{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolumeClaim", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimPending},
	}
	newPendingPVCObj, _ := helper.ToUnstructured(pendingNewPVC)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update pvc status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newBoundPVCObj,
		},
		{
			name:                  "update pvc status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems2,
			expectedObj:           newLostPVCObj,
		},
		{
			name:                  "update pvc status",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems3,
			expectedObj:           newPendingPVCObj,
		},
		{
			name:                  "ignore update pvc status as up to date",
			curObj:                newBoundPVCObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newBoundPVCObj,
		},
	}
	for _, tt := range tests {
		actualObj, _ := aggregatePersistentVolumeClaimStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj)
	}
}

func TestAggregatePVStatus(t *testing.T) {
	statusAvailableMap := map[string]any{
		"phase": corev1.VolumeAvailable,
	}
	// Available status
	availableRaw1, _ := helper.BuildStatusRawExtension(statusAvailableMap)
	availableRaw2, _ := helper.BuildStatusRawExtension(statusAvailableMap)

	aggregatedStatusItems1 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: availableRaw1, Applied: true},
		{ClusterName: "member2", Status: availableRaw2, Applied: true},
	}

	statusReleasedMap := map[string]any{
		"phase": corev1.VolumeReleased,
	}
	// Release status
	releasedRaw1, _ := helper.BuildStatusRawExtension(statusReleasedMap)
	releasedRaw2, _ := helper.BuildStatusRawExtension(statusReleasedMap)

	aggregatedStatusItems2 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: releasedRaw1, Applied: true},
		{ClusterName: "member2", Status: releasedRaw2, Applied: true},
	}

	statusBoundMap := map[string]any{
		"phase": corev1.VolumeBound,
	}
	// Bound status
	boundRaw1, _ := helper.BuildStatusRawExtension(statusBoundMap)
	boundRaw2, _ := helper.BuildStatusRawExtension(statusReleasedMap)

	aggregatedStatusItems3 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: boundRaw1, Applied: true},
		{ClusterName: "member2", Status: boundRaw2, Applied: true},
	}

	// Failed status
	statusFailedMap := map[string]any{
		"phase": corev1.VolumeFailed,
	}
	failedRaw1, _ := helper.BuildStatusRawExtension(releasedRaw1)
	failedRaw2, _ := helper.BuildStatusRawExtension(statusFailedMap)

	aggregatedStatusItems4 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: failedRaw1, Applied: true},
		{ClusterName: "member2", Status: failedRaw2, Applied: true},
	}

	// Pending status
	statusPendingMap := map[string]any{
		"phase": corev1.VolumePending,
	}
	pendingRaw1, _ := helper.BuildStatusRawExtension(statusAvailableMap)
	pendingRaw2, _ := helper.BuildStatusRawExtension(statusPendingMap)

	aggregatedStatusItems5 := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: pendingRaw1, Applied: true},
		{ClusterName: "member2", Status: pendingRaw2, Applied: true},
	}

	// test aggregatePersistentVolumeStatus function
	oldPVC := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
	}
	oldObj, _ := helper.ToUnstructured(oldPVC)

	availableNewPv := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeStatus{Phase: corev1.VolumeAvailable},
	}
	newAvailablePvObj, _ := helper.ToUnstructured(availableNewPv)

	boundNewPV := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeStatus{Phase: corev1.VolumeBound},
	}
	newBoundPVObj, _ := helper.ToUnstructured(boundNewPV)

	releaseNewPV := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeStatus{Phase: corev1.VolumeReleased},
	}
	newReleasePVObj, _ := helper.ToUnstructured(releaseNewPV)

	failedNewPV := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeStatus{Phase: corev1.VolumeFailed},
	}
	newFailedPVObj, _ := helper.ToUnstructured(failedNewPV)

	pendingNewPV := &corev1.PersistentVolume{
		TypeMeta: metav1.TypeMeta{Kind: "PersistentVolume", APIVersion: corev1.SchemeGroupVersion.String()},
		Status:   corev1.PersistentVolumeStatus{Phase: corev1.VolumePending},
	}
	newPendingPVObj, _ := helper.ToUnstructured(pendingNewPV)

	tests := []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update pvc status1",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newAvailablePvObj,
		},
		{
			name:                  "update pvc status2",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems2,
			expectedObj:           newReleasePVObj,
		},
		{
			name:                  "update pvc status3",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems3,
			expectedObj:           newBoundPVObj,
		},
		{
			name:                  "update pvc status4",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems4,
			expectedObj:           newFailedPVObj,
		},
		{
			name:                  "update pvc status5",
			curObj:                oldObj,
			aggregatedStatusItems: aggregatedStatusItems5,
			expectedObj:           newPendingPVObj,
		},
		{
			name:                  "ignore update pvc status as up to date",
			curObj:                newAvailablePvObj,
			aggregatedStatusItems: aggregatedStatusItems1,
			expectedObj:           newAvailablePvObj,
		},
	}
	for _, tt := range tests {
		actualObj, _ := aggregatePersistentVolumeStatus(tt.curObj, tt.aggregatedStatusItems)
		assert.Equal(t, tt.expectedObj, actualObj, tt.name)
	}
}

func TestAggregatedPodDisruptionBudgetStatus(t *testing.T) {
	currPdbObj, _ := helper.ToUnstructured(&policyv1.PodDisruptionBudget{
		TypeMeta: metav1.TypeMeta{
			Kind:       "PodDisruptionBudget",
			APIVersion: policyv1.SchemeGroupVersion.String(),
		},
		Status: policyv1.PodDisruptionBudgetStatus{
			CurrentHealthy:     1,
			DesiredHealthy:     1,
			DisruptionsAllowed: 1,
			ExpectedPods:       1,
		},
	})

	expectedPdbObj, _ := helper.ToUnstructured(&policyv1.PodDisruptionBudget{
		TypeMeta: metav1.TypeMeta{
			Kind:       "PodDisruptionBudget",
			APIVersion: policyv1.SchemeGroupVersion.String(),
		},
		Status: policyv1.PodDisruptionBudgetStatus{
			CurrentHealthy:     2,
			DesiredHealthy:     2,
			DisruptionsAllowed: 2,
			ExpectedPods:       2,
		},
	})

	healthyStatusRaw, _ := helper.BuildStatusRawExtension(map[string]any{
		"currentHealthy":     1,
		"desiredHealthy":     1,
		"disruptionsAllowed": 1,
		"expectedPods":       1,
	})

	evictionTime := metav1.Now()

	unHealthyStatusRaw, _ := helper.BuildStatusRawExtension(map[string]any{
		"currentHealthy":     0,
		"desiredHealthy":     1,
		"disruptionsAllowed": 0,
		"expectedPods":       1,
		"disruptedPods": map[string]metav1.Time{
			"pod-1234": evictionTime,
		},
	})

	expectedUnhealthyPdbObj, _ := helper.ToUnstructured(&policyv1.PodDisruptionBudget{
		TypeMeta: metav1.TypeMeta{
			Kind:       "PodDisruptionBudget",
			APIVersion: policyv1.SchemeGroupVersion.String(),
		},
		Status: policyv1.PodDisruptionBudgetStatus{
			CurrentHealthy:     0,
			DesiredHealthy:     2,
			DisruptionsAllowed: 0,
			ExpectedPods:       2,
			DisruptedPods: map[string]metav1.Time{
				"member1/pod-1234": evictionTime,
				"member2/pod-1234": evictionTime,
			},
		},
	})

	aggregateStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: healthyStatusRaw, Applied: true},
		{ClusterName: "member2", Status: healthyStatusRaw, Applied: true},
	}

	unhealthyAggregateStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: unHealthyStatusRaw, Applied: true},
		{ClusterName: "member2", Status: unHealthyStatusRaw, Applied: true},
	}

	for _, tt := range []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update pdb status",
			curObj:                currPdbObj,
			aggregatedStatusItems: aggregateStatusItems,
			expectedObj:           expectedPdbObj,
		},
		{
			name:                  "update pdb status with disrupted pods",
			curObj:                currPdbObj,
			aggregatedStatusItems: unhealthyAggregateStatusItems,
			expectedObj:           expectedUnhealthyPdbObj,
		},
		{
			name:                  "ignore update pdb status as up to date",
			curObj:                expectedPdbObj,
			aggregatedStatusItems: aggregateStatusItems,
			expectedObj:           expectedPdbObj,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			actualObj, err := aggregatePodDisruptionBudgetStatus(tt.curObj, tt.aggregatedStatusItems)
			require.NoError(t, err)
			assert.Equal(t, tt.expectedObj, actualObj)
		})
	}

	testPDBConditionSingleRoundCases(t)
	testPDBConditionExplicitCases(t)
	testPDBRawUnstructuredStatusShape(t)
}

func makePDBObj(t *testing.T, status policyv1.PodDisruptionBudgetStatus) *unstructured.Unstructured {
	t.Helper()
	obj, err := helper.ToUnstructured(&policyv1.PodDisruptionBudget{
		TypeMeta: metav1.TypeMeta{
			Kind:       "PodDisruptionBudget",
			APIVersion: policyv1.SchemeGroupVersion.String(),
		},
		Status: status,
	})
	require.NoError(t, err)
	return obj
}

func makePDBStatusItem(t *testing.T, cluster string, status policyv1.PodDisruptionBudgetStatus) workv1alpha2.AggregatedStatusItem {
	t.Helper()
	raw, err := helper.BuildStatusRawExtension(status)
	require.NoError(t, err)
	return workv1alpha2.AggregatedStatusItem{
		ClusterName: cluster,
		Status:      raw,
		Applied:     true,
	}
}

func makePDBDisruptionCond(status metav1.ConditionStatus, reason, msg string, obsGen int64, transitionTime metav1.Time) metav1.Condition {
	return metav1.Condition{
		Type:               policyv1.DisruptionAllowedCondition,
		Status:             status,
		ObservedGeneration: obsGen,
		LastTransitionTime: transitionTime,
		Reason:             reason,
		Message:            msg,
	}
}

func testPDBConditionSingleRoundCases(t *testing.T) {
	fixedEvictionTime := metav1.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	memberCondTime := metav1.Date(1999, 12, 31, 23, 0, 0, 0, time.UTC)

	case9Items := func(t *testing.T) []workv1alpha2.AggregatedStatusItem {
		return []workv1alpha2.AggregatedStatusItem{
			makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     0,
				DesiredHealthy:     1,
				DisruptionsAllowed: 0,
				ExpectedPods:       1,
				Conditions: []metav1.Condition{
					makePDBDisruptionCond(metav1.ConditionFalse, "ReasonAlpha", "alpha failure", 2, memberCondTime),
				},
			}),
			makePDBStatusItem(t, "member-b", policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     0,
				DesiredHealthy:     1,
				DisruptionsAllowed: 0,
				ExpectedPods:       1,
				Conditions: []metav1.Condition{
					makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "sync error", 3, memberCondTime),
				},
			}),
		}
	}

	tests := []struct {
		name                string
		sleep               time.Duration
		cur                 func(t *testing.T, start metav1.Time) *unstructured.Unstructured
		items               func(t *testing.T, start metav1.Time) []workv1alpha2.AggregatedStatusItem
		expected            func(t *testing.T, start, now metav1.Time) *unstructured.Unstructured
		checkItemsUnchanged bool
	}{
		{
			name: "case 1: all members True",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						DisruptedPods:      map[string]metav1.Time{"pod-a": fixedEvictionTime},
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 3, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     3,
						DesiredHealthy:     2,
						DisruptionsAllowed: 1,
						ExpectedPods:       3,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 4, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     5,
					DesiredHealthy:     3,
					DisruptionsAllowed: 2,
					ExpectedPods:       5,
					DisruptedPods:      map[string]metav1.Time{"member1/pod-a": fixedEvictionTime},
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             policyv1.SufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name: "case 2: one InsufficientPods, others True",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						DisruptedPods:      map[string]metav1.Time{"pod-b": fixedEvictionTime},
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 5, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     3,
					DesiredHealthy:     3,
					DisruptionsAllowed: 1,
					ExpectedPods:       4,
					DisruptedPods:      map[string]metav1.Time{"member2/pod-b": fixedEvictionTime},
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             policyv1.SufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name: "case 3: one InsufficientPods, one SyncFailed",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "sync error", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     3,
					DisruptionsAllowed: 0,
					ExpectedPods:       3,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member2): sync error",
						},
					},
				})
			},
		},
		{
			name: "case 4: one item with no status",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					{ClusterName: "member2", Status: nil, Applied: false},
				}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
				})
			},
		},
		{
			name: "case 5: one InsufficientPods, one Unknown",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionUnknown, "UnknownState", "unknown", 2, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     3,
					DisruptionsAllowed: 0,
					ExpectedPods:       3,
				})
			},
		},
		{
			name: "case 6: one SyncFailed, one item with no status",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "sync error", 4, memberCondTime),
						},
					}),
					{ClusterName: "member2", Status: nil, Applied: false},
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     0,
					DesiredHealthy:     1,
					DisruptionsAllowed: 0,
					ExpectedPods:       1,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member1): sync error",
						},
					},
				})
			},
		},
		{
			name: "case 7: no items removes previous True condition",
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: start,
							Reason:             policyv1.SufficientPodsReason,
						},
					},
				})
			},
			items: func(*testing.T, metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{})
			},
		},
		{
			name: "case 8: every member InsufficientPods",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						DisruptedPods:      map[string]metav1.Time{"pod-a": fixedEvictionTime},
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     3,
					DisruptionsAllowed: 0,
					ExpectedPods:       3,
					DisruptedPods:      map[string]metav1.Time{"member1/pod-a": fixedEvictionTime},
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             policyv1.InsufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name: "case 9: two members with different non-InsufficientPods reasons",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return case9Items(t)
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     0,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             "ReasonAlpha",
							Message:            "2 clusters failed, only the first one is shown: cluster(member-a): alpha failure",
						},
					},
				})
			},
		},
		{
			name: "case 10: status with only a condition of another type",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							{
								Type:               "OtherCondition",
								Status:             metav1.ConditionTrue,
								ObservedGeneration: 2,
								LastTransitionTime: memberCondTime,
								Reason:             "OtherReason",
								Message:            "other message",
							},
						},
					}),
				}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     4,
					DesiredHealthy:     2,
					DisruptionsAllowed: 2,
					ExpectedPods:       4,
				})
			},
		},
		{
			name: "case 11: one bad member behind healthy sums",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member-b", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     3,
						DesiredHealthy:     1,
						DisruptionsAllowed: 2,
						ExpectedPods:       3,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     3,
					DesiredHealthy:     2,
					DisruptionsAllowed: 2,
					ExpectedPods:       4,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             policyv1.SufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name:  "case 12: new member reports InsufficientPods while status stays False keeps transition time",
			sleep: time.Hour,
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: start,
							Reason:             policyv1.InsufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member-b", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, start, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     4,
					DisruptionsAllowed: 0,
					ExpectedPods:       4,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: start,
							Reason:             policyv1.InsufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name:  "case 14: SyncFailed member leaves uses observed time not remaining member time",
			sleep: 11 * time.Hour,
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				t10 := metav1.NewTime(start.Add(10 * time.Hour))
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     2,
					DisruptionsAllowed: 1,
					ExpectedPods:       3,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: t10,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member-b): sync error",
						},
					},
				})
			},
			items: func(t *testing.T, start metav1.Time) []workv1alpha2.AggregatedStatusItem {
				t08 := metav1.NewTime(start.Add(8 * time.Hour))
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, t08),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             policyv1.SufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name:  "case 15: previous True then member loses condition removes previous condition",
			sleep: time.Hour,
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     4,
					DesiredHealthy:     2,
					DisruptionsAllowed: 2,
					ExpectedPods:       4,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: start,
							Reason:             policyv1.SufficientPodsReason,
						},
					},
				})
			},
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
					}),
				}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     4,
					DesiredHealthy:     2,
					DisruptionsAllowed: 2,
					ExpectedPods:       4,
				})
			},
		},
		{
			name:  "case 18: reason changes while status stays False keeps transition time",
			sleep: time.Hour,
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: start,
							Reason:             policyv1.InsufficientPodsReason,
						},
					},
				})
			},
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "sync error", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, start, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     0,
					DesiredHealthy:     1,
					DisruptionsAllowed: 0,
					ExpectedPods:       1,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: start,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member1): sync error",
						},
					},
				})
			},
		},
		{
			name:                "case 19: case 9 items in reverse order gives identical result without mutating caller slice",
			checkItemsUnchanged: true,
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				base := case9Items(t)
				slices.Reverse(base)
				return base
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     0,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             "ReasonAlpha",
							Message:            "2 clusters failed, only the first one is shown: cluster(member-a): alpha failure",
						},
					},
				})
			},
		},
		{
			name:  "case 20: previous False with InsufficientPods then one member turns True updates transition time",
			sleep: time.Hour,
			cur: func(t *testing.T, start metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     4,
					DisruptionsAllowed: 0,
					ExpectedPods:       4,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: start,
							Reason:             policyv1.InsufficientPodsReason,
						},
					},
				})
			},
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     2,
						DisruptionsAllowed: 0,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     3,
					DesiredHealthy:     3,
					DisruptionsAllowed: 1,
					ExpectedPods:       4,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             policyv1.SufficientPodsReason,
							Message:            "",
						},
					},
				})
			},
		},
		{
			name: "case 21: two True reasons in reverse cluster-name order picks first by cluster name",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member-b", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     3,
						DesiredHealthy:     2,
						DisruptionsAllowed: 1,
						ExpectedPods:       3,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, "OtherReason", "other true message", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     5,
					DesiredHealthy:     3,
					DisruptionsAllowed: 2,
					ExpectedPods:       5,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionTrue,
							LastTransitionTime: now,
							Reason:             "OtherReason",
							Message:            "",
						},
					},
				})
			},
		},
		{
			name: "case 22: unrecognized status Maybe with SyncFailed counts as real failure",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionStatus("Maybe"), policyv1.SyncFailedReason, "maybe failure", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     2,
					DisruptionsAllowed: 1,
					ExpectedPods:       3,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member1): maybe failure",
						},
					},
				})
			},
		},
		{
			name: "case 23: SyncFailed with empty message preserves trailing space",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     0,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "", 2, memberCondTime),
						},
					}),
					makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     2,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       2,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 3, memberCondTime),
						},
					}),
				}
			},
			expected: func(t *testing.T, _, now metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     2,
					DisruptionsAllowed: 1,
					ExpectedPods:       3,
					Conditions: []metav1.Condition{
						{
							Type:               policyv1.DisruptionAllowedCondition,
							Status:             metav1.ConditionFalse,
							LastTransitionTime: now,
							Reason:             policyv1.SyncFailedReason,
							Message:            "cluster(member1): ",
						},
					},
				})
			},
		},
		{
			name: "case 24: repeated cluster name uses later item for condition and sums counters",
			items: func(t *testing.T, _ metav1.Time) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member-a", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     1,
						DisruptionsAllowed: 0,
						ExpectedPods:       1,
						Conditions: []metav1.Condition{
							makePDBDisruptionCond(metav1.ConditionFalse, policyv1.SyncFailedReason, "sync error", 2, memberCondTime),
						},
					}),
					{ClusterName: "member-a", Status: nil, Applied: false},
				}
			},
			expected: func(t *testing.T, _, _ metav1.Time) *unstructured.Unstructured {
				return makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     1,
					DisruptionsAllowed: 0,
					ExpectedPods:       1,
				})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := metav1.Now()
				cur := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{})
				if tt.cur != nil {
					cur = tt.cur(t, start)
				}
				if tt.sleep > 0 {
					time.Sleep(tt.sleep)
				}
				now := metav1.Now()
				items := tt.items(t, start)
				var itemsBefore []workv1alpha2.AggregatedStatusItem
				if tt.checkItemsUnchanged {
					itemsBefore = slices.Clone(items)
				}

				got, err := aggregatePodDisruptionBudgetStatus(cur, items)
				require.NoError(t, err)
				assert.Equal(t, tt.expected(t, start, now), got)
				if tt.checkItemsUnchanged {
					assert.Equal(t, itemsBefore, items)
				}
			})
		})
	}
}

func testPDBConditionExplicitCases(t *testing.T) {
	fixedEvictionTime := metav1.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	memberCondTime := metav1.Date(1999, 12, 31, 23, 0, 0, 0, time.UTC)

	t.Run("case 13: previous False then all True updates transition time and leaves input unchanged", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			prevTime := metav1.Now()
			cur := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     0,
				DesiredHealthy:     2,
				DisruptionsAllowed: 0,
				ExpectedPods:       2,
				Conditions: []metav1.Condition{
					{
						Type:               policyv1.DisruptionAllowedCondition,
						Status:             metav1.ConditionFalse,
						LastTransitionTime: prevTime,
						Reason:             policyv1.InsufficientPodsReason,
					},
				},
			})
			inputSnapshot := cur.DeepCopy()

			time.Sleep(time.Hour)
			now := metav1.Now()

			items := []workv1alpha2.AggregatedStatusItem{
				makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
					},
				}),
				makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 3, memberCondTime),
					},
				}),
			}
			expected := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     4,
				DesiredHealthy:     2,
				DisruptionsAllowed: 2,
				ExpectedPods:       4,
				Conditions: []metav1.Condition{
					{
						Type:               policyv1.DisruptionAllowedCondition,
						Status:             metav1.ConditionTrue,
						LastTransitionTime: now,
						Reason:             policyv1.SufficientPodsReason,
						Message:            "",
					},
				},
			})

			got, err := aggregatePodDisruptionBudgetStatus(cur, items)
			require.NoError(t, err)
			assert.Equal(t, expected, got)
			assert.Equal(t, inputSnapshot, cur)
		})
	})

	t.Run("case 16: False then missing data then False uses second observation time", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			t0 := metav1.Now()
			cur := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     1,
				DesiredHealthy:     2,
				DisruptionsAllowed: 0,
				ExpectedPods:       2,
				Conditions: []metav1.Condition{
					{
						Type:               policyv1.DisruptionAllowedCondition,
						Status:             metav1.ConditionFalse,
						LastTransitionTime: t0,
						Reason:             policyv1.InsufficientPodsReason,
					},
				},
			})

			time.Sleep(time.Hour)
			missingItems := []workv1alpha2.AggregatedStatusItem{
				makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
					},
				}),
				{ClusterName: "member2", Status: nil, Applied: false},
			}
			midObj, err := aggregatePodDisruptionBudgetStatus(cur, missingItems)
			require.NoError(t, err)
			expectedMid := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     1,
				DesiredHealthy:     2,
				DisruptionsAllowed: 0,
				ExpectedPods:       2,
			})
			assert.Equal(t, expectedMid, midObj)

			time.Sleep(time.Hour)
			t2 := metav1.Now()
			falseAgainItems := []workv1alpha2.AggregatedStatusItem{
				makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
					},
				}),
				makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     1,
					DesiredHealthy:     2,
					DisruptionsAllowed: 0,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionFalse, policyv1.InsufficientPodsReason, "not enough pods", 2, memberCondTime),
					},
				}),
			}
			finalObj, err := aggregatePodDisruptionBudgetStatus(midObj, falseAgainItems)
			require.NoError(t, err)
			expectedFinal := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{
				CurrentHealthy:     2,
				DesiredHealthy:     4,
				DisruptionsAllowed: 0,
				ExpectedPods:       4,
				Conditions: []metav1.Condition{
					{
						Type:               policyv1.DisruptionAllowedCondition,
						Status:             metav1.ConditionFalse,
						LastTransitionTime: t2,
						Reason:             policyv1.InsufficientPodsReason,
						Message:            "",
					},
				},
			})
			assert.Equal(t, expectedFinal, finalObj)
		})
	})

	t.Run("case 17: replay 2 seconds later returns equal status without mutating input", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			items := []workv1alpha2.AggregatedStatusItem{
				makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					DisruptedPods:      map[string]metav1.Time{"pod-1": fixedEvictionTime},
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 2, memberCondTime),
					},
				}),
				makePDBStatusItem(t, "member2", policyv1.PodDisruptionBudgetStatus{
					CurrentHealthy:     2,
					DesiredHealthy:     1,
					DisruptionsAllowed: 1,
					ExpectedPods:       2,
					Conditions: []metav1.Condition{
						makePDBDisruptionCond(metav1.ConditionTrue, policyv1.SufficientPodsReason, "enough pods", 3, memberCondTime),
					},
				}),
			}
			cur := makePDBObj(t, policyv1.PodDisruptionBudgetStatus{})
			firstObj, err := aggregatePodDisruptionBudgetStatus(cur, items)
			require.NoError(t, err)

			firstSnapshot := firstObj.DeepCopy()

			time.Sleep(2 * time.Second)
			secondObj, err := aggregatePodDisruptionBudgetStatus(firstObj, items)
			require.NoError(t, err)

			assert.Equal(t, firstSnapshot, secondObj)
			assert.Equal(t, firstSnapshot, firstObj)
		})
	})
}

func testPDBRawUnstructuredStatusShape(t *testing.T) {
	fixedEvictionTime := metav1.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name               string
		cur                *unstructured.Unstructured
		items              func(t *testing.T) []workv1alpha2.AggregatedStatusItem
		wantStatusCounters map[string]int64
		wantDisruptedPods  map[string]any
	}{
		{
			name: "raw unstructured with empty conditions slice and no items rebuilds zero counters and omits conditions",
			cur: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "policy/v1",
					"kind":       "PodDisruptionBudget",
					"metadata":   map[string]any{"name": "test-pdb", "namespace": "default"},
					"status": map[string]any{
						"conditions": []any{},
					},
				},
			},
			items: func(*testing.T) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{}
			},
			wantStatusCounters: map[string]int64{
				"currentHealthy":     0,
				"desiredHealthy":     0,
				"disruptionsAllowed": 0,
				"expectedPods":       0,
			},
		},
		{
			name: "raw unstructured without status field and no items rebuilds zero counters and omits conditions",
			cur: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "policy/v1",
					"kind":       "PodDisruptionBudget",
					"metadata":   map[string]any{"name": "test-pdb", "namespace": "default"},
				},
			},
			items: func(*testing.T) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{}
			},
			wantStatusCounters: map[string]int64{
				"currentHealthy":     0,
				"desiredHealthy":     0,
				"disruptionsAllowed": 0,
				"expectedPods":       0,
			},
		},
		{
			name: "raw unstructured with matching disruptedPods and empty conditions slice omits conditions",
			cur: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "policy/v1",
					"kind":       "PodDisruptionBudget",
					"metadata":   map[string]any{"name": "test-pdb", "namespace": "default"},
					"status": map[string]any{
						"currentHealthy":     int64(1),
						"desiredHealthy":     int64(1),
						"disruptionsAllowed": int64(1),
						"expectedPods":       int64(1),
						"disruptedPods": map[string]any{
							"member1/pod-1": "2000-01-01T00:00:00Z",
						},
						"conditions": []any{},
					},
				},
			},
			items: func(t *testing.T) []workv1alpha2.AggregatedStatusItem {
				return []workv1alpha2.AggregatedStatusItem{
					makePDBStatusItem(t, "member1", policyv1.PodDisruptionBudgetStatus{
						CurrentHealthy:     1,
						DesiredHealthy:     1,
						DisruptionsAllowed: 1,
						ExpectedPods:       1,
						DisruptedPods:      map[string]metav1.Time{"pod-1": fixedEvictionTime},
					}),
				}
			},
			wantStatusCounters: map[string]int64{
				"currentHealthy":     1,
				"desiredHealthy":     1,
				"disruptionsAllowed": 1,
				"expectedPods":       1,
			},
			wantDisruptedPods: map[string]any{
				"member1/pod-1": "2000-01-01T00:00:00Z",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				inputSnapshot := tt.cur.DeepCopy()
				got, err := aggregatePodDisruptionBudgetStatus(tt.cur, tt.items(t))
				require.NoError(t, err)
				assert.Equal(t, inputSnapshot, tt.cur)

				status, found, err := unstructured.NestedMap(got.Object, "status")
				require.NoError(t, err)
				require.True(t, found)

				for k, wantVal := range tt.wantStatusCounters {
					assert.Equal(t, wantVal, status[k], "status.%s", k)
				}
				_, hasConditions := status["conditions"]
				assert.False(t, hasConditions, "status.conditions should be omitted")
				if tt.wantDisruptedPods != nil {
					assert.Equal(t, tt.wantDisruptedPods, status["disruptedPods"])
				} else {
					_, hasDisrupted := status["disruptedPods"]
					assert.False(t, hasDisrupted, "status.disruptedPods should be omitted")
				}
			})
		})
	}
}

func Test_aggregateDisruptionAllowedCondition(t *testing.T) {
	sufficient := &metav1.Condition{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionTrue, Reason: policyv1.SufficientPodsReason}
	insufficient := &metav1.Condition{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionFalse, Reason: policyv1.InsufficientPodsReason}
	syncFailed := &metav1.Condition{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionFalse, Reason: policyv1.SyncFailedReason, Message: "no controller"}
	unknownFalse := &metav1.Condition{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionFalse, Reason: "NewReason", Message: "new"}
	unknownStatus := &metav1.Condition{Type: policyv1.DisruptionAllowedCondition, Status: metav1.ConditionUnknown, Reason: "Unknown"}

	for _, tt := range []struct {
		name             string
		memberConditions map[string]*metav1.Condition
		want             *metav1.Condition
	}{
		{
			name:             "no clusters",
			memberConditions: map[string]*metav1.Condition{},
			want:             nil,
		},
		{
			name:             "all clusters sufficient",
			memberConditions: map[string]*metav1.Condition{"member1": sufficient, "member2": sufficient},
			want:             sufficient,
		},
		{
			name:             "any cluster sufficient wins over insufficient",
			memberConditions: map[string]*metav1.Condition{"member1": insufficient, "member2": sufficient},
			want:             sufficient,
		},
		{
			name:             "all clusters insufficient",
			memberConditions: map[string]*metav1.Condition{"member1": insufficient, "member2": insufficient},
			want:             insufficient,
		},
		{
			name:             "any cluster not reported hides sufficient",
			memberConditions: map[string]*metav1.Condition{"member1": sufficient, "member2": nil},
			want:             nil,
		},
		{
			name:             "unknown status is treated as not reported",
			memberConditions: map[string]*metav1.Condition{"member1": sufficient, "member2": unknownStatus},
			want:             nil,
		},
		{
			name:             "sync failed wins over sufficient and not reported",
			memberConditions: map[string]*metav1.Condition{"member1": sufficient, "member2": syncFailed, "member3": nil},
			want: &metav1.Condition{
				Type:    policyv1.DisruptionAllowedCondition,
				Status:  metav1.ConditionFalse,
				Reason:  policyv1.SyncFailedReason,
				Message: "cluster(member2): no controller",
			},
		},
		{
			name:             "multiple failures take the reason of the first cluster in name order",
			memberConditions: map[string]*metav1.Condition{"member2": syncFailed, "member1": unknownFalse},
			want: &metav1.Condition{
				Type:    policyv1.DisruptionAllowedCondition,
				Status:  metav1.ConditionFalse,
				Reason:  "NewReason",
				Message: "2 clusters failed, only the first one is shown: cluster(member1): new",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, aggregateDisruptionAllowedCondition(tt.memberConditions))
		})
	}
}

func Test_aggregatePodDisruptionBudgetStatus_conditions(t *testing.T) {
	newPDB := func(t *testing.T, conditions ...metav1.Condition) *unstructured.Unstructured {
		t.Helper()
		obj, err := helper.ToUnstructured(&policyv1.PodDisruptionBudget{
			TypeMeta: metav1.TypeMeta{Kind: "PodDisruptionBudget", APIVersion: policyv1.SchemeGroupVersion.String()},
			Status:   policyv1.PodDisruptionBudgetStatus{Conditions: conditions},
		})
		require.NoError(t, err)
		return obj
	}
	memberStatus := func(t *testing.T, status metav1.ConditionStatus, reason string, condTime metav1.Time) *runtime.RawExtension {
		t.Helper()
		raw, err := helper.BuildStatusRawExtension(policyv1.PodDisruptionBudgetStatus{
			Conditions: []metav1.Condition{{Type: policyv1.DisruptionAllowedCondition, Status: status, Reason: reason, LastTransitionTime: condTime}},
		})
		require.NoError(t, err)
		return raw
	}
	aggregate := func(t *testing.T, cur *unstructured.Unstructured, items ...workv1alpha2.AggregatedStatusItem) []metav1.Condition {
		t.Helper()
		got, err := aggregatePodDisruptionBudgetStatus(cur, items)
		require.NoError(t, err)
		pdb := &policyv1.PodDisruptionBudget{}
		require.NoError(t, helper.ConvertToTypedObject(got, pdb))
		return pdb.Status.Conditions
	}

	t.Run("lastTransitionTime is kept when status does not change", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			prevTime := metav1.Now()
			existing := metav1.Condition{
				Type:               policyv1.DisruptionAllowedCondition,
				Status:             metav1.ConditionTrue,
				Reason:             policyv1.SufficientPodsReason,
				LastTransitionTime: prevTime,
			}
			time.Sleep(time.Minute)
			memberTime := metav1.Now()
			time.Sleep(time.Hour)

			got := aggregate(t, newPDB(t, existing),
				workv1alpha2.AggregatedStatusItem{ClusterName: "member1", Status: memberStatus(t, metav1.ConditionTrue, policyv1.SufficientPodsReason, memberTime)},
				workv1alpha2.AggregatedStatusItem{ClusterName: "member2", Status: memberStatus(t, metav1.ConditionFalse, policyv1.InsufficientPodsReason, memberTime)},
			)
			require.Len(t, got, 1)
			assert.Equal(t, metav1.ConditionTrue, got[0].Status)
			assert.Equal(t, policyv1.SufficientPodsReason, got[0].Reason)
			assert.True(t, got[0].LastTransitionTime.Equal(&prevTime), "got %v, want %v", got[0].LastTransitionTime, prevTime)
		})
	})

	t.Run("lastTransitionTime is updated when status flips", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			prevTime := metav1.Now()
			existing := metav1.Condition{
				Type:               policyv1.DisruptionAllowedCondition,
				Status:             metav1.ConditionTrue,
				Reason:             policyv1.SufficientPodsReason,
				LastTransitionTime: prevTime,
			}
			time.Sleep(time.Minute)
			memberTime := metav1.Now()
			time.Sleep(time.Hour)
			obsTime := metav1.Now()

			got := aggregate(t, newPDB(t, existing),
				workv1alpha2.AggregatedStatusItem{ClusterName: "member1", Status: memberStatus(t, metav1.ConditionFalse, policyv1.InsufficientPodsReason, memberTime)},
			)
			require.Len(t, got, 1)
			assert.Equal(t, metav1.ConditionFalse, got[0].Status)
			assert.Equal(t, policyv1.InsufficientPodsReason, got[0].Reason)
			assert.True(t, got[0].LastTransitionTime.Equal(&obsTime), "got %v, want %v", got[0].LastTransitionTime, obsTime)
		})
	})
}

func Test_aggregateCronJobStatus(t *testing.T) {
	currCronJobObj, _ := helper.ToUnstructured(&batchv1.CronJob{
		TypeMeta: metav1.TypeMeta{
			Kind:       "CronJob",
			APIVersion: batchv1.SchemeGroupVersion.String(),
		},
		Status: batchv1.CronJobStatus{
			Active:             []corev1.ObjectReference{},
			LastScheduleTime:   nil,
			LastSuccessfulTime: nil,
		},
	})

	cronjobStatusRaw1, _ := helper.BuildStatusRawExtension(map[string]any{
		"active": []corev1.ObjectReference{
			{
				APIVersion:      "batch/v1",
				Kind:            "Job",
				Name:            "foo",
				Namespace:       "default",
				ResourceVersion: "1",
				UID:             "1d5db04f-f2e8-4807-b6d4-7b78f402250d",
			},
		},
		"lastScheduleTime":   "2023-02-08T07:16:00Z",
		"lastSuccessfulTime": nil,
	})
	cronjobStatusRaw2, _ := helper.BuildStatusRawExtension(map[string]any{
		"active": []corev1.ObjectReference{
			{
				APIVersion:      "batch/v1",
				Kind:            "Job",
				Name:            "foo",
				Namespace:       "default",
				ResourceVersion: "1",
				UID:             "1d5db04f-f2e8-4807-b6d4-7b78f402250d",
			},
		},
		"lastScheduleTime":   "2023-02-08T07:17:00Z",
		"lastSuccessfulTime": "2023-02-08T07:17:00Z",
	})
	parse, _ := time.Parse("2006-01-02 15:04:05", "2023-02-08 07:17:00")
	successfulTime := metav1.NewTime(parse)
	expectedCronJobObj, _ := helper.ToUnstructured(&batchv1.CronJob{
		TypeMeta: metav1.TypeMeta{
			Kind:       "CronJob",
			APIVersion: batchv1.SchemeGroupVersion.String(),
		},
		Status: batchv1.CronJobStatus{
			Active: []corev1.ObjectReference{
				{
					APIVersion:      "batch/v1",
					Kind:            "Job",
					Name:            "foo",
					Namespace:       "default",
					ResourceVersion: "1",
					UID:             "1d5db04f-f2e8-4807-b6d4-7b78f402250d",
				},
				{
					APIVersion:      "batch/v1",
					Kind:            "Job",
					Name:            "foo",
					Namespace:       "default",
					ResourceVersion: "1",
					UID:             "1d5db04f-f2e8-4807-b6d4-7b78f402250d",
				},
			},
			LastScheduleTime:   &successfulTime,
			LastSuccessfulTime: &successfulTime,
		},
	})

	aggregateStatusItems := []workv1alpha2.AggregatedStatusItem{
		{ClusterName: "member1", Status: cronjobStatusRaw1, Applied: true},
		{ClusterName: "member2", Status: cronjobStatusRaw2, Applied: true},
	}
	for _, tt := range []struct {
		name                  string
		curObj                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
		expectedObj           *unstructured.Unstructured
	}{
		{
			name:                  "update cronjob status",
			curObj:                currCronJobObj,
			expectedObj:           expectedCronJobObj,
			aggregatedStatusItems: aggregateStatusItems,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			actualObj, _ := aggregateCronJobStatus(tt.curObj, tt.aggregatedStatusItems)
			assert.Equal(t, tt.expectedObj, actualObj)
		})
	}
}

func Test_aggregateHorizontalPodAutoscalerStatus(t *testing.T) {
	curHPA, _ := helper.ToUnstructured(&autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta: metav1.TypeMeta{
			Kind:       "HorizontalPodAutoscaler",
			APIVersion: autoscalingv2.SchemeGroupVersion.String(),
		},
		Status: autoscalingv2.HorizontalPodAutoscalerStatus{
			CurrentReplicas: 0,
			DesiredReplicas: 0,
		},
	})
	aggregatedStatusItem1, _ := helper.BuildStatusRawExtension(map[string]any{
		"currentReplicas": 2,
		"desiredReplicas": 2,
	})
	aggregatedStatusItem2, _ := helper.BuildStatusRawExtension(map[string]any{
		"currentReplicas": 4,
		"desiredReplicas": 4,
	})
	expectHPA, _ := helper.ToUnstructured(&autoscalingv2.HorizontalPodAutoscaler{
		TypeMeta: metav1.TypeMeta{
			Kind:       "HorizontalPodAutoscaler",
			APIVersion: autoscalingv2.SchemeGroupVersion.String(),
		},
		Status: autoscalingv2.HorizontalPodAutoscalerStatus{
			CurrentReplicas: 6,
			DesiredReplicas: 6,
		},
	})

	type args struct {
		object                *unstructured.Unstructured
		aggregatedStatusItems []workv1alpha2.AggregatedStatusItem
	}
	tests := []struct {
		name    string
		args    args
		want    *unstructured.Unstructured
		wantErr bool
	}{
		{
			name: "update hpa status",
			args: args{
				object: curHPA,
				aggregatedStatusItems: []workv1alpha2.AggregatedStatusItem{
					{ClusterName: "member1", Status: aggregatedStatusItem1, Applied: true},
					{ClusterName: "member2", Status: aggregatedStatusItem2, Applied: true},
					{ClusterName: "member3", Status: nil, Applied: true},
				},
			},
			want:    expectHPA,
			wantErr: false,
		},
		{
			name: "hpa status update to dates",
			args: args{
				object: expectHPA,
				aggregatedStatusItems: []workv1alpha2.AggregatedStatusItem{
					{ClusterName: "member1", Status: aggregatedStatusItem1, Applied: true},
					{ClusterName: "member2", Status: aggregatedStatusItem2, Applied: true},
					{ClusterName: "member3", Status: nil, Applied: true},
				},
			},
			want:    expectHPA,
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := aggregateHorizontalPodAutoscalerStatus(tt.args.object, tt.args.aggregatedStatusItems)
			if (err != nil) != tt.wantErr {
				t.Errorf("Test_aggregateHorizontalPodAutoscalerStatus() err = %v, wantErr %v", err, tt.wantErr)
			}
			assert.Equalf(t, tt.want, got, "aggregateHorizontalPodAutoscalerStatus(%v, %v)", tt.args.object, tt.args.aggregatedStatusItems)
		})
	}
}

func Test_getAllDefaultAggregateStatusInterpreter(t *testing.T) {
	expectedKinds := []schema.GroupVersionKind{
		{Group: "apps", Version: "v1", Kind: "Deployment"},
		{Group: "apps", Version: "v1", Kind: "ReplicaSet"},
		{Group: "apps", Version: "v1", Kind: "StatefulSet"},
		{Group: "batch", Version: "v1", Kind: "Job"},
		{Group: "", Version: "v1", Kind: "Pod"},
		{Group: "", Version: "v1", Kind: "Service"},
		{Group: "networking.k8s.io", Version: "v1", Kind: "Ingress"},
		{Group: "batch", Version: "v1", Kind: "CronJob"},
		{Group: "apps", Version: "v1", Kind: "DaemonSet"},
		{Group: "", Version: "v1", Kind: "PersistentVolume"},
		{Group: "", Version: "v1", Kind: "PersistentVolumeClaim"},
		{Group: "policy", Version: "v1", Kind: "PodDisruptionBudget"},
		{Group: "autoscaling", Version: "v2", Kind: "HorizontalPodAutoscaler"},
	}

	got := getAllDefaultAggregateStatusInterpreter()

	if len(got) != len(expectedKinds) {
		t.Errorf("getAllDefaultAggregateStatusInterpreter() length = %d, want %d", len(got), len(expectedKinds))
	}

	for _, key := range expectedKinds {
		_, exists := got[key]
		if !exists {
			t.Errorf("getAllDefaultAggregateStatusInterpreter() missing key %v", key)
		}
	}
}
