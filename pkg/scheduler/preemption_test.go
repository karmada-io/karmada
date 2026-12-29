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

package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/tools/record"

	clusterv1alpha1 "github.com/karmada-io/karmada/pkg/apis/cluster/v1alpha1"
	policyv1alpha1 "github.com/karmada-io/karmada/pkg/apis/policy/v1alpha1"
	workv1alpha2 "github.com/karmada-io/karmada/pkg/apis/work/v1alpha2"
	estimatorclient "github.com/karmada-io/karmada/pkg/estimator/client"
	"github.com/karmada-io/karmada/pkg/features"
	karmadafake "github.com/karmada-io/karmada/pkg/generated/clientset/versioned/fake"
	clusterlister "github.com/karmada-io/karmada/pkg/generated/listers/cluster/v1alpha1"
	worklister "github.com/karmada-io/karmada/pkg/generated/listers/work/v1alpha2"
	schedulercache "github.com/karmada-io/karmada/pkg/scheduler/cache"
	"github.com/karmada-io/karmada/pkg/scheduler/core"
	"github.com/karmada-io/karmada/pkg/scheduler/framework"
	"github.com/karmada-io/karmada/pkg/util"
	"github.com/karmada-io/karmada/pkg/util/indexregistry"
	"github.com/karmada-io/karmada/pkg/util/names"
)

func preemptionTestBinding(name string, priority int32) *workv1alpha2.ResourceBinding {
	return &workv1alpha2.ResourceBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Name: name, UID: "original", ResourceVersion: "7"},
		Spec: workv1alpha2.ResourceBindingSpec{
			Resource:         workv1alpha2.ObjectReference{Namespace: "team-a"},
			Placement:        &policyv1alpha1.Placement{},
			SchedulePriority: &workv1alpha2.SchedulePriority{Priority: priority},
			PodSelector:      &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			Clusters:         []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 2}, {Name: "member2", Replicas: 1}},
		},
	}
}

