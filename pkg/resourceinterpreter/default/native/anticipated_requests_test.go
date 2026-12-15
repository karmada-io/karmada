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
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/karmada-io/karmada/pkg/features"
	"github.com/karmada-io/karmada/pkg/util/helper"
)

func TestPodReplicaAnticipatedResourceRequests(t *testing.T) {
	const (
		accelerator = corev1.ResourceName("example.com/accelerator")
		other       = corev1.ResourceName("example.com/other-device")
	)
	tests := []struct {
		name       string
		requests   map[corev1.ResourceName]string
		annotation string
		legacy     string
		want       map[corev1.ResourceName]string
		withClaim  bool
		wantNil    bool
	}{
		{
			name:    "unannotated pod without requests stays nil",
			wantNil: true,
		},
		{
			name:     "unannotated pod keeps original requests",
			requests: map[corev1.ResourceName]string{corev1.ResourceCPU: "50m", corev1.ResourceMemory: "32Mi"},
			want:     map[corev1.ResourceName]string{corev1.ResourceCPU: "50m", corev1.ResourceMemory: "32Mi"},
		},
		{
			name:       "anticipated accelerator without real requests initializes requirements",
			annotation: `{"example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "anticipated CPU memory and accelerator",
			requests:   map[corev1.ResourceName]string{corev1.ResourceCPU: "50m", corev1.ResourceMemory: "32Mi"},
			annotation: `{"cpu":"4","memory":"8Gi","example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "4", corev1.ResourceMemory: "8Gi", accelerator: "8"},
		},
		{
			name:       "CPU and memory are not reduced",
			requests:   map[corev1.ResourceName]string{corev1.ResourceCPU: "8", corev1.ResourceMemory: "16Gi"},
			annotation: `{"cpu":"4","memory":"8Gi"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "8", corev1.ResourceMemory: "16Gi"},
		},
		{
			name:   "legacy extended-only annotation remains supported",
			legacy: `{"example.com/accelerator":"8"}`,
			want:   map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "new annotation takes precedence over legacy",
			annotation: `{"example.com/accelerator":"2"}`,
			legacy:     `{"example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{accelerator: "2"},
		},
		{
			name:       "malformed JSON falls back to requests",
			requests:   map[corev1.ResourceName]string{corev1.ResourceCPU: "50m"},
			annotation: `{"example.com/accelerator":`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "50m"},
		},
		{
			name:       "empty JSON object does not synthesize requirements",
			annotation: `{}`,
			wantNil:    true,
		},
		{
			name:       "JSON scalar quantities must be strings",
			annotation: `{"example.com/accelerator":8}`,
			wantNil:    true,
		},
		{
			name:       "one invalid accelerator leaves valid CPU and memory",
			annotation: `{"cpu":"4","memory":"8Gi","example.com/accelerator":"1.5"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "4", corev1.ResourceMemory: "8Gi"},
		},
		{
			name:       "unknown resource name is skipped",
			annotation: `{"pods":"2","example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "invalid qualified name is skipped independently",
			annotation: `{"Bad/Name/Another":"8","example.com/accelerator":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "2"},
		},
		{
			name:       "multiple extended resources",
			annotation: `{"example.com/accelerator":"8","example.com/other-device":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8", other: "2"},
		},
		{
			name:       "zero accelerator is ignored",
			annotation: `{"example.com/accelerator":"0"}`,
			wantNil:    true,
		},
		{
			name:       "negative accelerator is ignored",
			annotation: `{"example.com/accelerator":"-1"}`,
			wantNil:    true,
		},
		{
			name:       "actual accelerator is not reduced",
			requests:   map[corev1.ResourceName]string{accelerator: "8"},
			annotation: `{"example.com/accelerator":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "future accelerator larger than real accelerator uses larger value",
			requests:   map[corev1.ResourceName]string{accelerator: "2"},
			annotation: `{"example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "invalid negative CPU is skipped; valid memory survives",
			requests:   map[corev1.ResourceName]string{corev1.ResourceCPU: "50m"},
			annotation: `{"cpu":"-4","memory":"8Gi"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "50m", corev1.ResourceMemory: "8Gi"},
		},
		{
			name:   "extended-only legacy annotation ignores CPU",
			legacy: `{"cpu":"4","example.com/accelerator":"8"}`,
			want:   map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "nodeClaim is preserved",
			annotation: `{"cpu":"4","memory":"8Gi","example.com/accelerator":"8"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "4", corev1.ResourceMemory: "8Gi", accelerator: "8"},
			withClaim:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(corev1.ResourceList)
			for name, value := range tc.requests {
				requests[name] = resource.MustParse(value)
			}
			pod := &corev1.Pod{
				Spec: corev1.PodSpec{Containers: []corev1.Container{{
					Name: "runner", Image: "busybox",
					Resources: corev1.ResourceRequirements{Requests: requests},
				}}},
			}
			if tc.annotation != "" || tc.legacy != "" {
				pod.Annotations = make(map[string]string)
				if tc.annotation != "" {
					pod.Annotations[anticipatedResourceRequestsAnnotation] = tc.annotation
				}
				if tc.legacy != "" {
					pod.Annotations[anticipatedExtendedResourcesAnnotation] = tc.legacy
				}
			}
			if tc.withClaim {
				pod.Spec.NodeSelector = map[string]string{"accelerator": "accelerator"}
				pod.Spec.Tolerations = []corev1.Toleration{{
					Key: "dedicated", Operator: corev1.TolerationOpEqual,
					Value: "ci", Effect: corev1.TaintEffectNoSchedule,
				}}
			}

			baseline := helper.GenerateReplicaRequirements(&corev1.PodTemplateSpec{Spec: pod.Spec})
			u, err := helper.ToUnstructured(pod)
			require.NoError(t, err)
			before := u.DeepCopy()

			replicas, got, err := podReplica(u)
			require.NoError(t, err)
			require.EqualValues(t, 1, replicas)
			require.Equal(t, before.Object, u.Object, "native interpreter modified the Pod")

			if tc.wantNil {
				require.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			require.Len(t, got.ResourceRequest, len(tc.want))
			for name, expected := range tc.want {
				actual, found := got.ResourceRequest[name]
				require.True(t, found, "missing resource %s", name)
				require.Zero(t, actual.Cmp(resource.MustParse(expected)), "wrong quantity of %s", name)
			}
			if baseline == nil {
				require.Nil(t, got.NodeClaim)
			} else {
				require.Equal(t, baseline.NodeClaim, got.NodeClaim)
			}
		})
	}
}

func TestPodReplicaAnticipatedResourceValidation(t *testing.T) {
	const accelerator = corev1.ResourceName("example.com/accelerator")
	tests := []struct {
		name       string
		annotation string
		want       map[corev1.ResourceName]string
	}{
		{
			name:       "non-string entry does not discard other requirements",
			annotation: `{"cpu":"4","memory":"8Gi","example.com/accelerator":8}`,
			want: map[corev1.ResourceName]string{
				corev1.ResourceCPU: "4", corev1.ResourceMemory: "8Gi",
			},
		},
		{
			name:       "null entry does not discard valid extended resource",
			annotation: `{"cpu":null,"example.com/accelerator":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "2"},
		},
		{
			name:       "requests prefix is not an extended resource",
			annotation: `{"requests.example.com/device":"8","example.com/accelerator":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "2"},
		},
		{
			name:       "native kubernetes namespace is not an extended resource",
			annotation: `{"kubernetes.io/device":"8","example.com/accelerator":"2"}`,
			want:       map[corev1.ResourceName]string{accelerator: "2"},
		},
		{
			name:       "decimal representation of integral quantity",
			annotation: `{"example.com/accelerator":"8.0"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "milli representation of integral quantity",
			annotation: `{"example.com/accelerator":"8000m"}`,
			want:       map[corev1.ResourceName]string{accelerator: "8"},
		},
		{
			name:       "fractional resource quantity is rejected independently",
			annotation: `{"cpu":"4","example.com/accelerator":"1500m"}`,
			want:       map[corev1.ResourceName]string{corev1.ResourceCPU: "4"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
					anticipatedResourceRequestsAnnotation: tc.annotation,
				}},
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "runner", Image: "busybox"}}},
			}
			u, err := helper.ToUnstructured(pod)
			require.NoError(t, err)
			_, got, err := podReplica(u)
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Len(t, got.ResourceRequest, len(tc.want))
			for name, expected := range tc.want {
				actual, found := got.ResourceRequest[name]
				require.True(t, found, "missing resource %s", name)
				require.Zero(t, actual.Cmp(resource.MustParse(expected)), "wrong quantity of %s", name)
			}
		})
	}
}

func TestPodReplicaAnticipatedPriorityClassFallback(t *testing.T) {
	previouslyEnabled := features.FeatureGate.Enabled(features.ResourceQuotaEstimate)
	t.Cleanup(func() {
		require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", features.ResourceQuotaEstimate, previouslyEnabled)))
	})

	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("ResourceQuotaEstimate=%t", enabled), func(t *testing.T) {
			require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("%s=%t", features.ResourceQuotaEstimate, enabled)))
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
					anticipatedResourceRequestsAnnotation: `{"example.com/accelerator":"8"}`,
				}},
				Spec: corev1.PodSpec{
					PriorityClassName: "high-priority",
					Containers:        []corev1.Container{{Name: "runner", Image: "busybox"}},
				},
			}
			// There are no actual requests or node constraints, so the helper returns nil.
			require.Nil(t, helper.GenerateReplicaRequirements(&corev1.PodTemplateSpec{Spec: pod.Spec}))
			u, err := helper.ToUnstructured(pod)
			require.NoError(t, err)
			_, got, err := podReplica(u)
			require.NoError(t, err)
			require.NotNil(t, got)
			if enabled {
				require.Equal(t, "high-priority", got.PriorityClassName)
			} else {
				require.Empty(t, got.PriorityClassName)
			}
		})
	}
}
