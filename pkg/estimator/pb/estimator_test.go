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

package pb

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestSelectVictimsRequestRoundTrip(t *testing.T) {
	selectors := []metav1.LabelSelector{
		{
			MatchLabels: map[string]string{"app": "example"},
			MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key: "role", Operator: metav1.LabelSelectorOpIn, Values: []string{"manager", "worker"},
			}},
		},
		{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "batch", Operator: metav1.LabelSelectorOpExists}}},
	}
	selectorBytes := make([][]byte, len(selectors))
	for i := range selectors {
		var err error
		selectorBytes[i], err = selectors[i].Marshal()
		require.NoError(t, err)
	}
	candidates := []*VictimCandidate{
		{BindingPermanentID: "victim-b", Namespace: "team-a", PodSelectorBytes: selectorBytes},
		{BindingPermanentID: "victim-a", Namespace: "team-b", PodSelectorBytes: selectorBytes[:1]},
	}
	managerRequirements := &ComponentReplicaRequirements{
		NodeClaim:         &NodeClaim{NodeSelector: map[string]string{"kubernetes.io/os": "linux"}},
		PriorityClassName: "high",
	}
	require.NoError(t, managerRequirements.SetResourceRequest(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}))
	workerRequirements := &ComponentReplicaRequirements{}
	require.NoError(t, workerRequirements.SetResourceRequest(corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("1Gi")}))

	request := &SelectVictimsRequest{
		Cluster: "member1",
		PreemptorComponents: []*Component{
			{Name: "manager", Replicas: 1, ReplicaRequirements: managerRequirements},
			{Name: "worker", Replicas: 4, ReplicaRequirements: workerRequirements},
		},
		PreemptorNamespace: "team-a",
		Candidates:         candidates,
	}
	data, err := proto.Marshal(request)
	require.NoError(t, err)
	var decoded SelectVictimsRequest
	require.NoError(t, proto.Unmarshal(data, &decoded))
	require.Equal(t, request.Cluster, decoded.GetCluster())
	require.Equal(t, request.PreemptorNamespace, decoded.GetPreemptorNamespace())
	require.Len(t, decoded.GetPreemptorComponents(), len(request.PreemptorComponents))
	for i, component := range decoded.GetPreemptorComponents() {
		require.True(t, proto.Equal(request.PreemptorComponents[i], component))
	}
	require.Len(t, decoded.GetCandidates(), len(candidates))
	for i, candidate := range decoded.GetCandidates() {
		require.Equal(t, candidates[i].BindingPermanentID, candidate.GetBindingPermanentID())
		require.Equal(t, candidates[i].Namespace, candidate.GetNamespace())
		require.Equal(t, candidates[i].PodSelectorBytes, candidate.GetPodSelectorBytes())
	}
	for i, data := range decoded.GetCandidates()[0].GetPodSelectorBytes() {
		var selector metav1.LabelSelector
		require.NoError(t, selector.Unmarshal(data))
		require.Equal(t, selectors[i], selector)
	}
}

func TestSelectVictimsResponseRoundTrip(t *testing.T) {
	victims := []*VictimCandidate{{BindingPermanentID: "victim-b", Namespace: "team-a"}, {BindingPermanentID: "victim-a", Namespace: "team-b"}}
	tests := []struct {
		name     string
		response *SelectVictimsResponse
	}{
		{name: "feasible with victims", response: &SelectVictimsResponse{Feasible: true, SelectedVictims: victims}},
		{name: "feasible without eviction", response: &SelectVictimsResponse{Feasible: true}},
		{name: "infeasible", response: &SelectVictimsResponse{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := proto.Marshal(tt.response)
			require.NoError(t, err)
			// Reusing a response must not retain feasibility or victims from an earlier RPC.
			decoded := &SelectVictimsResponse{Feasible: true, SelectedVictims: victims}
			require.NoError(t, proto.Unmarshal(data, decoded))
			require.Equal(t, tt.response.Feasible, decoded.GetFeasible())
			require.Len(t, decoded.GetSelectedVictims(), len(tt.response.SelectedVictims))
			for i, victim := range decoded.GetSelectedVictims() {
				require.True(t, proto.Equal(tt.response.SelectedVictims[i], victim))
			}
		})
	}
}
