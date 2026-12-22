/*
Copyright 2021 The Karmada Authors.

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

package client

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/metadata"
	"k8s.io/apimachinery/pkg/types"
	utilerrors "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/estimator/pb"
	"github.com/karmada-io/karmada/pkg/util"
)

var _ ReplicaEstimator = &SchedulerEstimator{}
var _ UnschedulableReplicaEstimator = &SchedulerEstimator{}
var _ SelectVictimsEstimator = &SchedulerEstimator{}

// RegisterSchedulerEstimator will register a SchedulerEstimator.
func RegisterSchedulerEstimator(se *SchedulerEstimator) {
	replicaEstimators["scheduler-estimator"] = se
	unschedulableReplicaEstimators["scheduler-estimator"] = se
	selectVictimsEstimators["scheduler-estimator"] = se
}

type getClusterReplicasFunc func(ctx context.Context, cluster string) (int32, error)

// SchedulerEstimator is an estimator that calls karmada-scheduler-estimator for estimation.
type SchedulerEstimator struct {
	cache   *SchedulerEstimatorCache
	timeout time.Duration
}

// NewSchedulerEstimator builds a new SchedulerEstimator.
func NewSchedulerEstimator(cache *SchedulerEstimatorCache, timeout time.Duration) *SchedulerEstimator {
	return &SchedulerEstimator{
		cache:   cache,
		timeout: timeout,
	}
}

// MaxAvailableReplicas estimates the maximum replicas that can be applied to the target cluster by calling karmada-scheduler-estimator.
func (se *SchedulerEstimator) MaxAvailableReplicas(
	parentCtx context.Context,
	req ReplicaEstimationRequest,
) ([]workv1alpha2.TargetCluster, error) {
	clusterNames := make([]string, len(req.Clusters))
	for i, cluster := range req.Clusters {
		clusterNames[i] = cluster.Name
	}
	return getClusterReplicasConcurrently(parentCtx, clusterNames, se.timeout, func(ctx context.Context, cluster string) (int32, error) {
		return se.maxAvailableReplicas(ctx, cluster, req.ReplicaRequirements, req.AssumedWorkloads[cluster])
	})
}

// MaxAvailableComponentSets returns the maximum number of complete multi-component sets (in terms of replicas) that each cluster can host.
func (se *SchedulerEstimator) MaxAvailableComponentSets(
	parentCtx context.Context,
	req ComponentSetEstimationRequest,
) ([]ComponentSetEstimationResponse, error) {
	return getClusterComponentSetsConcurrently(parentCtx, req.Clusters, se.timeout, func(ctx context.Context, cluster string) (int32, error) {
		components := getScaleUpComponentDeltas(req.Components, req.ScheduledClusters, cluster)
		if len(components) == 0 {
			// No additional replicas need to be placed.
			return 1, nil
		}
		return se.maxAvailableComponentSets(ctx, cluster, req.Namespace, components, req.AssumedWorkloads[cluster])
	})
}

// SelectVictims calls the target cluster's estimator with the configured timeout.
// Errors return no usable result; infeasibility is a successful response with Feasible=false.
func (se *SchedulerEstimator) SelectVictims(parentCtx context.Context, req VictimSelectionRequest) (VictimSelectionResponse, error) {
	if u, ok := parentCtx.Value(util.ContextKeyObject).(string); ok {
		parentCtx = metadata.AppendToOutgoingContext(parentCtx, string(util.ContextKeyObject), u)
	}
	ctx, cancel := context.WithTimeout(parentCtx, se.timeout)
	defer cancel()

	client, err := se.cache.GetClient(req.Cluster)
	if err != nil {
		return VictimSelectionResponse{}, fmt.Errorf("SelectVictims cluster(%s): %w", req.Cluster, err)
	}
	components, err := toPBComponents(req.PreemptorComponents)
	if err != nil {
		return VictimSelectionResponse{}, fmt.Errorf("SelectVictims cluster(%s): convert preemptor components: %w", req.Cluster, err)
	}
	pbReq := &pb.SelectVictimsRequest{
		Cluster:             req.Cluster,
		PreemptorNamespace:  req.PreemptorNamespace,
		PreemptorComponents: components,
		Candidates:          make([]*pb.VictimCandidate, len(req.Candidates)),
	}
	for i, candidate := range req.Candidates {
		pbCandidate := &pb.VictimCandidate{
			BindingName: candidate.Binding.Name,
			Namespace:   candidate.Binding.Namespace,
		}
		if err := pbCandidate.SetPodSelectors(candidate.PodSelectors); err != nil {
			return VictimSelectionResponse{}, fmt.Errorf("SelectVictims cluster(%s): convert candidate %s: %w", req.Cluster, candidate.Binding, err)
		}
		pbReq.Candidates[i] = pbCandidate
	}
	res, err := client.SelectVictims(ctx, pbReq)
	if err != nil {
		return VictimSelectionResponse{}, fmt.Errorf("SelectVictims cluster(%s): %w", req.Cluster, err)
	}
	result, err := fromPBVictimSelectionResponse(res, req.Candidates)
	if err != nil {
		return VictimSelectionResponse{}, fmt.Errorf("SelectVictims cluster(%s): invalid response: %w", req.Cluster, err)
	}
	return result, nil
}

func fromPBVictimSelectionResponse(res *pb.SelectVictimsResponse, candidates []VictimCandidate) (VictimSelectionResponse, error) {
	if res == nil {
		return VictimSelectionResponse{}, errors.New("nil response")
	}
	if !res.Feasible && len(res.SelectedVictims) > 0 {
		return VictimSelectionResponse{}, errors.New("infeasible response contains selected victims")
	}
	candidateBindings := sets.New[types.NamespacedName]()
	for _, candidate := range candidates {
		candidateBindings.Insert(candidate.Binding)
	}
	selectedBindings := sets.New[types.NamespacedName]()
	result := VictimSelectionResponse{Feasible: res.Feasible}
	for _, victim := range res.SelectedVictims {
		if victim == nil {
			return VictimSelectionResponse{}, errors.New("nil victim")
		}
		binding := types.NamespacedName{Namespace: victim.Namespace, Name: victim.BindingName}
		if !candidateBindings.Has(binding) {
			return VictimSelectionResponse{}, fmt.Errorf("unknown victim %s", binding)
		}
		if selectedBindings.Has(binding) {
			return VictimSelectionResponse{}, fmt.Errorf("duplicate victim %s", binding)
		}
		selectedBindings.Insert(binding)
		result.SelectedVictims = append(result.SelectedVictims, binding)
	}
	return result, nil
}

// GetUnschedulableReplicas gets the unschedulable replicas which belong to a specified workload by calling karmada-scheduler-estimator.
func (se *SchedulerEstimator) GetUnschedulableReplicas(
	parentCtx context.Context,
	clusters []string,
	reference *workv1alpha2.ObjectReference,
	unscheduableThreshold time.Duration,
) ([]workv1alpha2.TargetCluster, error) {
	return getClusterReplicasConcurrently(parentCtx, clusters, se.timeout, func(ctx context.Context, cluster string) (int32, error) {
		return se.maxUnscheduableReplicas(ctx, cluster, reference.DeepCopy(), unscheduableThreshold)
	})
}

func (se *SchedulerEstimator) maxAvailableComponentSets(ctx context.Context, cluster string, namespace string, components []workv1alpha2.Component, assumedWorkloads []AssumedWorkload) (int32, error) {
	client, err := se.cache.GetClient(cluster)
	if err != nil {
		return 0, err
	}

	pbComponents, err := toPBComponents(components)
	if err != nil {
		return 0, err
	}

	pbReq := &pb.MaxAvailableComponentSetsRequest{
		Cluster:    cluster,
		Components: pbComponents,
		Namespace:  namespace,
	}

	if len(assumedWorkloads) > 0 {
		pbReq.AssumedWorkloads = make([]*pb.AssumedWorkload, len(assumedWorkloads))
		for i, aw := range assumedWorkloads {
			awComponents, err := toPBComponents(aw.Components)
			if err != nil {
				return 0, err
			}
			pbReq.AssumedWorkloads[i] = &pb.AssumedWorkload{
				Namespace:  aw.Namespace,
				Components: awComponents,
			}
		}
	}

	res, err := client.MaxAvailableComponentSets(ctx, pbReq)
	if err != nil {
		return 0, fmt.Errorf("gRPC request cluster(%s) estimator error when calling MaxAvailableComponentSets: %v", cluster, err)
	}
	return res.MaxSets, nil
}

// toPBComponents converts a slice of API Component objects to their protobuf
// representation. Returns nil when the input is empty to avoid empty objects
// in serialized output.
func toPBComponents(components []workv1alpha2.Component) ([]*pb.Component, error) {
	if len(components) == 0 {
		return nil, nil
	}
	out := make([]*pb.Component, len(components))
	for i, comp := range components {
		var cr *workv1alpha2.ComponentReplicaRequirements
		if comp.ReplicaRequirements != nil {
			cr = comp.ReplicaRequirements.DeepCopy()
		}
		replicaRequirements, err := toPBReplicaRequirements(cr)
		if err != nil {
			return nil, err
		}
		out[i] = &pb.Component{
			Name:                comp.Name,
			Replicas:            comp.Replicas,
			ReplicaRequirements: replicaRequirements,
		}
	}
	return out, nil
}

// toPBReplicaRequirements converts the API ComponentReplicaRequirements to the pb.ComponentReplicaRequirements pointer.
func toPBReplicaRequirements(cr *workv1alpha2.ComponentReplicaRequirements) (*pb.ComponentReplicaRequirements, error) {
	if cr == nil {
		return nil, nil
	}
	out := &pb.ComponentReplicaRequirements{
		PriorityClassName: cr.PriorityClassName,
	}
	if err := out.SetResourceRequest(cr.ResourceRequest); err != nil {
		return nil, err
	}
	if cr.NodeClaim != nil {
		out.NodeClaim = &pb.NodeClaim{
			NodeSelector: cr.NodeClaim.NodeSelector,
		}
		if err := out.NodeClaim.SetNodeAffinity(cr.NodeClaim.HardNodeAffinity); err != nil {
			return nil, err
		}
		if err := out.NodeClaim.SetTolerations(cr.NodeClaim.Tolerations); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (se *SchedulerEstimator) maxAvailableReplicas(ctx context.Context, cluster string, replicaRequirements *workv1alpha2.ReplicaRequirements, assumedWorkloads []AssumedWorkload) (int32, error) {
	client, err := se.cache.GetClient(cluster)
	if err != nil {
		return UnauthenticReplica, err
	}

	req := &pb.MaxAvailableReplicasRequest{
		Cluster: cluster,
	}
	if replicaRequirements != nil {
		req.ReplicaRequirements = &pb.ReplicaRequirements{
			Namespace:         replicaRequirements.Namespace,
			PriorityClassName: replicaRequirements.PriorityClassName,
		}
		if err = req.ReplicaRequirements.SetResourceRequest(replicaRequirements.ResourceRequest); err != nil {
			return UnauthenticReplica, err
		}
		if replicaRequirements.NodeClaim != nil {
			req.ReplicaRequirements.NodeClaim = &pb.NodeClaim{
				NodeSelector: replicaRequirements.NodeClaim.NodeSelector,
			}
			if err = req.ReplicaRequirements.NodeClaim.SetNodeAffinity(replicaRequirements.NodeClaim.HardNodeAffinity); err != nil {
				return UnauthenticReplica, err
			}
			if err = req.ReplicaRequirements.NodeClaim.SetTolerations(replicaRequirements.NodeClaim.Tolerations); err != nil {
				return UnauthenticReplica, err
			}
		}
	}
	if len(assumedWorkloads) > 0 {
		req.AssumedWorkloads = make([]*pb.AssumedWorkload, 0, len(assumedWorkloads))
		for _, aw := range assumedWorkloads {
			pbAW, err := toAssumedWorkload(aw)
			if err != nil {
				return UnauthenticReplica, err
			}
			req.AssumedWorkloads = append(req.AssumedWorkloads, pbAW)
		}
	}
	res, err := client.MaxAvailableReplicas(ctx, req)
	if err != nil {
		return UnauthenticReplica, fmt.Errorf("gRPC request cluster(%s) estimator error when calling MaxAvailableReplicas: %v", cluster, err)
	}
	return res.MaxReplicas, nil
}

func (se *SchedulerEstimator) maxUnscheduableReplicas(
	ctx context.Context,
	cluster string,
	reference *workv1alpha2.ObjectReference,
	threshold time.Duration,
) (int32, error) {
	client, err := se.cache.GetClient(cluster)
	if err != nil {
		return UnauthenticReplica, err
	}

	req := &pb.UnschedulableReplicasRequest{
		Cluster: cluster,
		Resource: &pb.ObjectReference{
			ApiVersion: reference.APIVersion,
			Kind:       reference.Kind,
			Namespace:  reference.Namespace,
			Name:       reference.Name,
		},
		UnschedulableThreshold: int64(threshold),
	}
	res, err := client.GetUnschedulableReplicas(ctx, req)
	if err != nil {
		return UnauthenticReplica, fmt.Errorf("gRPC request cluster(%s) estimator error when calling UnschedulableReplicas: %v", cluster, err)
	}
	return res.UnschedulableReplicas, nil
}

func getClusterReplicasConcurrently(parentCtx context.Context, clusters []string,
	timeout time.Duration, getClusterReplicas getClusterReplicasFunc) ([]workv1alpha2.TargetCluster, error) {
	// add object information into gRPC metadata
	if u, ok := parentCtx.Value(util.ContextKeyObject).(string); ok {
		parentCtx = metadata.AppendToOutgoingContext(parentCtx, string(util.ContextKeyObject), u)
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	clusterReplicas := make([]workv1alpha2.TargetCluster, len(clusters))
	funcs := make([]func() error, len(clusters))
	for index, cluster := range clusters {
		localIndex, localCluster := index, cluster
		funcs[index] = func() error {
			replicas, err := getClusterReplicas(ctx, localCluster)
			if err != nil {
				return err
			}
			clusterReplicas[localIndex] = workv1alpha2.TargetCluster{Name: localCluster, Replicas: replicas}
			return nil
		}
	}
	return clusterReplicas, utilerrors.AggregateGoroutines(funcs...)
}

func getClusterComponentSetsConcurrently(
	parentCtx context.Context,
	clusters []*clusterv1alpha1.Cluster,
	timeout time.Duration,
	getClusterSetsEstimation func(ctx context.Context, cluster string) (int32, error),
) ([]ComponentSetEstimationResponse, error) {
	// add object info to gRPC metadata
	if u, ok := parentCtx.Value(util.ContextKeyObject).(string); ok {
		parentCtx = metadata.AppendToOutgoingContext(parentCtx, string(util.ContextKeyObject), u)
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	results := make([]ComponentSetEstimationResponse, len(clusters))
	funcs := make([]func() error, len(clusters))
	for i, cluster := range clusters {
		localIndex, localCluster := i, cluster
		funcs[i] = func() error {
			sets, err := getClusterSetsEstimation(ctx, localCluster.Name)
			if err != nil {
				return err
			}
			results[localIndex] = ComponentSetEstimationResponse{Name: localCluster.Name, Sets: sets}
			return nil
		}
	}
	return results, utilerrors.AggregateGoroutines(funcs...)
}

// toAssumedWorkload converts an AssumedWorkload client value to its pb wire representation.
func toAssumedWorkload(aw AssumedWorkload) (*pb.AssumedWorkload, error) {
	out := &pb.AssumedWorkload{
		Namespace:  aw.Namespace,
		Components: make([]*pb.Component, 0, len(aw.Components)),
	}
	for _, comp := range aw.Components {
		reqs, err := toPBReplicaRequirements(comp.ReplicaRequirements)
		if err != nil {
			return nil, err
		}
		out.Components = append(out.Components, &pb.Component{
			Name:                comp.Name,
			Replicas:            comp.Replicas,
			ReplicaRequirements: reqs,
		})
	}
	return out, nil
}
