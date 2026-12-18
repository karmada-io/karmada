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
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/karmada-io/karmada/pkg/estimator/pb"
	"github.com/karmada-io/karmada/pkg/util"
	schedulerframework "github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

func TestMatchNode(t *testing.T) {
	tests := []struct {
		name                string
		replicaRequirements *pb.ReplicaRequirements
		node                *schedulerframework.NodeInfo
		expected            bool
	}{
		{
			name: "no enough information to perform the match operation - should match",
			replicaRequirements: (&pb.ReplicaRequirements{
				NodeClaim: (&pb.NodeClaim{}).MustSetNodeAffinity(&corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{
							MatchExpressions: []corev1.NodeSelectorRequirement{
								{
									Key:      "zone",
									Operator: corev1.NodeSelectorOpIn,
									Values:   []string{"us-west"},
								},
							},
						},
					},
				}),
			}).MustSetResourceRequest(corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("1"),
			}),
			node: func() *schedulerframework.NodeInfo {
				return schedulerframework.NewNodeInfo()
			}(),
			expected: true,
		},
		{
			name: "no constraints - should match",
			replicaRequirements: (&pb.ReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("1"),
			}),
			node: func() *schedulerframework.NodeInfo {
				nodeInfo := schedulerframework.NewNodeInfo()
				nodeInfo.SetNode(makeNode("node1", map[string]string{}, corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("4"),
				}))
				return nodeInfo
			}(),
			expected: true,
		},
		{
			name: "node affinity matches",
			replicaRequirements: (&pb.ReplicaRequirements{
				NodeClaim: (&pb.NodeClaim{}).MustSetNodeAffinity(&corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{
							MatchExpressions: []corev1.NodeSelectorRequirement{
								{
									Key:      "zone",
									Operator: corev1.NodeSelectorOpIn,
									Values:   []string{"us-west"},
								},
							},
						},
					},
				}),
			}).MustSetResourceRequest(corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("1"),
			}),
			node: func() *schedulerframework.NodeInfo {
				nodeInfo := schedulerframework.NewNodeInfo()
				nodeInfo.SetNode(makeNode("node1", map[string]string{"zone": "us-west"}, corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("4"),
				}))
				return nodeInfo
			}(),
			expected: true,
		},
		{
			name: "node affinity does not match",
			replicaRequirements: (&pb.ReplicaRequirements{
				NodeClaim: (&pb.NodeClaim{}).MustSetNodeAffinity(&corev1.NodeSelector{
					NodeSelectorTerms: []corev1.NodeSelectorTerm{
						{
							MatchExpressions: []corev1.NodeSelectorRequirement{
								{
									Key:      "zone",
									Operator: corev1.NodeSelectorOpIn,
									Values:   []string{"us-west"},
								},
							},
						},
					},
				}),
			}).MustSetResourceRequest(corev1.ResourceList{
				corev1.ResourceCPU: resource.MustParse("1"),
			}),
			node: func() *schedulerframework.NodeInfo {
				nodeInfo := schedulerframework.NewNodeInfo()
				nodeInfo.SetNode(makeNode("node1", map[string]string{"zone": "us-east"}, corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("4"),
				}))
				return nodeInfo
			}(),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			affinity, tolerations, err := GetAffinityAndTolerations(tt.replicaRequirements.NodeClaim)
			if err != nil {
				t.Fatalf("GetAffinityAndTolerations() error: %v", err)
			}
			result := MatchNode(tt.node, affinity, tolerations)
			if result != tt.expected {
				t.Errorf("MatchNode() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestSchedulingSimulator_SimulateSchedulingFF(t *testing.T) {
	tests := []struct {
		name         string
		nodes        []*schedulerframework.NodeInfo
		components   []*pb.Component
		upperBound   int32
		expectedSets int32
	}{
		{
			name: "single component fits perfectly",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("4"),
					corev1.ResourceMemory: resource.MustParse("8Gi"),
					corev1.ResourcePods:   resource.MustParse("10"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "web",
					Replicas: 2,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("1"),
						corev1.ResourceMemory: resource.MustParse("2Gi"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 2, // 4 CPU / 1 CPU per replica = 4 replicas, 4 / 2 replicas per set = 2 sets
		},
		{
			name: "multiple components with resource constraints",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("8"),
					corev1.ResourceMemory: resource.MustParse("16Gi"),
					corev1.ResourcePods:   resource.MustParse("10"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "web",
					Replicas: 2,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("1"),
						corev1.ResourceMemory: resource.MustParse("2Gi"),
					}),
				},
				{
					Name:     "db",
					Replicas: 1,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("2"),
						corev1.ResourceMemory: resource.MustParse("4Gi"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 2, // Each set needs 4 CPU (2*1 + 1*2) and 8Gi memory (2*2 + 1*4), so 2 sets fit
		},
		{
			name: "no resources available",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("0"),
					corev1.ResourceMemory: resource.MustParse("0"),
					corev1.ResourcePods:   resource.MustParse("10"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "web",
					Replicas: 1,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("1"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 0,
		},
		{
			name: "upper bound limits scheduling",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("100"),
					corev1.ResourcePods: resource.MustParse("10"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "web",
					Replicas: 1,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("1"),
					}),
				},
			},
			upperBound:   3,
			expectedSets: 3, // Limited by upper bound, not resources
		},
		{
			name: "multiple nodes distribution",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("2"),
					corev1.ResourcePods: resource.MustParse("10"),
				}),
				createNodeInfo("node2", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("2"),
					corev1.ResourcePods: resource.MustParse("10"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "web",
					Replicas: 3,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("1"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 1, // Total 4 CPU, need 3 CPU per set, so 1 set fits
		},
		{
			name: "nodes with different capacities",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("small-node", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("2Gi"),
					corev1.ResourcePods:   resource.MustParse("10"),
				}),
				createNodeInfo("medium-node", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("4"),
					corev1.ResourceMemory: resource.MustParse("8Gi"),
					corev1.ResourcePods:   resource.MustParse("20"),
				}),
				createNodeInfo("large-node", corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("8"),
					corev1.ResourceMemory: resource.MustParse("16Gi"),
					corev1.ResourcePods:   resource.MustParse("30"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "frontend",
					Replicas: 2,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("1Gi"),
					}),
				},
				{
					Name:     "backend",
					Replicas: 1,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("2"),
						corev1.ResourceMemory: resource.MustParse("4Gi"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 4,
		},
		{
			name: "many small nodes",
			nodes: []*schedulerframework.NodeInfo{
				createNodeInfo("node1", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("1"),
					corev1.ResourcePods: resource.MustParse("5"),
				}),
				createNodeInfo("node2", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("1"),
					corev1.ResourcePods: resource.MustParse("5"),
				}),
				createNodeInfo("node3", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("1"),
					corev1.ResourcePods: resource.MustParse("5"),
				}),
				createNodeInfo("node4", corev1.ResourceList{
					corev1.ResourceCPU:  resource.MustParse("1"),
					corev1.ResourcePods: resource.MustParse("5"),
				}),
			},
			components: []*pb.Component{
				{
					Name:     "microservice",
					Replicas: 1,
					ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
						corev1.ResourceCPU: resource.MustParse("2"),
					}),
				},
			},
			upperBound:   10,
			expectedSets: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			simulator := NewSchedulingSimulator(tt.nodes)
			result, err := simulator.SimulateScheduling(tt.components, tt.upperBound)
			if err != nil {
				t.Fatalf("SimulateScheduling() error: %v", err)
			}
			if result != tt.expectedSets {
				t.Errorf("SimulateScheduling() = %d, expected %d", result, tt.expectedSets)
			}
		})
	}
}

