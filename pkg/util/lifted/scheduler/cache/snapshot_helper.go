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
	"maps"
	"slices"

	"github.com/karmada-io/karmada/pkg/util/lifted/scheduler/framework"
)

// CloneNodes clones the node infos for simulation. Node, PodInfo/Pod, and image
// data remain shared and must not be modified.
func (s *Snapshot) CloneNodes() map[string]*framework.NodeInfo {
	nodes := make(map[string]*framework.NodeInfo, len(s.nodeInfoMap))
	for name, nodeInfo := range s.nodeInfoMap {
		nodes[name] = nodeInfo.Clone()
	}
	return nodes
}

// NewFromNodeInfoMap builds a snapshot sharing the supplied map and node infos.
// Entries must contain valid Nodes, as in a cache snapshot. Rebuild the snapshot
// after changing Pods in nodeInfoMap to refresh the affinity lists and PVC usage.
func NewFromNodeInfoMap(nodeInfoMap map[string]*framework.NodeInfo) *Snapshot {
	s := NewEmptySnapshot()
	if nodeInfoMap != nil {
		s.nodeInfoMap = nodeInfoMap
	}
	s.nodeInfoList = make([]*framework.NodeInfo, 0, len(nodeInfoMap))
	for _, name := range slices.Sorted(maps.Keys(nodeInfoMap)) {
		nodeInfo := nodeInfoMap[name]
		s.nodeInfoList = append(s.nodeInfoList, nodeInfo)
		if len(nodeInfo.PodsWithAffinity) > 0 {
			s.havePodsWithAffinityNodeInfoList = append(s.havePodsWithAffinityNodeInfoList, nodeInfo)
		}
		if len(nodeInfo.PodsWithRequiredAntiAffinity) > 0 {
			s.havePodsWithRequiredAntiAffinityNodeInfoList = append(s.havePodsWithRequiredAntiAffinityNodeInfoList, nodeInfo)
		}
		for key := range nodeInfo.PVCRefCounts {
			s.usedPVCSet.Insert(key)
		}
	}
	return s
}
