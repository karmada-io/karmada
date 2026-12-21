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

package cache

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	"github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

func TestSnapshotCloneNodes(t *testing.T) {
	pod := makePod("pod1", "node1", true, true)
	pod.UID = "pod1"
	pod.Spec.Containers = []corev1.Container{{
		Name:      "container",
		Resources: corev1.ResourceRequirements{Requests: makeResourceList(100, 200)},
	}}
	survivor := makePod("pod2", "node1", true, true)
	survivor.UID = "pod2"
	source := NewSnapshot([]*corev1.Pod{pod, survivor}, []*corev1.Node{
		makeNode("node1", makeResourceList(1000, 2000)),
		makeNode("node2", makeResourceList(1000, 2000)),
	})

	nodes := source.CloneNodes()
	require.Len(t, nodes, 2)
	original, err := source.Get("node1")
	require.NoError(t, err)
	assert.NotSame(t, original, nodes["node1"])
	require.NoError(t, nodes["node1"].RemovePod(pod))
	assert.Len(t, nodes["node1"].Pods, 1)
	assert.Zero(t, nodes["node1"].Requested.MilliCPU)
	assert.Len(t, original.Pods, 2)
	assert.Same(t, pod, original.Pods[0].Pod)
	assert.Same(t, pod, original.PodsWithAffinity[0].Pod)
	assert.Same(t, pod, original.PodsWithRequiredAntiAffinity[0].Pod)
	assert.Equal(t, int64(100), original.Requested.MilliCPU)

	delete(nodes, "node2")
	_, err = source.Get("node2")
	assert.NoError(t, err)
}

func TestNewFromNodeInfoMap(t *testing.T) {
	pod := makePodWithPVC("pod1", "node1", "shared-pvc")
	pod.UID = "pod1"
	pod.Spec.Affinity = makePod("pod1", "node1", true, true).Spec.Affinity
	pod.Spec.Containers = []corev1.Container{{
		Name:      "container",
		Resources: corev1.ResourceRequirements{Requests: makeResourceList(100, 200)},
	}}
	survivor := makePodWithPVC("pod2", "node2", "shared-pvc")
	survivor.UID = "pod2"
	source := NewSnapshot([]*corev1.Pod{pod, survivor}, []*corev1.Node{
		makeNode("node2", makeResourceList(1000, 2000)),
		makeNode("node1", makeResourceList(1000, 2000)),
	})
	nodes := source.CloneNodes()

	snapshot := NewFromNodeInfoMap(nodes)
	list, err := snapshot.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Same(t, nodes["node1"], list[0])
	assert.Same(t, nodes["node2"], list[1])
	info, err := snapshot.Get("node1")
	require.NoError(t, err)
	assert.Same(t, nodes["node1"], info)
	assert.Equal(t, int64(100), info.Requested.MilliCPU)
	assert.Equal(t, int64(1000), info.Allocatable.MilliCPU)
	assert.Len(t, snapshot.havePodsWithAffinityNodeInfoList, 1)
	assert.Len(t, snapshot.havePodsWithRequiredAntiAffinityNodeInfoList, 1)
	assert.True(t, snapshot.IsPVCUsedByPods("default/shared-pvc"))

	require.NoError(t, nodes["node1"].RemovePod(pod))
	snapshot = NewFromNodeInfoMap(nodes)
	assert.Equal(t, 2, snapshot.NumNodes())
	assert.Empty(t, snapshot.havePodsWithAffinityNodeInfoList)
	assert.Empty(t, snapshot.havePodsWithRequiredAntiAffinityNodeInfoList)
	assert.True(t, snapshot.IsPVCUsedByPods("default/shared-pvc"))
	assert.Zero(t, nodes["node1"].Requested.MilliCPU)

	require.NoError(t, nodes["node2"].RemovePod(survivor))
	snapshot = NewFromNodeInfoMap(nodes)
	assert.Equal(t, 2, snapshot.NumNodes())
	assert.False(t, snapshot.IsPVCUsedByPods("default/shared-pvc"))
	assert.True(t, source.IsPVCUsedByPods("default/shared-pvc"))

	nodes["node1"].AddPod(pod)
	snapshot = NewFromNodeInfoMap(nodes)
	assert.Len(t, snapshot.havePodsWithAffinityNodeInfoList, 1)
	assert.Len(t, snapshot.havePodsWithRequiredAntiAffinityNodeInfoList, 1)
	assert.True(t, snapshot.IsPVCUsedByPods("default/shared-pvc"))
	assert.Equal(t, int64(100), nodes["node1"].Requested.MilliCPU)
}

func TestSnapshotSimulationEmpty(t *testing.T) {
	nodes := NewEmptySnapshot().CloneNodes()
	require.NotNil(t, nodes)
	assert.Empty(t, nodes)
	for _, nodeInfoMap := range []map[string]*framework.NodeInfo{nil, nodes} {
		snapshot := NewFromNodeInfoMap(nodeInfoMap)
		require.NotNil(t, snapshot.nodeInfoMap)
		list, err := snapshot.List()
		require.NoError(t, err)
		assert.Empty(t, list)
		assert.Zero(t, snapshot.NumNodes())
		assert.Empty(t, snapshot.havePodsWithAffinityNodeInfoList)
		assert.Empty(t, snapshot.havePodsWithRequiredAntiAffinityNodeInfoList)
		assert.False(t, snapshot.IsPVCUsedByPods("default/pvc"))
		_, err = snapshot.Get("missing-node")
		assert.Error(t, err)
	}
}
