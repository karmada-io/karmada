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

package base

import (
	"context"
	"fmt"
	"math"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/utils/ptr"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	khelper "github.com/karmada-io/karmada/pkg/util/helper"
	"github.com/karmada-io/karmada/pkg/util/names"
	"github.com/karmada-io/karmada/test/e2e/framework"
	"github.com/karmada-io/karmada/test/helper"
)

var _ = framework.SerialDescribe("[BindingPreemption] binding priority preemption", func() {
	ginkgo.It("should evict only the lower-priority Deployment so the preemptor can run", func(ctx context.Context) {
		ginkgo.By("setting up a dedicated namespace for binding preemption")
		namespace := "karmadatest-binding-preemption-" + rand.String(RandomStrLength)
		err := setupTestNamespace(namespace, kubeClient)
		gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
		ginkgo.DeferCleanup(func() {
			framework.RemoveNamespace(kubeClient, namespace)
		})

		targetCluster := framework.ClusterNames()[0]
		clusterClient := framework.GetClusterClient(targetCluster)
		framework.WaitNamespacePresentOnCluster(targetCluster, namespace)
		nodeName, hostname, availableMilliCPU := mostAvailableSchedulableNodeCPU(ctx, targetCluster)
		// Two Deployments fit on this node, but all three cannot fit together.
		cpuMilli := availableMilliCPU * 2 / 5
		gomega.Expect(cpuMilli*2).Should(gomega.BeNumerically("<=", availableMilliCPU), "expected two Deployments to fit on node %q", nodeName)
		gomega.Expect(cpuMilli*3).Should(gomega.BeNumerically(">", availableMilliCPU), "expected three Deployments to create resource pressure on node %q", nodeName)
		cpu := *resource.NewMilliQuantity(cpuMilli, resource.DecimalSI)
		ginkgo.By(fmt.Sprintf("using node %q with %dm available CPU and %dm per Deployment", nodeName, availableMilliCPU, cpuMilli))
		configureBindingPreemptionCPUModel(targetCluster, cpu)

		createWorkload := func(priority int32, preemptionPolicy corev1.PreemptionPolicy) (*appsv1.Deployment, *workv1alpha2.ResourceBinding) {
			name := "binding-preemption-" + rand.String(RandomStrLength)
			priorityClass := helper.NewPriorityClass(name, priority)
			priorityClass.PreemptionPolicy = new(preemptionPolicy)
			framework.CreatePriorityClass(kubeClient, priorityClass)
			ginkgo.DeferCleanup(func() {
				framework.RemovePriorityClass(kubeClient, priorityClass.Name)
			})

			deployment := helper.NewDeployment(namespace, name)
			deployment.Spec.Replicas = ptr.To[int32](1)
			deployment.Spec.Selector.MatchLabels = map[string]string{"app": name}
			deployment.Spec.Template.Labels = map[string]string{"app": name}
			deployment.Spec.Template.Spec.NodeSelector = map[string]string{corev1.LabelHostname: hostname}
			// Keep native Pod priorities equal; resolve binding priority through the policy.
			deployment.Spec.Template.Spec.Containers[0].Resources = corev1.ResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceCPU: cpu.DeepCopy()},
			}

			policy := helper.NewPropagationPolicy(namespace, name, []policyv1alpha1.ResourceSelector{{
				APIVersion: deployment.APIVersion, Kind: deployment.Kind, Name: name,
			}}, policyv1alpha1.Placement{
				ClusterAffinity: &policyv1alpha1.ClusterAffinity{ClusterNames: []string{targetCluster}},
				SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
					SpreadByField: policyv1alpha1.SpreadByFieldCluster, MinGroups: 1, MaxGroups: 1,
				}},
				ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
					ReplicaSchedulingType:     policyv1alpha1.ReplicaSchedulingTypeDivided,
					ReplicaDivisionPreference: policyv1alpha1.ReplicaDivisionPreferenceAggregated,
				},
			})
			policy.Spec.SchedulePriority = &policyv1alpha1.SchedulePriority{
				PriorityClassSource: policyv1alpha1.KubePriorityClass,
				PriorityClassName:   priorityClass.Name,
			}
			framework.CreatePropagationPolicy(karmadaClient, policy)
			ginkgo.DeferCleanup(func() {
				framework.RemovePropagationPolicy(karmadaClient, policy.Namespace, policy.Name)
			})
			framework.CreateDeployment(kubeClient, deployment)
			ginkgo.DeferCleanup(func() {
				framework.RemoveDeployment(kubeClient, namespace, name)
				framework.WaitDeploymentDisappear(kubeClient, namespace, name)
				framework.WaitDeploymentDisappearOnCluster(targetCluster, namespace, name)
				waitBindingPreemptionPodsGone(targetCluster, deployment)
				gomega.Eventually(func() bool {
					_, err := karmadaClient.WorkV1alpha2().ResourceBindings(namespace).Get(context.TODO(), names.GenerateBindingName(deployment.Kind, name), metav1.GetOptions{})
					return apierrors.IsNotFound(err)
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.BeTrue())
			})

			var binding *workv1alpha2.ResourceBinding
			framework.WaitResourceBindingFitWith(karmadaClient, namespace, names.GenerateBindingName(deployment.Kind, name), func(rb *workv1alpha2.ResourceBinding) bool {
				if rb.Spec.SchedulePriority == nil || rb.Spec.SchedulePriority.Priority != priority ||
					rb.Spec.PodSelector == nil || rb.Spec.PodSelector.MatchLabels["app"] != name {
					return false
				}
				if preemptionPolicy == corev1.PreemptLowerPriority &&
					ptr.Deref(rb.Spec.SchedulePriority.PreemptionPolicy, workv1alpha2.PreemptionPolicy("")) != workv1alpha2.PreemptLowerPriority {
					return false
				}
				binding = rb
				return true
			})
			return deployment, binding
		}

		ginkgo.By("running a Deployment with priority above the preemptor on the target member cluster")
		survivor, survivorBinding := createWorkload(2000, corev1.PreemptNever)
		framework.AssertBindingScheduledClusters(karmadaClient, namespace, survivorBinding.Name, [][]string{{targetCluster}})
		framework.WaitDeploymentStatus(clusterClient, survivor, 1)

		ginkgo.By("running a lower-priority Deployment on the target member cluster")
		victim, victimBinding := createWorkload(100, corev1.PreemptNever)
		framework.AssertBindingScheduledClusters(karmadaClient, namespace, victimBinding.Name, [][]string{{targetCluster}})
		framework.WaitDeploymentStatus(clusterClient, victim, 1)

		ginkgo.By("recording the higher-priority Deployment's original Pod")
		survivorPods, err := clusterClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
			LabelSelector: labels.SelectorFromSet(survivor.Spec.Selector.MatchLabels).String(),
		})
		gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
		gomega.Expect(survivorPods.Items).Should(gomega.HaveLen(1))
		survivorPod := survivorPods.Items[0]

		ginkgo.By("submitting a higher-priority Deployment that needs the victim's CPU")
		preemptor, preemptorBinding := createWorkload(1000, corev1.PreemptLowerPriority)

		ginkgo.By("checking that Karmada initiated binding preemption")
		framework.WaitEventFitWith(kubeClient, namespace, preemptorBinding.Name, func(event corev1.Event) bool {
			return event.InvolvedObject.UID == preemptorBinding.UID && event.InvolvedObject.Kind == workv1alpha2.ResourceKindResourceBinding &&
				event.Type == corev1.EventTypeNormal && event.Reason == "PreemptionInitiated"
		})
		framework.WaitEventFitWith(kubeClient, namespace, victimBinding.Name, func(event corev1.Event) bool {
			return event.InvolvedObject.UID == victimBinding.UID && event.InvolvedObject.Kind == workv1alpha2.ResourceKindResourceBinding &&
				event.Type == corev1.EventTypeWarning && event.Reason == "Preempted"
		})

		ginkgo.By("waiting for the victim's Deployment and Pods to leave the member cluster")
		framework.WaitDeploymentDisappearOnCluster(targetCluster, namespace, victim.Name)
		waitBindingPreemptionPodsGone(targetCluster, victim)

		ginkgo.By("waiting for the higher-priority Deployment to be scheduled and become Ready")
		// The normal unschedulable queue flush can take five minutes; use the framework's longer timeout.
		framework.AssertBindingScheduledClusters(karmadaClient, namespace, preemptorBinding.Name, [][]string{{targetCluster}})
		framework.WaitDeploymentStatus(clusterClient, preemptor, 1)
		framework.AssertBindingScheduledClusters(karmadaClient, namespace, victimBinding.Name, [][]string{{}})
		framework.WaitDeploymentDisappearOnCluster(targetCluster, namespace, victim.Name)

		ginkgo.By("checking that the higher-priority Deployment's original Pod is still Ready")
		framework.AssertBindingScheduledClusters(karmadaClient, namespace, survivorBinding.Name, [][]string{{targetCluster}})
		framework.WaitPodPresentOnClusterFitWith(targetCluster, namespace, survivorPod.Name, func(pod *corev1.Pod) bool {
			return pod.UID == survivorPod.UID && pod.DeletionTimestamp == nil && khelper.IsPodReady(pod)
		})

		ginkgo.By("checking that the victim's source Deployment is preserved")
		_, err = kubeClient.AppsV1().Deployments(namespace).Get(ctx, victim.Name, metav1.GetOptions{})
		gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
	})
})

