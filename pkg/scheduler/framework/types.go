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

package framework

import (
	"fmt"
	"sort"
	"strings"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
)

const (
	// noClusterAvailableMsg is used to format message when no clusters available.
	noClusterAvailableMsg = "0/%d clusters are available: %s."
)

// ClusterToResultMap declares map from cluster name to its Result.
type ClusterToResultMap map[string]*Result

// ClusterInfo is cluster level aggregated information.
type ClusterInfo struct {
	// Overall cluster information.
	cluster *clusterv1alpha1.Cluster
}

// NewClusterInfo creates a ClusterInfo object.
func NewClusterInfo(cluster *clusterv1alpha1.Cluster) *ClusterInfo {
	return &ClusterInfo{
		cluster: cluster,
	}
}

// Cluster returns overall information about this cluster.
func (n *ClusterInfo) Cluster() *clusterv1alpha1.Cluster {
	if n == nil {
		return nil
	}
	return n.cluster
}

// Diagnosis records the details to diagnose a scheduling failure.
type Diagnosis struct {
	ClusterToResultMap ClusterToResultMap
}

// FitError describes a fit error of a object.
type FitError struct {
	NumAllClusters int
	Diagnosis      Diagnosis
}

// Error returns detailed information of why the object failed to fit on each cluster
func (f *FitError) Error() string {
	if f.NumAllClusters == 0 || len(f.Diagnosis.ClusterToResultMap) == 0 {
		return fmt.Sprintf(noClusterAvailableMsg, f.NumAllClusters, "no cluster exists")
	}

	reasons := make(map[string]int)
	for _, result := range f.Diagnosis.ClusterToResultMap {
		for _, reason := range result.Reasons() {
			reasons[reason]++
		}
	}

	sortReasonsHistogram := func() []string {
		var reasonStrings []string
		for k, v := range reasons {
			reasonStrings = append(reasonStrings, fmt.Sprintf("%v %v", v, k))
		}
		sort.Strings(reasonStrings)
		return reasonStrings
	}
	reasonMsg := fmt.Sprintf(noClusterAvailableMsg, f.NumAllClusters, strings.Join(sortReasonsHistogram(), ", "))
	return reasonMsg
}

// InsufficientCapacityError indicates that otherwise feasible clusters lack enough capacity.
type InsufficientCapacityError struct {
	Message string
	// CandidateClusters are the otherwise feasible clusters supplied to the
	// failing selection or replica-assignment stage, in that stage's input order.
	// Selection orders candidates by scheduler preference; assignment preserves
	// its supplied order, including overflow tiers. Preemption applicability
	// must be checked separately.
	CandidateClusters []*clusterv1alpha1.Cluster
}

func (i *InsufficientCapacityError) Error() string {
	return i.Message
}

// PreemptingError indicates that victim eviction has started and scheduling
// must wait for capacity to become available.
type PreemptingError struct {
	Cluster string
}

func (p *PreemptingError) Error() string {
	return fmt.Sprintf("waiting for preemption on cluster %s", p.Cluster)
}