func TestPreemptionClaimCleanup(t *testing.T) {
	defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedScheduling, true)()
	defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedPreemptiveScheduling, true)()

	for _, tt := range []struct {
		name        string
		target      string
		multi       bool
		noOp        bool
		deleteRB    bool
		tombstone   bool
		scheduleErr error
		patchFail   bool
		statusFail  bool
		wantErr     string
	}{
		{name: "scheduled on claimed cluster", target: "member1"},
		{name: "scheduled on another cluster", target: "member2"},
		{name: "scheduled on another cluster after switching to ClusterAffinities", target: "member2", multi: true},
		{name: "no-op assignment patch releases claim", target: "member1", noOp: true},
		{name: "preemptor deleted", deleteRB: true},
		{name: "preemptor deletion tombstone", deleteRB: true, tombstone: true},
		{name: "failed assignment patch retains claim", target: "member1", patchFail: true, wantErr: "assignment patch failed"},
		{name: "failed status patch retains claim", target: "member1", statusFail: true, wantErr: "status patch failed"},
		{name: "no cluster fits releases claim", scheduleErr: &framework.FitError{}},
		{name: "failed cleanup patch after FitError retains claim", scheduleErr: &framework.FitError{}, patchFail: true, wantErr: "assignment patch failed"},
		{name: "preemption in progress retains claim", scheduleErr: &framework.PreemptingError{Cluster: "member1"}, wantErr: "member1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rb := preemptionTestBinding("preemptor", 100)
			rb.Spec.Clusters = nil
			rb.Spec.Replicas = 1
			rb.Labels = map[string]string{workv1alpha2.BindingManagedByLabel: "test"}
			if tt.multi {
				rb.Spec.Placement.ClusterAffinities = []policyv1alpha1.ClusterAffinityTerm{{
					AffinityName:    "preferred",
					ClusterAffinity: policyv1alpha1.ClusterAffinity{ClusterNames: []string{tt.target}},
				}}
			}
			if tt.noOp {
				rb.Annotations = map[string]string{util.PolicyPlacementAnnotation: "{}"}
				rb.Spec.Clusters = []workv1alpha2.TargetCluster{{Name: tt.target, Replicas: 1}}
			}
			client := karmadafake.NewClientset(rb)
			s := &Scheduler{
				schedulerName:  DefaultScheduler,
				schedulerCache: schedulercache.NewCache(nil, nil, 0),
				KarmadaClient:  client,
				eventRecorder:  record.NewFakeRecorder(10),
			}
			claims := s.schedulerCache.PreemptionClaims()
			key := names.NamespacedKey(rb.Namespace, rb.Name)
			claims.Set(schedulercache.PreemptionClaim{BindingKey: key, Cluster: "member1"})
			claims.Set(schedulercache.PreemptionClaim{BindingKey: "team-b/preemptor", Cluster: "member1"})

			if tt.deleteRB {
				var obj any = rb
				if tt.tombstone {
					obj = cache.DeletedFinalStateUnknown{Key: key, Obj: rb}
				}
				require.True(t, s.resourceBindingEventFilter(obj))
				s.onResourceBindingDelete(obj)
			} else {
				indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
				require.NoError(t, indexer.Add(rb))
				s.bindingLister = worklister.NewResourceBindingLister(indexer)
				s.Algorithm = &mockAlgorithm{scheduleFunc: func(context.Context, *workv1alpha2.ResourceBindingSpec, *workv1alpha2.ResourceBindingStatus, *core.ScheduleAlgorithmOption) (core.ScheduleResult, error) {
					if tt.scheduleErr != nil {
						return core.ScheduleResult{}, tt.scheduleErr
					}
					return core.ScheduleResult{SuggestedClusters: []workv1alpha2.TargetCluster{{Name: tt.target, Replicas: 1}}}, nil
				}}
				client.PrependReactor("patch", "resourcebindings", func(action clienttesting.Action) (bool, runtime.Object, error) {
					if action.GetSubresource() == "status" && tt.statusFail {
						return true, nil, errors.New("status patch failed")
					}
					if action.GetSubresource() == "" && (tt.patchFail || tt.noOp) {
						return true, nil, errors.New("assignment patch failed")
					}
					return false, nil, nil
				})
				err := s.doScheduleBinding(rb.Namespace, rb.Name)
				if tt.wantErr != "" {
					require.ErrorContains(t, err, tt.wantErr)
				} else {
					require.NoError(t, err)
				}
			}
			require.Equal(t, tt.wantErr != "", claims.HasClaimOnCluster(key, "member1"))
			require.True(t, claims.HasClaimOnCluster("team-b/preemptor", "member1"))
		})
	}
}

func TestPreemptionClaimCleanupWhenSchedulingSkipped(t *testing.T) {
	defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedScheduling, true)()
	defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedPreemptiveScheduling, true)()

	rb := preemptionTestBinding("preemptor", 100)
	// The scale-up from two to four replicas was reverted before the retry.
	rb.Spec.Replicas = 2
	rb.Spec.Clusters = []workv1alpha2.TargetCluster{{Name: "member1", Replicas: 2}}
	rb.Spec.Placement.ReplicaScheduling = &policyv1alpha1.ReplicaSchedulingStrategy{ReplicaSchedulingType: policyv1alpha1.ReplicaSchedulingTypeDivided}
	placement, err := json.Marshal(rb.Spec.Placement)
	require.NoError(t, err)
	rb.Annotations = map[string]string{util.PolicyPlacementAnnotation: string(placement)}
	deleting := rb.DeepCopy()
	now := metav1.Now()
	deleting.DeletionTimestamp = &now

	for _, tt := range []struct {
		name    string
		binding *workv1alpha2.ResourceBinding
	}{
		{name: "scale-up reverted", binding: rb},
		{name: "binding deleting", binding: deleting},
		{name: "binding not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
			if tt.binding != nil {
				require.NoError(t, indexer.Add(tt.binding))
			}
			s := &Scheduler{
				bindingLister:  worklister.NewResourceBindingLister(indexer),
				clusterLister:  clusterlister.NewClusterLister(cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})),
				schedulerCache: schedulercache.NewCache(nil, nil, 0),
				eventRecorder:  record.NewFakeRecorder(2),
			}
			claims := s.schedulerCache.PreemptionClaims()
			key := names.NamespacedKey(rb.Namespace, rb.Name)
			claims.Set(schedulercache.PreemptionClaim{BindingKey: key, Cluster: "member1"})
			require.NoError(t, s.doScheduleBinding(rb.Namespace, rb.Name))
			require.False(t, claims.HasClaimOnCluster(key, "member1"))
		})
	}
}

