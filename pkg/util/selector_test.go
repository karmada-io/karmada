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

package util

import (
	"reflect"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
)

func TestResourceMatches(t *testing.T) {
	resource := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":      "test",
				"namespace": "default",
				"labels": map[string]any{
					"foo": "bar",
				},
			},
		},
	}

	misMatch := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod", Name: "unmatched"}
	matchAll := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod"}
	matchLabels := policyv1alpha1.ResourceSelector{
		APIVersion: "v1", Kind: "Pod",
		LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}},
	}
	matchName := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod", Name: "test"}

	if p := ResourceSelectorPriority(resource, misMatch); p != PriorityMisMatch {
		t.Errorf("misMatch shall not be %v", p)
		return
	}
	if p := ResourceSelectorPriority(resource, matchAll); p != PriorityMatchAll {
		t.Errorf("matchAll shall not be %v", p)
		return
	}
	if p := ResourceSelectorPriority(resource, matchLabels); p != PriorityMatchLabelSelector {
		t.Errorf("matchLabels shall not be %v", p)
		return
	}
	if p := ResourceSelectorPriority(resource, matchName); p != PriorityMatchName {
		t.Errorf("matchName shall not be %v", p)
		return
	}

	type args struct {
		rs policyv1alpha1.ResourceSelector
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "miss match",
			args: args{
				rs: misMatch,
			},
			want: false,
		},
		{
			name: "match all",
			args: args{
				rs: matchAll,
			},
			want: true,
		},
		{
			name: "match labels",
			args: args{
				rs: matchLabels,
			},
			want: true,
		},
		{
			name: "match name",
			args: args{
				rs: matchName,
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResourceMatches(resource, tt.args.rs); got != tt.want {
				t.Errorf("ResourceMatches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResourceSelectorPriority(t *testing.T) {
	resource := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":      "test",
				"namespace": "default",
				"labels": map[string]any{
					"foo": "bar",
				},
			},
		},
	}

	type args struct {
		rs policyv1alpha1.ResourceSelector
	}
	tests := []struct {
		name string
		args args
		want ImplicitPriority
	}{
		{
			name: "APIVersion not matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "unmatched",
					Kind:       "Pod",
					Name:       "foo",
					Namespace:  "default",
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "Kind not matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Unmatched",
					Name:       "foo",
					Namespace:  "default",
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "namespace not matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "foo",
					Namespace:  "Unmatched",
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "namespace unset and name matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "test",
				},
			},
			want: PriorityMatchName,
		},
		{
			name: "[case 1] name not matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "unmatched",
					LabelSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"foo": "bar",
						},
					},
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "[case 1] name matched, labels not matched and ignore",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "test",
					LabelSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"foo": "unmatched",
						},
					},
				},
			},
			want: PriorityMatchName,
		},
		{
			name: "[case 2] name not matched, labels unset",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "unmatched",
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "[case 2] name matched, labels unset",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					Name:       "test",
				},
			},
			want: PriorityMatchName,
		},
		{
			name: "[case 3] name unset, labels not matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					LabelSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"foo": "unmatched",
						},
					},
				},
			},
			want: PriorityMisMatch,
		},
		{
			name: "[case 3] name unset, labels matched",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					LabelSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"foo": "bar",
						},
					},
				},
			},
			want: PriorityMatchLabelSelector,
		},
		{
			name: "[case 4] name and labels unset, match all",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
				},
			},
			want: PriorityMatchAll,
		},
		{
			name: "[case 4] labels error",
			args: args{
				rs: policyv1alpha1.ResourceSelector{
					APIVersion: "v1",
					Kind:       "Pod",
					LabelSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"": "bar",
						},
					},
				},
			},
			want: PriorityMisMatch,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResourceSelectorPriority(resource, tt.args.rs); got != tt.want {
				t.Errorf("ResourceSelectorPriority() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompileResourceSelector(t *testing.T) {
	invalidLabelSelector := &metav1.LabelSelector{MatchLabels: map[string]string{"": "bar"}}

	tests := []struct {
		name         string
		selector     policyv1alpha1.ResourceSelector
		apiVersion   string
		kind         string
		namespace    string
		resourceName string
		objectLabels labels.Set
		wantErr      bool
		want         ImplicitPriority
	}{
		{
			name: "name match ignores label selector",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod", Namespace: "default", Name: "test",
				LabelSelector: invalidLabelSelector,
			},
			apiVersion: "v1", kind: "Pod", namespace: "default", resourceName: "test",
			want: PriorityMatchName,
		},
		{
			name: "name mismatch",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod", Name: "test",
			},
			apiVersion: "v1", kind: "Pod", resourceName: "other",
			want: PriorityMisMatch,
		},
		{
			name: "nil label selector matches all",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod",
			},
			apiVersion: "v1", kind: "Pod",
			want: PriorityMatchAll,
		},
		{
			name: "empty label selector matches all with match all priority",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod", LabelSelector: &metav1.LabelSelector{},
			},
			apiVersion: "v1", kind: "Pod",
			want: PriorityMatchAll,
		},
		{
			name: "label selector match",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod",
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}},
			},
			apiVersion: "v1", kind: "Pod", objectLabels: labels.Set{"foo": "bar"},
			want: PriorityMatchLabelSelector,
		},
		{
			name: "label selector mismatch",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod",
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"foo": "bar"}},
			},
			apiVersion: "v1", kind: "Pod", objectLabels: labels.Set{"foo": "other"},
			want: PriorityMisMatch,
		},
		{
			name: "invalid label selector",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "v1", Kind: "Pod", LabelSelector: invalidLabelSelector,
			},
			apiVersion: "v1", kind: "Pod",
			wantErr: true,
			want:    PriorityMisMatch,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			compiled, err := CompileResourceSelector(tt.selector)
			if tt.wantErr {
				if err == nil {
					t.Fatal("CompileResourceSelector() expected error, got nil")
				}
			} else {
				if err != nil {
					t.Fatalf("CompileResourceSelector() unexpected error: %v", err)
				}
				if got := compiled.Priority(tt.resourceName, tt.objectLabels); got != tt.want {
					t.Errorf("ResourceSelectorMatcher.Priority() = %v, want %v", got, tt.want)
				}
			}

			resource := &unstructured.Unstructured{}
			resource.SetAPIVersion(tt.apiVersion)
			resource.SetKind(tt.kind)
			resource.SetNamespace(tt.namespace)
			resource.SetName(tt.resourceName)
			resource.SetLabels(tt.objectLabels)
			if got := ResourceSelectorPriority(resource, tt.selector); got != tt.want {
				t.Errorf("ResourceSelectorPriority() = %v, want %v", got, tt.want)
			}
		})
	}
}

