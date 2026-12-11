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

package server

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes/fake"
	listcorev1 "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
)

func TestResolveCandidatePods(t *testing.T) {
	workerSelector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "worker"}}
	roleSelector := metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
		Key: "role", Operator: metav1.LabelSelectorOpIn, Values: []string{"worker", "manager"},
	}}}
	worker := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "worker", UID: "worker-uid", Labels: map[string]string{"app": "worker", "role": "worker"}},
		Spec:       corev1.PodSpec{NodeName: "node1"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	manager := worker.DeepCopy()
	manager.Name, manager.UID, manager.Labels = "manager", "manager-uid", map[string]string{"role": "manager"}
	otherNamespace := worker.DeepCopy()
	otherNamespace.Namespace, otherNamespace.UID = "team-b", "other-uid"
	pending := worker.DeepCopy()
	pending.Name, pending.UID, pending.Status.Phase = "pending", "pending-uid", corev1.PodPending
	unbound := worker.DeepCopy()
	unbound.Name, unbound.UID, unbound.Spec.NodeName = "unbound", "unbound-uid", ""
	succeeded := worker.DeepCopy()
	succeeded.Name, succeeded.UID, succeeded.Status.Phase = "succeeded", "succeeded-uid", corev1.PodSucceeded
	failed := worker.DeepCopy()
	failed.Name, failed.UID, failed.Status.Phase = "failed", "failed-uid", corev1.PodFailed
	terminating := worker.DeepCopy()
	deletionTime := metav1.Now()
	terminating.Name, terminating.UID = "terminating", "terminating-uid"
	terminating.DeletionTimestamp = &deletionTime

	indexer := newPodInformer(fake.NewClientset(), 0).GetIndexer()
	pods := []*corev1.Pod{worker, manager, otherNamespace, pending, unbound, succeeded, failed, terminating}
	before := make([]*corev1.Pod, len(pods))
	for i, pod := range pods {
		before[i] = pod.DeepCopy()
		require.NoError(t, indexer.Add(pod))
	}
	// The production informer must support indexed namespace lookups.
	indexed, err := indexer.ByIndex(cache.NamespaceIndex, "team-b")
	require.NoError(t, err)
	require.Len(t, indexed, 1)

	groups, err := resolveCandidatePods(t.Context(), listcorev1.NewPodLister(indexer), []*pb.VictimCandidate{
		newPodVictimCandidate(t, "team-b", "binding-b", workerSelector),
		newPodVictimCandidate(t, "team-c", "binding-c", workerSelector),
		newPodVictimCandidate(t, "team-a", "binding-a", workerSelector, roleSelector, metav1.LabelSelector{MatchLabels: map[string]string{"missing": "label"}}),
	})
	require.NoError(t, err)
	require.Len(t, groups, 3)
	assert.Equal(t, []*corev1.Pod{otherNamespace}, groups[0])
	assert.Empty(t, groups[1])
	assert.ElementsMatch(t, []*corev1.Pod{worker, manager, pending, terminating}, groups[2])
	assert.Equal(t, before, pods, "resolver must not mutate cached Pods")
}