// BenchmarkSimulateScheduling_AssumedWorkloadDeduction benchmarks the deduction loop
// used in the noderesource estimator plugin: for each assumed workload, call
// SimulateScheduling with upperBound=1 to consume its node resources.
//
// Scenario assumptions:
//   - Scheduler throughput ~100 RB/min, TTL 5 min → up to 500 assumed workloads in cache
//   - Each assumed workload has 2 components (typical multi-template app: web + db)
//   - Node clusters of 100 / 500 / 1000 nodes
func BenchmarkSimulateScheduling_AssumedWorkloadDeduction(b *testing.B) {
	nodeSizes := []int{100, 500, 1000}
	const assumedCount = 500

	// Build a typical 2-component assumed workload (web + db pattern)
	makeAssumedComponents := func() []*pb.Component {
		return []*pb.Component{
			{
				Name:     "web",
				Replicas: 2,
				ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("500m"),
					corev1.ResourceMemory: resource.MustParse("512Mi"),
				}),
			},
			{
				Name:     "db",
				Replicas: 1,
				ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
					corev1.ResourceCPU:    resource.MustParse("1"),
					corev1.ResourceMemory: resource.MustParse("1Gi"),
				}),
			},
		}
	}

	// Build 500 assumed workloads
	assumedWorkloads := make([][]*pb.Component, assumedCount)
	for i := range assumedWorkloads {
		assumedWorkloads[i] = makeAssumedComponents()
	}

	// makeNodes returns fresh node clones (nodes are mutated during simulation)
	makeNodes := func(n int) []*schedulerframework.NodeInfo {
		nodes := make([]*schedulerframework.NodeInfo, n)
		for i := range nodes {
			allocatable := corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("16"),
				corev1.ResourceMemory: resource.MustParse("32Gi"),
				corev1.ResourcePods:   resource.MustParse("110"),
			}
			nodes[i] = createNodeInfo(fmt.Sprintf("node-%d", i), allocatable)
		}
		return nodes
	}

	for _, nodeCount := range nodeSizes {
		b.Run(fmt.Sprintf("nodes=%d/assumedWorkloads=%d", nodeCount, assumedCount), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				// Each benchmark iteration simulates one EstimateComponents call:
				// clone fresh nodes (mimics getNodesAvailableResources) then deduct all assumed workloads
				nodes := makeNodes(nodeCount)
				simulator := NewSchedulingSimulator(nodes)
				for _, components := range assumedWorkloads {
					_, _ = simulator.SimulateScheduling(components, 1)
				}
			}
		})
	}
}