func compileResourceSelector(t *testing.T, selector policyv1alpha1.ResourceSelector) ResourceSelectorMatcher {
	t.Helper()
	matcher, err := CompileResourceSelector(selector)
	if err != nil {
		t.Fatalf("CompileResourceSelector() unexpected error: %v", err)
	}
	return matcher
}

func TestResourceSelectorMatcherAddMergesSelectors(t *testing.T) {
	nameA := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "a"})
	nameB := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "b"})
	labelProd := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}}})
	labelDev := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}})

	var merged ResourceSelectorMatcher
	merged.Add(nameA)
	merged.Add(nameA)
	merged.Add(nameB)
	merged.Add(labelProd)
	merged.Add(labelProd)
	merged.Add(labelDev)

	if merged.MatchesAll() {
		t.Fatal("merged matcher unexpectedly matches all")
	}
	if len(merged.labels) != 2 {
		t.Fatalf("merged matcher has %d label selectors, want 2; duplicate selectors must be dropped", len(merged.labels))
	}
	if got := merged.Names(); len(got) != 2 || !slices.Contains(got, "a") || !slices.Contains(got, "b") {
		t.Fatalf("merged.Names() = %v, want the names a and b without duplicates", got)
	}
	if !merged.NeedsScan() {
		t.Fatal("merged matcher with label selectors must need a bucket scan")
	}
}