func TestExecutePreemption(t *testing.T) {
	bindingResource := schema.GroupVersionResource{
		Group: workv1alpha2.GroupVersion.Group, Version: workv1alpha2.GroupVersion.Version,
		Resource: "resourcebindings",
	}
	for _, tt := range []struct {
		name                      string
		staleFirst, staleAll      bool
		previousClaimCluster      string
		wantEvictions, wantEvents int
		overcommitProtection      bool
		wantReservations          []string
	}{
		{
			name: "evicts all selected victims", wantEvictions: 2, wantEvents: 3,
			overcommitProtection: true, wantReservations: []string{"preemptor"},
		},
		{
			name: "changed victim conflicts but remaining victims are attempted", staleFirst: true, wantEvictions: 1, wantEvents: 2,
			overcommitProtection: true, wantReservations: []string{"preemptor", "first"},
		},
		{
			name: "all conflicts leave no claim", staleAll: true,
			overcommitProtection: true, wantReservations: []string{"preemptor", "first", "second"},
		},
		{
			name: "failed migration clears the old claim", staleAll: true, previousClaimCluster: "member2",
			overcommitProtection: true, wantReservations: []string{"preemptor", "first", "second"},
		},
		{
			name: "disabled overcommit protection leaves reservations unchanged", wantEvictions: 2, wantEvents: 3,
			wantReservations: []string{"preemptor", "first", "second"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer setFeatureGateDuringTest(t, features.FeatureGate, features.SchedulingOvercommitProtection, tt.overcommitProtection)()
			preemptor := preemptionTestBinding("preemptor", 100)
			first, second := preemptionTestBinding("first", 10), preemptionTestBinding("second", 10)
			selected := []*workv1alpha2.ResourceBinding{first.DeepCopy(), second.DeepCopy()}
			if tt.staleFirst || tt.staleAll {
				first.ResourceVersion = "8"
			}
			if tt.staleAll {
				second.ResourceVersion = "8"
			}
			client := karmadafake.NewClientset(preemptor, first, second)
			patches := 0
			client.PrependReactor("patch", "resourcebindings", func(action clienttesting.Action) (bool, runtime.Object, error) {
				patch := action.(clienttesting.PatchAction)
				patches++
				var body struct {
					Metadata metav1.ObjectMeta `json:"metadata"`
				}
				require.NoError(t, json.Unmarshal(patch.GetPatch(), &body))
				require.Equal(t, "7", body.Metadata.ResourceVersion, "patch must use the version selected before the estimator RPC")
				// The fake client does not enforce resourceVersion preconditions.
				current, getErr := client.Tracker().Get(bindingResource, patch.GetNamespace(), patch.GetName())
				require.NoError(t, getErr)
				if body.Metadata.ResourceVersion != current.(*workv1alpha2.ResourceBinding).ResourceVersion {
					return true, nil, apierrors.NewConflict(bindingResource.GroupResource(), patch.GetName(), errors.New("changed"))
				}
				return false, nil, nil
			})
			recorder := record.NewFakeRecorder(10)
			s := &Scheduler{KarmadaClient: client, eventRecorder: recorder, schedulerCache: schedulercache.NewCache(nil, nil, 0)}
			if tt.previousClaimCluster != "" {
				s.schedulerCache.PreemptionClaims().Set(schedulercache.PreemptionClaim{BindingKey: "team-a/preemptor", Cluster: tt.previousClaimCluster})
			}
			assumptions := s.schedulerCache.AssigningResourceBindings()
			workloads := make(map[string]schedulercache.AssumedWorkload)
			var allReservations []schedulercache.AssumedWorkload
			for _, binding := range []*workv1alpha2.ResourceBinding{preemptor, first, second} {
				workload := schedulercache.AssumedWorkload{
					Namespace:  binding.Namespace,
					Components: []workv1alpha2.Component{{Name: binding.Name, Replicas: 1}},
				}
				workloads[binding.Name] = workload
				allReservations = append(allReservations, workload)
				for _, cluster := range binding.Spec.Clusters {
					assumptions.Assume(names.NamespacedKey(binding.Namespace, binding.Name), cluster.Name, workload)
				}
			}
			need := corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1500m"), corev1.ResourcePods: resource.MustParse("3")}
			err := s.executePreemption(t.Context(), preemptor, &core.PreemptionResult{Cluster: "member1", Victims: selected, ResourceNeed: need})
			var pending *framework.PreemptingError
			require.Equal(t, tt.wantEvictions > 0, errors.As(err, &pending))
			require.Error(t, err)
			require.Equal(t, len(selected), patches)
			require.Equal(t, tt.wantEvictions > 0, s.schedulerCache.PreemptionClaims().HasClaimOnCluster("team-a/preemptor", "member1"))
			require.Empty(t, s.schedulerCache.PreemptionClaims().ClaimsOnCluster("member2"))
			if tt.wantEvictions > 0 {
				require.Equal(t, []schedulercache.PreemptionClaim{{BindingKey: "team-a/preemptor", Cluster: "member1", Priority: 100, ResourceNeed: need}}, s.schedulerCache.PreemptionClaims().ClaimsOnCluster("member1"))
			}
			evictions := 0
			for _, victim := range selected {
				current, getErr := client.WorkV1alpha2().ResourceBindings(victim.Namespace).Get(context.Background(), victim.Name, metav1.GetOptions{})
				require.NoError(t, getErr)
				require.EqualValues(t, 1, current.Spec.AssignedReplicasForCluster("member2"))
				if len(current.Spec.GracefulEvictionTasks) == 0 {
					continue
				}
				evictions++
				require.EqualValues(t, 0, current.Spec.AssignedReplicasForCluster("member1"))
				task := current.Spec.GracefulEvictionTasks[0]
				require.Equal(t, "member1", task.FromCluster)
				require.Equal(t, policyv1alpha1.PurgeModeGracefully, task.PurgeMode)
				require.Equal(t, "BindingPreempted", task.Reason)
				require.Equal(t, "Scheduler", task.Producer)
				require.NotNil(t, task.GracePeriodSeconds)
				require.EqualValues(t, 30, *task.GracePeriodSeconds)
				require.EqualValues(t, 2, *task.Replicas)
			}
			require.Equal(t, tt.wantEvictions, evictions)
			var remainingReservations []schedulercache.AssumedWorkload
			for _, name := range tt.wantReservations {
				remainingReservations = append(remainingReservations, workloads[name])
			}
			require.ElementsMatch(t, remainingReservations, assumptions.GetAssumedWorkloads("member1"))
			require.ElementsMatch(t, allReservations, assumptions.GetAssumedWorkloads("member2"))
			require.Len(t, recorder.Events, 2*tt.wantEvents, "each event targets both the binding and its workload")
			require.Equal(t, "member1", selected[0].Spec.Clusters[0].Name, "selected informer objects must not be mutated")
		})
	}
}

