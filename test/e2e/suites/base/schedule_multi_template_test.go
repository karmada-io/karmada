/*
Copyright 2025 The Karmada Authors.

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
	_ "embed"
	"fmt"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/util/names"
	"github.com/karmada-io/karmada/test/e2e/framework"
	testhelper "github.com/karmada-io/karmada/test/helper"
)

var (
	//go:embed manifest/flinkdeployments.flink.apache.org-v1.yaml
	flinkDeploymentCRDYAML string

	//go:embed manifest/flinkdeployment-cr.yaml
	flinkDeploymentCRYAML string

	//go:embed manifest/batch.volcano.sh_jobs.yaml
	volcanoJobCRDYAML string

	//go:embed manifest/volcanojob-cr.yaml
	volcanoJobCRYAML string
)

var _ = ginkgo.Describe("[ScheduleMultiTemplate] schedule multi template resource", func() {
	// Helper function to find component by name
	findComponent := func(components []workv1alpha2.Component, name string) *workv1alpha2.Component {
		for i := range components {
			if components[i].Name == name {
				return &components[i]
			}
		}
		return nil
	}

	// Helper function to verify component resource requirements
	verifyComponentResources := func(component *workv1alpha2.Component, expectedReplicas int32, expectedCPU, expectedMemory string) {
		gomega.Expect(component).ShouldNot(gomega.BeNil())
		gomega.Expect(component.Replicas).Should(gomega.Equal(expectedReplicas))
		gomega.Expect(component.ReplicaRequirements).ShouldNot(gomega.BeNil())
		gomega.Expect(component.ReplicaRequirements.ResourceRequest).Should(gomega.Equal(corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse(expectedCPU),
			corev1.ResourceMemory: resource.MustParse(expectedMemory),
		}))
	}

	// These specs share a cluster-scoped CRD and its propagation policy.
	ginkgo.Context("FlinkDeployment scheduling", ginkgo.Serial, func() {
		var (
			flinkDeploymentCRD       apiextensionsv1.CustomResourceDefinition
			flinkDeploymentNamespace string
			flinkDeploymentName      string
			flinkDeploymentObj       *unstructured.Unstructured
			flinkDeploymentGVR       schema.GroupVersionResource
		)

		ginkgo.BeforeEach(func() {
			ginkgo.By("create FlinkDeployment CRD on karmada control plane", func() {
				err := yaml.Unmarshal([]byte(flinkDeploymentCRDYAML), &flinkDeploymentCRD)
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())

				framework.CreateCRD(dynamicClient, &flinkDeploymentCRD)
				framework.WaitCRDEstablished(dynamicClient, flinkDeploymentCRD.Name)
				ginkgo.DeferCleanup(func() {
					framework.RemoveCRD(dynamicClient, flinkDeploymentCRD.Name)
					framework.WaitCRDDisappeared(dynamicClient, flinkDeploymentCRD.Name)
					framework.WaitCRDDisappearedOnClusters(framework.ClusterNames(), flinkDeploymentCRD.Name)
					framework.WaitCRDDisappearedFromClusterStatus(karmadaClient, framework.ClusterNames(),
						fmt.Sprintf("%s/%s", flinkDeploymentCRD.Spec.Group, "v1beta1"), flinkDeploymentCRD.Spec.Names.Kind)
				})
			})
		})

		ginkgo.BeforeEach(func() {
			ginkgo.By("propagate FlinkDeployment CRD to all clusters", func() {
				cpp := testhelper.NewClusterPropagationPolicy("flink-deployment-cpp", []policyv1alpha1.ResourceSelector{
					{
						APIVersion: flinkDeploymentCRD.APIVersion,
						Kind:       flinkDeploymentCRD.Kind,
						Name:       flinkDeploymentCRD.Name,
					},
				}, policyv1alpha1.Placement{
					ClusterAffinity: &policyv1alpha1.ClusterAffinity{
						ClusterNames: framework.ClusterNames(),
					},
				})

				framework.CreateClusterPropagationPolicy(karmadaClient, cpp)
				framework.WaitCRDPresentOnClusters(karmadaClient, framework.ClusterNames(),
					fmt.Sprintf("%s/%s", flinkDeploymentCRD.Spec.Group, "v1beta1"), flinkDeploymentCRD.Spec.Names.Kind)
				ginkgo.DeferCleanup(func() {
					framework.RemoveClusterPropagationPolicy(karmadaClient, cpp.Name)
				})
			})
		})

		ginkgo.It("base case: propagate FlinkDeployment to one cluster", func() {
			flinkDeploymentNamespace = testNamespace
			flinkDeploymentName = fmt.Sprintf("flinkdeployment-%s", rand.String(RandomStrLength))

			ginkgo.By("create FlinkDeployment on karmada control plane", func() {
				flinkDeploymentObj = &unstructured.Unstructured{}
				err := yaml.Unmarshal([]byte(flinkDeploymentCRYAML), flinkDeploymentObj)
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())

				flinkDeploymentObj.SetNamespace(flinkDeploymentNamespace)
				flinkDeploymentObj.SetName(flinkDeploymentName)

				flinkDeploymentGVR = schema.GroupVersionResource{
					Group:    flinkDeploymentObj.GroupVersionKind().Group,
					Version:  flinkDeploymentObj.GroupVersionKind().Version,
					Resource: "flinkdeployments",
				}

				_, err = dynamicClient.Resource(flinkDeploymentGVR).Namespace(flinkDeploymentNamespace).
					Create(context.Background(), flinkDeploymentObj, metav1.CreateOptions{})
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
				ginkgo.DeferCleanup(func() {
					err := dynamicClient.Resource(flinkDeploymentGVR).Namespace(flinkDeploymentNamespace).
						Delete(context.Background(), flinkDeploymentName, metav1.DeleteOptions{})
					gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
				})
			})

			ginkgo.By("propagate FlinkDeployment resource to one cluster", func() {
				pp := testhelper.NewPropagationPolicy(flinkDeploymentNamespace, flinkDeploymentName, []policyv1alpha1.ResourceSelector{
					{
						APIVersion: flinkDeploymentObj.GetAPIVersion(),
						Kind:       flinkDeploymentObj.GetKind(),
						Name:       flinkDeploymentObj.GetName(),
					},
				}, policyv1alpha1.Placement{
					ClusterAffinity: &policyv1alpha1.ClusterAffinity{
						ClusterNames: framework.ClusterNames(),
					},
					SpreadConstraints: []policyv1alpha1.SpreadConstraint{
						{
							SpreadByField: policyv1alpha1.SpreadByFieldCluster,
							MaxGroups:     1,
							MinGroups:     1,
						},
					},
					ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
						ReplicaSchedulingType:     policyv1alpha1.ReplicaSchedulingTypeDivided,
						ReplicaDivisionPreference: policyv1alpha1.ReplicaDivisionPreferenceAggregated,
					},
				})
				framework.CreatePropagationPolicy(karmadaClient, pp)
				ginkgo.DeferCleanup(func() {
					framework.RemovePropagationPolicy(karmadaClient, pp.Namespace, pp.Name)
				})
			})

			bindingName := names.GenerateBindingName(flinkDeploymentObj.GetKind(), flinkDeploymentObj.GetName())

			ginkgo.By("verify ResourceBinding components field", func() {
				var resourceBinding *workv1alpha2.ResourceBinding
				var err error

				// Wait for ResourceBinding to be created and components field to be populated
				gomega.Eventually(func(g gomega.Gomega) {
					resourceBinding, err = karmadaClient.WorkV1alpha2().ResourceBindings(flinkDeploymentNamespace).
						Get(context.Background(), bindingName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred())
					g.Expect(resourceBinding).ShouldNot(gomega.BeNil())
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())

				// Ensure components field exists and has the expected number of components
				gomega.Expect(resourceBinding.Spec.Components).ShouldNot(gomega.BeNil())
				gomega.Expect(resourceBinding.Spec.Components).Should(gomega.HaveLen(2), "components should have exactly 2 items")
				// Find both components
				jobManagerComponent := findComponent(resourceBinding.Spec.Components, "jobmanager")
				taskManagerComponent := findComponent(resourceBinding.Spec.Components, "taskmanager")
				gomega.Expect(jobManagerComponent).ShouldNot(gomega.BeNil(), "jobmanager component should exist")
				gomega.Expect(taskManagerComponent).ShouldNot(gomega.BeNil(), "taskmanager component should exist")
				// Verify the detailed content of components (including ReplicaRequirements and resource values)
				verifyComponentResources(jobManagerComponent, 1, "50m", "100Mi")
				verifyComponentResources(taskManagerComponent, 1, "100m", "100Mi")
			})

			var targetClusterName string
			ginkgo.By("verify ResourceBinding scheduling result", func() {
				var resourceBinding *workv1alpha2.ResourceBinding
				var err error
				// Wait for ResourceBinding to be scheduled (check Scheduled condition)
				gomega.Eventually(func(g gomega.Gomega) (bool, error) {
					resourceBinding, err = karmadaClient.WorkV1alpha2().ResourceBindings(flinkDeploymentNamespace).
						Get(context.Background(), bindingName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred())
					return meta.IsStatusConditionTrue(resourceBinding.Status.Conditions, workv1alpha2.Scheduled), nil
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Equal(true))

				// Verify scheduling result: exactly one cluster
				gomega.Expect(resourceBinding.Spec.Clusters).Should(gomega.HaveLen(1))
				targetClusterName = resourceBinding.Spec.Clusters[0].Name
				gomega.Expect(targetClusterName).ShouldNot(gomega.BeEmpty())
			})

			ginkgo.By("wait for FlinkDeployment to be created on the scheduled cluster", func() {
				// Verify FlinkDeployment is propagated to the scheduled cluster
				clusterDynamicClient := framework.GetClusterDynamicClient(targetClusterName)
				gomega.Expect(clusterDynamicClient).ShouldNot(gomega.BeNil())

				gomega.Eventually(func(g gomega.Gomega) {
					_, err := clusterDynamicClient.Resource(flinkDeploymentGVR).Namespace(flinkDeploymentNamespace).
						Get(context.Background(), flinkDeploymentName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred(), "FlinkDeployment should be present on cluster %s", targetClusterName)
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
			})
		})

		ginkgo.It("moves a FlinkDeployment when its current cluster cannot fit the scale-up", func(ctx context.Context) {
			source := framework.ClusterNames()[0]
			destination := framework.ClusterNames()[1]
			namespace := fmt.Sprintf("flink-scale-%s", rand.String(RandomStrLength))
			gomega.Expect(setupTestNamespace(namespace, kubeClient)).To(gomega.Succeed())
			ginkgo.DeferCleanup(framework.RemoveNamespace, kubeClient, namespace)
			framework.WaitNamespacePresentOnClusters([]string{source, destination}, namespace)

			ginkgo.By("limiting CPU quota on the preferred cluster", func() {
				// The initial set needs 150m (50m + 100m).
				sourceClient := framework.GetClusterClient(source)
				gomega.Expect(sourceClient).NotTo(gomega.BeNil())
				cpuLimit := resource.MustParse("150m")
				quota := &corev1.ResourceQuota{
					ObjectMeta: metav1.ObjectMeta{Name: "flink-scale-up", Namespace: namespace},
					Spec:       corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourceRequestsCPU: cpuLimit}},
				}
				framework.CreateResourceQuota(sourceClient, quota)
				ginkgo.DeferCleanup(framework.RemoveResourceQuota, sourceClient, namespace, quota.Name)
				gomega.Eventually(func(g gomega.Gomega) {
					observed, err := sourceClient.CoreV1().ResourceQuotas(namespace).Get(ctx, quota.Name, metav1.GetOptions{})
					g.Expect(err).NotTo(gomega.HaveOccurred())
					g.Expect(observed.Status.Hard).To(gomega.HaveKey(corev1.ResourceRequestsCPU))
					g.Expect(observed.Status.Used).To(gomega.HaveKey(corev1.ResourceRequestsCPU))
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
			})

			var obj *unstructured.Unstructured
			var gvr schema.GroupVersionResource
			var workloads dynamic.ResourceInterface
			var waitForAssignment func(cluster string, taskManagers int32)

			ginkgo.By("scheduling the initial workload on the preferred cluster", func() {
				obj = &unstructured.Unstructured{}
				gomega.Expect(yaml.Unmarshal([]byte(flinkDeploymentCRYAML), obj)).To(gomega.Succeed())
				obj.SetNamespace(namespace)
				obj.SetName("flink-scale-up")
				gvr = obj.GroupVersionKind().GroupVersion().WithResource("flinkdeployments")
				workloads = dynamicClient.Resource(gvr).Namespace(namespace)

				policy := testhelper.NewPropagationPolicy(namespace, obj.GetName(), []policyv1alpha1.ResourceSelector{{
					APIVersion: obj.GetAPIVersion(),
					Kind:       obj.GetKind(),
					Name:       obj.GetName(),
				}}, policyv1alpha1.Placement{
					ClusterAffinities: []policyv1alpha1.ClusterAffinityTerm{
						{AffinityName: "preferred", ClusterAffinity: policyv1alpha1.ClusterAffinity{ClusterNames: []string{source}}},
						{AffinityName: "fallback", ClusterAffinity: policyv1alpha1.ClusterAffinity{ClusterNames: []string{destination}}},
					},
					SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
						SpreadByField: policyv1alpha1.SpreadByFieldCluster,
						MinGroups:     1,
						MaxGroups:     1,
					}},
					ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
						ReplicaSchedulingType:     policyv1alpha1.ReplicaSchedulingTypeDivided,
						ReplicaDivisionPreference: policyv1alpha1.ReplicaDivisionPreferenceAggregated,
					},
				})
				framework.CreatePropagationPolicy(karmadaClient, policy)
				ginkgo.DeferCleanup(framework.RemovePropagationPolicy, karmadaClient, namespace, policy.Name)
				_, err := workloads.Create(ctx, obj, metav1.CreateOptions{})
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				ginkgo.DeferCleanup(workloads.Delete, obj.GetName(), metav1.DeleteOptions{})

				bindings := karmadaClient.WorkV1alpha2().ResourceBindings(namespace)
				bindingName := names.GenerateBindingName(obj.GetKind(), obj.GetName())
				waitForAssignment = func(cluster string, taskManagers int32) {
					gomega.Eventually(func(g gomega.Gomega) {
						binding, err := bindings.Get(ctx, bindingName, metav1.GetOptions{})
						g.Expect(err).NotTo(gomega.HaveOccurred())
						g.Expect(meta.IsStatusConditionTrue(binding.Status.Conditions, workv1alpha2.Scheduled)).To(gomega.BeTrue())
						g.Expect(binding.Spec.Clusters).To(gomega.Equal([]workv1alpha2.TargetCluster{{
							Name: cluster,
							Components: []workv1alpha2.TargetComponent{
								{Name: "jobmanager", Replicas: 1},
								{Name: "taskmanager", Replicas: taskManagers},
							},
						}}))
					}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
				}
				waitForAssignment(source, 1)
			})

			ginkgo.By("scaling up to three TaskManagers and waiting for propagation to the fallback cluster", func() {
				_, err := workloads.Patch(ctx, obj.GetName(), types.MergePatchType,
					[]byte(`{"spec":{"taskManager":{"replicas":3}}}`), metav1.PatchOptions{})
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				waitForAssignment(destination, 3)
			})
		})

		ginkgo.It("keeps a FlinkDeployment on its assigned cluster after scaling down", func(ctx context.Context) {
			obj := &unstructured.Unstructured{}
			gomega.Expect(yaml.Unmarshal([]byte(flinkDeploymentCRYAML), obj)).To(gomega.Succeed())
			obj.SetNamespace(testNamespace)
			obj.SetName(fmt.Sprintf("flink-scale-down-%s", rand.String(RandomStrLength)))
			gomega.Expect(unstructured.SetNestedField(obj.Object, int64(3), "spec", "taskManager", "replicas")).To(gomega.Succeed())

			gvr := obj.GroupVersionKind().GroupVersion().WithResource("flinkdeployments")
			workloads := dynamicClient.Resource(gvr).Namespace(testNamespace)
			bindings := karmadaClient.WorkV1alpha2().ResourceBindings(testNamespace)
			bindingName := names.GenerateBindingName(obj.GetKind(), obj.GetName())
			var assignedCluster string
			waitForAssignment := func(taskManagers int32) {
				gomega.Eventually(func(g gomega.Gomega) {
					binding, err := bindings.Get(ctx, bindingName, metav1.GetOptions{})
					g.Expect(err).NotTo(gomega.HaveOccurred())
					g.Expect(meta.IsStatusConditionTrue(binding.Status.Conditions, workv1alpha2.Scheduled)).To(gomega.BeTrue())
					g.Expect(binding.Spec.Clusters).To(gomega.HaveLen(1))
					assignment := binding.Spec.Clusters[0]
					g.Expect(assignment.Components).To(gomega.ConsistOf(
						workv1alpha2.TargetComponent{Name: "jobmanager", Replicas: 1},
						workv1alpha2.TargetComponent{Name: "taskmanager", Replicas: taskManagers},
					))
					if assignedCluster == "" {
						assignedCluster = assignment.Name
					} else {
						g.Expect(assignment.Name).To(gomega.Equal(assignedCluster))
					}
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
			}

			ginkgo.By("scheduling a FlinkDeployment with three TaskManagers", func() {
				policy := testhelper.NewPropagationPolicy(testNamespace, obj.GetName(), []policyv1alpha1.ResourceSelector{{
					APIVersion: obj.GetAPIVersion(),
					Kind:       obj.GetKind(),
					Name:       obj.GetName(),
				}}, policyv1alpha1.Placement{
					ClusterAffinity: &policyv1alpha1.ClusterAffinity{ClusterNames: framework.ClusterNames()},
					SpreadConstraints: []policyv1alpha1.SpreadConstraint{{
						SpreadByField: policyv1alpha1.SpreadByFieldCluster,
						MinGroups:     1,
						MaxGroups:     1,
					}},
					ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
						ReplicaSchedulingType:     policyv1alpha1.ReplicaSchedulingTypeDivided,
						ReplicaDivisionPreference: policyv1alpha1.ReplicaDivisionPreferenceAggregated,
					},
				})
				framework.CreatePropagationPolicy(karmadaClient, policy)
				ginkgo.DeferCleanup(framework.RemovePropagationPolicy, karmadaClient, policy.Namespace, policy.Name)
				_, err := workloads.Create(ctx, obj, metav1.CreateOptions{})
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				ginkgo.DeferCleanup(workloads.Delete, obj.GetName(), metav1.DeleteOptions{})
				waitForAssignment(3)
			})

			ginkgo.By("scaling down to one TaskManager without changing the assigned cluster", func() {
				_, err := workloads.Patch(ctx, obj.GetName(), types.MergePatchType,
					[]byte(`{"spec":{"taskManager":{"replicas":1}}}`), metav1.PatchOptions{})
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				waitForAssignment(1)
			})
		})
	})

	ginkgo.Context("VolcanoJob scheduling", func() {
		var (
			volcanoJobCRD       apiextensionsv1.CustomResourceDefinition
			volcanoJobNamespace string
			volcanoJobName      string
			volcanoJobObj       *unstructured.Unstructured
			volcanoJobGVR       schema.GroupVersionResource
		)

		ginkgo.BeforeEach(func() {
			ginkgo.By("create VolcanoJob CRD on karmada control plane", func() {
				err := yaml.Unmarshal([]byte(volcanoJobCRDYAML), &volcanoJobCRD)
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())

				framework.CreateCRD(dynamicClient, &volcanoJobCRD)
				ginkgo.DeferCleanup(func() {
					framework.RemoveCRD(dynamicClient, volcanoJobCRD.Name)
				})
			})
		})

		ginkgo.BeforeEach(func() {
			ginkgo.By("propagate VolcanoJob CRD to all clusters", func() {
				cpp := testhelper.NewClusterPropagationPolicy("volcano-job-cpp", []policyv1alpha1.ResourceSelector{
					{
						APIVersion: volcanoJobCRD.APIVersion,
						Kind:       volcanoJobCRD.Kind,
						Name:       volcanoJobCRD.Name,
					},
				}, policyv1alpha1.Placement{
					ClusterAffinity: &policyv1alpha1.ClusterAffinity{
						ClusterNames: framework.ClusterNames(),
					},
				})

				framework.CreateClusterPropagationPolicy(karmadaClient, cpp)
				framework.WaitCRDPresentOnClusters(karmadaClient, framework.ClusterNames(),
					fmt.Sprintf("%s/%s", volcanoJobCRD.Spec.Group, "v1alpha1"), volcanoJobCRD.Spec.Names.Kind)
				ginkgo.DeferCleanup(func() {
					framework.RemoveClusterPropagationPolicy(karmadaClient, cpp.Name)
				})
			})
		})

		ginkgo.It("base case: propagate VolcanoJob to one cluster", func() {
			volcanoJobNamespace = testNamespace
			volcanoJobName = fmt.Sprintf("volcanojob-%s", rand.String(RandomStrLength))

			ginkgo.By("create VolcanoJob on karmada control plane", func() {
				volcanoJobObj = &unstructured.Unstructured{}
				err := yaml.Unmarshal([]byte(volcanoJobCRYAML), volcanoJobObj)
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())

				volcanoJobObj.SetNamespace(volcanoJobNamespace)
				volcanoJobObj.SetName(volcanoJobName)

				volcanoJobGVR = schema.GroupVersionResource{
					Group:    volcanoJobObj.GroupVersionKind().Group,
					Version:  volcanoJobObj.GroupVersionKind().Version,
					Resource: "jobs",
				}

				_, err = dynamicClient.Resource(volcanoJobGVR).Namespace(volcanoJobNamespace).
					Create(context.Background(), volcanoJobObj, metav1.CreateOptions{})
				gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
				ginkgo.DeferCleanup(func() {
					err := dynamicClient.Resource(volcanoJobGVR).Namespace(volcanoJobNamespace).
						Delete(context.Background(), volcanoJobName, metav1.DeleteOptions{})
					gomega.Expect(err).ShouldNot(gomega.HaveOccurred())
				})
			})

			ginkgo.By("propagate VolcanoJob resource to one cluster", func() {
				pp := testhelper.NewPropagationPolicy(volcanoJobNamespace, volcanoJobName, []policyv1alpha1.ResourceSelector{
					{
						APIVersion: volcanoJobObj.GetAPIVersion(),
						Kind:       volcanoJobObj.GetKind(),
						Name:       volcanoJobObj.GetName(),
					},
				}, policyv1alpha1.Placement{
					ClusterAffinity: &policyv1alpha1.ClusterAffinity{
						ClusterNames: framework.ClusterNames(),
					},
					SpreadConstraints: []policyv1alpha1.SpreadConstraint{
						{
							SpreadByField: policyv1alpha1.SpreadByFieldCluster,
							MaxGroups:     1,
							MinGroups:     1,
						},
					},
					ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
						ReplicaSchedulingType:     policyv1alpha1.ReplicaSchedulingTypeDivided,
						ReplicaDivisionPreference: policyv1alpha1.ReplicaDivisionPreferenceAggregated,
					},
				})
				framework.CreatePropagationPolicy(karmadaClient, pp)
				ginkgo.DeferCleanup(func() {
					framework.RemovePropagationPolicy(karmadaClient, pp.Namespace, pp.Name)
				})
			})

			bindingName := names.GenerateBindingName(volcanoJobObj.GetKind(), volcanoJobObj.GetName())

			ginkgo.By("verify ResourceBinding components field", func() {
				var resourceBinding *workv1alpha2.ResourceBinding
				var err error

				// Wait for ResourceBinding to be created and components field to be populated
				gomega.Eventually(func(g gomega.Gomega) {
					resourceBinding, err = karmadaClient.WorkV1alpha2().ResourceBindings(volcanoJobNamespace).
						Get(context.Background(), bindingName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred())
					g.Expect(resourceBinding).ShouldNot(gomega.BeNil())
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())

				// Ensure components field exists and has the expected number of components
				gomega.Expect(resourceBinding.Spec.Components).ShouldNot(gomega.BeNil())
				gomega.Expect(resourceBinding.Spec.Components).Should(gomega.HaveLen(2), "components should have exactly 2 items")
				// Find both components
				jobNginx1Component := findComponent(resourceBinding.Spec.Components, "job-nginx1")
				jobNginx2Component := findComponent(resourceBinding.Spec.Components, "job-nginx2")
				gomega.Expect(jobNginx1Component).ShouldNot(gomega.BeNil(), "job-nginx1 component should exist")
				gomega.Expect(jobNginx2Component).ShouldNot(gomega.BeNil(), "job-nginx2 component should exist")
				// Verify the detailed content of components (including ReplicaRequirements and resource values)
				verifyComponentResources(jobNginx1Component, 1, "200m", "100Mi")
				verifyComponentResources(jobNginx2Component, 2, "100m", "100Mi")
			})

			var targetClusterName string
			ginkgo.By("verify ResourceBinding scheduling result", func() {
				var resourceBinding *workv1alpha2.ResourceBinding
				var err error
				// Wait for ResourceBinding to be scheduled (check Scheduled condition)
				gomega.Eventually(func(g gomega.Gomega) (bool, error) {
					resourceBinding, err = karmadaClient.WorkV1alpha2().ResourceBindings(volcanoJobNamespace).
						Get(context.Background(), bindingName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred())
					return meta.IsStatusConditionTrue(resourceBinding.Status.Conditions, workv1alpha2.Scheduled), nil
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Equal(true))

				// Verify scheduling result: exactly one cluster
				gomega.Expect(resourceBinding.Spec.Clusters).Should(gomega.HaveLen(1))
				targetClusterName = resourceBinding.Spec.Clusters[0].Name
				gomega.Expect(targetClusterName).ShouldNot(gomega.BeEmpty())
			})

			ginkgo.By("wait for VolcanoJob to be created on the scheduled cluster", func() {
				// Verify VolcanoJob is propagated to the scheduled cluster
				clusterDynamicClient := framework.GetClusterDynamicClient(targetClusterName)
				gomega.Expect(clusterDynamicClient).ShouldNot(gomega.BeNil())

				gomega.Eventually(func(g gomega.Gomega) {
					_, err := clusterDynamicClient.Resource(volcanoJobGVR).Namespace(volcanoJobNamespace).
						Get(context.Background(), volcanoJobName, metav1.GetOptions{})
					g.Expect(err).ShouldNot(gomega.HaveOccurred(), "VolcanoJob should be present on cluster %s", targetClusterName)
				}, framework.PollTimeout, framework.PollInterval).Should(gomega.Succeed())
			})
		})
	})

})