func TestResourceSelectorMatcherAddAndMatch(t *testing.T) {
	nameA := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "a"})
	nameB := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "b"})
	labelProd := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}}})
	labelDev := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}}})

	var merged ResourceSelectorMatcher
	merged.Add(nameA)
	merged.Add(nameA)
	merged.Add(nameB)
	merged.Add(labelProd)
	merged.Add(labelProd)
	merged.Add(labelDev)

	if !merged.Matches("a", nil) || !merged.Matches("b", nil) {
		t.Fatal("merged matcher must match every name selector")
	}
	if merged.Matches("c", nil) {
		t.Fatal("merged matcher unexpectedly matched an unlisted name")
	}
	if got := merged.Priority("a", nil); got != PriorityMatchName {
		t.Fatalf("merged.Priority() for a name selector = %v, want %v", got, PriorityMatchName)
	}
	if !merged.Matches("other", labels.Set{"env": "prod"}) || !merged.Matches("other", labels.Set{"env": "dev"}) {
		t.Fatal("merged matcher must match any label selector")
	}
	if got := merged.Priority("other", labels.Set{"env": "prod"}); got != PriorityMatchLabelSelector {
		t.Fatalf("merged.Priority() for a label selector = %v, want %v", got, PriorityMatchLabelSelector)
	}
	if merged.Matches("other", labels.Set{"env": "test"}) {
		t.Fatal("merged matcher unexpectedly matched unrelated labels")
	}
	if got := merged.Priority("other", labels.Set{"env": "test"}); got != PriorityMisMatch {
		t.Fatalf("merged.Priority() for unrelated labels = %v, want %v", got, PriorityMisMatch)
	}
}

func TestResourceSelectorMatcherSingleSelector(t *testing.T) {
	nameA := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "a"})
	labelProd := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}}})

	if !nameA.Matches("a", nil) || nameA.Matches("other", labels.Set{"env": "prod"}) {
		t.Fatal("name-only matcher must only match the listed name")
	}
	if got := nameA.Names(); len(got) != 1 || got[0] != "a" || nameA.NeedsScan() {
		t.Fatalf("name-only matcher Names() = %v, NeedsScan() = %v; want [a] and no scan", got, nameA.NeedsScan())
	}
	if !labelProd.Matches("other", labels.Set{"env": "prod"}) || labelProd.Matches("a", nil) {
		t.Fatal("label matcher must match by labels only")
	}
	if len(labelProd.Names()) != 0 || !labelProd.NeedsScan() {
		t.Fatalf("label matcher Names() = %v, NeedsScan() = %v; want no names and a required scan", labelProd.Names(), labelProd.NeedsScan())
	}
}

func TestResourceSelectorMatcherEmptyLabelSelector(t *testing.T) {
	nameA := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "a"})
	labelProd := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}}})
	empty := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{}})
	if !empty.MatchesAll() || empty.Priority("", nil) != PriorityMatchAll {
		t.Fatalf("empty label selector must match all with match all priority, got matchesAll=%v priority=%v",
			empty.MatchesAll(), empty.Priority("", nil))
	}
	if len(empty.Names()) != 0 || !empty.NeedsScan() {
		t.Fatalf("empty label matcher Names() = %v, NeedsScan() = %v; want no names and a required scan", empty.Names(), empty.NeedsScan())
	}
	var emptyMerged ResourceSelectorMatcher
	emptyMerged.Add(nameA)
	emptyMerged.Add(labelProd)
	emptyMerged.Add(empty)
	if !emptyMerged.MatchesAll() || len(emptyMerged.names) != 0 || len(emptyMerged.labels) != 0 {
		t.Fatalf("empty label selector must absorb other selectors, got names=%v labels=%d", emptyMerged.names, len(emptyMerged.labels))
	}
	if !emptyMerged.Matches("missing", nil) || !emptyMerged.Matches("other", labels.Set{"env": "test"}) {
		t.Fatal("matcher absorbed by empty label selector must match everything")
	}
	if len(emptyMerged.Names()) != 0 || !emptyMerged.NeedsScan() {
		t.Fatalf("matcher absorbed by empty label selector Names() = %v, NeedsScan() = %v; want no names and a required scan",
			emptyMerged.Names(), emptyMerged.NeedsScan())
	}
}

