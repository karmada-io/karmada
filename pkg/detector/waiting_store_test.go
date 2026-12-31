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

package detector

import (
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"

	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/keys"
)

func TestWaitingObjectStoreMatchesResourceSelectors(t *testing.T) {
	objects := []*unstructured.Unstructured{
		newWaitingStoreTestObject("apps/v1", "Deployment", "default", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "default", "other", map[string]string{"env": "dev"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("v1", "ConfigMap", "default", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("apps/v1beta1", "Deployment", "default", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("apps/v1", "StatefulSet", "default", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "default", "unlabeled", nil),
	}
	detector := &ResourceDetector{}
	for _, object := range objects {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		detector.AddWaiting(key, object)
	}

	tests := []struct {
		name      string
		selectors []policyv1alpha1.ResourceSelector
		want      []keys.ClusterWideKey
	}{
		{
			name: "exact namespaced object",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "demo",
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}},
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
			},
		},
		{
			name: "same name across namespaces",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment", Name: "demo",
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
			},
		},
		{
			name: "namespaced label selector",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default",
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
			},
		},
		{
			name: "global label expression",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment",
				LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
					Key: "env", Operator: metav1.LabelSelectorOpIn, Values: []string{"prod"},
				}}},
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
			},
		},
		{
			name: "global and namespace selectors are combined",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "apps/v1", Kind: "Deployment",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
				},
				{
					APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "dev"}},
				},
			},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "other"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
			},
		},
		{
			name: "missing global GVK does not stop other selectors",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{APIVersion: "batch/v1", Kind: "Job"},
				{APIVersion: "v1", Kind: "ConfigMap", Namespace: "default", Name: "demo"},
			},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Version: "v1", Kind: "ConfigMap", Namespace: "default", Name: "demo"},
			},
		},
		{
			name: "overlapping selectors are deduplicated",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default"},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
			},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "other"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "unlabeled"},
			},
		},
		{
			name: "same namespace and name with different API version does not match",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1beta1", Kind: "Deployment", Namespace: "default", Name: "demo",
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1beta1", Kind: "Deployment", Namespace: "default", Name: "demo"},
			},
		},
		{
			name: "same version with different kind does not match",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "StatefulSet", Namespace: "default", Name: "demo",
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "StatefulSet", Namespace: "default", Name: "demo"},
			},
		},
		{
			name: "namespace mismatch does not match",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-b", Name: "demo",
			}},
			want: nil,
		},
		{
			name: "explicit empty label selector matches all objects including unlabeled",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment",
				LabelSelector: &metav1.LabelSelector{},
			}},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "demo"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "other"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "unlabeled"},
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
			},
		},
		{
			name: "unmatched label selector does not match",
			selectors: []policyv1alpha1.ResourceSelector{{
				APIVersion: "apps/v1", Kind: "Deployment",
				LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "staging"}},
			}},
			want: nil,
		},
		{
			name: "invalid label selector does not break other selectors",
			selectors: []policyv1alpha1.ResourceSelector{
				{
					APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"": "invalid"}},
				},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "default", Name: "other"},
			},
			want: []keys.ClusterWideKey{
				{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "default", Name: "other"},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			want := sets.New(test.want...)
			got := sets.New(detector.GetMatching(test.selectors)...)
			if !got.Equal(want) {
				t.Fatalf("GetMatching() = %v, want %v", got, want)
			}
		})
	}
}

func TestWaitingObjectStoreNamespaceLessSelectorClusterScopedFastPath(t *testing.T) {
	// A GVK has a single scope, so a hit in the empty-namespace bucket proves
	// there are no namespaced objects of the same GVK. This artificial
	// mixed-scope state verifies that namespace-less selectors return after
	// inspecting the empty-namespace bucket instead of scanning all namespaces.
	clusterScoped := newWaitingStoreTestObject("example.com/v1", "Widget", "", "shared", map[string]string{"scope": "cluster"})
	namespaced := newWaitingStoreTestObject("example.com/v1", "Widget", "default", "shared", map[string]string{"scope": "cluster"})

	detector := &ResourceDetector{}
	for _, object := range []*unstructured.Unstructured{clusterScoped, namespaced} {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		detector.AddWaiting(key, object)
	}

	clusterScopedKey, err := keys.ClusterWideKeyFunc(clusterScoped)
	if err != nil {
		t.Fatalf("failed to build cluster-scoped key: %v", err)
	}
	namespacedKey, err := keys.ClusterWideKeyFunc(namespaced)
	if err != nil {
		t.Fatalf("failed to build namespaced key: %v", err)
	}

	tests := []struct {
		name     string
		selector policyv1alpha1.ResourceSelector
	}{
		{
			name: "name selector",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "example.com/v1",
				Kind:       "Widget",
				Name:       "shared",
			},
		},
		{
			name: "label selector",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "example.com/v1",
				Kind:       "Widget",
				LabelSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"scope": "cluster"},
				},
			},
		},
		{
			name: "match all",
			selector: policyv1alpha1.ResourceSelector{
				APIVersion: "example.com/v1",
				Kind:       "Widget",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := sets.New(detector.GetMatching([]policyv1alpha1.ResourceSelector{test.selector})...)
			if !got.Has(clusterScopedKey) {
				t.Fatalf("GetMatching() = %v, want cluster-scoped key %v", got, clusterScopedKey)
			}
			if got.Has(namespacedKey) {
				t.Fatalf("GetMatching() = %v, must not scan namespace buckets after a cluster-scoped hit", got)
			}
		})
	}
}

