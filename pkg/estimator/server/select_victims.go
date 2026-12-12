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
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"

	"github.com/karmada-io/karmada/pkg/estimator"
	"github.com/karmada-io/karmada/pkg/estimator/pb"
	schedulerframework "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

func validateSelectVictimsRequest(request *pb.SelectVictimsRequest, cluster string) error {
	if request == nil {
		return fmt.Errorf("request is required")
	}
	if request.Cluster == "" || request.Cluster != cluster {
		return fmt.Errorf("cluster name does not match, got: %s, desire: %s", request.Cluster, cluster)
	}
	if request.PreemptorNamespace == "" {
		return fmt.Errorf("preemptor namespace is required")
	}
	if err := validatePreemptorComponents(request.PreemptorComponents); err != nil {
		return err
	}
	seen := sets.New[types.NamespacedName]()
	for i, candidate := range request.Candidates {
		if candidate == nil || candidate.Namespace == "" || candidate.BindingName == "" {
			return fmt.Errorf("candidate at index %d must include a namespace and binding name", i)
		}
		key := types.NamespacedName{Namespace: candidate.Namespace, Name: candidate.BindingName}
		if seen.Has(key) {
			return fmt.Errorf("duplicate candidate %s", key)
		}
		seen.Insert(key)
		if _, err := candidatePodSelectors(candidate); err != nil {
			return fmt.Errorf("candidate %s: %w", key, err)
		}
	}
	return nil
}

func validatePreemptorComponents(components []*pb.Component) error {
	positiveReplicas := false
	for i, component := range components {
		if component == nil || component.Replicas < 0 {
			return fmt.Errorf("component at index %d must be non-nil with nonnegative replicas", i)
		}
		positiveReplicas = positiveReplicas || component.Replicas > 0
		requirements := component.GetReplicaRequirements()
		resources, err := requirements.UnmarshalResourceRequest()
		if err != nil {
			return fmt.Errorf("decode resources of component at index %d: %w", i, err)
		}
		for name, quantity := range resources {
			if quantity.Sign() < 0 {
				return fmt.Errorf("component at index %d has negative request for %s", i, name)
			}
		}
		if _, _, err := estimator.GetAffinityAndTolerations(requirements.GetNodeClaim()); err != nil {
			return fmt.Errorf("decode constraints of component at index %d: %w", i, err)
		}
	}
	// The simulator estimates maximum complete sets; all-zero demand would never
	// consume capacity. Nil requirements are valid and still consume Pod slots.
	if !positiveReplicas {
		return fmt.Errorf("at least one component must have positive replicas")
	}
	return nil
}

// capturedCandidatePods uses the footprint actually charged in the snapshot.
// RemovePod subtracts its argument's requests, so a newer informer Pod after a
// resize must not release more resources than the snapshot originally charged.
func capturedCandidatePods(ctx context.Context, nodes map[string]*schedulerframework.NodeInfo, groups [][]*corev1.Pod) ([][]*corev1.Pod, error) {
	indexed := make(map[string]map[types.UID]*corev1.Pod)
	captured := make([][]*corev1.Pod, len(groups))
	for i, pods := range groups {
		for _, pod := range pods {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			node := nodes[pod.Spec.NodeName]
			if node == nil {
				return nil, fmt.Errorf("node %s for Pod %s/%s is absent", pod.Spec.NodeName, pod.Namespace, pod.Name)
			}
			byUID, ok := indexed[pod.Spec.NodeName]
			if !ok {
				byUID = make(map[types.UID]*corev1.Pod, len(node.Pods))
				for _, info := range node.Pods {
					byUID[info.Pod.UID] = info.Pod
				}
				indexed[pod.Spec.NodeName] = byUID
			}
			original := byUID[pod.UID]
			if original == nil || original.Spec.NodeName != pod.Spec.NodeName || original.Namespace != pod.Namespace || original.Name != pod.Name {
				return nil, fmt.Errorf("Pod %s/%s (UID %s) does not match snapshot node %s", pod.Namespace, pod.Name, pod.UID, pod.Spec.NodeName)
			}
			captured[i] = append(captured[i], original)
		}
	}
	return captured, nil
}