func TestResourceSelectorMatcherMatchAllSelector(t *testing.T) {
	nameA := compileResourceSelector(t, policyv1alpha1.ResourceSelector{Name: "a"})
	labelProd := compileResourceSelector(t, policyv1alpha1.ResourceSelector{LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}}})
	matchAll := compileResourceSelector(t, policyv1alpha1.ResourceSelector{})
	var matchAllMerged ResourceSelectorMatcher
	matchAllMerged.Add(nameA)
	matchAllMerged.Add(labelProd)
	matchAllMerged.Add(matchAll)
	if !matchAllMerged.MatchesAll() || len(matchAllMerged.names) != 0 || len(matchAllMerged.labels) != 0 {
		t.Fatalf("match-all selector must absorb other selectors, got names=%v labels=%d", matchAllMerged.names, len(matchAllMerged.labels))
	}
	if !matchAllMerged.Matches("missing", nil) || matchAllMerged.Priority("missing", nil) != PriorityMatchAll {
		t.Fatal("matcher absorbed by match-all selector must match everything with match-all priority")
	}
	if len(matchAllMerged.Names()) != 0 || !matchAllMerged.NeedsScan() {
		t.Fatalf("matcher absorbed by match-all selector Names() = %v, NeedsScan() = %v; want no names and a required scan",
			matchAllMerged.Names(), matchAllMerged.NeedsScan())
	}
}