type victimSelectionFunc func(context.Context, estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error)

func (f victimSelectionFunc) SelectVictims(ctx context.Context, request estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error) {
	return f(ctx, request)
}

func TestScheduleResourceBindingDispatchesPreemption(t *testing.T) {
	estimators := estimatorclient.GetSelectVictimsEstimators()
	original := maps.Clone(estimators)
	clear(estimators)
	t.Cleanup(func() { clear(estimators); maps.Copy(estimators, original) })
	capacityErr := fmt.Errorf("failed to assign replicas: %w", &framework.InsufficientCapacityError{
		CandidateClusters: []*clusterv1alpha1.Cluster{{ObjectMeta: metav1.ObjectMeta{Name: "member1"}}},
	})
	for _, tt := range []struct {
		name            string
		inputErr        error
		rpcErr          error
		disablePriority bool
		disablePreempt  bool
		noPolicy        bool
		feasible        bool
		wantCalls       int
		wantPreemption  bool
	}{
		{name: "capacity failure starts preemption", inputErr: capacityErr, feasible: true, wantCalls: 1, wantPreemption: true},
		{name: "priority scheduling disabled", inputErr: capacityErr, disablePriority: true},
		{name: "preemptive scheduling disabled", inputErr: capacityErr, disablePreempt: true},
		{name: "both gates disabled", inputErr: capacityErr, disablePriority: true, disablePreempt: true},
		{name: "binding without preemption policy skips preemption", inputErr: capacityErr, noPolicy: true},
		{name: "no victims preserves the capacity error", inputErr: capacityErr, wantCalls: 1},
		{name: "estimator timeout preserves the capacity error", inputErr: capacityErr, rpcErr: context.DeadlineExceeded, wantCalls: 1},
		{name: "other failures skip preemption", inputErr: errors.New("filter failed")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedScheduling, !tt.disablePriority)()
			defer setFeatureGateDuringTest(t, features.FeatureGate, features.PriorityBasedPreemptiveScheduling, !tt.disablePreempt)()
			preemptor, victim := preemptionTestBinding("preemptor", 100), preemptionTestBinding("victim", 10)
			preemptor.Spec.Replicas = 3
			preemptor.Spec.ReplicaRequirements = &workv1alpha2.ReplicaRequirements{ResourceRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m")}}
			preemptor.Spec.Placement.SpreadConstraints = []policyv1alpha1.SpreadConstraint{{SpreadByField: policyv1alpha1.SpreadByFieldCluster, MaxGroups: 1}}
			if !tt.noPolicy {
				preemptor.Spec.SchedulePriority.PreemptionPolicy = new(workv1alpha2.PreemptLowerPriority)
			}
			indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{indexregistry.ResourceBindingIndexByFieldCluster: resourceBindingClusterIndexer})
			require.NoError(t, indexer.Add(victim))
			client := karmadafake.NewClientset(preemptor, victim)
			s := &Scheduler{KarmadaClient: client, eventRecorder: record.NewFakeRecorder(10), schedulerCache: schedulercache.NewCache(nil, indexer, 0)}
			calls := 0
			estimators["test"] = victimSelectionFunc(func(context.Context, estimatorclient.VictimSelectionRequest) (estimatorclient.VictimSelectionResponse, error) {
				calls++
				if tt.rpcErr != nil {
					return estimatorclient.VictimSelectionResponse{}, tt.rpcErr
				}
				return estimatorclient.VictimSelectionResponse{Feasible: tt.feasible, SelectedVictims: []types.NamespacedName{{Namespace: victim.Namespace, Name: victim.Name}}}, nil
			})
			client.PrependReactor("patch", "resourcebindings", func(clienttesting.Action) (bool, runtime.Object, error) {
				require.Empty(t, s.schedulerCache.PreemptionClaims().ClaimsOnCluster("member1"), "the claim is created after an eviction patch succeeds")
				return false, nil, nil
			})
			s.Algorithm = &mockAlgorithm{scheduleFunc: func(context.Context, *workv1alpha2.ResourceBindingSpec, *workv1alpha2.ResourceBindingStatus, *core.ScheduleAlgorithmOption) (core.ScheduleResult, error) {
				return core.ScheduleResult{}, tt.inputErr
			}}
			err := s.scheduleResourceBindingWithClusterAffinity(preemptor)
			require.Equal(t, tt.wantCalls, calls)
			if !tt.wantPreemption {
				require.ErrorIs(t, err, tt.inputErr)
				require.Empty(t, client.Actions())
				require.Empty(t, s.schedulerCache.PreemptionClaims().ClaimsOnCluster("member1"))
				return
			}
			var pending *framework.PreemptingError
			require.ErrorAs(t, err, &pending)
			for _, action := range client.Actions() {
				if action.GetVerb() == "patch" {
					require.Equal(t, victim.Name, action.(clienttesting.PatchAction).GetName(), "must not patch the preemptor's assignment")
				}
			}
			require.True(t, s.schedulerCache.PreemptionClaims().HasClaimOnCluster("team-a/preemptor", "member1"))
			condition, ignore := getConditionByError(err)
			require.False(t, ignore)
			require.Equal(t, metav1.ConditionFalse, condition.Status)
			require.Equal(t, workv1alpha2.BindingReasonUnschedulable, condition.Reason)
			queue := &mockSchedulingQueue{}
			s.priorityQueue = queue
			s.handleErr(err, nil)
			require.True(t, queue.pushUnschedulableCalled)
			require.False(t, queue.pushBackoffCalled)
			select {
			case event := <-s.eventRecorder.(*record.FakeRecorder).Events:
				require.Contains(t, event, corev1.EventTypeWarning+" Preempted")
			default:
				t.Fatal("missing victim event")
			}
		})
	}
}
