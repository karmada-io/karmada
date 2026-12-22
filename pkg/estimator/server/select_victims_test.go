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
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
	"github.com/karmada-io/karmada/pkg/estimator/server/framework"
	frameworkplugins "github.com/karmada-io/karmada/pkg/estimator/server/framework/plugins"
	frameworkruntime "github.com/karmada-io/karmada/pkg/estimator/server/framework/runtime"
	"github.com/karmada-io/karmada/pkg/features"
	schedcache "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/cache"
)

func TestSelectVictims(t *testing.T) {
	for _, tt := range []struct {
		name         string
		nodes        []*corev1.Node
		pods         []*corev1.Pod
		candidates   []string
		podBinding   string
		cpu          string
		replicas     int32
		wantFeasible bool
		wantVictims  []string
	}{
		{name: "reprieve in supplied order", nodes: []*corev1.Node{victimSelectionNode("node", "12", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("a", "node", "4"), victimSelectionPod("b", "node", "4"), victimSelectionPod("c", "node", "4")},
			candidates: []string{"a", "b", "c"}, cpu: "4", replicas: 1, wantFeasible: true, wantVictims: []string{"c"}},
		{name: "reversing reprieve order changes victims", nodes: []*corev1.Node{victimSelectionNode("node", "12", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("a", "node", "4"), victimSelectionPod("b", "node", "4"), victimSelectionPod("c", "node", "4")},
			candidates: []string{"c", "b", "a"}, cpu: "4", replicas: 1, wantFeasible: true, wantVictims: []string{"a"}},
		{name: "multiple noncontiguous victims", nodes: []*corev1.Node{victimSelectionNode("node", "12", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("a", "node", "7"), victimSelectionPod("b", "node", "1"), victimSelectionPod("c", "node", "4")},
			candidates: []string{"a", "b", "c"}, cpu: "4", replicas: 2, wantFeasible: true, wantVictims: []string{"a", "c"}},
		{name: "already fits", nodes: []*corev1.Node{victimSelectionNode("node", "8", "10")},
			pods: []*corev1.Pod{victimSelectionPod("a", "node", "4")}, candidates: []string{"a"}, cpu: "4", replicas: 1, wantFeasible: true},
		{name: "infeasible while noncandidate resources stay charged", nodes: []*corev1.Node{victimSelectionNode("node", "8", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("a", "node", "4"), victimSelectionPod("other", "node", "4")},
			candidates: []string{"a"}, cpu: "5", replicas: 1},
		{name: "empty candidates fits", nodes: []*corev1.Node{victimSelectionNode("node", "4", "10")}, cpu: "4", replicas: 1, wantFeasible: true},
		{name: "empty candidates infeasible", nodes: []*corev1.Node{victimSelectionNode("node", "4", "10")}, cpu: "5", replicas: 1},
		{name: "empty groups preserve alignment", nodes: []*corev1.Node{victimSelectionNode("node", "8", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("a", "node", "4"), victimSelectionPod("b", "node", "4")},
			candidates: []string{"empty-first", "a", "empty-middle", "b", "empty-last"}, cpu: "4", replicas: 1, wantFeasible: true, wantVictims: []string{"b"}},
		{name: "no nodes", cpu: "1", replicas: 1},
		{name: "fragmentation prevents fit", nodes: []*corev1.Node{victimSelectionNode("a", "2", "10"), victimSelectionNode("b", "2", "10")}, cpu: "3", replicas: 1},
		{name: "whole binding across nodes", nodes: []*corev1.Node{victimSelectionNode("a", "4", "10"), victimSelectionNode("b", "4", "10")},
			pods:       []*corev1.Pod{victimSelectionPod("job-1", "a", "4"), victimSelectionPod("job-2", "b", "4")},
			candidates: []string{"job"}, podBinding: "job", cpu: "4", replicas: 2, wantFeasible: true, wantVictims: []string{"job"}},
		{name: "pod slots without resource requests", nodes: []*corev1.Node{victimSelectionNode("node", "4", "1")},
			pods: []*corev1.Pod{victimSelectionPod("a", "node", "0")}, candidates: []string{"a"}, replicas: 1, wantFeasible: true, wantVictims: []string{"a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.podBinding != "" {
				for _, pod := range tt.pods {
					pod.Labels["binding"] = tt.podBinding
				}
			}
			es := newVictimSelectionServer(t, tt.nodes, tt.pods)
			request := victimSelectionRequest(t, tt.cpu, tt.replicas, tt.candidates...)
			before := schedcache.NewEmptySnapshot()
			require.NoError(t, es.Cache.UpdateSnapshot(before))
			original := before.CloneNodes()
			var originalPods []*corev1.Pod
			for _, pod := range tt.pods {
				originalPods = append(originalPods, pod.DeepCopy())
			}
			for range 2 {
				response, err := es.SelectVictims(t.Context(), request)
				require.NoError(t, err)
				require.NotNil(t, response)
				assert.Equal(t, tt.wantFeasible, response.Feasible)
				var victims []string
				for _, victim := range response.SelectedVictims {
					assert.Equal(t, "team", victim.Namespace)
					victims = append(victims, victim.BindingName)
				}
				assert.Equal(t, tt.wantVictims, victims)
				after := schedcache.NewEmptySnapshot()
				require.NoError(t, es.Cache.UpdateSnapshot(after))
				assert.Equal(t, original, after.CloneNodes(), "simulation must not change the live cache")
				assert.Equal(t, originalPods, tt.pods, "cached Pods must remain read-only")
			}
		})
	}
}

func TestSelectVictimsRejectsZeroWork(t *testing.T) {
	for _, components := range [][]*pb.Component{nil, {nil}, {{Replicas: 0}}, {nil, {Replicas: 0}}} {
		es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "4", "10")}, nil)
		// Verify zero-work requests fail fast before snapshotting the cache.
		es.Cache = failingVictimSelectionCache{Cache: es.Cache}
		called := false
		// Keep this regression from entering the real simulator's MaxInt32
		// empty-set loop if the guard is accidentally removed.
		es.estimateFramework = victimSelectionFramework{Framework: es.estimateFramework, estimate: func(context.Context, framework.ComponentEstimationContext) (int32, *framework.Result) {
			called = true
			return math.MaxInt32, framework.NewResult(framework.Success)
		}}
		request := victimSelectionRequest(t, "1", 1)
		request.PreemptorComponents = components
		response, err := es.SelectVictims(t.Context(), request)
		require.ErrorContains(t, err, "positive replica count")
		assert.Nil(t, response)
		assert.False(t, called, "zero-work demand must not reach the maximum-set simulator")
	}
	es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "4", "10")}, nil)
	request := victimSelectionRequest(t, "1", 1)
	request.PreemptorComponents = append(request.PreemptorComponents, nil, &pb.Component{})
	response, err := es.SelectVictims(t.Context(), request)
	require.NoError(t, err)
	assert.True(t, response.Feasible, "zero-count components beside positive demand are harmless")
}