func TestClusterMatches(t *testing.T) {
	cluster := &clusterv1alpha1.Cluster{
		ObjectMeta: metav1.ObjectMeta{
			Name: "cluster1",
			Labels: map[string]string{
				"foo": "bar",
			},
		},
		Spec: clusterv1alpha1.ClusterSpec{
			Zones:    []string{"zone1", "zone2", "zone3"},
			Region:   "region1",
			Provider: "provider1",
		},
	}

	tests := []struct {
		name     string
		affinity policyv1alpha1.ClusterAffinity
		want     bool
	}{
		{
			name: "test cluster excluded and names",
			affinity: policyv1alpha1.ClusterAffinity{
				ExcludeClusters: []string{cluster.Name},
				ClusterNames:    []string{cluster.Name},
			},
			want: false,
		},
		{
			name: "test cluster excluded and label selector",
			affinity: policyv1alpha1.ClusterAffinity{
				ExcludeClusters: []string{cluster.Name},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
			},
			want: false,
		},
		{
			name: "test cluster excluded and field selector",
			affinity: policyv1alpha1.ClusterAffinity{
				ExcludeClusters: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: false,
		},
		{
			name: "test cluster names",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
			},
			want: true,
		},
		{
			name: "test cluster names not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{"cluster2"},
			},
			want: false,
		},
		{
			name: "test cluster names and label selector",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				ClusterNames: []string{cluster.Name},
			},
			want: true,
		},
		{
			name: "test cluster names and label selector not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "unmatched"},
				},
				ClusterNames: []string{cluster.Name},
			},
			want: false,
		},
		{
			name: "test cluster names and field selector(zone & region)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
						{Key: RegionField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: true,
		},
		{
			name: "test cluster names and field selector(provider)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: true,
		},
		{
			name: "test cluster names and field selector(region)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: true,
		},
		{
			name: "test cluster names and field selector(zone not in)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpNotIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: false,
		},
		{
			name: "test cluster names and field selector(provider not in)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: false,
		},
		{
			name: "test cluster names and field selector(region not in)",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: false,
		},
		{
			name: "test label selector and field selector(zone)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: true,
		},
		{
			name: "test label selector and field selector(provider)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: true,
		},
		{
			name: "test label selector and field selector(region)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: true,
		},
		{
			name: "test label selector and field selector(zone not in)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpNotIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: false,
		},
		{
			name: "test label selector and field selector(provider)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: false,
		},
		{
			name: "test label selector and field selector(region)",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: false,
		},
		{
			name: "test label selector",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
			},
			want: true,
		},
		{
			name: "test label selector not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "unmatched"},
				},
			},
			want: false,
		},
		{
			name:     "test empty cluster affinity matched",
			affinity: policyv1alpha1.ClusterAffinity{},
			want:     true,
		},
		{
			name: "test label selector error",
			affinity: policyv1alpha1.ClusterAffinity{
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"": "bar"},
				},
			},
			want: false,
		},
		{
			name: "test field selector error",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ""},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector zone matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: true,
		},
		{
			name: "test field selector zone partially matched",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpNotIn, Values: cluster.Spec.Zones},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector zone not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: []string{"zone2"}},
					},
				},
			},
			want: true,
		},
		{
			name: "test field selector region matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: true,
		},
		{
			name: "test field selector region not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Region}},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector region not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				ClusterNames: []string{cluster.Name},
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: RegionField, Operator: corev1.NodeSelectorOpIn, Values: []string{"region2"}},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector provider matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: true,
		},
		{
			name: "test field selector provider not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpNotIn, Values: []string{cluster.Spec.Provider}},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector provider not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ProviderField, Operator: corev1.NodeSelectorOpIn, Values: []string{"provider2"}},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector other key not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{cluster.Name}},
					},
				},
			},
			want: false,
		},
		{
			name: "test field selector cluster names and label selector",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				ClusterNames: []string{cluster.Name},
			},
			want: true,
		},
		{
			name: "test field selector cluster names and label selector not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				ClusterNames: []string{"cluster2"},
			},
			want: false,
		},
		{
			name: "test field selector cluster names and label selector not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpNotIn, Values: cluster.Spec.Zones},
					},
				},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "bar"},
				},
				ClusterNames: []string{cluster.Name},
			},
			want: false,
		},
		{
			name: "test field selector cluster names and label selector not matched",
			affinity: policyv1alpha1.ClusterAffinity{
				FieldSelector: &policyv1alpha1.FieldSelector{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{Key: ZoneField, Operator: corev1.NodeSelectorOpIn, Values: cluster.Spec.Zones},
					},
				},
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"foo": "Unmatched"},
				},
				ClusterNames: []string{cluster.Name},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClusterMatches(cluster, tt.affinity); got != tt.want {
				t.Errorf("ClusterMatches() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResourceMatchSelectors(t *testing.T) {
	resource := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":      "test",
				"namespace": "default",
				"labels": map[string]any{
					"foo": "bar",
				},
			},
		},
	}
	matched := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod"}
	unmatched := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Unmatched"}

	if !ResourceMatches(resource, matched) {
		t.Error("matched shall be matched")
		return
	}
	if ResourceMatches(resource, unmatched) {
		t.Error("unmatched shall not be matched")
		return
	}

	type args struct {
		selectors []policyv1alpha1.ResourceSelector
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "empty",
			args: args{
				selectors: nil,
			},
			want: false,
		},
		{
			name: "selectors are [matched, unmatched]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{matched, unmatched},
			},
			want: true,
		},
		{
			name: "selectors are [unmatched, matched]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{unmatched, matched},
			},
			want: true,
		},
		{
			name: "selectors are [unmatched, unmatched]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{unmatched, unmatched},
			},
			want: false,
		},
		{
			name: "selectors are [matched, matched]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{matched, matched},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResourceMatchSelectors(resource, tt.args.selectors...); got != tt.want {
				t.Errorf("ResourceMatchSelectors() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResourceMatchSelectorsPriority(t *testing.T) {
	resource := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":      "test",
				"namespace": "default",
				"labels": map[string]any{
					"foo": "bar",
				},
			},
		},
	}

	p1 := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod"}
	p3 := policyv1alpha1.ResourceSelector{APIVersion: "v1", Kind: "Pod", Name: "test"}

	if p := ResourceSelectorPriority(resource, p1); p != PriorityMatchAll {
		t.Errorf("p1 shall not be %v", p)
		return
	}
	if p := ResourceSelectorPriority(resource, p3); p != PriorityMatchName {
		t.Errorf("p3 shall not be %v", p)
		return
	}

	type args struct {
		selectors []policyv1alpha1.ResourceSelector
	}
	tests := []struct {
		name string
		args args
		want ImplicitPriority
	}{
		{
			name: "empty",
			args: args{
				selectors: nil,
			},
			want: 0,
		},
		{
			name: "priority of selectors are [1, 1]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{p1, p1},
			},
			want: 1,
		},
		{
			name: "priority of selectors are [1, 3]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{p1, p3},
			},
			want: 3,
		},
		{
			name: "priority of selectors are [3, 1]",
			args: args{
				selectors: []policyv1alpha1.ResourceSelector{p3, p1},
			},
			want: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResourceMatchSelectorsPriority(resource, tt.args.selectors...); got != tt.want {
				t.Errorf("ResourceMatchSelectorsPriority() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_extractClusterFields(t *testing.T) {
	type args struct {
		cluster *clusterv1alpha1.Cluster
	}
	tests := []struct {
		name string
		args args
		want labels.Set
	}{
		{
			name: "empty",
			args: args{
				cluster: &clusterv1alpha1.Cluster{},
			},
			want: labels.Set{},
		},
		{
			name: "provider is set",
			args: args{
				cluster: &clusterv1alpha1.Cluster{
					Spec: clusterv1alpha1.ClusterSpec{
						Provider: "foo",
					},
				},
			},
			want: labels.Set{
				ProviderField: "foo",
			},
		},
		{
			name: "region is set",
			args: args{
				cluster: &clusterv1alpha1.Cluster{
					Spec: clusterv1alpha1.ClusterSpec{
						Region: "foo",
					},
				},
			},
			want: labels.Set{
				RegionField: "foo",
			},
		},
		{
			name: "all are set",
			args: args{
				cluster: &clusterv1alpha1.Cluster{
					Spec: clusterv1alpha1.ClusterSpec{
						Provider: "foo",
						Region:   "bar",
					},
				},
			},
			want: labels.Set{
				ProviderField: "foo",
				RegionField:   "bar",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractClusterFields(tt.args.cluster); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("extractClusterFields() = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_matchZones(t *testing.T) {
	tests := []struct {
		name                string
		zoneMatchExpression *corev1.NodeSelectorRequirement
		zones               []string
		matched             bool
	}{
		{
			name: "empty zones for In operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpIn,
				Values:   []string{"foo"},
			},
			zones:   nil,
			matched: false,
		},
		{
			name: "overlapping zones for In operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpIn,
				Values:   []string{"foo"},
			},
			zones:   []string{"foo", "bar"},
			matched: true,
		},
		{
			name: "all zones for In operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpIn,
				Values:   []string{"foo", "bar"},
			},
			zones:   []string{"foo", "bar"},
			matched: true,
		},
		{
			name: "empty zones for NotIn operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpNotIn,
				Values:   []string{"foo"},
			},
			zones:   nil,
			matched: true,
		},
		{
			name: "partial zones for NotIn operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpNotIn,
				Values:   []string{"foo"},
			},
			zones:   []string{"foo", "bar"},
			matched: false,
		},
		{
			name: "empty zones for Exists operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpExists,
				Values:   nil,
			},
			zones:   nil,
			matched: false,
		},
		{
			name: "empty zones for DoesNotExist operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpDoesNotExist,
				Values:   nil,
			},
			zones:   nil,
			matched: true,
		},
		{
			name: "unknown operator",
			zoneMatchExpression: &corev1.NodeSelectorRequirement{
				Key:      ZoneField,
				Operator: corev1.NodeSelectorOpGt,
				Values:   nil,
			},
			zones:   []string{"foo"},
			matched: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchZones(tt.zoneMatchExpression, tt.zones); got != tt.matched {
				t.Errorf("matchZones() got %v, but expected %v", got, tt.matched)
			}
		})
	}
}