// configureBindingPreemptionCPUModel ensures the general estimator can admit one
// test Pod. Default model grades can otherwise round available CPU below its request,
// preventing scheduling even after the accurate estimator confirms the victim is gone.
func configureBindingPreemptionCPUModel(clusterName string, cpu resource.Quantity) {
	cluster, err := karmadaClient.ClusterV1alpha1().Clusters().Get(context.TODO(), clusterName, metav1.GetOptions{})
	gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
	originalModels := cluster.Spec.ResourceModels
	updateModels := func(models []clusterv1alpha1.ResourceModel) {
		gomega.Eventually(func() error {
			current, getErr := karmadaClient.ClusterV1alpha1().Clusters().Get(context.TODO(), clusterName, metav1.GetOptions{})
			if getErr != nil {
				return getErr
			}
			current.Spec.ResourceModels = models
			_, updateErr := karmadaClient.ClusterV1alpha1().Clusters().Update(context.TODO(), current, metav1.UpdateOptions{})
			return updateErr
		}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
	}
	ginkgo.DeferCleanup(func() {
		updateModels(originalModels)
		framework.WaitClusterFitWith(controlPlaneClient, clusterName, func(current *clusterv1alpha1.Cluster) bool {
			if current.Status.ResourceSummary == nil || len(current.Status.ResourceSummary.AllocatableModelings) != len(originalModels) {
				return false
			}
			for i, model := range current.Status.ResourceSummary.AllocatableModelings {
				if model.Grade != originalModels[i].Grade {
					return false
				}
			}
			return true
		})
	})
	updateModels([]clusterv1alpha1.ResourceModel{
		{Grade: 0, Ranges: []clusterv1alpha1.ResourceModelRange{{
			Name: corev1.ResourceCPU, Min: resource.MustParse("0"), Max: cpu.DeepCopy(),
		}}},
		{Grade: 1, Ranges: []clusterv1alpha1.ResourceModelRange{{
			Name: corev1.ResourceCPU, Min: cpu.DeepCopy(), Max: *resource.NewQuantity(math.MaxInt64, resource.DecimalSI),
		}}},
	})
	framework.WaitClusterFitWith(controlPlaneClient, clusterName, func(current *clusterv1alpha1.Cluster) bool {
		if current.Status.ResourceSummary == nil || len(current.Status.ResourceSummary.AllocatableModelings) != 2 {
			return false
		}
		for _, model := range current.Status.ResourceSummary.AllocatableModelings {
			if model.Grade == 1 && model.Count > 0 {
				return true
			}
		}
		return false
	})
}

func waitBindingPreemptionPodsGone(clusterName string, deployment *appsv1.Deployment) {
	clusterClient := framework.GetClusterClient(clusterName)
	selector := labels.SelectorFromSet(deployment.Spec.Selector.MatchLabels).String()
	gomega.Eventually(func(g gomega.Gomega) {
		pods, err := clusterClient.CoreV1().Pods(deployment.Namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: selector})
		g.Expect(err).ShouldNot(gomega.HaveOccurred())
		g.Expect(pods.Items).Should(gomega.BeEmpty())
	}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
}
