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

package client

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	"github.com/karmada-io/karmada/pkg/estimator/pb"
	estimatorservice "github.com/karmada-io/karmada/pkg/estimator/service"
	"github.com/karmada-io/karmada/pkg/util"
)

// fakeEstimatorClient is a hand-written stub for estimatorservice.EstimatorClient.
// It avoids testify/mock's Arguments.Diff, which formats proto messages via %v and
// triggers a lazyInitOnce deadlock caused by the incomplete rawDescGZIP in estimator.pb.go.
type fakeEstimatorClient struct {
	capturedReq          *pb.MaxAvailableReplicasRequest
	capturedComponentReq *pb.MaxAvailableComponentSetsRequest
	maxReplicas          int32
	err                  error
	selectVictims        func(context.Context, *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error)
}

func (f *fakeEstimatorClient) MaxAvailableReplicas(_ context.Context, in *pb.MaxAvailableReplicasRequest, _ ...grpc.CallOption) (*pb.MaxAvailableReplicasResponse, error) {
	f.capturedReq = in
	if f.err != nil {
		return nil, f.err
	}
	return &pb.MaxAvailableReplicasResponse{MaxReplicas: f.maxReplicas}, nil
}

func (f *fakeEstimatorClient) MaxAvailableComponentSets(_ context.Context, in *pb.MaxAvailableComponentSetsRequest, _ ...grpc.CallOption) (*pb.MaxAvailableComponentSetsResponse, error) {
	f.capturedComponentReq = in
	return &pb.MaxAvailableComponentSetsResponse{MaxSets: 2}, nil
}

func (f *fakeEstimatorClient) GetUnschedulableReplicas(_ context.Context, _ *pb.UnschedulableReplicasRequest, _ ...grpc.CallOption) (*pb.UnschedulableReplicasResponse, error) {
	return nil, nil
}

func (f *fakeEstimatorClient) SelectVictims(ctx context.Context, req *pb.SelectVictimsRequest, _ ...grpc.CallOption) (*pb.SelectVictimsResponse, error) {
	if f.selectVictims != nil {
		return f.selectVictims(ctx, req)
	}
	return nil, status.Error(codes.Unimplemented, "SelectVictims is not implemented by fakeEstimatorClient")
}

// compile-time check
var _ estimatorservice.EstimatorClient = (*fakeEstimatorClient)(nil)

func TestSchedulerEstimator_SelectVictims(t *testing.T) {
	req := VictimSelectionRequest{
		Cluster:            "member1",
		PreemptorNamespace: "preemptor-ns",
		PreemptorComponents: []workv1alpha2.Component{
			{
				Name: "worker", Replicas: 3,
				ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
					ResourceRequest:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")},
					PriorityClassName: "high",
					NodeClaim: &workv1alpha2.NodeClaim{
						NodeSelector: map[string]string{"pool": "worker"},
						Tolerations:  []corev1.Toleration{{Key: "dedicated", Operator: corev1.TolerationOpExists}},
					},
				},
			},
			{Name: "manager", Replicas: 1},
		},
		Candidates: []VictimCandidate{
			{
				Binding: types.NamespacedName{Namespace: "ns1", Name: "victim"},
				PodSelectors: []metav1.LabelSelector{
					{MatchLabels: map[string]string{"app": "worker"}},
					{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "role", Operator: metav1.LabelSelectorOpIn, Values: []string{"manager"}}}},
				},
			},
			{Binding: types.NamespacedName{Namespace: "ns2", Name: "victim"}},
			{Binding: types.NamespacedName{Namespace: "ns1", Name: "other"}},
		},
	}
	fake := &fakeEstimatorClient{selectVictims: func(ctx context.Context, got *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error) {
		assert.Equal(t, req.Cluster, got.Cluster)
		assert.Equal(t, req.PreemptorNamespace, got.PreemptorNamespace)
		require.Len(t, got.PreemptorComponents, 2)
		for i, component := range req.PreemptorComponents {
			assert.Equal(t, component.Name, got.PreemptorComponents[i].Name)
			assert.Equal(t, component.Replicas, got.PreemptorComponents[i].Replicas)
		}
		require.Nil(t, got.PreemptorComponents[1].ReplicaRequirements)
		requirements := got.PreemptorComponents[0].ReplicaRequirements
		require.NotNil(t, requirements)
		resources, err := requirements.UnmarshalResourceRequest()
		require.NoError(t, err)
		assert.Equal(t, req.PreemptorComponents[0].ReplicaRequirements.ResourceRequest, resources)
		assert.Equal(t, "high", requirements.PriorityClassName)
		require.NotNil(t, requirements.NodeClaim)
		assert.Equal(t, map[string]string{"pool": "worker"}, requirements.NodeClaim.NodeSelector)
		tolerations, err := requirements.NodeClaim.UnmarshalTolerations()
		require.NoError(t, err)
		assert.Equal(t, req.PreemptorComponents[0].ReplicaRequirements.NodeClaim.Tolerations, tolerations)
		require.Len(t, got.Candidates, len(req.Candidates))
		for i, candidate := range req.Candidates {
			assert.Equal(t, candidate.Binding.Namespace, got.Candidates[i].Namespace)
			assert.Equal(t, candidate.Binding.Name, got.Candidates[i].BindingName)
			selectors, err := got.Candidates[i].UnmarshalPodSelectors()
			require.NoError(t, err)
			assert.Equal(t, candidate.PodSelectors, selectors)
		}
		md, _ := metadata.FromOutgoingContext(ctx)
		assert.Equal(t, []string{"preemptor-ns/preemptor"}, md.Get(string(util.ContextKeyObject)))
		assert.Equal(t, []string{"existing"}, md.Get("request-id"))
		return &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{
			{Namespace: "ns1", BindingName: "other"},
			{Namespace: "ns2", BindingName: "victim"},
		}}, nil
	}}
	cache := NewSchedulerEstimatorCache()
	cache.AddCluster(req.Cluster, nil, fake)
	estimator := NewSchedulerEstimator(cache, time.Second)
	ctx := context.WithValue(context.Background(), util.ContextKeyObject, "preemptor-ns/preemptor")
	ctx = metadata.AppendToOutgoingContext(ctx, "request-id", "existing")
	got, err := estimator.SelectVictims(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, VictimSelectionResponse{Feasible: true, SelectedVictims: []types.NamespacedName{
		{Namespace: "ns1", Name: "other"},
		{Namespace: "ns2", Name: "victim"},
	}}, got)
}

