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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	listcorev1 "k8s.io/client-go/listers/core/v1"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
)

// resolveCandidatePods returns read-only Pod groups in candidate order.
// Candidates without assigned non-terminal Pods have empty groups.
// Any resolution failure discards all groups, so simulation cannot use a partial result.
func resolveCandidatePods(ctx context.Context, podLister listcorev1.PodLister, candidates []*pb.VictimCandidate) ([][]*corev1.Pod, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	groups := make([][]*corev1.Pod, len(candidates))
	podOwners := make(map[types.UID]types.NamespacedName)
	for i, candidate := range candidates {
		if candidate == nil {
			return nil, fmt.Errorf("nil candidate at index %d", i)
		}
		if candidate.Namespace == "" || candidate.BindingName == "" {
			return nil, fmt.Errorf("candidate at index %d must include a namespace and binding name", i)
		}
		binding := types.NamespacedName{Namespace: candidate.Namespace, Name: candidate.BindingName}
		selectors, err := candidatePodSelectors(candidate)
		if err != nil {
			return nil, fmt.Errorf("resolve candidate %s: %w", binding, err)
		}
		pods, err := listCandidatePods(ctx, podLister, candidate.Namespace, selectors)
		if err != nil {
			return nil, fmt.Errorf("resolve candidate %s: %w", binding, err)
		}
		for _, pod := range pods {
			if owner, exists := podOwners[pod.UID]; exists {
				return nil, fmt.Errorf("pod %s/%s matches multiple candidates: %s and %s", pod.Namespace, pod.Name, owner, binding)
			}
			podOwners[pod.UID] = binding
		}
		groups[i] = pods
	}
	return groups, nil
}

func candidatePodSelectors(candidate *pb.VictimCandidate) ([]labels.Selector, error) {
	decoded, err := candidate.UnmarshalPodSelectors()
	if err != nil {
		return nil, fmt.Errorf("decode Pod selectors: %w", err)
	}
	if len(decoded) == 0 {
		return nil, errors.New("no Pod selectors")
	}
	selectors := make([]labels.Selector, len(decoded))
	for i := range decoded {
		selector, err := metav1.LabelSelectorAsSelector(&decoded[i])
		if err != nil {
			return nil, fmt.Errorf("invalid selector at index %d: %w", i, err)
		}
		if selector.Empty() {
			return nil, fmt.Errorf("empty selector at index %d", i)
		}
		selectors[i] = selector
	}
	return selectors, nil
}

func listCandidatePods(ctx context.Context, podLister listcorev1.PodLister, namespace string, selectors []labels.Selector) ([]*corev1.Pod, error) {
	var pods []*corev1.Pod
	seen := sets.New[types.UID]()
	for i, selector := range selectors {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		matches, err := podLister.Pods(namespace).List(selector)
		if err != nil {
			return nil, fmt.Errorf("list Pods for selector at index %d: %w", i, err)
		}
		for _, pod := range matches {
			if !assignedPod(pod) || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
				continue
			}
			if pod.UID == "" {
				return nil, fmt.Errorf("pod %s/%s has no UID", pod.Namespace, pod.Name)
			}
			if !seen.Has(pod.UID) {
				seen.Insert(pod.UID)
				pods = append(pods, pod)
			}
		}
	}
	return pods, nil
}