func TestSelectVictimsUsesConstraintsAndNamespace(t *testing.T) {
	wasEnabled := features.FeatureGate.Enabled(features.ResourceQuotaEstimate)
	require.NoError(t, features.FeatureGate.Set("ResourceQuotaEstimate=true"))
	t.Cleanup(func() {
		require.NoError(t, features.FeatureGate.Set(fmt.Sprintf("ResourceQuotaEstimate=%t", wasEnabled)))
	})
	es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "8", "10")}, []*corev1.Pod{victimSelectionPod("a", "node", "4")})
	quota := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: "cpu"}, Status: corev1.ResourceQuotaStatus{
		Hard: corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("8")},
		Used: corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("4")},
	}}
	require.NoError(t, es.informerFactory.Core().V1().ResourceQuotas().Informer().GetStore().Add(quota))
	request := victimSelectionRequest(t, "6", 1, "a")
	response, err := es.SelectVictims(t.Context(), request)
	require.NoError(t, err)
	assert.False(t, response.Feasible, "scratch Pod removal must not invent quota headroom")
	assert.Empty(t, response.SelectedVictims)

	request.PreemptorNamespace = "other"
	response, err = es.SelectVictims(t.Context(), request)
	require.NoError(t, err)
	assert.True(t, response.Feasible, "quota must use the preemptor namespace")
	assert.Equal(t, []*pb.SelectedVictim{{Namespace: "team", BindingName: "a"}}, response.SelectedVictims)

	request.PreemptorComponents[0].ReplicaRequirements.NodeClaim = &pb.NodeClaim{NodeSelector: map[string]string{"zone": "absent"}}
	response, err = es.SelectVictims(t.Context(), request)
	require.NoError(t, err)
	assert.False(t, response.Feasible, "available CPU must not bypass node constraints")
	assert.Empty(t, response.SelectedVictims)
}