// Helper functions

func createNodeInfo(name string, allocatable corev1.ResourceList) *schedulerframework.NodeInfo {
	nodeInfo := schedulerframework.NewNodeInfo()
	nodeInfo.SetNode(makeNode(name, map[string]string{}, allocatable))
	// Set the Allocatable field using util.NewResource
	nodeInfo.Allocatable = util.NewResource(allocatable)
	return nodeInfo
}

func makeNode(name string, labels map[string]string, allocatable corev1.ResourceList) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: labels,
		},
		Status: corev1.NodeStatus{
			Allocatable: allocatable,
			Capacity:    allocatable,
		},
	}
}

// TestSimulateScheduling_SingleComponentMatchesSetBySet checks that the single-component path returns the
// same number of sets as scheduling one set at a time, and leaves every node with the same resources.
func TestSimulateScheduling_SingleComponentMatchesSetBySet(t *testing.T) {
	rng := rand.New(rand.NewSource(1)) // #nosec G404: deterministic test input
	gpu := corev1.ResourceName("nvidia.com/gpu")
	dedicated := corev1.Taint{Key: "dedicated", Value: "batch", Effect: corev1.TaintEffectNoSchedule}
	newNodes := func() []*schedulerframework.NodeInfo {
		nodes := make([]*schedulerframework.NodeInfo, 12)
		for i := range nodes {
			allocatable := corev1.ResourceList{
				corev1.ResourceCPU:    *resource.NewMilliQuantity(int64(rng.Intn(8000)), resource.DecimalSI),
				corev1.ResourceMemory: *resource.NewQuantity(int64(rng.Intn(16))<<30, resource.BinarySI),
				corev1.ResourcePods:   *resource.NewQuantity(int64(rng.Intn(20)), resource.DecimalSI),
			}
			if i%3 == 0 {
				allocatable[gpu] = *resource.NewQuantity(int64(rng.Intn(4)), resource.DecimalSI)
			}
			n := makeNode(fmt.Sprintf("node-%d", i), map[string]string{"zone": fmt.Sprintf("z%d", i%2)}, allocatable)
			if i%4 == 3 {
				n.Spec.Taints = []corev1.Taint{dedicated}
			}
			node := schedulerframework.NewNodeInfo()
			node.SetNode(n)
			node.Allocatable = util.NewResource(allocatable)
			nodes[i] = node
		}
		return nodes
	}
	cloneNodes := func(nodes []*schedulerframework.NodeInfo) []*schedulerframework.NodeInfo {
		out := make([]*schedulerframework.NodeInfo, len(nodes))
		for i, node := range nodes {
			out[i] = node.Clone()
		}
		return out
	}
	zone0 := &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
		MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "zone", Operator: corev1.NodeSelectorOpIn, Values: []string{"z0"}}},
	}}}
	toleratesDedicated := []corev1.Toleration{{Key: "dedicated", Operator: corev1.TolerationOpEqual, Value: "batch", Effect: corev1.TaintEffectNoSchedule}}
	claims := []*pb.NodeClaim{
		nil,
		(&pb.NodeClaim{}).MustSetNodeAffinity(zone0),
		(&pb.NodeClaim{}).MustSetTolerations(toleratesDedicated),
		(&pb.NodeClaim{}).MustSetNodeAffinity(zone0).MustSetTolerations(toleratesDedicated),
	}
	requests := []corev1.ResourceList{
		{corev1.ResourceCPU: resource.MustParse("250m"), corev1.ResourceMemory: resource.MustParse("512Mi")},
		{corev1.ResourceCPU: resource.MustParse("1"), gpu: resource.MustParse("1")},
		{corev1.ResourceMemory: resource.MustParse("3Gi")},
		{},
	}

	for round := range 200 {
		replicas := []int32{1, 2, 3, 7}[rng.Intn(4)]
		upperBound := []int32{0, 1, 2, 5, 40, math.MaxInt32}[rng.Intn(6)]
		component := &pb.Component{
			Name:                "c",
			Replicas:            replicas,
			ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(requests[rng.Intn(len(requests))]),
		}
		component.ReplicaRequirements.NodeClaim = claims[rng.Intn(len(claims))]

		nodes := newNodes()
		fast, setBySet := NewSchedulingSimulator(nodes), NewSchedulingSimulator(cloneNodes(nodes))
		got, err := fast.SimulateScheduling([]*pb.Component{component}, upperBound)
		if err != nil {
			t.Fatal(err)
		}
		want, err := setBySet.simulateSetBySet([]*pb.Component{component}, upperBound)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("round %d (replicas %d, upperBound %d): got %d sets, set by set gives %d", round, replicas, upperBound, got, want)
		}
		for i := range nodes {
			if !reflect.DeepEqual(fast.nodes[i].Allocatable, setBySet.nodes[i].Allocatable) {
				t.Fatalf("round %d (replicas %d, upperBound %d): node %d left with %+v, set by set leaves %+v",
					round, replicas, upperBound, i, fast.nodes[i].Allocatable, setBySet.nodes[i].Allocatable)
			}
		}
	}
}

// BenchmarkSimulateScheduling_SingleComponent estimates how many replicas of one component fit,
// as GeneralEstimator does for a single-template workload on a cluster with resource models.
func BenchmarkSimulateScheduling_SingleComponent(b *testing.B) {
	component := []*pb.Component{{
		Name:     "replica",
		Replicas: 1,
		ReplicaRequirements: (&pb.ComponentReplicaRequirements{}).MustSetResourceRequest(corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		}),
	}}
	for _, nodeCount := range []int32{10, 100, 500} {
		b.Run(fmt.Sprintf("nodes=%d", nodeCount), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				b.StopTimer()
				nodes := make([]*schedulerframework.NodeInfo, nodeCount)
				for i := range nodes {
					nodes[i] = createNodeInfo(fmt.Sprintf("node-%d", i), corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("16"),
						corev1.ResourceMemory: resource.MustParse("32Gi"),
						corev1.ResourcePods:   resource.MustParse("110"),
					})
				}
				b.StartTimer()
				sets, err := NewSchedulingSimulator(nodes).SimulateScheduling(component, math.MaxInt32)
				if err != nil || sets != 110*nodeCount {
					b.Fatalf("got %d sets, err %v", sets, err)
				}
			}
		})
	}
}
