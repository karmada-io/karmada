---
title: Binding Preemption for Karmada Scheduler

authors:
- "@seanlaii"
- "@asarj"

reviewers:
- "@RainbowMango"
- "@XiShanYongYe-Chang"
- "@zhzhuang-zju"
- "@whitewindmills"

approvers:
- "@RainbowMango"

creation-date: 2026-03-22
---

# Binding Preemption for Karmada Scheduler

## Table of Contents

- [Summary](#summary)
- [Motivation](#motivation)
- [Background](#background)
- [Design Overview](#design-overview)
- [How to Enable Preemption](#how-to-enable-preemption)
- [API Changes](#api-changes)
- [Preemption Framework](#preemption-framework)
- [Estimator-Based Preemption](#estimator-based-preemption)
- [Why ClusterAffinities Is Excluded](#why-clusteraffinities-is-excluded)
- [Alternative Designs Considered](#alternative-designs-considered)
- [Risks and Limitations](#risks-and-limitations)
- [Backward Compatibility](#backward-compatibility)
- [Rollout Plan](#rollout-plan)
- [Test Plan](#test-plan)
- [Observability](#observability)

---

## Summary

This proposal introduces **binding-level preemption** to the Karmada scheduler, scoped to **single-cluster scheduling scenarios**. When a high-priority ResourceBinding cannot be scheduled on its target cluster due to insufficient resources, the scheduler may evict lower-priority bindings from that cluster to make room.

Victim selection uses node-level simulation from the scheduler-estimator. Aggregate `ResourceSummary` data is not used for victim selection. If the scheduler-estimator is unavailable, preemption is not attempted.

Priority is sourced from the existing `SchedulePriority` mechanism in `PropagationPolicy`, resolved via Kubernetes `PriorityClass`, and propagated to `ResourceBindingSpec.SchedulePriority.Priority`.

## Motivation

Karmada v1.13 introduced priority-based scheduling (`PriorityBasedScheduling` feature gate), which orders the scheduling queue by priority. The feature was promoted to beta and enabled by default in v1.19. However, a high-priority binding that arrives after cluster resources are consumed by low-priority bindings will remain pending indefinitely. This is especially painful for batch/AI workloads where GPU resources are scarce. Binding preemption closes this gap.

### Example: GPU Training Preemption

Consider a Karmada environment with a single GPU cluster (`gpu-cluster`, 8 GPUs) where all workloads target this cluster via `MaxGroups == 1`:

**Initial state** — the cluster is full with low-priority batch jobs:

| Binding | Workload | Priority | GPUs | PriorityClass |
|---|---|---|---|---|
| batch-job-1 | Deployment (2 replicas, 2 GPU each) | 100 | 4 | `batch` (preemptionPolicy: Never) |
| batch-job-2 | Deployment (2 replicas, 2 GPU each) | 100 | 4 | `batch` (preemptionPolicy: Never) |

Total used: 8/8 GPUs. No capacity remaining.

**A high-priority training job arrives**:

```yaml
apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata:
  name: critical-training
value: 1000
globalDefault: false
preemptionPolicy: PreemptLowerPriority
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: training-job
spec:
  replicas: 2
  selector:
    matchLabels:
      app: training-job
  template:
    metadata:
      labels:
        app: training-job
    spec:
      containers:
      - name: trainer
        image: busybox:1.36.0
        command: ["/bin/sh", "-c", "while true; do sleep 30; done"]
        resources:
          requests:
            nvidia.com/gpu: 2
---
apiVersion: policy.karmada.io/v1alpha1
kind: PropagationPolicy
metadata:
  name: training-policy
spec:
  schedulePriority:
    priorityClassSource: KubePriorityClass
    priorityClassName: critical-training  # priority: 1000, preemptionPolicy: PreemptLowerPriority
  placement:
    clusterAffinity:
      clusterNames: [gpu-cluster]
    spreadConstraints:
    - spreadByField: cluster
      maxGroups: 1
    replicaScheduling:
      replicaSchedulingType: Divided
      replicaDivisionPreference: Aggregated
  resourceSelectors:
  - apiVersion: apps/v1
    kind: Deployment
    name: training-job
```

**Key points in the PropagationPolicy**:
- `priorityClassName: critical-training` — references the PriorityClass that has `preemptionPolicy: PreemptLowerPriority`. This is the opt-in.
- `maxGroups: 1` — declares single-cluster intent. Without this, the binding could reroute to other clusters on retry, making preemption unnecessary. **Preemption requires explicit `MaxGroups == 1`.**

**Without preemption**: `training-job` stays pending indefinitely — the cluster is full and priority only affects queue ordering, not resource allocation.

**With preemption (this proposal)**:

1. Cluster selection reports insufficient capacity for `training-job` (priority 1000).
2. Scheduler finds lower-priority bindings on `gpu-cluster`: `batch-job-1` (100), `batch-job-2` (100).
3. `training-job` needs 4 GPUs. Either batch job alone frees 4 GPUs — sufficient. The reprieve loop keeps the older job (`batch-job-1`) and selects `batch-job-2` as the victim.
4. Scheduler evicts `batch-job-2` from `gpu-cluster` via GracefulEviction and records a claim.
5. After `batch-job-2`'s resources are freed, `training-job` schedules successfully on `gpu-cluster`.
6. `batch-job-2` reschedules to another cluster (if available) or stays pending.

### Goals

1. Define the preemption model for Karmada bindings in single-cluster scenarios.
2. Reuse the existing `SchedulePriority` / `PriorityClass` mechanism for preemption ordering.
3. Add a `PreemptionPolicy` field to `ResourceBindingSpec.SchedulePriority`.
4. Implement preemption inside `Schedule()` when cluster selection reports insufficient capacity.
5. Integrate with GracefulEviction for victim eviction.
6. Gate behind `PriorityBasedPreemptiveScheduling` (alpha, default off).

### Non-Goals

1. **Multi-cluster preemption**: Coordinated victim eviction across multiple clusters. Requires iterative recalculation.
2. **Duplicated mode preemption**: Cluster selection ignores available resources for Duplicated mode, so it does not return an insufficient-capacity result.
3. **StaticWeight preemption**: StaticWeight placement does not check available capacity, so it does not return an insufficient-capacity result.
4. Preemption for ClusterResourceBinding.
5. Gang preemption.
6. Cross-scheduler preemption coordination.
7. PodDisruptionBudget-aware preemption at the Karmada level.
8. **ClusterAffinities preemption**: See [Why ClusterAffinities Is Excluded](#why-clusteraffinities-is-excluded).

## Background

### Current Scheduling Pipeline

```
ResourceBinding enqueued → Pop (priority-ordered) → findClustersThatFit (Filter)
→ prioritizeClusters (Score) → selectClusters (SpreadConstraints + capacity)
→ assignReplicas (Duplicated/Aggregated/StaticWeight/DynamicWeight) → Write result
```

There is no preemption phase. If scheduling fails, the binding enters `backoffQ` or `unschedulableBindings`.

**Where capacity is checked**: Filter plugins do **not** check resource capacity. Capacity is first evaluated in `selectClusters` via `calAvailableReplicas` (which queries the general-estimator and/or scheduler-estimator for `AllocatableReplicas`). Both cluster selection and replica assignment can return a typed `InsufficientCapacityError` when clusters pass non-capacity filters and placement constraints but do not have enough capacity. Assignment checks include dynamic replica division and exhausted overflow tiers. Affinity, taint, spread, and other non-capacity failures do not trigger preemption. The error type does not override the preemption applicability checks below.

### Existing Priority Scheduling

`PropagationPolicy.spec.schedulePriority` specifies a `PriorityClassSource` and `PriorityClassName`. The ResourceDetector resolves this to a numeric priority written to `ResourceBindingSpec.SchedulePriority.Priority`. The priority queue orders bindings by priority descending, FIFO for ties.

### Prior Art

| System | Preemption unit | Trigger | Post-preemption coordination |
|---|---|---|---|
| **Kubernetes** | Pod on a node | PostFilter (all nodes rejected) | NominatedNodeName + in-memory nominator |
| **Kueue** | Workload (atomic) | Insufficient ClusterQueue quota | preemptionExpectations (UID tracking) |
| **Volcano** | Task within Job | Preempt/Reclaim actions | Transaction commit/rollback |

Related proposals: [Binding Priority and Preemption](../binding-priority-preemption/README.md) (direct predecessor), [Policy Preemption](../policy-preemption/README.md), [Multiple Pod Templates Scheduling](../multi-podtemplate-support/multiple-pod-template-support.md).

**Note**: Policy preemption (`PolicyPreemption` feature gate) resolves "which policy controls a resource" at the ResourceDetector level. Binding preemption (this proposal) resolves "which workload gets cluster resources when scarce" at the scheduler level. They are complementary and independent.

## Design Overview

```
High-priority binding cannot schedule (insufficient capacity)
        │
        ▼
┌─── Preemption Trigger ───────────────────────────────────────────────┐
│  Is preemption applicable?                                           │
│  (workload? single-component? ClusterAffinity? MaxGroups==1?         │
│   PreemptLowerPriority? feature gates enabled?)                      │
│  Did cluster selection return InsufficientCapacityError?             │
└───────────────────────┬──────────────────────────────────────────────┘
                        │ yes
                        ▼
┌─── Victim Selection ─────────────────────────────────────────────────┐
│  1. Find lower-priority bindings on target cluster (via index)       │
│  2. Scheduler-estimator simulates Pod removal on its node snapshot   │
│  3. Reprieve highest-priority candidates first (minimum victim set)  │
│  4. Estimator absence or error returns no victims                    │
└───────────────────────┬──────────────────────────────────────────────┘
                        │ victims found
                        ▼
┌─── Preemption Claims ────────────────────────────────────────────────┐
│  Record in-memory claim on target cluster (10-min TTL)               │
│  → Prevents re-preemption on retry                                   │
│  → Reserves capacity (lower-priority bindings see reduced capacity)  │
│  → Replaced (not accumulated) if target cluster changes              │
└───────────────────────┬──────────────────────────────────────────────┘
                        │
                        ▼
┌─── Preemption Execution ─────────────────────────────────────────────┐
│  For each victim: GracefulEvictCluster (30s grace period)            │
│  Preemptor enters unschedulableBindings (waits for resources)        │
│  On retry: victim resources freed → preemptor schedules successfully │
└──────────────────────────────────────────────────────────────────────┘
```

**Key concepts**:

- **Preemption trigger**: a typed insufficient-capacity result from cluster selection. Non-capacity failures never trigger preemption.
- **Victim selection**: "Remove all, then reprieve" greedy heuristic (same as Kubernetes `SelectVictimsOnNode`).
- **Preemption claims**: In-memory capacity reservation (equivalent to Kubernetes' in-memory pod nominator).
- **Preemption execution**: Existing GracefulEviction mechanism. Per-cluster, all-or-nothing (consistent with Kubernetes per-pod preemption).
- **Victim scope**: Cross-kind preemption is supported. Victims are limited to the preemptor's namespace by default; cluster administrators may explicitly enable cross-namespace preemption.

## How to Enable Preemption

1. **Enable feature gates** on both control-plane components:
   - `karmada-scheduler`: `--feature-gates=PriorityBasedScheduling=true,PriorityBasedPreemptiveScheduling=true`
   - `karmada-controller-manager`: `--feature-gates=PriorityBasedScheduling=true,PriorityBasedPreemptiveScheduling=true`
2. **Create PriorityClasses** with `preemptionPolicy: PreemptLowerPriority` (for preemptors) or `preemptionPolicy: Never` (for non-preemptors). Note: Kubernetes defaults `preemptionPolicy` to `PreemptLowerPriority` when unset, so omitting the field enables preemption.
3. **Reference the PriorityClass** in PropagationPolicy via `schedulePriority.priorityClassSource: KubePriorityClass`.
4. **Declare single-cluster intent** with `maxGroups: 1` in `placement.spreadConstraints`.

Victim selection uses the preemptor's namespace by default. The `--enable-cross-namespace-preemption` flag defaults to `false`; cluster administrators can set it to `true` to allow cross-namespace victims. The default keeps tenants from disrupting workloads in another namespace. Installations with shared capacity and centrally managed PriorityClasses can enable cluster-wide selection. Before enabling it, operators must use identity-aware admission to restrict who may reference PriorityClasses that resolve to `PreemptLowerPriority`; the scheduler does not retain submission identity and cannot enforce that policy itself.

## API Changes

### Add `PreemptionPolicy` to `ResourceBinding.Spec.SchedulePriority`

```go
type PreemptionPolicy string

const (
    PreemptLowerPriority PreemptionPolicy = "PreemptLowerPriority"
)

type SchedulePriority struct {
    Priority         int32             `json:"priority,omitempty"`
    PreemptionPolicy *PreemptionPolicy `json:"preemptionPolicy,omitempty"`
}
```

- `nil` means the binding never preempts; only `PreemptLowerPriority` enables preemption. No `Never` constant is needed: unlike Kubernetes, ResourceBinding does not default this field, so leaving it unset already means "no preemption".
- The ResourceDetector sets `PreemptionPolicy` to `PreemptLowerPriority` when the PriorityClass's `preemptionPolicy` is `PreemptLowerPriority` and `PriorityBasedPreemptiveScheduling` is enabled; otherwise it leaves the field `nil`. 

### New Constants and Feature Gate

```go
const (
    EvictionProducerScheduler      = "Scheduler"
    EvictionReasonBindingPreempted = "BindingPreempted"
)

// Feature gate (alpha, default off). Requires PriorityBasedScheduling.
PriorityBasedPreemptiveScheduling featuregate.Feature = "PriorityBasedPreemptiveScheduling"
```

### Extended ScheduleResult

```go
type ScheduleResult struct {
    SuggestedClusters []workv1alpha2.TargetCluster
    // Non-nil when preemption was performed.
    // When set, SuggestedClusters is nil — the preemptor is NOT yet scheduled.
    PreemptionResult  *PreemptionResult
}

type PreemptionResult struct {
    Cluster string
    Victims []VictimBinding
}

type VictimBinding struct {
    Namespace string
    Name      string
    Replicas  int32
    Priority  int32
}
```

### Add `PodSelector` to `ResourceBindingSpec`

```go
type ResourceBindingSpec struct {
    // PodSelector is the label selector that identifies the Pods derived from
    // the referenced workload in member clusters.
    //
    // It is used to locate the Pods of the binding, for example, when the
    // scheduler evaluates the binding as a preemption victim. The Pods are
    // looked up in the namespace of the binding.
    //
    // It only applies to workloads with a single pod template (e.g. Deployment),
    // that is, workloads described by the Replicas and ReplicaRequirements fields.
    // It is discovered by the 'InterpretPodSelector' operation of the resource
    // interpreter. Workloads with multiple pod templates declare the selector
    // on each entry of Components instead.
    //
    // If not set, the Pods of the binding can not be located. The binding is
    // still scheduled as usual and may still preempt other bindings, but it is
    // never selected as a preemption victim.
    //
    // It is only populated when the PriorityBasedPreemptiveScheduling feature
    // gate is enabled.
    // +optional
    PodSelector *metav1.LabelSelector `json:"podSelector,omitempty"`
}
```

`PodSelector`, like the existing `Replicas` and `ReplicaRequirements`, describes a single-template workload. All three fields will eventually be consolidated into `Components`. The new field is still added at the top level for now, so that preemption is not coupled with the `MultiplePodTemplatesScheduling` feature.

### Add `InterpretPodSelector` to the Resource Interpreter

```go
const (
    // InterpreterOperationInterpretPodSelector indicates that karmada wants to figure out
    // the label selector that identifies the Pods derived from a specific object.
    // Only necessary for resource types with a single pod template, that is, those
    // whose replicas are interpreted by 'InterpretReplica'.
    // This operation is only used when the feature gate 'PriorityBasedPreemptiveScheduling' is enabled.
    InterpreterOperationInterpretPodSelector InterpreterOperation = "InterpretPodSelector"
)

type ResourceInterpreterResponse struct {
    // PodSelector is the label selector that identifies the Pods derived from the object.
    // It is only read when InterpreterOperation is InterpreterOperationInterpretPodSelector.
    // A webhook that can not identify the Pods should leave it unset.
    // +optional
    PodSelector *metav1.LabelSelector `json:"podSelector,omitempty"`
}

type CustomizationRules struct {
    // PodSelector describes the rules for Karmada to discover the label selector
    // that identifies the Pods derived from the resource.
    // It is intended for CRD resources with a single pod template whose replicas
    // are discovered by ReplicaResource.
    // It is usually not needed for Kubernetes native resources (e.g. Deployment)
    // as Karmada knows how to discover it. If set, the built-in rule is ignored.
    // +optional
    PodSelector *PodSelectorInterpretation `json:"podSelector,omitempty"`
}

// PodSelectorInterpretation holds the script for discovering the label selector
// that identifies the Pods derived from a resource with a single pod template.
type PodSelectorInterpretation struct {
    // LuaScript holds the Lua script that is used to discover the label selector.
    //
    // The script should implement a function as follows:
    //
    //   function GetPodSelector(desiredObj)
    //       return desiredObj.spec.selector
    //   end
    //
    // The parameter 'desiredObj' is the object to be applied to the member cluster.
    // The function returns one value: a table with the same schema as
    // metav1.LabelSelector, or nil if the Pods can not be identified.
    // +required
    LuaScript string `json:"luaScript"`
}
```

## Preemption Framework

### Scope and Applicability

Preemption is attempted only when **all** of the following hold:

1. The binding is a workload (`IsWorkload() == true`).
2. The binding uses `ClusterAffinity`, not `ClusterAffinities`. See [Why ClusterAffinities Is Excluded](#why-clusteraffinities-is-excluded).
3. The binding explicitly targets one cluster via `SpreadConstraints` (`MaxGroups == 1`).
4. Cluster selection returns a typed `InsufficientCapacityError` after non-capacity filters and placement constraints have passed.

### Modified Schedule() Flow

Preemption is placed inside `genericScheduler.Schedule()` because the trigger is cluster selection failure, and otherwise feasible clusters with per-cluster capacity are local to `Schedule()`. The `ScheduleAlgorithm` interface is unchanged.

```
function Schedule(spec):
    feasibleClusters = findClustersThatFit(spec)
    clustersScore    = prioritizeClusters(feasibleClusters)

    // Wrap calAvailableReplicas with claim deductions so that
    // AllocatableReplicas reflects reserved capacity from existing claims.
    calcFunc = withClaimDeductions(calAvailableReplicas, preemptionClaims)
    groupClustersInfo = GroupClustersWithScore(clustersScore, spec, calcFunc)

    // Step 1: Normal cluster selection (with capacity check)
    selectedClusters, err = SelectBestClusters(spec.Placement, groupClustersInfo, spec.Replicas)

    if err is InsufficientCapacityError AND preemptionEnabled(spec):
        for targetCluster in err.otherwiseFeasibleClusters:
            if preemptionClaims.hasClaimOnCluster(bindingKey, targetCluster):
                continue
            victims, ok = selectVictimsWithEstimator(targetCluster, spec, ...)
            if ok:
                preemptionClaims.set(bindingKey, claim)
                return {PreemptionResult: {targetCluster, victims}}

        return err  // no preemption; estimator unavailable, infeasible, or no eligible victims

    if err: return err

    // Step 2: Assign replicas
    clustersWithReplicas, err = assignReplicas(selectedClusters, spec, status)
    if err: return err

    return {SuggestedClusters: clustersWithReplicas}
```

`InsufficientCapacityError` is returned only when clusters passed non-capacity filters and placement constraints but lack capacity. Affinity, taint, spread, and other filter failures do not enter preemption. Ordinary scheduling continues to use its existing capacity-estimation path.

**After `Schedule()` returns** (in the scheduler main loop):

- If `PreemptionResult != nil`: execute preemption (evict victims), then return `PreemptingError` → preemptor enters `unschedulableBindings` queue.
- If scheduling succeeds: clear the claim.

### Victim Selection Algorithm

The algorithm uses the **"remove all, then reprieve"** pattern from Kubernetes. The scheduler sends the estimator only candidates that are assigned to the target cluster, have lower effective priority than the preemptor, have a Pod selector, are not suspended, and are not already in graceful eviction.

A binding with `SchedulePriority == nil` has effective priority `0`. It can be a victim when its priority is lower than the preemptor, but it cannot initiate preemption because it has not opted into `PreemptLowerPriority`. Victim eligibility depends on relative priority, not on the victim's own preemption policy.

Candidates are limited to the preemptor's namespace by default. With `--enable-cross-namespace-preemption=true`, the scheduler may consider eligible namespaced bindings from any namespace.

### Preemption Execution

Victim eviction uses the existing `GracefulEvictCluster` mechanism. For each victim, the scheduler:
1. Creates a `GracefulEvictionTask` with `PurgeModeGracefully`, reason `BindingPreempted`, producer `Scheduler`, and 30-second grace period (shorter than the default 10-minute failover eviction because users who opt into `PreemptLowerPriority` accept that lower-priority workloads may experience disruption).
2. Calls `GracefulEvictCluster` to remove the victim's cluster assignment and add the eviction task.
3. Patches the victim binding via `GenMergePatch`.
4. Emits events on both preemptor (`PreemptionInitiated`) and victim (`Preempted`).

If all victim patches fail, the claim is cleared immediately.

**Per-cluster eviction granularity**: `GracefulEvictCluster` removes the victim's entire cluster assignment — all replicas on that cluster are evicted, even if the preemptor only needs a fraction. This is consistent with Kubernetes per-pod preemption (all-or-nothing). Partial-replica eviction is deferred.

**Multi-cluster bindings as victims**: A victim assigned to multiple clusters is only evicted from the target cluster. Replicas on other clusters are unaffected.

### Post-Preemption Behavior

**Preemptor**: After preemption succeeds, the preemptor enters the `unschedulableBindings` queue with its claim active (TTL 10 min). It waits for victim resources to be freed:
1. Victim eviction begins (30-second grace period via GracefulEviction).
2. When the victim's cluster assignment is removed and `ResourceSummary` updates, the preemptor is moved to `activeQ` (via companion [PR #7369](https://github.com/karmada-io/karmada/pull/7369)). Without that PR, the preemptor waits for the 5-minute `unschedulableBindings` flush interval.
3. On retry: cluster selection observes the freed capacity → preemptor schedules → claim cleared.
4. If the claim expires (10 min) without success, the preemptor retries normally (may re-preempt if victims have returned).

**Victim**: After eviction, the victim's cluster assignment is removed and a `GracefulEvictionTask` is created. The binding controller re-queues the victim for scheduling:
1. The scheduler processes the victim's new scheduling attempt.
2. `withClaimDeductions` reduces the preemptor's claimed cluster capacity, directing the victim to non-claimed clusters.
3. If another cluster has room, the victim schedules there. If not, it stays pending until the claim expires or capacity becomes available.

### Preemption Claims

After preemption is initiated, three coordination problems arise. The **preemption claims** mechanism — an in-memory claim store on the scheduler — addresses all three. It is the cluster-level equivalent of Kubernetes' in-memory pod nominator.

#### Claim Data Structure

```go
type PreemptionClaimStore struct {
    mu        sync.RWMutex
    byBinding map[string]*preemptionClaim     // one claim per preemptor
    byCluster map[string][]*preemptionClaim   // all claims on a cluster
}

type preemptionClaim struct {
    bindingKey   string              // "Kind/Namespace/Name"
    cluster      string
    priority     int32
    resourceNeed corev1.ResourceList
    expiry       time.Time           // 10-minute TTL
}
```

The store is dual-indexed: `byBinding` ensures one claim per preemptor (replacement, not accumulation), while `byCluster` enables efficient per-cluster resource accounting.

#### Problems and Solutions

**Problem 1 — Preventing repeated preemption**: After preemption, the preemptor waits in `unschedulableBindings`. On retry, if resources aren't freed yet, cluster selection reports insufficient capacity again. The claim blocks re-preemption on the same cluster while active.

**Problem 2 — Reserving cluster capacity**: The evicted victim is re-queued and could schedule back to the same cluster before the preemptor retries. Claims are injected into `calAvailableReplicas` via `withClaimDeductions`:

```
function withClaimDeductions(baseFn, claims):
    return function(clusters, spec):
        result = baseFn(clusters, spec)
        for each cluster in result:
            for each claim on this cluster:
                // Deduct for equal-or-higher priority claims, except the claim owner.
                // This matches K8s RunFilterPluginsWithNominatedPods behavior.
                if claim.priority >= currentPriority AND claim.bindingKey != self:
                    cluster.Replicas -= claimedReplicas(claim.resourceNeed, spec)
        return result
```

Because `calAvailableReplicas` feeds into `AllocatableReplicas` (via `GroupClustersWithScore`), claim deductions flow through the **entire scheduling pipeline** — cluster scoring, cluster selection, and replica assignment — with a single injection point.

The `>=` (not `>`) comparison is intentional: equal-priority bindings must also see reduced capacity on the claimed cluster. If strict `>` were used, an equal-priority binding could consume the reserved resources before the preemptor retries, creating a livelock where both keep preempting each other. With `>=`, the FIFO ordering in the priority queue resolves ties — the first preemptor gets the reservation, and the second is directed elsewhere.

**Problem 3 — Handling claim migration**: If the claimed cluster becomes unfit (tainted, deleted), the claim is **replaced** (not accumulated) when the preemptor preempts on a different cluster.

#### Claim Lifecycle

1. **Set** when preemption succeeds. Replaces any existing claim for the same preemptor.
2. **Cleared on success** when the preemptor schedules.
3. **Cleared on deletion** when the preemptor's ResourceBinding is deleted (event handler).
4. **Auto-expired** after 10 minutes (lazy filtering). TTL exceeds the 5-min unschedulableBindings flush + 30s grace period + safety margin.

**Why in-memory, not API-backed**: Kubernetes' correctness depends on the in-memory nominator, not `pod.Status.NominatedNodeName`. We follow the same pattern. On scheduler restart, claims are lost; the preemptor may re-preempt once. The system is self-healing.

## Estimator-Based Preemption

Estimator-based preemption uses node-level simulation via the scheduler estimator. The scope, claims, and execution mechanisms remain unchanged.

### Why Estimator-Based Preemption Is Needed

Aggregate capacity data from `ResourceSummary` cannot detect node-level constraints:

- Preemptor needs 8 CPU with node affinity to `gpu-pool` nodes.
- Victim A: 4 CPU on Node1 (gpu-pool). Victim B: 4 CPU on Node2 (cpu-pool).
- Summary says "8 CPU freed" → preemption appears feasible.
- Reality: only 4 CPU freed on gpu-pool nodes → preemptor still cannot schedule.

The estimator has a per-node snapshot and can simulate pod removal to accurately determine feasibility. If the estimator is unavailable, times out, returns an error, or cannot locate a candidate's pods, victim selection returns no victims.

### Flow

```
Cluster selection returns InsufficientCapacityError
  → Scheduler pre-filters candidates
  → Scheduler orders candidates by reprieve priority
  → Scheduler sends ordered candidate list to estimator via SelectVictims RPC
  → Estimator runs node-level "remove all, then reprieve" on cloned snapshot
  → Estimator returns minimum victim set
  → Scheduler evicts victims via GracefulEviction
```

The scheduler handles **policy** (who is eligible, what reprieve order). The estimator handles **feasibility** (does the preemptor fit after removing victims, which victims can be reprieved).

### Estimator API

```protobuf
rpc SelectVictims(SelectVictimsRequest) returns (SelectVictimsResponse) {}

message SelectVictimsRequest {
    string cluster = 1;
    // preemptorComponents describes what the preemptor needs on the cluster, as
    // one full set of components. Each component carries its name, its replicas,
    // and the requirements of each replica (see the existing Component message).
    // The preemptor fits if one full set can be placed.
    // A single-template preemptor is sent as exactly one component, whose replicas
    // is the number of replicas the preemptor needs on the cluster.
    repeated Component preemptorComponents = 2;
    // preemptorNamespace is the namespace of the preemptor. Estimation plugins
    // that work per namespace (e.g. resource quota) need it.
    string preemptorNamespace = 3;
    repeated VictimCandidate candidates = 4;  // ordered by reprieve priority
}

message VictimCandidate {
    string bindingName = 1;
    string namespace = 2;
    // podSelectors identify the Pods of the candidate. A Pod belongs to the
    // candidate if it matches any one of the selectors; a Pod matched by several
    // selectors is counted once.
    // It is a list so that the estimator does not need to know the shape of the
    // workload: a single-template workload carries one selector, a multi-template
    // workload carries one per component.
    repeated LabelSelector podSelectors = 3;
}

message SelectedVictim {
    string bindingName = 1;
    string namespace = 2;
}

message SelectVictimsResponse {
    bool feasible = 1;
    repeated SelectedVictim selectedVictims = 2;  // bindings that must be evicted
}
```

The scheduler sends only **pre-filtered, ordered** candidates (typically 10-50 entries). Each candidate is identified by its binding name and namespace and includes the Pod selectors recorded on its binding. The estimator returns selected victims as binding names and namespaces, without the request's Pod selectors. The estimator does not need per-candidate priority because the reprieve order is determined by the scheduler.

### Estimator-Side Algorithm

```
function SelectVictims(request):
    snapshot = Cache.UpdateSnapshot()
    clonedNodes = snapshot.CloneNodes()

    // Find pods for each candidate using its interpreted selectors
    for each candidate in request.candidates:
        for each selector in candidate.podSelectors:
            pods = podLister.Pods(candidate.namespace).List(selector)
            candidatePods[i].addAll(pods)
        candidatePods[i] = deduplicate(candidatePods[i])

    // Step 1: Remove ALL candidate pods from cloned snapshot
    for each candidate's pods:
        clonedNodes[pod.nodeName].RemovePod(pod)

    // Feasibility check: does preemptor fit with all candidates removed?
    modifiedSnapshot = NewFromNodeInfoMap(clonedNodes)
    maxSets = estimateComponentSets(modifiedSnapshot, request.preemptor_components)
    if maxSets < 1:
        return {feasible: false}

    // Step 2: Reprieve in given order (candidates arrive sorted by scheduler)
    for each candidate in request.candidates:
        for each pod in candidatePods[i]:
            clonedNodes[pod.nodeName].AddPod(pod)  // try adding back

        checkSnapshot = NewFromNodeInfoMap(clonedNodes)
        maxSets = estimateComponentSets(checkSnapshot, request.preemptor_components)
        if maxSets < 1:
            // Cannot reprieve — undo and mark as victim
            for each pod: clonedNodes[pod.nodeName].RemovePod(pod)
        // else: reprieved (pods stay added back)

    return {feasible: true, selected_victims: un-reprieved candidates}
```

The `estimateComponentSets` function reuses the existing component-set estimation framework (the one behind `MaxAvailableComponentSets`) including the `noderesource` plugin for per-node capacity with affinity/toleration filtering. Snapshot manipulation uses `CloneNodes()` and `NewFromNodeInfoMap()` helpers added to `pkg/util/lifted/scheduler/cache/snapshot.go`.

### What Changes in the Estimator

1. **Mutable snapshot clone**: `CloneNodes()` deep-clones all `NodeInfo` objects. `NewFromNodeInfoMap()` reconstructs a `Snapshot` from the modified map.

2. **Selector-based Pod lookup**: The estimator uses its Pod informer cache to list Pods in the candidate's namespace with each selector of the candidate. If more than one selector is matched to a single Pod, that pod is counted only once.

3. **`SelectVictims` RPC**: Clones the snapshot, removes candidate pods, checks preemptor feasibility, and runs the reprieve loop.

### Locating Candidate Pods (Prerequisite)

A new read-only Resource Interpreter operation, `InterpretPodSelector`, returns the label selector for the Pods derived from a workload with a single pod template. The ResourceDetector calls it for workloads interpreted by `InterpretReplica` when it creates or updates the binding, and records the result in `ResourceBindingSpec.PodSelector`. The built-in interpreter returns `spec.selector` for Deployment; other native workloads are added incrementally.

The scheduler includes the selector, in addition to the binding namespace, in each `VictimCandidate`. The estimator evaluates it against its Pod informer cache in that namespace.

An unavailable operation, an interpreter error, or an empty selector leaves the field unset and the binding ineligible as a victim. An empty selector (`{}`) is not stored because, by Kubernetes convention, it matches every Pod in the namespace. A selector lookup error will result in the estimator request to return no victims. This avoids changing the workload or its Pod templates and keeps selector failures from causing speculative eviction.

### Component Scheduling Path

When `MultiplePodTemplatesScheduling` is enabled, multi-component workloads are described by `spec.components`. This feature gate is alpha and disabled by default. Phase 1 does not depend on it; phase 2 lets multi-component workloads take both roles.

**As victims.** Each component declares its own selector, returned by `InterpretComponent` together with the rest of the component, so no extra interpreter operation is needed:

```go
type Component struct {
    // PodSelector is the label selector that identifies the Pods derived from
    // the pod template of this component in member clusters.
    //
    // It is used to locate the Pods of the component, for example, when the
    // scheduler evaluates the binding as a preemption victim. The Pods are
    // looked up in the namespace of the binding.
    //
    // If not set, the Pods of the component can not be located, and the whole
    // binding is never selected as a preemption victim.
    // +optional
    PodSelector *metav1.LabelSelector `json:"podSelector,omitempty"`
}
```

A multi-component binding is eligible as a victim only if every component has a selector; otherwise the estimator would under-count what an eviction frees. The scheduler passes the selectors of all components in `VictimCandidate.podSelectors`. The estimator selects victims from their Pods instead of relying on `spec.clusters[*].replicas`, so it needs no change.

**As preemptors.** A preemptor needs no Pod selector, and most of the machinery already fits: multi-component scheduling goes through the same cluster selection and gets the same `InsufficientCapacityError`, `SelectVictimsRequest` already carries components, and a claim records the summed resources of the components. What remains is dropping the `len(Components) > 1` check in `isPreemptionApplicable`.

## Why ClusterAffinities Is Excluded

`ClusterAffinities` allows multiple affinity terms in preference order. Preemption interacts poorly with this loop:

1. **Semantic ambiguity**: If term 1 (preferred) needs preemption but term 2 (less preferred) has resources, should the scheduler preempt on term 1 or schedule on term 2? Neither is obviously correct.
2. **Claim consistency**: Each term calls `Schedule()`, which overwrites the previous claim. The claim state may point to the wrong cluster.
3. **Nil-clusters bug**: `Schedule()` returns `(result, nil)` on preemption with `SuggestedClusters == nil`. Without a `PreemptionResult` check, the ClusterAffinities success path would patch the binding with nil clusters.

These issues require deliberate design (e.g., two-phase preemption, multi-claim support, or "try all terms before preempting"). The `isPreemptionApplicable` check returns `false` when `ClusterAffinities != nil`, cleanly excluding this case. This limitation is deferred to a future proposal.

## Alternative Designs Considered

| Alternative | Verdict |
|---|---|
| Multi-cluster preemption from start | Deferred. Cross-cluster coordination requires iterative recalculation. |
| Fall back to `ResourceSummary` when the estimator is unavailable | Rejected. Aggregate data cannot prove node-level feasibility, so using it for a disruptive decision could evict workloads without making the preemptor schedulable. |
| Preempt entire bindings across all clusters | Rejected. Massive blast radius. Per-cluster preemption minimizes disruption. |
| NominatedCluster (persistent on binding) | Rejected. Informer cache lag creates race conditions. In-memory claims provide equivalent functionality without API changes. |
| Cooldown-only (no resource accounting) | Rejected. Does not prevent victims from consuming resources reserved for the preemptor. |
| `PodSelectors` list on `ResourceBindingSpec`, filled by one operation for all workloads | Rejected. Once single- and multi-template workloads converge on `Components`, the natural home of a selector is the component. A flat list would sit beside it, lose the component mapping, and need a second interpreter call for workloads that already describe their components. |
| Mirror single-template workloads into one component now and store the selector there | Rejected for now. It ties preemption to `MultiplePodTemplatesScheduling` and changes how the scheduler tells the two kinds of workload apart. |

## Risks and Limitations

### Preemption delay

After preemption, the preemptor enters `unschedulableBindings` and waits for the 5-minute flush interval. Worst-case delay: **~5 minutes**. The claim (TTL 10 min) protects freed resources during this window. A companion PR ([#7369](https://github.com/karmada-io/karmada/pull/7369)) adds `ResourceSummary` change detection to move the preemptor to `activeQ` immediately when victim resources are freed, reducing delay to near-real-time.

### Cascading preemption

Preemption chains (P1→V1→V2→V3) are possible, bounded by the number of distinct priority levels. Each step is a locally correct single-cluster preemption. This is inherent to priority-based preemption and consistent with Kubernetes.

### Optimistic locking

Preemption uses `GenMergePatch` for victim patches without conflict retry. Concurrent modifications by other controllers could be overwritten. A retry loop on `409 Conflict` is tracked as a follow-up improvement before beta promotion.

### Cross-namespace preemption

Victim selection is limited to the preemptor's namespace by default. Operators may explicitly enable cross-namespace preemption with `--enable-cross-namespace-preemption=true`; doing so requires identity-aware admission that restricts who may use preempting PriorityClasses.

### Informer cache lag

Between the time the scheduler patches a victim with `GracefulEvictCluster` and the time the informer cache reflects the change, `filterPreemptionCandidates` may still see the victim as assigned to the target cluster. The `ClusterInGracefulEvictionTasks` check mitigates this once the patch lands in the cache. In the worst case, the victim appears as a candidate for another preemption attempt, but the redundant eviction patch is harmless (idempotent). The system is self-correcting.

### Preemptor deleted mid-preemption

If the preemptor is deleted after victims are evicted but before it schedules, the claim is cleared (via the delete event handler), and freed resources become available to other bindings. The evicted victims were already re-queued and will reschedule normally. This is a transient resource waste bounded by the eviction grace period, and is inherent to any preemption system.

### Namespace quota interaction

Preemption is triggered by cluster-level resource exhaustion, not namespace quota. If preemption frees cluster resources but the preemptor's binding patch is rejected by the quota webhook, evicted victims are rescheduled and the claim expires. The system is self-healing.

### Scheduler high availability

The preemption claim store is in-memory and not replicated. This is safe because the Karmada scheduler uses leader election (`--leader-elect=true` by default) and runs single-active, consistent with the Kubernetes scheduler. Only the leader performs scheduling and holds claims. On leader failover, in-memory claims are lost; the new leader may re-preempt once for any in-flight preemptors, which is self-healing — identical to how Kubernetes handles its in-memory pod nominator across kube-scheduler restarts.

### Performance impact

When the feature gate is enabled but no preemption is occurring (common case), the overhead is minimal. `withClaimDeductions` wraps `calAvailableReplicas` and iterates over claims on each cluster; when the claim store is empty, this loop executes zero iterations per cluster. The cluster-to-bindings index is populated by the existing informer and adds no extra API calls. During preemption, `filterPreemptionCandidates` performs one index lookup (O(bindings on cluster)) plus a sort (O(n log n)), and victim selection adds one gRPC round-trip to the estimator (10-second timeout). These costs are incurred only after cluster selection returns a typed insufficient-capacity result.

## Backward Compatibility

1. **Feature-gated**: `PriorityBasedPreemptiveScheduling` defaults to `false`. No behavior change when disabled.
2. **API additive**: `PreemptionPolicy` and `PodSelector` are new optional fields. They default to unset.
3. **Hard dependency**: Requires `PriorityBasedScheduling`. Preemption is a no-op if that gate is disabled.
4. **Cluster-to-bindings index**: Only initialized when feature gate is enabled.
5. **Composable**: Works alongside PolicyPreemption, GracefulEviction, Failover, SpreadConstraints.

## Rollout Plan

| Phase | Release | Scope | Feature Gate |
|---|---|---|---|
| 0 | v1.13 (done) | Priority-based scheduling (queue ordering) | `PriorityBasedScheduling` (beta, default on since v1.19) |
| 1 | v1.20 | Estimator-based single-cluster preemption for single-template workloads, as preemptor and as victim | `PriorityBasedPreemptiveScheduling` (alpha, default off) |
| 2 | TBD | Multi-component workloads, as preemptor and as victim | Also requires `MultiplePodTemplatesScheduling` |

## Test Plan

### Unit Tests
- Victim selection: minimum victims, priority ordering, reprieve correctness.
- Priority handling: nil victim priority is treated as `0`; a binding without `PreemptLowerPriority` cannot initiate preemption.
- `PreemptionPolicy` resolution: feature gate disabled → `nil`; PriorityClass `PreemptLowerPriority` → set; PriorityClass `Never` or `nil` → `nil`.
- Trigger handling: typed insufficient-capacity results trigger preemption; affinity, taint, spread, and other failures do not.
- Applicability checks: `MaxGroups == 1`, non-workload, multi-component preemptor (phase 1), ClusterAffinities exclusions.
- Victim scope: same namespace by default; cross-namespace victims require `--enable-cross-namespace-preemption=true`.
- Estimator failure: absence, timeout, error, infeasibility, or a selector lookup error produces no victims.
- Pod selectors: unavailable operation, interpreter error, or empty selector makes a binding ineligible as a victim; Pods matched by multiple selectors are counted once.
- Claim store: set, hasClaimOnCluster, ClearBinding, TTL expiry, claim replacement.
- `withClaimDeductions`: claim-adjusted AllocatableReplicas, self-exception, priority filtering.

### Integration Tests
- End-to-end: high-priority binding preempts low-priority binding on single cluster.
- No preemption when PreemptionPolicy is `nil` or when the feature gate is disabled.
- A binding without a Pod selector is never selected as a victim.
- Phase 2: with `MultiplePodTemplatesScheduling` enabled, multi-component bindings can preempt and can be selected as victims.
- Cross-namespace victims require `--enable-cross-namespace-preemption=true`; same-namespace behavior remains the default.
- Preempted binding reschedules to another cluster.
- Claim prevents victim from returning to claimed cluster.

### E2E Tests
- Fill a cluster with low-priority bindings, submit high-priority binding, verify preemption.
- Verify events on both preemptor and victim.
- Verify estimator failure causes no eviction.
- Verify no preemption for Duplicated, StaticWeight, multi-component preemptors (phase 1), ClusterAffinities, multi-cluster.

## Observability

### Events

| Target | Type | Reason | Message |
|---|---|---|---|
| Preemptor | Normal | `PreemptionInitiated` | "Initiated preemption of N binding(s) on cluster C" |
| Victim | Warning | `Preempted` | "Preempted by {kind} {namespace}/{name} (priority=N) from cluster C" |
| Preemptor | Normal | `ScheduleBindingSucceed` | Standard scheduling success |

### Metrics

| Metric | Type | Labels |
|---|---|---|
| `karmada_scheduler_preemption_attempts_total` | Counter | `result={success,failure}` |
| `karmada_scheduler_preemption_victims_total` | Counter | (none) |

### Status Conditions

1. **Preemption initiated**: `Scheduled=False, Reason=Preempting`.
2. **Scheduled after preemption**: `Scheduled=True, Reason=Success`.
3. **Failed**: `Scheduled=False, Reason=Unschedulable`.
