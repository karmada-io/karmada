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

package estimator

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
	nodeutil "github.com/karmada-io/karmada/pkg/estimator/server/nodes"
	"github.com/karmada-io/karmada/pkg/util"
	schedulerframework "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

// SchedulingSimulator simulates a scheduling process to estimate workload capacity.
// It uses the First Fit(FF) algorithm to pack components into available nodes efficiently.
// During the simulation, it will consume node resources as components are scheduled, so make
// sure the nodes passed in are cloned copies or not used elsewhere.
type SchedulingSimulator struct {
	// nodes represent the available cluster nodes with their resource capacity
	nodes []*schedulerframework.NodeInfo
}

// NewSchedulingSimulator creates a new scheduling simulator instance.
func NewSchedulingSimulator(nodes []*schedulerframework.NodeInfo) *SchedulingSimulator {
	return &SchedulingSimulator{
		nodes: nodes,
	}
}

// SimulateScheduling implements the First Fit(FF) algorithm to estimate
// the maximum number of complete component sets that can be scheduled on the cluster.
//
// FF Algorithm Steps:
// 1. For each complete set, try to schedule all components using first-fit strategy
// 2. Continue until no more complete sets can be scheduled or upper limit is reached
//
// A set made of a single component gets the same result from two passes over the nodes
// (see simulateSingleComponent) instead of one pass per set.
func (s *SchedulingSimulator) SimulateScheduling(components []*pb.Component, upperBound int32) (int32, error) {
	if len(components) == 1 && components[0] != nil && components[0].Replicas > 0 {
		return s.simulateSingleComponent(components[0], upperBound)
	}
	return s.simulateSetBySet(components, upperBound)
}

// simulateSetBySet schedules one complete set at a time until a set does not fit or upperBound is reached.
func (s *SchedulingSimulator) simulateSetBySet(components []*pb.Component, upperBound int32) (int32, error) {
	var completeSets int32
	// Try to schedule complete component sets until we can no longer do so or reach the upper limit.
	for completeSets < upperBound {
		ok, err := s.scheduleComponentSet(components)
		if err != nil {
			return 0, err
		}
		if !ok {
			break
		}
		completeSets++
	}

	return completeSets, nil
}

// scheduleComponentSet attempts to schedule one complete set of all components.
func (s *SchedulingSimulator) scheduleComponentSet(components []*pb.Component) (bool, error) {
	for _, component := range components {
		ok, err := s.scheduleComponent(component)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
	}

	return true, nil
}

// simulateSingleComponent returns what simulateSetBySet returns for a set made of one component, and
// leaves the nodes in the same state, while walking the nodes twice rather than once per set.
// The replicas of one component are interchangeable, so k sets fit exactly when k*Replicas replicas
// fit, and first fit places them on the nodes in the same order either way.
func (s *SchedulingSimulator) simulateSingleComponent(component *pb.Component, upperBound int32) (int32, error) {
	if upperBound <= 0 {
		return 0, nil
	}
	requiredPerReplica, affinity, tolerations, err := replicaRequirements(component)
	if err != nil {
		return 0, err
	}
	request := requiredPerReplica.ResourceList()

	// Count the replicas that fit, up to the replicas of upperBound sets.
	wanted := int64(upperBound) * int64(component.Replicas)
	var fit int64
	for _, node := range s.nodes {
		if fit == wanted {
			break
		}
		if MatchNode(node, affinity, tolerations) {
			fit += min(node.Allocatable.MaxDivided(request), wanted-fit)
		}
	}

	// Place them all: set by set, the set that does not fit also takes the replicas that still fit.
	remaining := fit
	for _, node := range s.nodes {
		if remaining == 0 {
			break
		}
		if !MatchNode(node, affinity, tolerations) {
			continue
		}
		placed := min(node.Allocatable.MaxDivided(request), remaining)
		if placed == 0 {
			continue
		}
		node.Allocatable.SubResource(requiredPerReplica.Clone().Multiply(placed))
		remaining -= placed
	}

	return int32(fit / int64(component.Replicas)), nil // #nosec G115: fit <= upperBound*Replicas
}

// replicaRequirements returns the resources one replica of the component requests and the nodes it may run on.
func replicaRequirements(component *pb.Component) (*util.Resource, nodeaffinity.RequiredNodeAffinity, []corev1.Toleration, error) {
	var res corev1.ResourceList
	var affinity nodeaffinity.RequiredNodeAffinity
	var tolerations []corev1.Toleration
	var err error
	if component.ReplicaRequirements != nil {
		res, err = component.ReplicaRequirements.UnmarshalResourceRequest()
		if err != nil {
			return nil, affinity, nil, err
		}

		affinity, tolerations, err = GetAffinityAndTolerations(component.ReplicaRequirements.NodeClaim)
		if err != nil {
			return nil, affinity, nil, err
		}
	}

	requiredPerReplica := util.NewResource(res)
	requiredPerReplica.AllowedPodNumber = 1
	return requiredPerReplica, affinity, tolerations, nil
}

func (s *SchedulingSimulator) scheduleComponent(component *pb.Component) (bool, error) {
	if component == nil {
		return true, nil
	}

	requiredPerReplica, affinity, tolerations, err := replicaRequirements(component)
	if err != nil {
		return false, err
	}
	remaining := component.Replicas

	for _, node := range s.nodes {
		if !MatchNode(node, affinity, tolerations) {
			continue
		}

		allocatable := node.Allocatable.MaxDivided(requiredPerReplica.ResourceList())
		if allocatable == 0 {
			continue
		}

		if int64(remaining) < allocatable {
			allocatable = int64(remaining)
		}

		node.Allocatable.SubResource(requiredPerReplica.Clone().Multiply(allocatable))
		remaining -= int32(allocatable) // #nosec G115: integer overflow conversion int64 -> int32
		if remaining == 0 {
			return true, nil
		}
	}

	return remaining == 0, nil
}

// GetAffinityAndTolerations extracts node affinity and tolerations from a NodeClaim.
func GetAffinityAndTolerations(nodeClaim *pb.NodeClaim) (nodeaffinity.RequiredNodeAffinity, []corev1.Toleration, error) {
	affinity, err := nodeutil.GetRequiredNodeAffinity(&pb.ReplicaRequirements{NodeClaim: nodeClaim})
	if err != nil {
		return nodeaffinity.RequiredNodeAffinity{}, nil, err
	}
	var tolerations []corev1.Toleration
	if nodeClaim != nil {
		tolerations, err = nodeClaim.UnmarshalTolerations()
		if err != nil {
			return nodeaffinity.RequiredNodeAffinity{}, nil, err
		}
	}
	return affinity, tolerations, nil
}

// MatchNode checks whether the node matches the node affinity and tolerations specified in the component's replica requirements.
func MatchNode(node *schedulerframework.NodeInfo, affinity nodeaffinity.RequiredNodeAffinity, tolerations []corev1.Toleration) bool {
	if node.Node() == nil {
		// Always match since we lack node affinity/toleration info, so we skip these checks.
		return true
	}

	return nodeutil.IsNodeAffinityMatched(node.Node(), affinity) && nodeutil.IsTolerationMatched(node.Node(), tolerations)
}