func TestExtractUniqueNamespacedSelectors(t *testing.T) {
	tests := []struct {
		name      string
		selectors []policyv1alpha1.ResourceSelector
		want      []policyv1alpha1.ResourceSelector
	}{
		{
			name:      "empty selectors",
			selectors: nil,
			want:      nil,
		},
		{
			name: "single selector",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
			},
			want: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
			},
		},
		{
			name: "multiple different selectors",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
				{
					APIVersion: "v1",
					Kind:       "Service",
				},
			},
			want: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
				{
					APIVersion: "v1",
					Kind:       "Service",
				},
			},
		},
		{
			name: "duplicate selectors should be deduplicated",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
				{
					APIVersion: "v1",
					Kind:       "Pod", // duplicate
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment", // duplicate
				},
			},
			want: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "v1",
					Kind:       "Pod",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
			},
		},
		{
			name: "selectors with same kind but different API versions",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "extensions/v1beta1",
					Kind:       "Deployment",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
			},
			want: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "extensions/v1beta1",
					Kind:       "Deployment",
				},
				{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
			},
		},
		{
			name: "selectors with custom resources",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "custom.io/v1alpha1",
					Kind:       "CustomResource",
				},
				{
					APIVersion: "example.com/v1beta1",
					Kind:       "ExampleResource",
				},
			},
			want: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "custom.io/v1alpha1",
					Kind:       "CustomResource",
				},
				{
					APIVersion: "example.com/v1beta1",
					Kind:       "ExampleResource",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractUniqueNamespacedSelectors(tt.selectors)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ExtractUniqueNamespacedSelectors() = %v, want %v", got, tt.want)
			}
		})
	}
}
