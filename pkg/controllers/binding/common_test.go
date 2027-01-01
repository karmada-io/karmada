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

package binding

import (
	"reflect"
	"sort"
	"testing"

	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/event"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
)

func Test_mergeTargetClusters(t *testing.T) {
	tests := []struct {
		name                      string
		targetClusters            []workv1alpha2.TargetCluster
		requiredByBindingSnapshot []workv1alpha2.BindingSnapshot
		want                      []workv1alpha2.TargetCluster
	}{
		{
			name: "the same cluster",
			targetClusters: []workv1alpha2.TargetCluster{
				{
					Name:     "foo",
					Replicas: 1,
				},
			},
			requiredByBindingSnapshot: []workv1alpha2.BindingSnapshot{
				{
					Clusters: []workv1alpha2.TargetCluster{
						{
							Name:     "foo",
							Replicas: 1,
						},
					},
				},
			},
			want: []workv1alpha2.TargetCluster{
				{
					Name:     "foo",
					Replicas: 1,
				},
			},
		},
		{
			name: "different clusters",
			targetClusters: []workv1alpha2.TargetCluster{
				{
					Name:     "foo",
					Replicas: 1,
				},
			},
			requiredByBindingSnapshot: []workv1alpha2.BindingSnapshot{
				{
					Clusters: []workv1alpha2.TargetCluster{
						{
							Name:     "bar",
							Replicas: 1,
						},
					},
				},
			},
			want: []workv1alpha2.TargetCluster{
				{
					Name:     "foo",
					Replicas: 1,
				},
				{
					Name:     "bar",
					Replicas: 1,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeTargetClusters(tt.targetClusters, tt.requiredByBindingSnapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeTargetClusters() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_mergeLabel(t *testing.T) {
	namespace := "fake-ns"
	bindingName := "fake-bindingName"
	rbID := "93162d3c-ee8e-4995-9034-05f4d5d2c2b9"

	tests := []struct {
		name     string
		workload *unstructured.Unstructured
		binding  metav1.Object
		scope    v1.ResourceScope
		want     map[string]string
	}{
		{
			name: "NamespaceScoped",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "demo-deployment",
						"namespace": namespace,
					},
				},
			},
			binding: &workv1alpha2.ClusterResourceBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bindingName,
					Namespace: namespace,
					Labels: map[string]string{
						workv1alpha2.ResourceBindingPermanentIDLabel: rbID,
					},
				},
			},
			scope: v1.NamespaceScoped,
			want: map[string]string{
				workv1alpha2.ResourceBindingPermanentIDLabel: rbID,
			},
		},
		{
			name: "ClusterScoped",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Namespace",
					"metadata": map[string]any{
						"name": "demo-ns",
					},
				},
			},
			binding: &workv1alpha2.ClusterResourceBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name: bindingName,
					Labels: map[string]string{
						workv1alpha2.ClusterResourceBindingPermanentIDLabel: rbID,
					},
				},
			},
			scope: v1.ClusterScoped,
			want: map[string]string{
				workv1alpha2.ClusterResourceBindingPermanentIDLabel: rbID,
			},
		},
	}

	checker := func(got, want map[string]string) bool {
		for key, val := range want {
			if got[key] != val {
				return false
			}
		}
		return true
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeLabel(tt.workload, tt.binding, tt.scope); !checker(got, tt.want) {
				t.Errorf("mergeLabel() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_mergeAnnotations(t *testing.T) {
	namespace := "fake-ns"
	bindingName := "fake-bindingName"

	tests := []struct {
		name     string
		workload *unstructured.Unstructured
		binding  metav1.Object
		scope    v1.ResourceScope
		want     map[string]string
	}{
		{
			name: "NamespaceScoped",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "apps/v1",
					"kind":       "Deployment",
					"metadata": map[string]any{
						"name":      "demo-deployment",
						"namespace": namespace,
					},
				},
			},
			binding: &workv1alpha2.ClusterResourceBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name:      bindingName,
					Namespace: namespace,
				},
			},
			scope: v1.NamespaceScoped,
			want: map[string]string{
				workv1alpha2.ResourceBindingNamespaceAnnotationKey: namespace,
				workv1alpha2.ResourceBindingNameAnnotationKey:      bindingName,
			},
		},
		{
			name: "ClusterScoped",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"apiVersion": "v1",
					"kind":       "Namespace",
					"metadata": map[string]any{
						"name": "demo-ns",
					},
				},
			},
			binding: &workv1alpha2.ClusterResourceBinding{
				ObjectMeta: metav1.ObjectMeta{
					Name: bindingName,
				},
			},
			scope: v1.ClusterScoped,
			want: map[string]string{
				workv1alpha2.ClusterResourceBindingAnnotationKey: bindingName,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeAnnotations(tt.workload, tt.binding, tt.scope); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeAnnotations() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_mergeConflictResolution(t *testing.T) {
	namespace := "fake-ns"
	workload := unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      "test-deployment",
				"namespace": namespace,
			},
		},
	}
	workloadOverwrite := workload.DeepCopy()
	workloadOverwrite.SetAnnotations(map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionOverwrite})
	workloadAbort := workload.DeepCopy()
	workloadAbort.SetAnnotations(map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionAbort})
	workloadInvalid := workload.DeepCopy()
	workloadInvalid.SetAnnotations(map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: "unknown"})

	tests := []struct {
		name                        string
		workload                    *unstructured.Unstructured
		conflictResolutionInBinding policyv1alpha1.ConflictResolution
		annotations                 map[string]string
		want                        map[string]string
	}{
		{
			name:                        "EmptyInRT_OverwriteInRB",
			workload:                    &workload,
			conflictResolutionInBinding: policyv1alpha1.ConflictOverwrite,
			annotations:                 map[string]string{},
			want:                        map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionOverwrite},
		},
		{
			name:                        "EmptyInRT_AbortInRB",
			workload:                    &workload,
			conflictResolutionInBinding: policyv1alpha1.ConflictAbort,
			annotations:                 map[string]string{},
			want:                        map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionAbort},
		},
		{
			name:                        "OverwriteInRT_AbortInPP",
			workload:                    workloadOverwrite,
			conflictResolutionInBinding: policyv1alpha1.ConflictAbort,
			annotations:                 map[string]string{},
			want:                        map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionOverwrite},
		},
		{
			name:                        "AbortInRT_OverwriteInPP",
			workload:                    workloadAbort,
			conflictResolutionInBinding: policyv1alpha1.ConflictOverwrite,
			annotations:                 map[string]string{},
			want:                        map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionAbort},
		},
		{
			name:                        "InvalidInRT_OverwriteInPP",
			workload:                    workloadInvalid,
			conflictResolutionInBinding: policyv1alpha1.ConflictOverwrite,
			annotations:                 map[string]string{},
			want:                        map[string]string{workv1alpha2.ResourceConflictResolutionAnnotation: workv1alpha2.ResourceConflictResolutionOverwrite},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeConflictResolution(tt.workload, tt.conflictResolutionInBinding, tt.annotations); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("mergeConflictResolution() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_shouldSuspendDispatching(t *testing.T) {
	type args struct {
		suspension    *workv1alpha2.Suspension
		targetCluster workv1alpha2.TargetCluster
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "false for nil suspension",
			args: args{},
			want: false,
		},
		{
			name: "false for nil dispatching",
			args: args{
				suspension: &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{Dispatching: nil}},
			},
			want: false,
		},
		{
			name: "false for not suspension",
			args: args{
				suspension: &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{Dispatching: new(false)}},
			},
			want: false,
		},
		{
			name: "true for suspension",
			args: args{
				suspension: &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{Dispatching: new(true)}},
			},
			want: true,
		},
		{
			name: "true for matching cluster",
			args: args{
				suspension:    &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{DispatchingOnClusters: &policyv1alpha1.SuspendClusters{ClusterNames: []string{"clusterA"}}}},
				targetCluster: workv1alpha2.TargetCluster{Name: "clusterA"},
			},
			want: true,
		},
		{
			name: "false for mismatched cluster",
			args: args{
				suspension:    &workv1alpha2.Suspension{Suspension: policyv1alpha1.Suspension{DispatchingOnClusters: &policyv1alpha1.SuspendClusters{ClusterNames: []string{"clusterB"}}}},
				targetCluster: workv1alpha2.TargetCluster{Name: "clusterA"},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldSuspendDispatching(tt.args.suspension, tt.args.targetCluster); got != tt.want {
				t.Errorf("shouldSuspendDispatching() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_needReviseJobCompletions(t *testing.T) {
	tests := []struct {
		name      string
		replicas  int32
		placement *policyv1alpha1.Placement
		want      bool
	}{
		{
			name:     "replicas is zero",
			replicas: 0,
			placement: &policyv1alpha1.Placement{
				ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
					ReplicaSchedulingType: policyv1alpha1.ReplicaSchedulingTypeDivided,
				},
			},
			want: false,
		},
		{
			name:      "placement is nil",
			replicas:  1,
			placement: nil,
			want:      false,
		},
		{
			name:     "replica scheduling type is not divided",
			replicas: 1,
			placement: &policyv1alpha1.Placement{
				ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
					ReplicaSchedulingType: policyv1alpha1.ReplicaSchedulingTypeDuplicated,
				},
			},
			want: false,
		},
		{
			name:     "replica scheduling type is divided",
			replicas: 1,
			placement: &policyv1alpha1.Placement{
				ReplicaScheduling: &policyv1alpha1.ReplicaSchedulingStrategy{
					ReplicaSchedulingType: policyv1alpha1.ReplicaSchedulingTypeDivided,
				},
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := needReviseJobCompletions(tt.replicas, tt.placement); got != tt.want {
				t.Errorf("needReviseJobCompletions() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_divideReplicasByJobCompletions(t *testing.T) {
	tests := []struct {
		name     string
		workload *unstructured.Unstructured
		clusters []workv1alpha2.TargetCluster
		want     []workv1alpha2.TargetCluster
		wantErr  bool
	}{
		{
			name: "completions found",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"spec": map[string]any{
						"completions": int64(10),
					},
				},
			},
			clusters: []workv1alpha2.TargetCluster{
				{Name: "cluster1", Replicas: 5},
				{Name: "cluster2", Replicas: 5},
			},
			want: []workv1alpha2.TargetCluster{
				{Name: "cluster1", Replicas: 5},
				{Name: "cluster2", Replicas: 5},
			},
			wantErr: false,
		},
		{
			name: "error in NestedInt64",
			workload: &unstructured.Unstructured{
				Object: map[string]any{
					"spec": "invalid",
				},
			},
			clusters: []workv1alpha2.TargetCluster{
				{Name: "cluster1", Replicas: 5},
				{Name: "cluster2", Replicas: 5},
			},
			want:    nil,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := divideReplicasByJobCompletions(tt.workload, tt.clusters)
			if (err != nil) != tt.wantErr {
				t.Errorf("divideReplicasByJobCompletions() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			sort.Slice(got, func(i, j int) bool {
				return got[i].Name < got[j].Name
			})
			sort.Slice(tt.want, func(i, j int) bool {
				return tt.want[i].Name < tt.want[j].Name
			})

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("divideReplicasByJobCompletions() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuildJobCompletionsMap(t *testing.T) {
	tests := []struct {
		name        string
		completions []workv1alpha2.TargetCluster
		want        map[string]int32
	}{
		{
			name: "multiple clusters with different replica counts",
			completions: []workv1alpha2.TargetCluster{
				{Name: "cluster-a", Replicas: 6},
				{Name: "cluster-b", Replicas: 4},
			},
			want: map[string]int32{
				"cluster-a": 6,
				"cluster-b": 4,
			},
		},
		{
			name:        "empty completions",
			completions: []workv1alpha2.TargetCluster{},
			want:        map[string]int32{},
		},
		{
			name: "single cluster",
			completions: []workv1alpha2.TargetCluster{
				{Name: "cluster-a", Replicas: 10},
			},
			want: map[string]int32{
				"cluster-a": 10,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildJobCompletionsMap(tt.completions)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("buildJobCompletionsMap() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestApplyJobCompletions(t *testing.T) {
	tests := []struct {
		name            string
		workload        *unstructured.Unstructured
		clusterName     string
		completionsMap  map[string]int32
		wantErr         bool
		wantCompletions int64
	}{
		{
			name:        "apply completions successfully",
			workload:    generateJobWorkload("test-job"),
			clusterName: "cluster-a",
			completionsMap: map[string]int32{
				"cluster-a": 6,
				"cluster-b": 4,
			},
			wantErr:         false,
			wantCompletions: 6,
		},
		{
			name:        "cluster not in map returns error",
			workload:    generateJobWorkload("test-job"),
			clusterName: "cluster-c",
			completionsMap: map[string]int32{
				"cluster-a": 6,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := applyJobCompletions(tt.workload, tt.clusterName, tt.completionsMap)
			if (err != nil) != tt.wantErr {
				t.Errorf("applyJobCompletions() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				got, _, _ := unstructured.NestedInt64(tt.workload.Object, "spec", "completions")
				if got != tt.wantCompletions {
					t.Errorf("completions = %v, want %v", got, tt.wantCompletions)
				}
			}
		})
	}
}

func generateJobWorkload(name string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "batch/v1",
			"kind":       "Job",
			"metadata": map[string]any{
				"name": name,
			},
			"spec": map[string]any{
				"completions": int64(10),
				"parallelism": int64(2),
			},
		},
	}
}

func Test_clusterOverrideTargetChanged(t *testing.T) {
	base := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{Name: "member1", Labels: map[string]string{"env": "dev"}},
		Spec:       clusterv1alpha1.ClusterSpec{Provider: "aws", Region: "us-east-1", Zones: []string{"a"}},
	}
	tests := []struct {
		name   string
		mutate func(c *clusterv1alpha1.Cluster)
		want   bool
	}{
		{name: "label added", mutate: func(c *clusterv1alpha1.Cluster) { c.Labels["region"] = "cn" }, want: true},
		{name: "provider changed", mutate: func(c *clusterv1alpha1.Cluster) { c.Spec.Provider = "gcp" }, want: true},
		{name: "region changed", mutate: func(c *clusterv1alpha1.Cluster) { c.Spec.Region = "eu-west-1" }, want: true},
		{name: "zones changed", mutate: func(c *clusterv1alpha1.Cluster) { c.Spec.Zones = []string{"a", "b"} }, want: true},
		{name: "taint added", mutate: func(c *clusterv1alpha1.Cluster) {
			c.Spec.Taints = []corev1.Taint{{Key: "k", Effect: corev1.TaintEffectNoSchedule}}
		}, want: false},
		{name: "status changed", mutate: func(c *clusterv1alpha1.Cluster) { c.Status.KubernetesVersion = "v1.34.0" }, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			updated := base.DeepCopy()
			tt.mutate(updated)
			if got := clusterOverrideTargetChanged.Update(event.UpdateEvent{ObjectOld: base, ObjectNew: updated}); got != tt.want {
				t.Errorf("Update() = %v, want %v", got, tt.want)
			}
		})
	}
	if clusterOverrideTargetChanged.Create(event.CreateEvent{Object: base}) {
		t.Errorf("Create() = true, want false")
	}
}