func TestCompileWaitingObjectSelectorsAbsorbsMatchAll(t *testing.T) {
	type matcherCheck struct {
		name   string
		labels labels.Set
		want   bool
	}
	type wantMatcher struct {
		matchAll  bool
		names     []string
		needsScan bool
		checks    []matcherCheck
	}
	tests := []struct {
		name      string
		selectors []policyv1alpha1.ResourceSelector
		want      map[string]wantMatcher
	}{
		{
			name: "global match-all absorbs every selector of the GVK",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
				{
					APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
				},
				{APIVersion: "apps/v1", Kind: "Deployment"},
			},
			want: map[string]wantMatcher{
				"": {
					matchAll:  true,
					needsScan: true,
					checks: []matcherCheck{
						{name: "demo", labels: labels.Set{"env": "prod"}, want: true},
						{name: "anything", want: true},
					},
				},
			},
		},
		{
			name: "namespace match-all only absorbs its own namespace",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
				{
					APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a",
					LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
				},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a"},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-b", Name: "other"},
			},
			want: map[string]wantMatcher{
				"team-a": {
					matchAll:  true,
					needsScan: true,
					checks: []matcherCheck{
						{name: "demo", labels: labels.Set{"env": "prod"}, want: true},
					},
				},
				"team-b": {
					names: []string{"other"},
					checks: []matcherCheck{
						{name: "other", want: true},
						{name: "demo", labels: labels.Set{"env": "prod"}, want: false},
					},
				},
			},
		},
		{
			name: "duplicate name selectors are deduplicated",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-b", Name: "other"},
			},
			want: map[string]wantMatcher{
				"team-a": {names: []string{"demo"}},
				"team-b": {names: []string{"other"}},
			},
		},
		{
			name: "empty label selector absorbs selectors of its namespace",
			selectors: []policyv1alpha1.ResourceSelector{
				{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a", Name: "demo"},
				{
					APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a",
					LabelSelector: &metav1.LabelSelector{},
				},
			},
			want: map[string]wantMatcher{
				"team-a": {
					matchAll:  true,
					needsScan: true,
					checks: []matcherCheck{
						{name: "missing", want: true},
					},
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			matchers := compileWaitingObjectSelectors(test.selectors)
			if len(matchers) != len(test.want) {
				t.Fatalf("compileWaitingObjectSelectors() returned %d matchers, want %d", len(matchers), len(test.want))
			}
			for _, matcher := range matchers {
				want, exists := test.want[matcher.namespace]
				if !exists {
					t.Fatalf("unexpected matcher for namespace %q: %+v", matcher.namespace, matcher)
				}
				if matcher.matcher.MatchesAll() != want.matchAll {
					t.Fatalf("matcher for namespace %q MatchesAll() = %v, want %v", matcher.namespace, matcher.matcher.MatchesAll(), want.matchAll)
				}
				if got := matcher.matcher.Names(); len(got) != len(want.names) || !sets.New(got...).Equal(sets.New(want.names...)) {
					t.Fatalf("matcher for namespace %q Names() = %v, want %v", matcher.namespace, got, want.names)
				}
				if matcher.matcher.NeedsScan() != want.needsScan {
					t.Fatalf("matcher for namespace %q NeedsScan() = %v, want %v", matcher.namespace, matcher.matcher.NeedsScan(), want.needsScan)
				}
				for _, check := range want.checks {
					if got := matcher.matcher.Matches(check.name, check.labels); got != check.want {
						t.Fatalf("matcher for namespace %q Matches(%q, %v) = %v, want %v",
							matcher.namespace, check.name, check.labels, got, check.want)
					}
				}
			}
		})
	}
}