func TestResolveCandidatePodsValidation(t *testing.T) {
	selector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "worker"}}
	valid := newPodVictimCandidate(t, "team-a", "binding", selector)
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "worker", UID: "worker-uid", Labels: map[string]string{"app": "worker"}},
		Spec:       corev1.PodSpec{NodeName: "node1"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	for _, tt := range []struct {
		name      string
		candidate *pb.VictimCandidate
		changePod func(*corev1.Pod)
		wantErr   string
	}{
		{name: "nil candidate", wantErr: "nil candidate"},
		{name: "missing namespace", candidate: newPodVictimCandidate(t, "", "binding", selector), wantErr: "namespace"},
		{name: "missing binding name", candidate: newPodVictimCandidate(t, "team-a", "", selector), wantErr: "binding name"},
		{name: "missing selectors", candidate: newPodVictimCandidate(t, "team-a", "binding"), wantErr: "no Pod selectors"},
		{name: "empty selector", candidate: newPodVictimCandidate(t, "team-a", "binding", metav1.LabelSelector{}), wantErr: "empty selector"},
		{name: "empty selector among valid selectors", candidate: newPodVictimCandidate(t, "team-a", "binding", selector, metav1.LabelSelector{}), wantErr: "empty selector"},
		{name: "malformed selector bytes", candidate: &pb.VictimCandidate{Namespace: "team-a", BindingName: "binding", PodSelectorBytes: [][]byte{{0xff}}}, wantErr: "decode"},
		{name: "invalid selector", candidate: newPodVictimCandidate(t, "team-a", "binding", metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: "Invalid"}}}), wantErr: "selector"},
		{name: "no matching Pods", candidate: newPodVictimCandidate(t, "team-a", "binding", metav1.LabelSelector{MatchLabels: map[string]string{"app": "other"}})},
		{name: "only unbound Pods", candidate: valid, changePod: func(p *corev1.Pod) { p.Spec.NodeName = "" }},
		{name: "only terminal Pods", candidate: valid, changePod: func(p *corev1.Pod) { p.Status.Phase = corev1.PodSucceeded }},
		{name: "missing Pod UID", candidate: valid, changePod: func(p *corev1.Pod) { p.UID = "" }, wantErr: "UID"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cachedPod := pod.DeepCopy()
			if tt.changePod != nil {
				tt.changePod(cachedPod)
			}
			lister := newCandidatePodLister(t, cachedPod)
			got, err := resolveCandidatePods(t.Context(), lister, []*pb.VictimCandidate{tt.candidate})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Empty(t, got[0])
		})
	}
}

func TestResolveCandidatePodsDiscardsPartialResults(t *testing.T) {
	selector := metav1.LabelSelector{MatchLabels: map[string]string{"app": "worker"}}
	lister := newCandidatePodLister(t, &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: "worker", UID: "worker-uid", Labels: map[string]string{"app": "worker"}},
		Spec:       corev1.PodSpec{NodeName: "node1"},
	})
	listErr := errors.New("cannot list Pods")
	for _, tt := range []struct {
		name      string
		lister    listcorev1.PodLister
		candidate *pb.VictimCandidate
		wantErr   string
		wantCause error
	}{
		{name: "same Pod belongs to different candidates", lister: lister, candidate: newPodVictimCandidate(t, "team-a", "other", selector), wantErr: "matches multiple candidates"},
		{name: "later lookup fails", lister: failingCandidatePodLister{PodLister: lister, err: listErr}, candidate: newPodVictimCandidate(t, "team-b", "other", selector), wantErr: "team-b/other", wantCause: listErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveCandidatePods(t.Context(), tt.lister, []*pb.VictimCandidate{
				newPodVictimCandidate(t, "team-a", "binding", selector), tt.candidate,
			})
			require.ErrorContains(t, err, tt.wantErr)
			if tt.wantCause != nil {
				assert.ErrorIs(t, err, tt.wantCause)
			}
			assert.Nil(t, got)
		})
	}
}

func TestResolveCandidatePodsContextAndEmptyInput(t *testing.T) {
	got, err := resolveCandidatePods(t.Context(), nil, nil)
	require.NoError(t, err)
	assert.Empty(t, got)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err = resolveCandidatePods(ctx, nil, []*pb.VictimCandidate{{Namespace: "team-a", BindingName: "binding"}})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, got)
}

func newCandidatePodLister(t *testing.T, pods ...*corev1.Pod) listcorev1.PodLister {
	t.Helper()
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	for _, pod := range pods {
		require.NoError(t, indexer.Add(pod))
	}
	return listcorev1.NewPodLister(indexer)
}

func newPodVictimCandidate(t *testing.T, namespace, name string, selectors ...metav1.LabelSelector) *pb.VictimCandidate {
	t.Helper()
	candidate := &pb.VictimCandidate{Namespace: namespace, BindingName: name}
	require.NoError(t, candidate.SetPodSelectors(selectors))
	return candidate
}

type failingCandidatePodLister struct {
	listcorev1.PodLister
	err error
}

func (l failingCandidatePodLister) Pods(namespace string) listcorev1.PodNamespaceLister {
	if namespace == "team-b" {
		return failingCandidatePodNamespaceLister{err: l.err}
	}
	return l.PodLister.Pods(namespace)
}

type failingCandidatePodNamespaceLister struct {
	listcorev1.PodNamespaceLister
	err error
}

func (l failingCandidatePodNamespaceLister) List(labels.Selector) ([]*corev1.Pod, error) {
	return nil, l.err
}