func TestSchedulerEstimator_SelectVictimsResponse(t *testing.T) {
	victim := &pb.SelectedVictim{Namespace: "ns1", BindingName: "victim"}
	for _, tt := range []struct {
		name     string
		response *pb.SelectVictimsResponse
		want     VictimSelectionResponse
		wantErr  string
	}{
		{name: "infeasible", response: &pb.SelectVictimsResponse{}},
		{name: "feasible without victims", response: &pb.SelectVictimsResponse{Feasible: true}, want: VictimSelectionResponse{Feasible: true}},
		{name: "nil response", wantErr: "nil response"},
		{name: "infeasible with victims", response: &pb.SelectVictimsResponse{SelectedVictims: []*pb.SelectedVictim{victim}}, wantErr: "infeasible"},
		{name: "nil victim after valid victim", response: &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{victim, nil}}, wantErr: "nil victim"},
		{name: "unknown binding", response: &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{victim, {Namespace: "ns1", BindingName: "other"}}}, wantErr: "unknown"},
		{name: "wrong namespace", response: &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{{Namespace: "ns2", BindingName: "victim"}}}, wantErr: "unknown"},
		{name: "duplicate victim", response: &pb.SelectVictimsResponse{Feasible: true, SelectedVictims: []*pb.SelectedVictim{victim, victim}}, wantErr: "duplicate"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cache := NewSchedulerEstimatorCache()
			cache.AddCluster("member1", nil, &fakeEstimatorClient{selectVictims: func(context.Context, *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error) {
				return tt.response, nil
			}})
			estimator := NewSchedulerEstimator(cache, time.Second)
			got, err := estimator.SelectVictims(context.Background(), VictimSelectionRequest{
				Cluster:    "member1",
				Candidates: []VictimCandidate{{Binding: types.NamespacedName{Namespace: "ns1", Name: "victim"}}},
			})
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.ErrorContains(t, err, "member1")
				assert.ErrorContains(t, err, "SelectVictims")
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, got, "invalid responses must not return partial victims")
		})
	}
}

func TestSchedulerEstimator_SelectVictimsErrors(t *testing.T) {
	rpcErr := status.Error(codes.Unavailable, "estimator unavailable")
	for _, tt := range []struct {
		name      string
		client    *fakeEstimatorClient
		wantErr   string
		wantCause error
	}{
		{name: "missing client", wantErr: "does not exist in estimator cache"},
		{name: "old server", client: &fakeEstimatorClient{}, wantErr: "Unimplemented"},
		{name: "RPC failure discards response", client: &fakeEstimatorClient{selectVictims: func(context.Context, *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error) {
			return &pb.SelectVictimsResponse{Feasible: true}, rpcErr
		}}, wantErr: "estimator unavailable", wantCause: rpcErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cache := NewSchedulerEstimatorCache()
			if tt.client != nil {
				cache.AddCluster("member1", nil, tt.client)
			}
			got, err := NewSchedulerEstimator(cache, time.Second).SelectVictims(context.Background(), VictimSelectionRequest{Cluster: "member1"})
			require.ErrorContains(t, err, tt.wantErr)
			assert.ErrorContains(t, err, "member1")
			assert.ErrorContains(t, err, "SelectVictims")
			if tt.wantCause != nil {
				assert.ErrorIs(t, err, tt.wantCause)
			}
			assert.Equal(t, VictimSelectionResponse{}, got)
		})
	}
}