func TestWaitingObjectStoreNamespaceScopedSelectorDoesNotLeak(t *testing.T) {
	objects := []*unstructured.Unstructured{
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "a-match", map[string]string{"app": "a"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "a-other", map[string]string{"app": "other"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-b", "b-match", map[string]string{"tenant": "b"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-b", "b-a", map[string]string{"app": "a"}),
	}

	detector := &ResourceDetector{}
	for _, object := range objects {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		detector.AddWaiting(key, object)
	}

	selectors := []policyv1alpha1.ResourceSelector{
		{
			APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "a"}},
		},
		{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "b"}},
		},
	}

	want := sets.New[keys.ClusterWideKey]()
	for _, object := range []*unstructured.Unstructured{objects[0], objects[2]} {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build expected key: %v", err)
		}
		want.Insert(key)
	}

	got := sets.New(detector.GetMatching(selectors)...)
	if !got.Equal(want) {
		t.Fatalf("GetMatching() = %v, want %v", got, want)
	}
}

func TestCompileWaitingObjectSelectorsDropsInvalidAndDuplicateSelectors(t *testing.T) {
	matchers := compileWaitingObjectSelectors([]policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1/extra", Kind: "Deployment"},
		{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
		},
		{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": "prod"}},
		},
		{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "env", Operator: metav1.LabelSelectorOpIn},
			}},
		},
	})

	if len(matchers) != 1 {
		t.Fatalf("compileWaitingObjectSelectors() returned %d matchers, want 1", len(matchers))
	}
	matcher := matchers[0].matcher
	if matcher.MatchesAll() {
		t.Fatalf("matcher = %+v, want a label-only matcher after dropping invalid selectors", matcher)
	}
	if len(matcher.Names()) != 0 || !matcher.NeedsScan() {
		t.Fatalf("matcher Names() = %v, NeedsScan() = %v; want a label-only matcher that scans the bucket", matcher.Names(), matcher.NeedsScan())
	}
	if !matcher.Matches("prod", labels.Set{"env": "prod"}) || matcher.Matches("prod", labels.Set{"env": "dev"}) {
		t.Fatal("matcher must keep the valid label selector and drop duplicate or invalid selectors")
	}
}

func TestWaitingObjectStoreTracksLabelUpdatesAndDeletion(t *testing.T) {
	object := newWaitingStoreTestObject("apps/v1", "Deployment", "default", "demo", map[string]string{"env": "prod"})
	key, err := keys.ClusterWideKeyFunc(object)
	if err != nil {
		t.Fatalf("failed to build object key: %v", err)
	}
	detector := &ResourceDetector{}
	detector.AddWaiting(key, object)

	selectorFor := func(env string) []policyv1alpha1.ResourceSelector {
		return []policyv1alpha1.ResourceSelector{{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": env}},
		}}
	}

	if !sets.New(detector.GetMatching(selectorFor("prod"))...).Has(key) {
		t.Fatal("object must match its current labels")
	}

	object.SetLabels(map[string]string{"env": "dev"})
	detector.AddWaiting(key, object)
	if sets.New(detector.GetMatching(selectorFor("prod"))...).Has(key) {
		t.Fatal("object must not match labels it no longer has")
	}
	if !sets.New(detector.GetMatching(selectorFor("dev"))...).Has(key) {
		t.Fatal("object must match its updated labels")
	}

	detector.RemoveWaiting(key)
	if got := detector.GetMatching(selectorFor("dev")); len(got) != 0 {
		t.Fatalf("GetMatching() = %v after removal, want no match", got)
	}
}

func TestWaitingObjectStoreMatchAllAbsorbsOtherSelectors(t *testing.T) {
	objects := []*unstructured.Unstructured{
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "a", map[string]string{"app": "a"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "b", map[string]string{"app": "b"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-b", "c", map[string]string{"app": "a"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-b", "d", map[string]string{"tenant": "x"}),
	}

	detector := &ResourceDetector{}
	want := sets.New[keys.ClusterWideKey]()
	for _, object := range objects {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		detector.AddWaiting(key, object)
		want.Insert(key)
	}

	selectors := []policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "Deployment"},
		{
			APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "a"}},
		},
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-b", Name: "c"},
		{APIVersion: "apps/v1", Kind: "Deployment", Name: "a"},
	}

	got := sets.New(detector.GetMatching(selectors)...)
	if !got.Equal(want) {
		t.Fatalf("GetMatching() = %v, want every waiting object %v", got, want)
	}
}

func TestWaitingObjectStoreNamespaceMatchAll(t *testing.T) {
	objects := []*unstructured.Unstructured{
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "a", map[string]string{"app": "a"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "b", map[string]string{"app": "b"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "team-b", "c", map[string]string{"app": "a"}),
	}

	detector := &ResourceDetector{}
	for _, object := range objects {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		detector.AddWaiting(key, object)
	}

	want := sets.New[keys.ClusterWideKey]()
	for _, object := range objects[:2] {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build expected key: %v", err)
		}
		want.Insert(key)
	}

	selectors := []policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-a"},
	}

	got := sets.New(detector.GetMatching(selectors)...)
	if !got.Equal(want) {
		t.Fatalf("GetMatching() = %v, want %v", got, want)
	}
}