func TestSelectVictimsPreservesNamespacedIdentity(t *testing.T) {
	a, b := victimSelectionPod("same", "node", "4"), victimSelectionPod("same", "node", "4")
	b.Namespace, b.UID = "other", "other-uid"
	es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "8", "10")}, []*corev1.Pod{a, b})
	request := victimSelectionRequest(t, "4", 1, "same", "same")
	request.Candidates[1].Namespace = "other"
	response, err := es.SelectVictims(t.Context(), request)
	require.NoError(t, err)
	assert.Equal(t, []*pb.SelectedVictim{{Namespace: "other", BindingName: "same"}}, response.SelectedVictims)
}

func TestSelectVictimsDiscardsResultsOnError(t *testing.T) {
	for _, name := range []string{"wrong cluster", "invalid selector", "missing node", "missing Pod", "cache failure"} {
		t.Run(name, func(t *testing.T) {
			pod := victimSelectionPod("a", "node", "4")
			es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "4", "10")}, []*corev1.Pod{pod})
			cache := es.Cache
			before := schedcache.NewEmptySnapshot()
			require.NoError(t, cache.UpdateSnapshot(before))
			original := before.CloneNodes()
			request := victimSelectionRequest(t, "4", 1, "a")
			wantErr := ""
			switch name {
			case "wrong cluster":
				request.Cluster, wantErr = "other", "cluster name does not match"
			case "invalid selector":
				request.Candidates[0].PodSelectorBytes, wantErr = [][]byte{{0xff}}, "decode Pod selectors"
			case "missing node", "missing Pod":
				// The first group can be removed before a later group fails.
				request = victimSelectionRequest(t, "4", 1, "a", "missing")
				listed := victimSelectionPod("missing-pod", "node", "4")
				listed.Labels["binding"] = "missing"
				if name == "missing node" {
					listed.Spec.NodeName, wantErr = "missing", "is absent"
				} else {
					wantErr = "no corresponding pod"
				}
				require.NoError(t, es.informerFactory.Core().V1().Pods().Informer().GetStore().Add(listed))
			case "cache failure":
				es.Cache, wantErr = failingVictimSelectionCache{Cache: cache}, "snapshot failed"
			}
			response, err := es.SelectVictims(t.Context(), request)
			require.ErrorContains(t, err, wantErr)
			if name == "missing node" || name == "missing Pod" {
				assert.ErrorContains(t, err, "remove candidate team/missing:")
			}
			assert.Nil(t, response)
			after := schedcache.NewEmptySnapshot()
			require.NoError(t, cache.UpdateSnapshot(after))
			assert.Equal(t, original, after.CloneNodes())
		})
	}
}

func TestSelectVictimsDiscardsTentativeVictims(t *testing.T) {
	for _, name := range []string{"plugin error", "all plugins no-op", "cancellation", "final infeasible", "final error"} {
		t.Run(name, func(t *testing.T) {
			es := newVictimSelectionServer(t, []*corev1.Node{victimSelectionNode("node", "12", "10")}, []*corev1.Pod{
				victimSelectionPod("a", "node", "4"), victimSelectionPod("b", "node", "4"), victimSelectionPod("c", "node", "4"),
			})
			before := schedcache.NewEmptySnapshot()
			require.NoError(t, es.Cache.UpdateSnapshot(before))
			original := before.CloneNodes()
			base, calls := es.estimateFramework, 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			es.estimateFramework = victimSelectionFramework{Framework: base, estimate: func(ctx context.Context, estCtx framework.ComponentEstimationContext) (int32, *framework.Result) {
				calls++
				node, err := estCtx.Snapshot.NodeInfos().Get("node")
				require.NoError(t, err)
				var pods []string
				for _, pod := range node.Pods {
					pods = append(pods, pod.Pod.Name)
				}
				// With an 8-CPU preemptor, b is a tentative victim at call 3.
				// Call 4 tests c; call 5 validates the final state.
				if calls == 4 {
					require.ElementsMatch(t, []string{"a", "c"}, pods, "b must already be a tentative victim while c is restored")
					switch name {
					case "plugin error":
						return 0, framework.AsResult(errors.New("plugin failed"))
					case "all plugins no-op":
						return math.MaxInt32, framework.NewResult(framework.Noopperation, "no plugins")
					case "cancellation":
						cancel()
					}
				}
				if calls == 5 {
					require.Equal(t, []string{"a"}, pods, "the final check must keep both tentative victims removed")
					switch name {
					case "final infeasible":
						return 0, framework.NewResult(framework.Unschedulable)
					case "final error":
						return 0, framework.AsResult(errors.New("plugin failed"))
					}
				}
				return base.RunEstimateComponentsPlugins(ctx, estCtx)
			}}
			response, err := es.SelectVictims(ctx, victimSelectionRequest(t, "8", 1, "a", "b", "c"))
			if name == "final infeasible" {
				require.NoError(t, err)
				assert.False(t, response.Feasible)
				assert.Empty(t, response.SelectedVictims)
			} else {
				require.Error(t, err)
				assert.Nil(t, response)
				if name == "cancellation" {
					assert.Equal(t, codes.Canceled, status.Code(err))
				}
			}
			after := schedcache.NewEmptySnapshot()
			require.NoError(t, es.Cache.UpdateSnapshot(after))
			assert.Equal(t, original, after.CloneNodes())
		})
	}
}