func TestSchedulerEstimator_SelectVictimsContext(t *testing.T) {
	for _, tt := range []struct {
		name           string
		timeout        time.Duration
		parentDeadline bool
		cancelParent   bool
		wantErr        error
	}{
		{name: "configured timeout", timeout: 20 * time.Millisecond, wantErr: context.DeadlineExceeded},
		{name: "earlier parent deadline", timeout: time.Minute, parentDeadline: true, wantErr: context.DeadlineExceeded},
		{name: "parent cancellation", timeout: time.Minute, cancelParent: true, wantErr: context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.parentDeadline {
				var deadlineCancel context.CancelFunc
				parent, deadlineCancel = context.WithTimeout(parent, 20*time.Millisecond)
				defer deadlineCancel()
			}
			before := time.Now()
			cache := NewSchedulerEstimatorCache()
			cache.AddCluster("member1", nil, &fakeEstimatorClient{selectVictims: func(ctx context.Context, _ *pb.SelectVictimsRequest) (*pb.SelectVictimsResponse, error) {
				deadline, ok := ctx.Deadline()
				require.True(t, ok, "the RPC must have a deadline")
				if tt.parentDeadline {
					want, _ := parent.Deadline()
					assert.Equal(t, want, deadline)
				} else {
					assert.WithinRange(t, deadline, before.Add(tt.timeout), time.Now().Add(tt.timeout))
				}
				if tt.cancelParent {
					cancel()
				}
				<-ctx.Done()
				return nil, ctx.Err()
			}})
			got, err := NewSchedulerEstimator(cache, tt.timeout).SelectVictims(parent, VictimSelectionRequest{Cluster: "member1"})
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, VictimSelectionResponse{}, got)
		})
	}
}

func TestSchedulerEstimator_MaxAvailableComponentSets(t *testing.T) {
	for _, tt := range []struct {
		name             string
		assignedReplicas int32
		wantDelta        int32
		wantAssignedSets int32
	}{
		{name: "scale up sends only the delta", assignedReplicas: 2, wantDelta: 1, wantAssignedSets: 2},
		{name: "scale down skips the RPC", assignedReplicas: 4, wantAssignedSets: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assignedClient, otherClient := &fakeEstimatorClient{}, &fakeEstimatorClient{}
			cache := NewSchedulerEstimatorCache()
			cache.AddCluster("assigned", nil, assignedClient)
			cache.AddCluster("other", nil, otherClient)
			assigned, other := &clusterv1alpha1.Cluster{}, &clusterv1alpha1.Cluster{}
			assigned.Name, other.Name = "assigned", "other"
			estimator := NewSchedulerEstimator(cache, 5*time.Second)
			got, err := estimator.MaxAvailableComponentSets(context.Background(), ComponentSetEstimationRequest{
				Clusters:   []*clusterv1alpha1.Cluster{assigned, other},
				Components: []workv1alpha2.Component{{Name: "worker", Replicas: 3}},
				ScheduledClusters: []workv1alpha2.TargetCluster{{
					Name:       assigned.Name,
					Components: []workv1alpha2.TargetComponent{{Name: "worker", Replicas: tt.assignedReplicas}},
				}},
			})
			require.NoError(t, err)
			assert.ElementsMatch(t, []ComponentSetEstimationResponse{
				{Name: assigned.Name, Sets: tt.wantAssignedSets},
				{Name: other.Name, Sets: 2},
			}, got)
			require.NotNil(t, otherClient.capturedComponentReq)
			require.Len(t, otherClient.capturedComponentReq.Components, 1)
			assert.EqualValues(t, 3, otherClient.capturedComponentReq.Components[0].Replicas)
			if tt.wantDelta == 0 {
				assert.Nil(t, assignedClient.capturedComponentReq)
			} else {
				require.NotNil(t, assignedClient.capturedComponentReq)
				require.Len(t, assignedClient.capturedComponentReq.Components, 1)
				assert.Equal(t, tt.wantDelta, assignedClient.capturedComponentReq.Components[0].Replicas)
			}
		})
	}
}

