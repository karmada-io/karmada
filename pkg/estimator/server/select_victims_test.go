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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
	schedcache "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/cache"
)

func TestValidateSelectVictimsRequest(t *testing.T) {
	require.ErrorContains(t, validateSelectVictimsRequest(nil, "member"), "request is required")
	tests := []struct {
		name   string
		change func(*pb.SelectVictimsRequest)
	}{
		{name: "missing cluster", change: func(r *pb.SelectVictimsRequest) { r.Cluster = "" }},
		{name: "wrong cluster", change: func(r *pb.SelectVictimsRequest) { r.Cluster = "other" }},
		{name: "missing namespace", change: func(r *pb.SelectVictimsRequest) { r.PreemptorNamespace = "" }},
		{name: "missing components", change: func(r *pb.SelectVictimsRequest) { r.PreemptorComponents = nil }},
		{name: "nil component", change: func(r *pb.SelectVictimsRequest) { r.PreemptorComponents = []*pb.Component{nil} }},
		{name: "negative replicas", change: func(r *pb.SelectVictimsRequest) { r.PreemptorComponents[0].Replicas = -1 }},
		{name: "zero demand", change: func(r *pb.SelectVictimsRequest) { r.PreemptorComponents[0].Replicas = 0 }},
		{name: "negative resources", change: func(r *pb.SelectVictimsRequest) {
			r.PreemptorComponents[0].ReplicaRequirements.MustSetResourceRequest(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("-1")})
		}},
		{name: "malformed resources", change: func(r *pb.SelectVictimsRequest) {
			r.PreemptorComponents[0].ReplicaRequirements.ResourceRequestBytes = map[string][]byte{"cpu": {0xff}}
		}},
		{name: "malformed affinity", change: func(r *pb.SelectVictimsRequest) {
			r.PreemptorComponents[0].ReplicaRequirements.NodeClaim = &pb.NodeClaim{NodeAffinityBytes: []byte{0xff}}
		}},
		{name: "malformed tolerations", change: func(r *pb.SelectVictimsRequest) {
			r.PreemptorComponents[0].ReplicaRequirements.NodeClaim = &pb.NodeClaim{TolerationsBytes: [][]byte{{0xff}}}
		}},
		{name: "nil candidate", change: func(r *pb.SelectVictimsRequest) { r.Candidates = []*pb.VictimCandidate{nil} }},
		{name: "missing candidate identity", change: func(r *pb.SelectVictimsRequest) { r.Candidates[0].BindingName = "" }},
		{name: "missing candidate namespace", change: func(r *pb.SelectVictimsRequest) { r.Candidates[0].Namespace = "" }},
		{name: "duplicate candidates", change: func(r *pb.SelectVictimsRequest) { r.Candidates = append(r.Candidates, r.Candidates[0]) }},
		{name: "missing selectors", change: func(r *pb.SelectVictimsRequest) { r.Candidates[0].PodSelectorBytes = nil }},
		{name: "empty selector", change: func(r *pb.SelectVictimsRequest) { r.Candidates[0].PodSelectorBytes = [][]byte{{}} }},
		{name: "malformed selector", change: func(r *pb.SelectVictimsRequest) { r.Candidates[0].PodSelectorBytes = [][]byte{{0xff}} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := newVictimSelectionInputRequest(t)
			tt.change(request)
			require.Error(t, validateSelectVictimsRequest(request, "member"))
		})
	}
}

func TestValidateSelectVictimsRequestValid(t *testing.T) {
	tests := []struct {
		name   string
		change func(*pb.SelectVictimsRequest)
	}{
		{name: "ordinary demand", change: func(*pb.SelectVictimsRequest) {}},
		{name: "no candidates", change: func(r *pb.SelectVictimsRequest) { r.Candidates = nil }},
		{name: "Pod slots only", change: func(r *pb.SelectVictimsRequest) { r.PreemptorComponents[0].ReplicaRequirements = nil }},
		{name: "positive and zero replicas", change: func(r *pb.SelectVictimsRequest) {
			r.PreemptorComponents = append(r.PreemptorComponents, &pb.Component{Name: "optional"})
		}},
		{name: "same name in different namespaces", change: func(r *pb.SelectVictimsRequest) {
			r.Candidates = append(r.Candidates, &pb.VictimCandidate{Namespace: "other-team", BindingName: "binding", PodSelectorBytes: r.Candidates[0].PodSelectorBytes})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := newVictimSelectionInputRequest(t)
			tt.change(request)
			require.NoError(t, validateSelectVictimsRequest(request, "member"))
		})
	}
}

