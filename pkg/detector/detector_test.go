/*
Copyright 2023 The Karmada Authors.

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

package detector

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/tools/record"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	configv1alpha1 "github.com/karmada-io/karmada/pkg/apis/config/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/features"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/fedinformer"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/genericmanager"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/keys"
)

func BenchmarkEventFilterNoSkipNameSpaces(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = nil
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "benchmark",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}

func BenchmarkEventFilterNoMatchSkipNameSpaces(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^benchmark-.*$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "benchmark",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}

func BenchmarkEventFilterNoWildcards(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^benchmark$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "benchmark-1",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}

func BenchmarkEventFilterPrefixMatchSkipNameSpaces(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^benchmark-.*$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "benchmark-1",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}
func BenchmarkEventFilterSuffixMatchSkipNameSpaces(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^.*-benchmark$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "example-benchmark",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}

func BenchmarkEventFilterMultiSkipNameSpaces(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^.*-benchmark$"), regexp.MustCompile("^benchmark-.*$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata": map[string]any{
					"name":      "demo-deployment",
					"namespace": "benchmark-1",
				},
				"spec": map[string]any{
					"replicas": 2,
				},
			},
		})
	}
}

func BenchmarkEventFilterExtensionApiserverAuthentication(b *testing.B) {
	dt := &ResourceDetector{}
	dt.SkippedPropagatingNamespaces = append(dt.SkippedPropagatingNamespaces, regexp.MustCompile("^kube-.*$"))
	for b.Loop() {
		dt.EventFilter(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "v1",
				"kind":       "ConfigMap",
				"metadata": map[string]any{
					"name":      "extension-apiserver-authentication",
					"namespace": "kube-system",
				},
			},
		})
	}
}

func TestGVRDisabled(t *testing.T) {
	tests := []struct {
		name     string
		gvr      schema.GroupVersionResource
		config   *util.SkippedResourceConfig
		expected bool
	}{
		{
			name:     "GVR not disabled",
			gvr:      schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"},
			config:   &util.SkippedResourceConfig{},
			expected: false,
		},
		{
			name:     "GVR disabled by group",
			gvr:      schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"},
			config:   &util.SkippedResourceConfig{Groups: map[string]struct{}{"apps": {}}},
			expected: true,
		},
		{
			name:     "GVR disabled by group version",
			gvr:      schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"},
			config:   &util.SkippedResourceConfig{GroupVersions: map[schema.GroupVersion]struct{}{{Group: "apps", Version: "v1"}: {}}},
			expected: true,
		},
		{
			name:     "SkippedResourceConfig is nil",
			gvr:      schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"},
			config:   nil,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &ResourceDetector{
				SkippedResourceConfig: tt.config,
				RESTMapper:            &mockRESTMapper{},
			}
			result := d.gvrDisabled(tt.gvr)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func TestNeedLeaderElection(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{
			name: "NeedLeaderElection always returns true",
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &ResourceDetector{}
			got := d.NeedLeaderElection()
			assert.Equal(t, tt.want, got, "NeedLeaderElection() = %v, want %v", got, tt.want)
		})
	}
}

func TestEventFilter(t *testing.T) {
	tests := []struct {
		name                         string
		obj                          *unstructured.Unstructured
		skippedPropagatingNamespaces []*regexp.Regexp
		expected                     bool
	}{
		{
			name: "object in karmada-system namespace",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Pod",
					"metadata": map[string]any{
						"namespace": "karmada-system",
						"name":      "test-obj",
					},
				},
			},
			expected: false,
		},
		{
			name: "object in karmada-cluster namespace",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Pod",
					"metadata": map[string]any{
						"namespace": "karmada-cluster",
						"name":      "test-obj",
					},
				},
			},
			expected: false,
		},
		{
			name: "object in karmada-es-* namespace",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Pod",
					"metadata": map[string]any{
						"namespace": "karmada-es-test",
						"name":      "test-obj",
					},
				},
			},
			expected: false,
		},
		{
			name: "object in skipped namespace",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Pod",
					"metadata": map[string]any{
						"namespace": "kube-system",
						"name":      "test-obj",
					},
				},
			},
			skippedPropagatingNamespaces: []*regexp.Regexp{regexp.MustCompile("kube-.*")},
			expected:                     false,
		},
		{
			name: "object in non-skipped namespace",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Pod",
					"metadata": map[string]any{
						"namespace": "default",
						"name":      "test-obj",
					},
				},
			},
			expected: true,
		},
		{
			name: "extension-apiserver-authentication configmap in kube-system",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "ConfigMap",
					"metadata": map[string]any{
						"namespace": "kube-system",
						"name":      "extension-apiserver-authentication",
					},
				},
			},
			expected: false,
		},
		{
			name: "cluster-scoped resource",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Node",
					"metadata": map[string]any{
						"name": "test-node",
					},
				},
			},
			expected: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &ResourceDetector{
				SkippedPropagatingNamespaces: tt.skippedPropagatingNamespaces,
			}
			result := d.EventFilter(tt.obj)
			assert.Equal(t, tt.expected, result, "For test case: %s", tt.name)
		})
	}
}

func TestOnAdd(t *testing.T) {
	tests := []struct {
		name            string
		obj             any
		expectedEnqueue bool
		isInInitialList bool
	}{
		{
			name: "valid unstructured object",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			expectedEnqueue: true,
		},
		{
			name: "valid unstructured object, with low priority",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			expectedEnqueue: true,
			isInInitialList: true,
		},
		{
			name: "invalid unstructured object",
			obj: &unstructured.Unstructured{
				Object: map[string]any{},
			},
			expectedEnqueue: true, // The function doesn't check for validity, so it will still enqueue
		},
		{
			name:            "non-runtime object",
			obj:             "not a runtime.Object",
			expectedEnqueue: false,
		},
		{
			name: "core v1 object",
			obj: &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod",
					Namespace: "default",
				},
			},
			expectedEnqueue: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockProcessor := &mockAsyncWorker{}
			d := &ResourceDetector{
				Processor: mockProcessor,
			}
			d.OnAdd(tt.obj, tt.isInInitialList)
			if tt.expectedEnqueue {
				assert.Equal(t, 1, mockProcessor.enqueueCount, "Object should be enqueued")
				assert.IsType(t, ResourceItem{}, mockProcessor.lastEnqueued, "Enqueued item should be of type ResourceItem")
				enqueued := mockProcessor.lastEnqueued.(ResourceItem)
				assert.Equal(t, tt.obj, enqueued.Obj, "Enqueued object should match the input object")
			} else {
				assert.Equal(t, 0, mockProcessor.enqueueCount, "Object should not be enqueued")
			}
		})
	}
}

func TestOnUpdate(t *testing.T) {
	tests := []struct {
		name                      string
		oldObj                    any
		newObj                    any
		expectedEnqueue           bool
		expectToUnstructuredError bool
	}{
		{
			name: "valid update with changes",
			oldObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
					"spec": map[string]any{
						"replicas": int64(1),
					},
				},
			},
			newObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
					"spec": map[string]any{
						"replicas": int64(2),
					},
				},
			},
			expectedEnqueue: true,
		},
		{
			name: "update without changes",
			oldObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
					"spec": map[string]any{
						"replicas": int64(1),
					},
				},
			},
			newObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
					"spec": map[string]any{
						"replicas": int64(1),
					},
				},
			},
			expectedEnqueue: false,
		},
		{
			name:            "invalid object",
			oldObj:          "not a runtime.Object",
			newObj:          "not a runtime.Object",
			expectedEnqueue: false,
		},
		{
			name: "change by Karmada",
			oldObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			newObj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"annotations": map[string]any{
							util.PolicyPlacementAnnotation: "test",
						},
					},
				},
			},
			expectedEnqueue: true,
		},
		{
			name: "core v1 object",
			oldObj: &corev1.Pod{
				TypeMeta: metav1.TypeMeta{
					Kind:       "Pod",
					APIVersion: corev1.SchemeGroupVersion.String(),
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod",
					Namespace: "default",
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "container1"}},
				},
			},
			newObj: &corev1.Pod{
				TypeMeta: metav1.TypeMeta{
					Kind:       "Pod",
					APIVersion: corev1.SchemeGroupVersion.String(),
				},
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod",
					Namespace: "default",
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{Name: "container1"}, {Name: "container2"}},
				},
			},
			expectedEnqueue: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockProcessor := &mockAsyncWorker{}
			d := &ResourceDetector{
				Processor: mockProcessor,
			}

			d.OnUpdate(tt.oldObj, tt.newObj)

			if tt.expectedEnqueue {
				assert.Equal(t, 1, mockProcessor.enqueueCount, "Object should be enqueued")
				assert.IsType(t, ResourceItem{}, mockProcessor.lastEnqueued, "Enqueued item should be of type ResourceItem")
				enqueued := mockProcessor.lastEnqueued.(ResourceItem)
				assert.Equal(t, tt.newObj, enqueued.Obj, "Enqueued object should match the new object")
			} else {
				assert.Equal(t, 0, mockProcessor.enqueueCount, "Object should not be enqueued")
			}
		})
	}
}

func TestOnDelete(t *testing.T) {
	tests := []struct {
		name            string
		obj             runtime.Object
		expectedEnqueue bool
	}{
		{
			name: "valid object",
			obj: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			expectedEnqueue: true,
		},
		{
			name: "invalid object",
			obj: &unstructured.Unstructured{
				Object: map[string]any{},
			},
			expectedEnqueue: true, // The function doesn't check for validity, so it will still enqueue
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockProcessor := &mockAsyncWorker{}
			d := &ResourceDetector{
				Processor: mockProcessor,
			}

			d.OnDelete(tt.obj)

			if tt.expectedEnqueue {
				assert.Equal(t, 1, mockProcessor.enqueueCount, "Object should be enqueued")
			} else {
				assert.Equal(t, 0, mockProcessor.enqueueCount, "Object should not be enqueued")
			}
		})
	}
}

func TestLookForMatchedPolicy(t *testing.T) {
	tests := []struct {
		name           string
		object         *unstructured.Unstructured
		policies       []client.Object
		expectedPolicy *policyv1alpha1.PropagationPolicy
	}{
		{
			name: "matching policy found",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			policies: []client.Object{
				&policyv1alpha1.PropagationPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "policy-1",
						Namespace: "default",
					},
					Spec: policyv1alpha1.PropagationSpec{
						ResourceSelectors: []policyv1alpha1.ResourceSelector{
							{
								APIVersion: "apps/v1",
								Kind:       "Deployment",
							},
						},
					},
				},
			},
			expectedPolicy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "policy-1",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					ResourceSelectors: []policyv1alpha1.ResourceSelector{
						{
							APIVersion: "apps/v1",
							Kind:       "Deployment",
						},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := setupTestScheme()
			fakeClient := dynamicfake.NewSimpleDynamicClient(scheme)

			d := &ResourceDetector{
				DynamicClient: fakeClient,
				Client:        fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.policies...).Build(),
			}

			objectKey := keys.ClusterWideKey{
				Name:      tt.object.GetName(),
				Namespace: tt.object.GetNamespace(),
				Kind:      tt.object.GetKind(),
			}

			policy, err := d.LookForMatchedPolicy(tt.object, objectKey)

			if err != nil {
				t.Errorf("LookForMatchedPolicy returned an error: %v", err)
			}

			fmt.Printf("Returned policy: %+v\n", policy)

			if tt.expectedPolicy == nil {
				assert.Nil(t, policy)
			} else {
				assert.NotNil(t, policy)
				if policy != nil {
					assert.Equal(t, tt.expectedPolicy.Name, policy.Name)
					assert.Equal(t, tt.expectedPolicy.Namespace, policy.Namespace)
				}
			}
		})
	}
}

func TestLookForMatchedClusterPolicy(t *testing.T) {
	tests := []struct {
		name           string
		object         *unstructured.Unstructured
		policies       []client.Object
		expectedPolicy *policyv1alpha1.ClusterPropagationPolicy
	}{
		{
			name: "matching cluster policy found",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
					},
				},
			},
			policies: []client.Object{
				&policyv1alpha1.ClusterPropagationPolicy{
					ObjectMeta: metav1.ObjectMeta{
						Name: "cluster-policy-1",
					},
					Spec: policyv1alpha1.PropagationSpec{
						ResourceSelectors: []policyv1alpha1.ResourceSelector{
							{
								APIVersion: "apps/v1",
								Kind:       "Deployment",
							},
						},
					},
				},
			},
			expectedPolicy: &policyv1alpha1.ClusterPropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "cluster-policy-1",
				},
				Spec: policyv1alpha1.PropagationSpec{
					ResourceSelectors: []policyv1alpha1.ResourceSelector{
						{
							APIVersion: "apps/v1",
							Kind:       "Deployment",
						},
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := setupTestScheme()
			fakeClient := dynamicfake.NewSimpleDynamicClient(scheme)

			d := &ResourceDetector{
				DynamicClient: fakeClient,
				Client:        fake.NewClientBuilder().WithScheme(scheme).WithObjects(tt.policies...).Build(),
			}

			objectKey := keys.ClusterWideKey{
				Name:      tt.object.GetName(),
				Namespace: tt.object.GetNamespace(),
				Kind:      tt.object.GetKind(),
			}

			policy, err := d.LookForMatchedClusterPolicy(tt.object, objectKey)

			if err != nil {
				t.Errorf("LookForMatchedClusterPolicy returned an error: %v", err)
			}

			fmt.Printf("Returned cluster policy: %+v\n", policy)

			if tt.expectedPolicy == nil {
				assert.Nil(t, policy)
			} else {
				assert.NotNil(t, policy)
				if policy != nil {
					assert.Equal(t, tt.expectedPolicy.Name, policy.Name)
				}
			}
		})
	}
}

func verifyWorkloadAffinity(t *testing.T, object *unstructured.Unstructured, policySpec *policyv1alpha1.PropagationSpec, bindingSpec *workv1alpha2.ResourceBindingSpec) {
	if policySpec.Placement.WorkloadAffinity == nil {
		assert.Nil(t, bindingSpec.WorkloadAffinityGroups)
		return
	}

	expectedAffinityGroup := ""
	if affinityTerm := policySpec.Placement.WorkloadAffinity.Affinity; affinityTerm != nil {
		if affinityValue, ok := object.GetLabels()[affinityTerm.GroupByLabelKey]; ok {
			expectedAffinityGroup = fmt.Sprintf("%s=%s", affinityTerm.GroupByLabelKey, affinityValue)
		}
	}

	expectedAntiAffinityGroup := ""
	if antiAffinityTerm := policySpec.Placement.WorkloadAffinity.AntiAffinity; antiAffinityTerm != nil {
		if antiAffinityValue, ok := object.GetLabels()[antiAffinityTerm.GroupByLabelKey]; ok {
			expectedAntiAffinityGroup = fmt.Sprintf("%s=%s", antiAffinityTerm.GroupByLabelKey, antiAffinityValue)
		}
	}

	if expectedAffinityGroup == "" && expectedAntiAffinityGroup == "" {
		assert.Nil(t, bindingSpec.WorkloadAffinityGroups)
		return
	}

	assert.NotNil(t, bindingSpec.WorkloadAffinityGroups)
	assert.Equal(t, expectedAffinityGroup, bindingSpec.WorkloadAffinityGroups.AffinityGroup)
	assert.Equal(t, expectedAntiAffinityGroup, bindingSpec.WorkloadAffinityGroups.AntiAffinityGroup)
}

func TestApplyPolicy(t *testing.T) {
	tests := []struct {
		name                    string
		object                  *unstructured.Unstructured
		policy                  *policyv1alpha1.PropagationPolicy
		resourceChangeByKarmada bool
		expectError             bool
		enableWorkloadAffinity  bool
	}{
		{
			name: "basic apply policy",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
					},
				},
			},
			policy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  false,
		},
		{
			name: "both affinity and antiAffinity label exists",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
						"labels": map[string]any{
							"affinityKey":     "affinityValue",
							"antiAffinityKey": "antiAffinityValue",
						},
					},
				},
			},
			policy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					Placement: policyv1alpha1.Placement{
						WorkloadAffinity: &policyv1alpha1.WorkloadAffinity{
							Affinity:     &policyv1alpha1.WorkloadAffinityTerm{GroupByLabelKey: "affinityKey"},
							AntiAffinity: &policyv1alpha1.WorkloadAntiAffinityTerm{GroupByLabelKey: "antiAffinityKey"},
						},
					},
				},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  true,
		},
		{
			name: "Only Affinity rule and label exists",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
						"labels": map[string]any{
							"affinityKey": "affinityValue",
						},
					},
				},
			},
			policy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					Placement: policyv1alpha1.Placement{
						WorkloadAffinity: &policyv1alpha1.WorkloadAffinity{
							Affinity: &policyv1alpha1.WorkloadAffinityTerm{GroupByLabelKey: "affinityKey"},
						},
					},
				},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  true,
		},
		{
			name: "Only Anti Affinity rule and label exists",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
						"labels": map[string]any{
							"antiAffinityKey": "antiAffinityValue",
						},
					},
				},
			},
			policy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					Placement: policyv1alpha1.Placement{
						WorkloadAffinity: &policyv1alpha1.WorkloadAffinity{
							AntiAffinity: &policyv1alpha1.WorkloadAntiAffinityTerm{GroupByLabelKey: "antiAffinityKey"},
						},
					},
				},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  true,
		},
		{
			name: "Affinity/AntiAffinity rule exists but label missing",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
					},
				},
			},
			policy: &policyv1alpha1.PropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					Placement: policyv1alpha1.Placement{
						WorkloadAffinity: &policyv1alpha1.WorkloadAffinity{
							Affinity:     &policyv1alpha1.WorkloadAffinityTerm{GroupByLabelKey: "affinityKey"},
							AntiAffinity: &policyv1alpha1.WorkloadAntiAffinityTerm{GroupByLabelKey: "antiAffinityKey"},
						},
					},
				},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := setupTestScheme()
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithRuntimeObjects(tt.object).Build()
			fakeRecorder := record.NewFakeRecorder(10)
			fakeDynamicClient := dynamicfake.NewSimpleDynamicClient(scheme)

			d := &ResourceDetector{
				Client:              fakeClient,
				DynamicClient:       fakeDynamicClient,
				EventRecorder:       fakeRecorder,
				ResourceInterpreter: &mockResourceInterpreter{},
				RESTMapper:          &mockRESTMapper{},
			}

			if err := features.FeatureGate.Set(fmt.Sprintf("%s=%v", features.WorkloadAffinity, tt.enableWorkloadAffinity)); err != nil {
				t.Fatalf("Failed to set feature gate %s to %v: %v", features.WorkloadAffinity, tt.enableWorkloadAffinity, err)
			}

			err := d.ApplyPolicy(tt.object, keys.ClusterWideKey{}, tt.resourceChangeByKarmada, tt.policy)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)

				// Verify that the ResourceBinding was created
				binding := &workv1alpha2.ResourceBinding{}
				err = fakeClient.Get(context.TODO(), client.ObjectKey{
					Namespace: tt.object.GetNamespace(),
					Name:      tt.object.GetName() + "-" + strings.ToLower(tt.object.GetKind()),
				}, binding)
				assert.NoError(t, err)
				assert.Equal(t, tt.object.GetName(), binding.Spec.Resource.Name)

				verifyWorkloadAffinity(t, tt.object, &tt.policy.Spec, &binding.Spec)
			}
		})
	}
}
func TestApplyClusterPolicy(t *testing.T) {
	tests := []struct {
		name                    string
		object                  *unstructured.Unstructured
		policy                  *policyv1alpha1.ClusterPropagationPolicy
		resourceChangeByKarmada bool
		expectError             bool
		enableWorkloadAffinity  bool
	}{
		{
			name: "apply cluster policy for namespaced resource",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
					},
				},
			},
			policy: &policyv1alpha1.ClusterPropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-cluster-policy",
				},
				Spec: policyv1alpha1.PropagationSpec{},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  false,
		},
		{
			name: "apply cluster policy for cluster-scoped resource",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "rbac.authorization.k8s.io/v1",
					"kind":       "ClusterRole",
					"metadata": map[string]any{
						"name": "test-cluster-role",
						"uid":  "test-uid",
					},
				},
			},
			policy: &policyv1alpha1.ClusterPropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-cluster-policy",
				},
				Spec: policyv1alpha1.PropagationSpec{},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  false,
		},
		{
			name: "both affinity and antiAffinity label exists",
			object: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
						"labels": map[string]any{
							"affinityKey":     "affinityValue",
							"antiAffinityKey": "antiAffinityValue",
						},
					},
				},
			},
			policy: &policyv1alpha1.ClusterPropagationPolicy{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-policy",
					Namespace: "default",
				},
				Spec: policyv1alpha1.PropagationSpec{
					Placement: policyv1alpha1.Placement{
						WorkloadAffinity: &policyv1alpha1.WorkloadAffinity{
							Affinity:     &policyv1alpha1.WorkloadAffinityTerm{GroupByLabelKey: "affinityKey"},
							AntiAffinity: &policyv1alpha1.WorkloadAntiAffinityTerm{GroupByLabelKey: "antiAffinityKey"},
						},
					},
				},
			},
			resourceChangeByKarmada: false,
			expectError:             false,
			enableWorkloadAffinity:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := setupTestScheme()
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
			fakeRecorder := record.NewFakeRecorder(10)
			fakeDynamicClient := dynamicfake.NewSimpleDynamicClient(scheme)

			d := &ResourceDetector{
				Client:              fakeClient,
				DynamicClient:       fakeDynamicClient,
				EventRecorder:       fakeRecorder,
				ResourceInterpreter: &mockResourceInterpreter{},
				RESTMapper:          &mockRESTMapper{},
			}

			if err := features.FeatureGate.Set(fmt.Sprintf("%s=%v", features.WorkloadAffinity, tt.enableWorkloadAffinity)); err != nil {
				t.Fatalf("Failed to set feature gate %s to %v: %v", features.WorkloadAffinity, tt.enableWorkloadAffinity, err)
			}

			err := d.ApplyClusterPolicy(tt.object, keys.ClusterWideKey{}, tt.resourceChangeByKarmada, tt.policy)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)

				// Check if ResourceBinding or ClusterResourceBinding was created
				if tt.object.GetNamespace() != "" {
					binding := &workv1alpha2.ResourceBinding{}
					err = fakeClient.Get(context.TODO(), client.ObjectKey{
						Namespace: tt.object.GetNamespace(),
						Name:      tt.object.GetName() + "-" + strings.ToLower(tt.object.GetKind()),
					}, binding)
					assert.NoError(t, err)
					assert.Equal(t, tt.object.GetName(), binding.Spec.Resource.Name)
					verifyWorkloadAffinity(t, tt.object, &tt.policy.Spec, &binding.Spec)
				} else {
					binding := &workv1alpha2.ClusterResourceBinding{}
					err = fakeClient.Get(context.TODO(), client.ObjectKey{
						Name: tt.object.GetName() + "-" + strings.ToLower(tt.object.GetKind()),
					}, binding)
					assert.NoError(t, err)
					assert.Equal(t, tt.object.GetName(), binding.Spec.Resource.Name)
				}
			}
		})
	}
}

func TestBuildResourceBindingWithSchedulePriorityPreemptionPolicy(t *testing.T) {
	originalFeatureGate := features.FeatureGate.DeepCopy()
	t.Cleanup(func() {
		features.FeatureGate = originalFeatureGate
	})

	preemptLowerPriority := corev1.PreemptLowerPriority
	preemptNever := corev1.PreemptNever
	unknownPreemptionPolicy := corev1.PreemptionPolicy("Unknown")
	wantPreemptLowerPriority := workv1alpha2.PreemptLowerPriority

	tests := []struct {
		name                           string
		priorityBasedSchedulingEnabled bool
		preemptiveSchedulingEnabled    bool
		priorityClassPreemptionPolicy  *corev1.PreemptionPolicy
		priorityClassExists            bool
		wantSchedulePriority           bool
		wantBindingPreemptionPolicy    *workv1alpha2.PreemptionPolicy
		wantErr                        bool
	}{
		{
			name:                           "API-defaulted or explicit preempt lower priority maps when both feature gates are enabled",
			priorityBasedSchedulingEnabled: true,
			preemptiveSchedulingEnabled:    true,
			priorityClassPreemptionPolicy:  &preemptLowerPriority,
			priorityClassExists:            true,
			wantSchedulePriority:           true,
			wantBindingPreemptionPolicy:    &wantPreemptLowerPriority,
		},
		{
			name:                           "never leaves binding preemption policy unset",
			priorityBasedSchedulingEnabled: true,
			preemptiveSchedulingEnabled:    true,
			priorityClassPreemptionPolicy:  &preemptNever,
			priorityClassExists:            true,
			wantSchedulePriority:           true,
		},
		{
			name:                           "nil priority class preemption policy leaves binding policy unset",
			priorityBasedSchedulingEnabled: true,
			preemptiveSchedulingEnabled:    true,
			priorityClassExists:            true,
			wantSchedulePriority:           true,
		},
		{
			name:                           "unknown priority class preemption policy leaves binding policy unset",
			priorityBasedSchedulingEnabled: true,
			preemptiveSchedulingEnabled:    true,
			priorityClassPreemptionPolicy:  &unknownPreemptionPolicy,
			priorityClassExists:            true,
			wantSchedulePriority:           true,
		},
		{
			name:                           "disabled preemptive scheduling leaves binding policy unset",
			priorityBasedSchedulingEnabled: true,
			priorityClassPreemptionPolicy:  &preemptLowerPriority,
			priorityClassExists:            true,
			wantSchedulePriority:           true,
		},
		{
			name:                          "disabled priority based scheduling leaves schedule priority unset",
			preemptiveSchedulingEnabled:   true,
			priorityClassPreemptionPolicy: &preemptLowerPriority,
			priorityClassExists:           true,
		},
		{
			name:                           "missing priority class returns an error",
			priorityBasedSchedulingEnabled: true,
			preemptiveSchedulingEnabled:    true,
			wantErr:                        true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := features.FeatureGate.Set(fmt.Sprintf("%s=%t,%s=%t",
				features.PriorityBasedScheduling,
				test.priorityBasedSchedulingEnabled,
				features.PriorityBasedPreemptiveScheduling,
				test.preemptiveSchedulingEnabled,
			)); err != nil {
				t.Fatalf("failed to set feature gates: %v", err)
			}

			const priorityClassName = "high-priority"
			scheme := setupTestScheme()
			clientBuilder := fake.NewClientBuilder().WithScheme(scheme)
			if test.priorityClassExists {
				clientBuilder = clientBuilder.WithObjects(&schedulingv1.PriorityClass{
					ObjectMeta:       metav1.ObjectMeta{Name: priorityClassName},
					Value:            1000,
					PreemptionPolicy: test.priorityClassPreemptionPolicy,
				})
			}

			detector := &ResourceDetector{
				Client:              clientBuilder.Build(),
				EventRecorder:       record.NewFakeRecorder(10),
				ResourceInterpreter: &mockResourceInterpreter{},
			}
			object := &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "test-deployment",
						"namespace": "default",
						"uid":       "test-uid",
					},
				},
			}
			policySpec := &policyv1alpha1.PropagationSpec{
				SchedulePriority: &policyv1alpha1.SchedulePriority{
					PriorityClassSource: policyv1alpha1.KubePriorityClass,
					PriorityClassName:   priorityClassName,
				},
			}

			binding, err := detector.BuildResourceBinding(object, policySpec, "policy-id", metav1.ObjectMeta{}, func(_ metav1.Object, _ string, _ metav1.ObjectMeta) {})
			if test.wantErr {
				assert.Error(t, err)
				assert.Nil(t, binding)
				return
			}

			if !assert.NoError(t, err) || !assert.NotNil(t, binding) {
				return
			}
			if !test.wantSchedulePriority {
				assert.Nil(t, binding.Spec.SchedulePriority)
				return
			}

			if assert.NotNil(t, binding.Spec.SchedulePriority) {
				assert.Equal(t, int32(1000), binding.Spec.SchedulePriority.Priority)
				assert.Equal(t, test.wantBindingPreemptionPolicy, binding.Spec.SchedulePriority.PreemptionPolicy)
			}
		})
	}
}

func TestEnqueueResourceKeyWithActivationPref(t *testing.T) {
	testClusterWideKey := keys.ClusterWideKey{
		Group:     "foo",
		Version:   "foo",
		Kind:      "foo",
		Namespace: "foo",
		Name:      "foo",
	}
	tests := []struct {
		name string
		key  keys.ClusterWideKey
		pref policyv1alpha1.ActivationPreference
		want keys.ClusterWideKeyWithConfig
	}{
		{
			name: "lazy pp and resourceChangeByKarmada is true",
			key:  testClusterWideKey,
			pref: policyv1alpha1.LazyActivation,
			want: keys.ClusterWideKeyWithConfig{
				ClusterWideKey:          testClusterWideKey,
				ResourceChangeByKarmada: true,
			},
		},
		{
			name: "non-lazy ignores ResourceChangeByKarmada",
			key:  testClusterWideKey,
			pref: "",
			want: keys.ClusterWideKeyWithConfig{
				ClusterWideKey:          testClusterWideKey,
				ResourceChangeByKarmada: false,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			detector := ResourceDetector{
				Processor: util.NewAsyncWorker(util.Options{
					Name:    "resource detector",
					KeyFunc: ResourceItemKeyFunc,
					ReconcileFunc: func(key util.QueueKey) (err error) {
						defer cancel()
						defer func() {
							assert.NoError(t, err)
						}()
						clusterWideKeyWithConfig, ok := key.(keys.ClusterWideKeyWithConfig)
						if !ok {
							err = fmt.Errorf("invalid key")
							return err
						}
						if clusterWideKeyWithConfig != tt.want {
							err = fmt.Errorf("unexpected key. want:%+v, got:%+v", tt.want, clusterWideKeyWithConfig)
							return err
						}
						return nil
					},
				}),
			}
			detector.Processor.Run(ctx, 1)
			detector.enqueueResourceTemplateForPolicyChange(tt.key, tt.pref)
			<-ctx.Done()
		})
	}
}

func TestAddWaiting(t *testing.T) {
	d := &ResourceDetector{
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	key1 := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"}
	key2 := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "kube-system", Name: "another-deploy"}
	key3 := keys.ClusterWideKey{Group: "", Version: "v1", Kind: "ConfigMap", Namespace: "default", Name: "test-cm"}

	d.AddWaiting(key1)
	assert.Equal(t, 1, len(d.waitingObjects))
	assert.Equal(t, 1, len(d.waitingObjectsByGVK))
	assert.Contains(t, d.waitingObjects, key1)

	d.AddWaiting(key2)
	assert.Equal(t, 2, len(d.waitingObjects))
	assert.Equal(t, 1, len(d.waitingObjectsByGVK)) // same GVK bucket
	assert.Contains(t, d.waitingObjectsByGVK["apps/v1, Kind=Deployment"], key2)

	d.AddWaiting(key3)
	assert.Equal(t, 3, len(d.waitingObjects))
	assert.Equal(t, 2, len(d.waitingObjectsByGVK)) // new GVK bucket
	assert.Contains(t, d.waitingObjectsByGVK[key3.GroupVersionKind().String()], key3)
}

func TestRemoveWaiting(t *testing.T) {
	d := &ResourceDetector{
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	key1 := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"}
	key2 := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "kube-system", Name: "another-deploy"}
	key3 := keys.ClusterWideKey{Group: "", Version: "v1", Kind: "ConfigMap", Namespace: "default", Name: "test-cm"}

	d.AddWaiting(key1)
	d.AddWaiting(key2)
	d.AddWaiting(key3)

	d.RemoveWaiting(key1)
	assert.Equal(t, 2, len(d.waitingObjects))
	assert.NotContains(t, d.waitingObjects, key1)
	assert.NotContains(t, d.waitingObjectsByGVK["apps/v1, Kind=Deployment"], key1)
	// key2 still in the same GVK bucket
	assert.Contains(t, d.waitingObjectsByGVK["apps/v1, Kind=Deployment"], key2)

	d.RemoveWaiting(key2)
	assert.Equal(t, 1, len(d.waitingObjects))
	// GVK bucket should be empty and cleaned up
	assert.NotContains(t, d.waitingObjectsByGVK, "apps/v1, Kind=Deployment")

	d.RemoveWaiting(key3)
	assert.Equal(t, 0, len(d.waitingObjects))
	assert.NotContains(t, d.waitingObjectsByGVK, "v1, Kind=ConfigMap")
}

func TestIsWaiting(t *testing.T) {
	d := &ResourceDetector{
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	key := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"}
	assert.False(t, d.isWaiting(key))

	d.AddWaiting(key)
	assert.True(t, d.isWaiting(key))

	d.RemoveWaiting(key)
	assert.False(t, d.isWaiting(key))
}

func TestGetMatching(t *testing.T) {
	scheme := setupTestScheme()
	restMapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{
		{Group: "apps", Version: "v1"},
		{Group: "", Version: "v1"},
	})
	restMapper.Add(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, meta.RESTScopeNamespace)
	restMapper.Add(schema.GroupVersionKind{Group: "", Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)

	deployObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      "test-deploy",
				"namespace": "default",
				"labels":    map[string]any{"app": "nginx"},
			},
		},
	}
	otherDeployObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      "other-deploy",
				"namespace": "kube-system",
			},
		},
	}
	cmObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]any{
				"name":      "test-cm",
				"namespace": "default",
			},
		},
	}

	fakeClient := dynamicfake.NewSimpleDynamicClient(scheme, deployObj, otherDeployObj, cmObj)
	genMgr := genericmanager.NewSingleClusterInformerManager(t.Context(), fakeClient, 0, fedinformer.StripUnusedFields)

	d := &ResourceDetector{
		DynamicClient:       fakeClient,
		RESTMapper:          restMapper,
		InformerManager:     genMgr,
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	deployKey := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"}
	cmKey := keys.ClusterWideKey{Group: "", Version: "v1", Kind: "ConfigMap", Namespace: "default", Name: "test-cm"}
	otherDeployKey := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "kube-system", Name: "other-deploy"}

	d.AddWaiting(deployKey)
	d.AddWaiting(cmKey)
	d.AddWaiting(otherDeployKey)

	tests := []struct {
		name              string
		resourceSelectors []policyv1alpha1.ResourceSelector
		expectedKeys      []keys.ClusterWideKey
	}{
		{
			name: "match by GVK only - no namespace or name filter",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey, otherDeployKey},
		},
		{
			name: "match by GVK and namespace",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey},
		},
		{
			name: "match by GVK, namespace and name",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey},
		},
		{
			name: "match by GVK and name only",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Name: "test-deploy"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey},
		},
		{
			name: "no match - different GVK",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "v1", Kind: "Pod"},
			},
			expectedKeys: nil,
		},
		{
			name: "no match - different namespace",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "nonexistent"},
			},
			expectedKeys: nil,
		},
		{
			name: "no match - different name",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Name: "nonexistent"},
			},
			expectedKeys: nil,
		},
		{
			name: "match ConfigMap by GVK",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "v1", Kind: "ConfigMap"},
			},
			expectedKeys: []keys.ClusterWideKey{cmKey},
		},
		{
			name: "match with label selector",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion:    "apps/v1",
					Kind:          "Deployment",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}},
				},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey},
		},
		{
			name: "no match - label selector mismatch",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion:    "apps/v1",
					Kind:          "Deployment",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "apache"}},
				},
			},
			expectedKeys: nil,
		},
		{
			name: "multiple selectors - different GVKs",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
				{APIVersion: "v1", Kind: "ConfigMap", Namespace: "default"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey, cmKey},
		},
		{
			name: "multiple selectors - same GVK different namespaces",
			resourceSelectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "kube-system"},
			},
			expectedKeys: []keys.ClusterWideKey{deployKey, otherDeployKey},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := d.GetMatching(tt.resourceSelectors)
			assert.ElementsMatch(t, tt.expectedKeys, result)
		})
	}
}

func TestGetMatchingEmptyWaitingList(t *testing.T) {
	d := &ResourceDetector{
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	result := d.GetMatching([]policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "Deployment"},
	})
	assert.Nil(t, result)
}

func TestGetMatchingNoDuplicates(t *testing.T) {
	scheme := setupTestScheme()
	restMapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Group: "apps", Version: "v1"}})
	restMapper.Add(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, meta.RESTScopeNamespace)

	deployObj := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      "test-deploy",
				"namespace": "default",
			},
		},
	}

	fakeClient := dynamicfake.NewSimpleDynamicClient(scheme, deployObj)
	genMgr := genericmanager.NewSingleClusterInformerManager(t.Context(), fakeClient, 0, fedinformer.StripUnusedFields)

	d := &ResourceDetector{
		DynamicClient:       fakeClient,
		RESTMapper:          restMapper,
		InformerManager:     genMgr,
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	key := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "test-deploy"}
	d.AddWaiting(key)

	// Two selectors with the same GVK that both match the same object
	result := d.GetMatching([]policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
		{APIVersion: "apps/v1", Kind: "Deployment", Name: "test-deploy"},
	})
	assert.Equal(t, 1, len(result), "same object should not be duplicated in result")
	assert.Contains(t, result, key)
}

func TestGetMatchingFetchFailure(t *testing.T) {
	scheme := setupTestScheme()
	restMapper := meta.NewDefaultRESTMapper([]schema.GroupVersion{{Group: "apps", Version: "v1"}})
	deploymentGVK := schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}
	restMapper.Add(deploymentGVK, meta.RESTScopeNamespace)

	// Create a fake client with NO objects — GetUnstructuredObject will fail
	fakeClient := dynamicfake.NewSimpleDynamicClient(scheme)
	genMgr := genericmanager.NewSingleClusterInformerManager(t.Context(), fakeClient, 0, fedinformer.StripUnusedFields)

	d := &ResourceDetector{
		DynamicClient:       fakeClient,
		RESTMapper:          restMapper,
		InformerManager:     genMgr,
		waitingObjects:      make(map[keys.ClusterWideKey]struct{}),
		waitingObjectsByGVK: make(map[string]map[keys.ClusterWideKey]struct{}),
	}

	// Add a key for an object that doesn't exist in the fake client
	key := keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "nonexistent"}
	d.AddWaiting(key)

	// Even with a selector that would match by key-level (no LabelSelector),
	// the object should NOT be returned because GetUnstructuredObject fails.
	result := d.GetMatching([]policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
	})
	assert.Nil(t, result, "object should not be returned when fetch fails")
}

// Helper Functions

// setupTestScheme creates a runtime scheme with necessary types for testing
func setupTestScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	_ = workv1alpha2.Install(scheme)
	_ = corev1.AddToScheme(scheme)
	_ = schedulingv1.AddToScheme(scheme)
	_ = policyv1alpha1.Install(scheme)
	return scheme
}

// Mock implementations

// mockAsyncWorker is a mock implementation of util.AsyncWorker
type mockAsyncWorker struct {
	enqueueCount int
	lastEnqueued any
}

func (m *mockAsyncWorker) Enqueue(item any) {
	m.enqueueCount++
	m.lastEnqueued = item
}

func (m *mockAsyncWorker) Add(_ any) {
	m.enqueueCount++
}
func (m *mockAsyncWorker) AddAfter(_ any, _ time.Duration) {}
func (m *mockAsyncWorker) AddWithOpts(_ util.AddOpts, items ...any) {
	for _, item := range items {
		m.Add(item)
	}
}
func (m *mockAsyncWorker) EnqueueWithOpts(_ util.AddOpts, item any) {
	m.Enqueue(item)
}

func (m *mockAsyncWorker) Run(_ context.Context, _ int) {}

// mockRESTMapper is a simple mock that satisfies the meta.RESTMapper interface
type mockRESTMapper struct{}

func (m *mockRESTMapper) KindFor(resource schema.GroupVersionResource) (schema.GroupVersionKind, error) {
	return schema.GroupVersionKind{Group: resource.Group, Version: resource.Version, Kind: resource.Resource}, nil
}

func (m *mockRESTMapper) KindsFor(resource schema.GroupVersionResource) ([]schema.GroupVersionKind, error) {
	gvk, err := m.KindFor(resource)
	if err != nil {
		return nil, err
	}
	return []schema.GroupVersionKind{gvk}, nil
}

func (m *mockRESTMapper) ResourceFor(input schema.GroupVersionResource) (schema.GroupVersionResource, error) {
	return input, nil
}

func (m *mockRESTMapper) ResourcesFor(input schema.GroupVersionResource) ([]schema.GroupVersionResource, error) {
	return []schema.GroupVersionResource{input}, nil
}

func (m *mockRESTMapper) RESTMapping(gk schema.GroupKind, versions ...string) (*meta.RESTMapping, error) {
	return &meta.RESTMapping{
		Resource:         schema.GroupVersionResource{Group: gk.Group, Version: versions[0], Resource: gk.Kind},
		GroupVersionKind: schema.GroupVersionKind{Group: gk.Group, Version: versions[0], Kind: gk.Kind},
		Scope:            meta.RESTScopeNamespace,
	}, nil
}

func (m *mockRESTMapper) RESTMappings(gk schema.GroupKind, versions ...string) ([]*meta.RESTMapping, error) {
	mapping, err := m.RESTMapping(gk, versions...)
	if err != nil {
		return nil, err
	}
	return []*meta.RESTMapping{mapping}, nil
}

func (m *mockRESTMapper) ResourceSingularizer(resource string) (string, error) {
	return resource, nil
}

// mockResourceInterpreter is a mock implementation of the ResourceInterpreter interface
type mockResourceInterpreter struct{}

func (m *mockResourceInterpreter) GetComponents(_ *unstructured.Unstructured) ([]workv1alpha2.Component, error) {
	return nil, nil
}

func (m *mockResourceInterpreter) GetPodSelector(_ *unstructured.Unstructured) (*metav1.LabelSelector, error) {
	return nil, nil
}

func (m *mockResourceInterpreter) Start(_ context.Context) error {
	return nil
}

func (m *mockResourceInterpreter) HookEnabled(_ schema.GroupVersionKind, _ configv1alpha1.InterpreterOperation) bool {
	return false
}

func (m *mockResourceInterpreter) GetReplicas(_ *unstructured.Unstructured) (int32, *workv1alpha2.ReplicaRequirements, error) {
	return 0, nil, nil
}

func (m *mockResourceInterpreter) ReviseReplica(object *unstructured.Unstructured, _ int64) (*unstructured.Unstructured, error) {
	return object, nil
}

func (m *mockResourceInterpreter) Retain(desired *unstructured.Unstructured, _ *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	return desired, nil
}

func (m *mockResourceInterpreter) AggregateStatus(object *unstructured.Unstructured, _ []workv1alpha2.AggregatedStatusItem) (*unstructured.Unstructured, error) {
	return object, nil
}

func (m *mockResourceInterpreter) GetDependencies(_ *unstructured.Unstructured) ([]configv1alpha1.DependentObjectReference, error) {
	return nil, nil
}

func (m *mockResourceInterpreter) ReflectStatus(_ *unstructured.Unstructured) (*runtime.RawExtension, error) {
	return nil, nil
}

func (m *mockResourceInterpreter) InterpretHealth(_ *unstructured.Unstructured) (bool, error) {
	return true, nil
}

// podSelectorMockInterpreter is a mock covering the replica and pod selector hooks.
type podSelectorMockInterpreter struct {
	mockResourceInterpreter
	enabledOperations []configv1alpha1.InterpreterOperation
	selector          *metav1.LabelSelector
	selectorErr       error
}

func (m *podSelectorMockInterpreter) HookEnabled(_ schema.GroupVersionKind, op configv1alpha1.InterpreterOperation) bool {
	return slices.Contains(m.enabledOperations, op)
}

func (m *podSelectorMockInterpreter) GetReplicas(_ *unstructured.Unstructured) (int32, *workv1alpha2.ReplicaRequirements, error) {
	return 3, nil, nil
}

func (m *podSelectorMockInterpreter) GetComponents(_ *unstructured.Unstructured) ([]workv1alpha2.Component, error) {
	return []workv1alpha2.Component{{Name: "jobmanager", Replicas: 1}, {Name: "taskmanager", Replicas: 2}}, nil
}

func (m *podSelectorMockInterpreter) GetPodSelector(_ *unstructured.Unstructured) (*metav1.LabelSelector, error) {
	return m.selector, m.selectorErr
}

func TestApplyReplicaInterpretation_PodSelector(t *testing.T) {
	originalFeatureGate := features.FeatureGate.DeepCopy()
	t.Cleanup(func() {
		features.FeatureGate = originalFeatureGate
	})

	selector := &metav1.LabelSelector{MatchLabels: map[string]string{"app": "nginx"}}
	replicaAndSelector := []configv1alpha1.InterpreterOperation{
		configv1alpha1.InterpreterOperationInterpretReplica,
		configv1alpha1.InterpreterOperationInterpretPodSelector,
	}

	tests := []struct {
		name              string
		preemptionEnabled bool
		componentsEnabled bool
		interpreter       *podSelectorMockInterpreter
		wantSelector      *metav1.LabelSelector
	}{
		{
			name:              "preemption disabled: selector is not populated",
			preemptionEnabled: false,
			interpreter:       &podSelectorMockInterpreter{enabledOperations: replicaAndSelector, selector: selector},
			wantSelector:      nil,
		},
		{
			name:              "preemption enabled: selector is populated",
			preemptionEnabled: true,
			interpreter:       &podSelectorMockInterpreter{enabledOperations: replicaAndSelector, selector: selector},
			wantSelector:      selector,
		},
		{
			name:              "pod selector hook not enabled",
			preemptionEnabled: true,
			interpreter: &podSelectorMockInterpreter{
				enabledOperations: []configv1alpha1.InterpreterOperation{configv1alpha1.InterpreterOperationInterpretReplica},
				selector:          selector,
			},
			wantSelector: nil,
		},
		{
			name:              "interpreter error is not fatal",
			preemptionEnabled: true,
			interpreter:       &podSelectorMockInterpreter{enabledOperations: replicaAndSelector, selectorErr: fmt.Errorf("boom")},
			wantSelector:      nil,
		},
		{
			name:              "empty selector is not stored",
			preemptionEnabled: true,
			interpreter:       &podSelectorMockInterpreter{enabledOperations: replicaAndSelector, selector: &metav1.LabelSelector{}},
			wantSelector:      nil,
		},
		{
			name:              "invalid selector is not stored",
			preemptionEnabled: true,
			interpreter: &podSelectorMockInterpreter{
				enabledOperations: replicaAndSelector,
				selector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
					{Key: "app", Operator: "Unknown", Values: []string{"nginx"}},
				}},
			},
			wantSelector: nil,
		},
		{
			name:              "workload interpreted by components does not get a binding-level selector",
			preemptionEnabled: true,
			componentsEnabled: true,
			interpreter: &podSelectorMockInterpreter{
				enabledOperations: append([]configv1alpha1.InterpreterOperation{configv1alpha1.InterpreterOperationInterpretComponent}, replicaAndSelector...),
				selector:          selector,
			},
			wantSelector: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := features.FeatureGate.Set(fmt.Sprintf("%s=%t,%s=%t,%s=%t",
				features.PriorityBasedScheduling, tt.preemptionEnabled,
				features.PriorityBasedPreemptiveScheduling, tt.preemptionEnabled,
				features.MultiplePodTemplatesScheduling, tt.componentsEnabled)); err != nil {
				t.Fatalf("failed to set feature gate: %v", err)
			}

			detector := &ResourceDetector{
				EventRecorder:       record.NewFakeRecorder(10),
				ResourceInterpreter: tt.interpreter,
			}
			object := &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata":   map[string]any{"name": "nginx", "namespace": "default"},
				},
			}

			spec := workv1alpha2.ResourceBindingSpec{}
			assert.NoError(t, detector.applyReplicaInterpretation(object, &spec))
			assert.Equal(t, tt.wantSelector, spec.PodSelector)
		})
	}
}