func Test_toAssumedWorkload(t *testing.T) {
	tests := []struct {
		name           string
		input          AssumedWorkload
		wantNS         string
		wantLen        int
		wantComponents func(t *testing.T, comps []*pb.Component)
		wantErr        bool
	}{
		{
			name: "no components",
			input: AssumedWorkload{
				Namespace:  "default",
				Components: nil,
			},
			wantNS:  "default",
			wantLen: 0,
			wantComponents: func(t *testing.T, comps []*pb.Component) {
				assert.Empty(t, comps)
			},
		},
		{
			name: "component with nil ReplicaRequirements",
			input: AssumedWorkload{
				Namespace: "ns1",
				Components: []workv1alpha2.Component{
					{
						Name:                "worker",
						Replicas:            3,
						ReplicaRequirements: nil,
					},
				},
			},
			wantNS:  "ns1",
			wantLen: 1,
			wantComponents: func(t *testing.T, comps []*pb.Component) {
				assert.Equal(t, "worker", comps[0].Name)
				assert.EqualValues(t, 3, comps[0].Replicas)
				assert.Nil(t, comps[0].ReplicaRequirements)
			},
		},
		{
			name: "component with ReplicaRequirements",
			input: AssumedWorkload{
				Namespace: "ns2",
				Components: []workv1alpha2.Component{
					{
						Name:     "server",
						Replicas: 2,
						ReplicaRequirements: &workv1alpha2.ComponentReplicaRequirements{
							ResourceRequest: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("500m"),
								corev1.ResourceMemory: resource.MustParse("256Mi"),
							},
						},
					},
				},
			},
			wantNS:  "ns2",
			wantLen: 1,
			wantComponents: func(t *testing.T, comps []*pb.Component) {
				assert.Equal(t, "server", comps[0].Name)
				assert.EqualValues(t, 2, comps[0].Replicas)
				require.NotNil(t, comps[0].ReplicaRequirements)
			},
		},
		{
			name: "multiple components",
			input: AssumedWorkload{
				Namespace: "ns3",
				Components: []workv1alpha2.Component{
					{Name: "a", Replicas: 1, ReplicaRequirements: nil},
					{Name: "b", Replicas: 2, ReplicaRequirements: nil},
				},
			},
			wantNS:  "ns3",
			wantLen: 2,
			wantComponents: func(t *testing.T, comps []*pb.Component) {
				assert.Equal(t, "a", comps[0].Name)
				assert.Equal(t, "b", comps[1].Name)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := toAssumedWorkload(tt.input)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, tt.wantNS, got.Namespace)
			assert.Len(t, got.Components, tt.wantLen)
			if tt.wantComponents != nil {
				tt.wantComponents(t, got.Components)
			}
		})
	}
}

func Test_maxAvailableReplicas_assumedWorkloads(t *testing.T) {
	const clusterName = "cluster-a"
	const wantMaxReplicas = int32(10)

	tests := []struct {
		name             string
		assumedWorkloads []AssumedWorkload
		wantPBCount      int
	}{
		{
			name:             "no assumed workloads — AssumedWorkloads field empty in request",
			assumedWorkloads: nil,
			wantPBCount:      0,
		},
		{
			name: "single assumed workload forwarded in gRPC request",
			assumedWorkloads: []AssumedWorkload{
				{
					Namespace: "default",
					Components: []workv1alpha2.Component{
						{Name: "web", Replicas: 2, ReplicaRequirements: nil},
					},
				},
			},
			wantPBCount: 1,
		},
		{
			name: "multiple assumed workloads forwarded in gRPC request",
			assumedWorkloads: []AssumedWorkload{
				{Namespace: "ns1", Components: []workv1alpha2.Component{{Name: "a", Replicas: 1}}},
				{Namespace: "ns2", Components: []workv1alpha2.Component{{Name: "b", Replicas: 3}}},
			},
			wantPBCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeEstimatorClient{maxReplicas: wantMaxReplicas}

			c := NewSchedulerEstimatorCache()
			c.AddCluster(clusterName, nil, fake)

			se := NewSchedulerEstimator(c, 5*time.Second)
			got, err := se.maxAvailableReplicas(context.Background(), clusterName, nil, tt.assumedWorkloads)

			require.NoError(t, err)
			assert.Equal(t, wantMaxReplicas, got)

			require.NotNil(t, fake.capturedReq, "expected gRPC request to be captured")
			assert.Len(t, fake.capturedReq.AssumedWorkloads, tt.wantPBCount)

			// Verify namespace is preserved for each assumed workload.
			for i, aw := range tt.assumedWorkloads {
				assert.Equal(t, aw.Namespace, fake.capturedReq.AssumedWorkloads[i].Namespace)
			}
		})
	}
}
