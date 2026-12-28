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

package provider

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes/fake"
	listv1 "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	clusterlister "github.com/karmada-io/karmada/pkg/generated/listers/cluster/v1alpha1"
	"github.com/karmada-io/karmada/pkg/util/fedinformer/typedmanager"
)

const (
	testCluster = "member1"
	testNode    = "node1"
)

// newTestNodeLister returns a NodeLister backed by a synced informer of one member cluster,
// together with the lister that reads the informer cache directly.
func newTestNodeLister(t *testing.T, node *corev1.Node) (*NodeLister, listv1.NodeLister) {
	t.Helper()

	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	require.NoError(t, indexer.Add(&clusterv1alpha1.Cluster{ObjectMeta: metav1.ObjectMeta{Name: testCluster}}))

	manager := typedmanager.NewMultiClusterInformerManager(t.Context(), nil)
	sci := manager.ForCluster(testCluster, fake.NewClientset(node), 0)
	lister, err := sci.Lister(NodesGVR)
	require.NoError(t, err)
	sci.Start()
	require.True(t, sci.WaitForCacheSyncWithTimeout(5 * time.Second)[NodesGVR], "node cache did not sync")

	return NewNodeLister(clusterlister.NewClusterLister(indexer), manager), lister.(listv1.NodeLister)
}

func newTestNode() *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:   testNode,
		Labels: map[string]string{"zone": "a", "arch": "amd64"},
	}}
}

func mustParseSelector(t *testing.T, s string) labels.Selector {
	t.Helper()
	selector, err := labels.Parse(s)
	require.NoError(t, err)
	return selector
}

func TestNodeLister_OverlappingRequests(t *testing.T) {
	nodeLister, _ := newTestNodeLister(t, newTestNode())

	first, err := nodeLister.List(mustParseSelector(t, "zone=a"))
	require.NoError(t, err)
	require.Len(t, first, 1)

	// Other requests for the same node come in before the metrics of the first one are queried.
	second, err := nodeLister.List(mustParseSelector(t, "arch=amd64"))
	require.NoError(t, err)
	require.Len(t, second, 1)
	byName, err := nodeLister.Get(testNode)
	require.NoError(t, err)

	assert.Equal(t, "zone=a", first[0].Annotations[labelSelectorAnnotationInternal])
	assert.Equal(t, "arch=amd64", second[0].Annotations[labelSelectorAnnotationInternal])
	assert.NotContains(t, byName.Annotations, labelSelectorAnnotationInternal)
}

func TestNodeLister_DoesNotModifyCache(t *testing.T) {
	node := newTestNode()
	// The internal annotation is dropped from the result if a user sets it, but not from the cache.
	node.Annotations = map[string]string{labelSelectorAnnotationInternal: "set-by-user", "foo": "bar"}
	nodeLister, cacheLister := newTestNodeLister(t, node)

	listed, err := nodeLister.List(mustParseSelector(t, "zone=a"))
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, map[string]string{labelSelectorAnnotationInternal: "zone=a", "foo": "bar"}, listed[0].Annotations)

	got, err := nodeLister.Get(testNode)
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"foo": "bar"}, got.Annotations)

	cached, err := cacheLister.Get(testNode)
	require.NoError(t, err)
	assert.Equal(t, node.Annotations, cached.Annotations)
}

// TestNodeLister_Concurrent is mainly useful with the race detector enabled.
func TestNodeLister_Concurrent(t *testing.T) {
	nodeLister, _ := newTestNodeLister(t, newTestNode())
	selector := mustParseSelector(t, "zone=a")

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 100 {
				_, err := nodeLister.List(selector)
				assert.NoError(t, err)
				_, err = nodeLister.Get(testNode)
				assert.NoError(t, err)
			}
		})
	}
	wg.Wait()
}