func TestSelectVictimsContext(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		es := newVictimSelectionServer(t, nil, nil)
		ctx, cancel := context.WithCancel(t.Context())
		want := codes.Canceled
		if deadline {
			cancel()
			ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			want = codes.DeadlineExceeded
		} else {
			cancel()
		}
		response, err := es.SelectVictims(ctx, victimSelectionRequest(t, "1", 1))
		cancel()
		assert.Nil(t, response)
		assert.Equal(t, want, status.Code(err))
	}
}

type victimSelectionFramework struct {
	framework.Framework
	estimate func(context.Context, framework.ComponentEstimationContext) (int32, *framework.Result)
}

func (f victimSelectionFramework) RunEstimateComponentsPlugins(ctx context.Context, estCtx framework.ComponentEstimationContext) (int32, *framework.Result) {
	return f.estimate(ctx, estCtx)
}

type failingVictimSelectionCache struct{ schedcache.Cache }

func (f failingVictimSelectionCache) UpdateSnapshot(*schedcache.Snapshot) error {
	return errors.New("snapshot failed")
}

func newVictimSelectionServer(t *testing.T, nodes []*corev1.Node, pods []*corev1.Pod) *AccurateSchedulerEstimatorServer {
	t.Helper()
	factory := informers.NewSharedInformerFactory(fake.NewSimpleClientset(), 0)
	podInformer := factory.Core().V1().Pods().Informer()
	cache := schedcache.New(time.Minute, t.Context().Done())
	for _, node := range nodes {
		cache.AddNode(node)
	}
	for _, pod := range pods {
		require.NoError(t, cache.AddPod(pod))
		require.NoError(t, podInformer.GetStore().Add(pod.DeepCopy()))
	}
	fw, err := frameworkruntime.NewFramework(frameworkplugins.NewInTreeRegistry(), frameworkruntime.WithInformerFactory(factory), frameworkruntime.WithParallelism(1))
	require.NoError(t, err)
	return &AccurateSchedulerEstimatorServer{clusterName: "member", Cache: cache, informerFactory: factory, estimateFramework: fw}
}

func victimSelectionNode(name, cpu, pods string) *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name}, Status: corev1.NodeStatus{Allocatable: corev1.ResourceList{
		corev1.ResourceCPU: resource.MustParse(cpu), corev1.ResourcePods: resource.MustParse(pods),
	}}}
}

func victimSelectionPod(name, node, cpu string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team", Name: name, UID: types.UID(name), Labels: map[string]string{"binding": name}},
		Spec: corev1.PodSpec{NodeName: node, Containers: []corev1.Container{{Name: "main", Resources: corev1.ResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu)},
		}}}},
	}
}

func victimSelectionRequest(t *testing.T, cpu string, replicas int32, candidates ...string) *pb.SelectVictimsRequest {
	t.Helper()
	component := &pb.Component{Replicas: replicas}
	if cpu != "" {
		component.ReplicaRequirements = (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{corev1.ResourceCPU: resource.MustParse(cpu)})
	}
	request := &pb.SelectVictimsRequest{Cluster: "member", PreemptorNamespace: "team", PreemptorComponents: []*pb.Component{component}}
	for _, name := range candidates {
		request.Candidates = append(request.Candidates, newPodVictimCandidate(t, "team", name, metav1.LabelSelector{MatchLabels: map[string]string{"binding": name}}))
	}
	return request
}