func TestWaitingObjectStoreIgnoresMissingTargets(t *testing.T) {
	object := newWaitingStoreTestObject("apps/v1", "Deployment", "team-a", "a", map[string]string{"app": "a"})
	key, err := keys.ClusterWideKeyFunc(object)
	if err != nil {
		t.Fatalf("failed to build object key: %v", err)
	}
	detector := &ResourceDetector{}
	detector.AddWaiting(key, object)

	// Removing objects with an unknown GVK, namespace, or name is a no-op.
	detector.RemoveWaiting(keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "StatefulSet", Namespace: "team-a", Name: "x"})
	detector.RemoveWaiting(keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-z", Name: "x"})
	detector.RemoveWaiting(keys.ClusterWideKey{Group: "apps", Version: "v1", Kind: "Deployment", Namespace: "team-a", Name: "missing"})

	selectors := []policyv1alpha1.ResourceSelector{
		{APIVersion: "apps/v1", Kind: "StatefulSet", Name: "x"},
		{APIVersion: "apps/v1", Kind: "DaemonSet"},
		{APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-z", Name: "x"},
		{
			APIVersion: "apps/v1", Kind: "Deployment", Namespace: "team-z",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "a"}},
		},
	}

	if got := detector.GetMatching(selectors); len(got) != 0 {
		t.Fatalf("GetMatching() = %v, want no match", got)
	}
}

func TestWaitingObjectStoreConcurrentLabelUpdates(t *testing.T) {
	objects := []*unstructured.Unstructured{
		newWaitingStoreTestObject("apps/v1", "Deployment", "default", "demo", map[string]string{"env": "prod"}),
		newWaitingStoreTestObject("apps/v1", "Deployment", "default", "other", map[string]string{"env": "dev"}),
	}
	objectKeys := make([]keys.ClusterWideKey, len(objects))
	detector := &ResourceDetector{}
	for i, object := range objects {
		key, err := keys.ClusterWideKeyFunc(object)
		if err != nil {
			t.Fatalf("failed to build object key: %v", err)
		}
		objectKeys[i] = key
		detector.AddWaiting(key, object)
	}
	knownKeys := sets.New(objectKeys...)
	selectorFor := func(env string) []policyv1alpha1.ResourceSelector {
		return []policyv1alpha1.ResourceSelector{{
			APIVersion: "apps/v1", Kind: "Deployment",
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"env": env}},
		}}
	}
	prodSelectors := selectorFor("prod")
	devSelectors := selectorFor("dev")

	const (
		workers = 16
		rounds  = 100
	)
	var wg sync.WaitGroup
	wg.Add(workers * 2)
	for worker := range workers {
		go func(worker int) {
			defer wg.Done()
			for round := range rounds {
				index := worker % len(objects)
				env := "prod"
				if round%2 == 1 {
					env = "dev"
				}
				object := objects[index].DeepCopy()
				object.SetLabels(map[string]string{"env": env})
				detector.AddWaiting(objectKeys[index], object)
			}
		}(worker)
		go func() {
			defer wg.Done()
			for range rounds {
				for _, matched := range detector.GetMatching(prodSelectors) {
					if !knownKeys.Has(matched) {
						t.Errorf("GetMatching() returned unexpected key %v", matched)
					}
				}
				for _, matched := range detector.GetMatching(devSelectors) {
					if !knownKeys.Has(matched) {
						t.Errorf("GetMatching() returned unexpected key %v", matched)
					}
				}
			}
		}()
	}
	wg.Wait()

	if got := detector.waitingObjects.Len(); got != len(objects) {
		t.Fatalf("waiting object count after concurrent label updates = %d, want %d", got, len(objects))
	}

	for i, object := range objects {
		object = object.DeepCopy()
		object.SetLabels(map[string]string{"env": "prod"})
		detector.AddWaiting(objectKeys[i], object)
	}
	if got := sets.New(detector.GetMatching(prodSelectors)...); !got.Equal(knownKeys) {
		t.Fatalf("GetMatching(prod) = %v, want %v", got, knownKeys)
	}
	if got := detector.GetMatching(devSelectors); len(got) != 0 {
		t.Fatalf("GetMatching(dev) = %v, want no match", got)
	}
}

func newWaitingStoreTestObject(apiVersion, kind, namespace, name string, objectLabels map[string]string) *unstructured.Unstructured {
	object := &unstructured.Unstructured{}
	object.SetAPIVersion(apiVersion)
	object.SetKind(kind)
	object.SetNamespace(namespace)
	object.SetName(name)
	object.SetLabels(objectLabels)
	return object
}
