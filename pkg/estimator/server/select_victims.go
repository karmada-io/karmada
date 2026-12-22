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
	"slices"
	"time"

	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
	"github.com/karmada-io/karmada/pkg/estimator/server/framework"
	"github.com/karmada-io/karmada/pkg/estimator/server/metrics"
	schedcache "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/cache"
	schedulerframework "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

// SelectVictims implements remove-all, feasibility checking and ordered reprieve
// on a cloned node snapshot. Candidate eligibility and order belong to the scheduler.
func (es *AccurateSchedulerEstimatorServer) SelectVictims(ctx context.Context, request *pb.SelectVictimsRequest) (response *pb.SelectVictimsResponse, rerr error) {
	start := time.Now()
	defer func() {
		if err := ctx.Err(); err != nil {
			response, rerr = nil, status.FromContextError(err).Err()
		}
		metrics.CountRequests(rerr, metrics.EstimatingTypeSelectVictims)
		metrics.UpdateEstimatingAlgorithmLatency(rerr, metrics.EstimatingTypeSelectVictims, metrics.EstimatingStepTotal, start)
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := es.validateSelectVictimsRequest(request); err != nil {
		return nil, err
	}

	// groups[i] contains the assigned, non-terminal Pods for request.Candidates[i].
	// Empty groups retain their position and must never become victims.
	groups, err := resolveCandidatePods(ctx, es.informerFactory.Core().V1().Pods().Lister(), request.GetCandidates())
	if err != nil {
		return nil, fmt.Errorf("resolve candidate Pods: %w", err)
	}
	snapshot := schedcache.NewEmptySnapshot()
	if err = es.Cache.UpdateSnapshot(snapshot); err != nil {
		return nil, fmt.Errorf("snapshot estimator cache: %w", err)
	}
	// UpdateSnapshot already cloned the node accounting for this request.
	// Build the simulation map from those copies, keeping shared Node/Pod objects read-only.
	nodeInfos, err := snapshot.NodeInfos().List()
	if err != nil {
		return nil, fmt.Errorf("list snapshot nodes: %w", err)
	}
	nodes := make(map[string]*schedulerframework.NodeInfo, len(nodeInfos))
	for _, node := range nodeInfos {
		nodes[node.Node().Name] = node
	}
	for i, pods := range groups {
		if err = removeCandidatePods(nodes, pods); err != nil {
			candidate := request.Candidates[i]
			return nil, fmt.Errorf("remove candidate %s/%s: %w", candidate.Namespace, candidate.BindingName, err)
		}
	}

	feasible, err := es.preemptorFits(ctx, nodes, request)
	if err != nil {
		return nil, err
	}
	if !feasible {
		return &pb.SelectVictimsResponse{}, nil
	}

	victims, err := es.reprieveVictimCandidates(ctx, nodes, groups, request)
	if err != nil {
		return nil, err
	}
	// Namespace quota can change during victim selection because it is read
	// separately from the node snapshot. Before returning any victims, check
	// that the preemptor still fits with those victims removed.
	feasible, err = es.preemptorFits(ctx, nodes, request)
	if err != nil {
		return nil, err
	}
	if !feasible {
		return &pb.SelectVictimsResponse{}, nil
	}
	return &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: victims}, nil
}

func (es *AccurateSchedulerEstimatorServer) validateSelectVictimsRequest(request *pb.SelectVictimsRequest) error {
	if request.GetCluster() != es.clusterName {
		return fmt.Errorf("cluster name does not match, got: %s, desire: %s", request.GetCluster(), es.clusterName)
	}
	// The node resource estimator keeps scheduling component sets until one no
	// longer fits. If no component has a positive replica count, a component set
	// consumes nothing and the simulation would loop MaxInt32 times, so reject
	// such a request up front.
	if !slices.ContainsFunc(request.GetPreemptorComponents(), func(component *pb.Component) bool {
		return component.GetReplicas() > 0
	}) {
		return fmt.Errorf("preemptor components must contain a positive replica count")
	}
	return nil
}

// reprieveVictimCandidates tries restoring each binding's entire Pod group to
// the cloned nodes. groups and request.Candidates have the same order and length.
func (es *AccurateSchedulerEstimatorServer) reprieveVictimCandidates(ctx context.Context, nodes map[string]*schedulerframework.NodeInfo, groups [][]*corev1.Pod, request *pb.SelectVictimsRequest) ([]*pb.SelectedVictim, error) {
	var victims []*pb.SelectedVictim
	for i, pods := range groups {
		if len(pods) == 0 {
			continue
		}
		// Reprieve a whole binding at a time, in the order supplied by the scheduler.
		for _, pod := range pods {
			nodes[pod.Spec.NodeName].AddPod(pod)
		}
		feasible, err := es.preemptorFits(ctx, nodes, request)
		if err != nil {
			return nil, err
		}
		if !feasible {
			candidate := request.Candidates[i]
			if err := removeCandidatePods(nodes, pods); err != nil {
				return nil, fmt.Errorf("undo reprieve for candidate %s/%s: %w", candidate.Namespace, candidate.BindingName, err)
			}
			victims = append(victims, &pb.SelectedVictim{Namespace: candidate.Namespace, BindingName: candidate.BindingName})
		}
	}

	return victims, nil
}

// removeCandidatePods updates only the cloned NodeInfos, using the listed Pods.
func removeCandidatePods(nodes map[string]*schedulerframework.NodeInfo, pods []*corev1.Pod) error {
	for _, pod := range pods {
		node := nodes[pod.Spec.NodeName]
		if node == nil {
			return fmt.Errorf("node %s for Pod %s/%s is absent", pod.Spec.NodeName, pod.Namespace, pod.Name)
		}
		if err := node.RemovePod(pod); err != nil {
			return fmt.Errorf("remove candidate Pod %s/%s: %w", pod.Namespace, pod.Name, err)
		}
	}
	return nil
}

func (es *AccurateSchedulerEstimatorServer) preemptorFits(ctx context.Context, nodes map[string]*schedulerframework.NodeInfo, request *pb.SelectVictimsRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if len(nodes) == 0 {
		return false, nil
	}
	// Rebuild derived snapshot state after Pod changes. A fit requires one full
	// component set, including all replicas, and all configured plugin constraints.
	sets, result := es.estimateFramework.RunEstimateComponentsPlugins(ctx, framework.ComponentEstimationContext{
		Snapshot:   schedcache.NewFromNodeInfoMap(nodes),
		Components: request.GetPreemptorComponents(),
		Namespace:  request.GetPreemptorNamespace(),
	})
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if result.IsFailed() || result.IsNoOperation() {
		return false, fmt.Errorf("estimate victim-selection feasibility: %w", result.AsError())
	}
	return result.IsSuccess() && sets > 0, nil
}