func TestCapturedCandidatePods(t *testing.T) {
	for _, listedCPU := range []string{"1", "6"} {
		t.Run("listed CPU "+listedCPU, func(t *testing.T) {
			original := victimSelectionInputPod("candidate", "node", "2")
			other := victimSelectionInputPod("other", "node", "3")
			snapshot := schedcache.NewSnapshot([]*corev1.Pod{original, other}, []*corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "node"}}})
			before := snapshot.CloneNodes()
			nodes := snapshot.CloneNodes()
			listed := victimSelectionInputPod("candidate", "node", listedCPU)
			listed.ResourceVersion = "newer"
			groups := [][]*corev1.Pod{nil, {listed}, {other}, nil}
			captured, err := capturedCandidatePods(t.Context(), nodes, groups)
			require.NoError(t, err)
			require.Len(t, captured, 4)
			assert.Empty(t, captured[0])
			assert.Empty(t, captured[3])
			require.Len(t, captured[1], 1)
			require.Len(t, captured[2], 1)
			assert.Same(t, other, captured[2][0], "preserve candidate group order")
			assert.Same(t, original, captured[1][0], "use the Pod footprint charged in the snapshot")
			require.NoError(t, nodes["node"].RemovePod(captured[1][0]))
			assert.Equal(t, int64(3000), nodes["node"].Requested.MilliCPU)
			nodes["node"].AddPod(captured[1][0])
			assert.Equal(t, int64(5000), nodes["node"].Requested.MilliCPU)
			assert.Equal(t, before, snapshot.CloneNodes(), "scratch accounting must leave the snapshot unchanged")
			assert.Same(t, listed, groups[1][0], "matching must not rewrite resolved groups")
		})
	}
}

func TestCapturedCandidatePodsRejectsInconsistentSnapshot(t *testing.T) {
	tests := []struct {
		name   string
		change func(*corev1.Pod)
	}{
		{name: "missing node", change: func(p *corev1.Pod) { p.Spec.NodeName = "missing" }},
		{name: "wrong node", change: func(p *corev1.Pod) { p.Spec.NodeName = "other" }},
		{name: "missing UID", change: func(p *corev1.Pod) { p.UID = "absent" }},
		{name: "different name", change: func(p *corev1.Pod) { p.Name = "new-name" }},
		{name: "different namespace", change: func(p *corev1.Pod) { p.Namespace = "other-team" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := victimSelectionInputPod("candidate", "node", "2")
			snapshot := schedcache.NewSnapshot([]*corev1.Pod{original}, []*corev1.Node{
				{ObjectMeta: metav1.ObjectMeta{Name: "node"}}, {ObjectMeta: metav1.ObjectMeta{Name: "other"}},
			})
			listed := original.DeepCopy()
			tt.change(listed)
			captured, err := capturedCandidatePods(t.Context(), snapshot.CloneNodes(), [][]*corev1.Pod{{original}, {listed}})
			require.Error(t, err)
			assert.Nil(t, captured, "a later mismatch must discard earlier matched groups")
		})
	}
}

func TestCapturedCandidatePodsCancellationAndEmptyInput(t *testing.T) {
	captured, err := capturedCandidatePods(t.Context(), nil, nil)
	require.NoError(t, err)
	assert.Empty(t, captured)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	captured, err = capturedCandidatePods(ctx, nil, [][]*corev1.Pod{{victimSelectionInputPod("candidate", "node", "2")}})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, captured)
}

func newVictimSelectionInputRequest(t *testing.T) *pb.SelectVictimsRequest {
	t.Helper()
	return &pb.SelectVictimsRequest{
		Cluster: "member", PreemptorNamespace: "team",
		PreemptorComponents: []*pb.Component{{Name: "main", Replicas: 1, ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")})}},
		Candidates:          []*pb.VictimCandidate{newPodVictimCandidate(t, "team", "binding", metav1.LabelSelector{MatchLabels: map[string]string{"app": "worker"}})},
	}
}

func victimSelectionInputPod(name, node, cpu string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: name, UID: types.UID(name)},
		Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Name: "main", Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu)},
		}}}},
	}
}
