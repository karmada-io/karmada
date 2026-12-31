<!-- START doctoc generated TOC please keep comment here to allow auto update -->
<!-- DON'T EDIT THIS SECTION, INSTEAD RE-RUN doctoc TO UPDATE -->
**Table of Contents**  *generated with [DocToc](https://github.com/thlorenz/doctoc)*

- [v1.20.0](#v1200)
  - [Downloads for v1.20.0](#downloads-for-v1200)
  - [Urgent Update Notes](#urgent-update-notes)
  - [What's New](#whats-new)
    - [Priority-Based Preemptive Scheduling (Alpha)](#priority-based-preemptive-scheduling-alpha)
    - [Multi-Component Workload Scheduling Enhancements](#multi-component-workload-scheduling-enhancements)
    - [Performance Improvements](#performance-improvements)
  - [Other Notable Changes](#other-notable-changes)
    - [API Changes](#api-changes)
    - [Features & Enhancements](#features--enhancements)
    - [Deprecation](#deprecation)
    - [Bug Fixes](#bug-fixes)
    - [Security](#security)
  - [Other](#other)
    - [Dependencies](#dependencies)
    - [Helm Charts](#helm-charts)
    - [Instrumentation](#instrumentation)
    - [Performance](#performance)
  - [Contributors](#contributors)
- [v1.20.0-rc.0](#v1200-rc0)
  - [Downloads for v1.20.0-rc.0](#downloads-for-v1200-rc0)
  - [Changelog since v1.20.0-beta.0](#changelog-since-v1200-beta0)
  - [Urgent Update Notes](#urgent-update-notes-1)
  - [Changes by Kind](#changes-by-kind)
    - [API Changes](#api-changes-1)
    - [Features & Enhancements](#features--enhancements-1)
    - [Deprecation](#deprecation-1)
    - [Bug Fixes](#bug-fixes-1)
    - [Security](#security-1)
  - [Other](#other-1)
    - [Dependencies](#dependencies-1)
    - [Helm Charts](#helm-charts-1)
    - [Instrumentation](#instrumentation-1)
    - [Performance](#performance-1)
- [v1.20.0-beta.0](#v1200-beta0)
  - [Downloads for v1.20.0-beta.0](#downloads-for-v1200-beta0)
  - [Changelog since v1.20.0-alpha.1](#changelog-since-v1200-alpha1)
  - [Urgent Update Notes](#urgent-update-notes-2)
  - [Changes by Kind](#changes-by-kind-1)
    - [API Changes](#api-changes-2)
    - [Features & Enhancements](#features--enhancements-2)
    - [Deprecation](#deprecation-2)
    - [Bug Fixes](#bug-fixes-2)
    - [Security](#security-2)
  - [Other](#other-2)
    - [Dependencies](#dependencies-2)
    - [Helm Charts](#helm-charts-2)
    - [Instrumentation](#instrumentation-2)
    - [Performance](#performance-2)
- [v1.20.0-alpha.1](#v1200-alpha1)
  - [Downloads for v1.20.0-alpha.1](#downloads-for-v1200-alpha1)
  - [Changelog since v1.20.0-alpha.0](#changelog-since-v1200-alpha0)
  - [Urgent Update Notes](#urgent-update-notes-3)
  - [Changes by Kind](#changes-by-kind-2)
    - [API Changes](#api-changes-3)
    - [Features & Enhancements](#features--enhancements-3)
    - [Deprecation](#deprecation-3)
    - [Bug Fixes](#bug-fixes-3)
    - [Security](#security-3)
  - [Other](#other-3)
    - [Dependencies](#dependencies-3)
    - [Helm Charts](#helm-charts-3)
    - [Instrumentation](#instrumentation-3)
    - [Performance](#performance-3)

<!-- END doctoc generated TOC please keep comment here to allow auto update -->

# v1.20.0
## Downloads for v1.20.0

Download v1.20.0 from the [v1.20.0 release page](https://github.com/karmada-io/karmada/releases/tag/v1.20.0).

## Urgent Update Notes
None.

## What's New

### Priority-Based Preemptive Scheduling (Alpha)

While `PriorityBasedScheduling` (promoted to Beta in v1.19) orders the scheduling queue by workload priority, a high-priority workload arriving after cluster capacity has already been consumed by lower-priority workloads would still remain pending indefinitely—a common pain point for batch and AI workloads competing for scarce resources such as GPUs.

This release introduces **binding-level preemptive scheduling** (gated behind the Alpha `PriorityBasedPreemptiveScheduling` feature gate, disabled by default) for single-cluster scheduling scenarios. By referencing a Kubernetes `PriorityClass` with `preemptionPolicy: PreemptLowerPriority` in a `PropagationPolicy`, critical workloads can automatically evict lower-priority workloads to reclaim cluster capacity when resources are exhausted.

This feature is particularly useful when:
- **AI workloads**: Ensuring urgent training jobs can preempt lower-priority batch jobs on scarce GPU clusters.
- **SLA-critical services**: Guaranteeing mission-critical workloads acquire capacity during resource contention without manual intervention.

For a detailed description of this feature, see the [official documentation](https://karmada.io/docs/next/userguide/scheduling/preemptive-scheduling) and the original [proposal](https://github.com/karmada-io/karmada/blob/master/docs/proposals/scheduling/binding-preemption/binding-preemption.md).

(Feature contributors: @asarj, @seanlaii, @whitewindmills, @RainbowMango, @zhzhuang-zju, @AarohiSharma5, @Tej-Katika)

### Multi-Component Workload Scheduling Enhancements

Karmada has supported scheduling multi-component workloads, such as `FlinkDeployment` and distributed AI training jobs. This release enhances the feature: the scheduler now reacts when the components of such a workload are scaled.

- **Automatic rescheduling on scale changes**: When component replicas of a multi-template workload change, `karmada-scheduler` automatically re-evaluates placement so the workload can adapt to updated resource demands.
- **Accurate in-place scaling**: When scaling up, the scheduler accounts for replicas already running on the assigned cluster and only checks capacity for the additional replicas; when scaling down, it skips unnecessary capacity re-estimation, avoiding spurious rescheduling or placement disruption.

For more details, see the tracking issue [#7895](https://github.com/karmada-io/karmada/issues/7895).

(Feature contributors: @zhzhuang-zju, @ranxi2001)

### Performance Improvements

In `karmada-search`, the cache proxy previously buffered the entire JSON-encoded `LIST` response in memory before writing it to the client, leading to high memory spikes when serving large or concurrent list requests.

This release enables incremental JSON encoding for `LIST` responses served by the `karmada-search` cache proxy, streaming list items instead of buffering the full encoded payload. In a benchmark issuing 5 concurrent `LIST` requests across 400,000 Pods, peak memory usage of `karmada-search` dropped from **107 GiB** to **82.6 GiB**.

For more details, see [#8021](https://github.com/karmada-io/karmada/pull/8021).

(Feature contributor: @xiangji2333)

## Other Notable Changes

### API Changes
- `Karmada API`: Introduced `spec.schedulePriority.preemptionPolicy` to the `ResourceBinding` and `ClusterResourceBinding` APIs to specify whether a binding may preempt lower-priority bindings. ([#7954](https://github.com/karmada-io/karmada/pull/7954), @RainbowMango)
- `Karmada API`: Introduced `spec.podSelector` to the `ResourceBinding` and `ClusterResourceBinding` APIs for identifying Pods represented by a binding during preemption victim evaluation. ([#8003](https://github.com/karmada-io/karmada/pull/8003), @asarj)
- `Karmada API`: Introduced a new resource interpreter operation `InterpretPodSelector` for discovering the label selector that identifies the Pods derived from a workload with a single pod template. It can be customized via the `podSelector` field of the webhook response or `spec.customizations.podSelector` of `ResourceInterpreterCustomization`. ([#8084](https://github.com/karmada-io/karmada/pull/8084), @RainbowMango)
- `karmada-scheduler-estimator`: Added `SelectVictims` RPC definitions to the scheduler estimator API in preparation for binding preemption. ([#8139](https://github.com/karmada-io/karmada/pull/8139), @asarj)

### Features & Enhancements
- `karmada-agent`: Introduced the `--enable-cluster-registration` flag (default `true`). When set to `false`, the agent skips self-registration and only validates that the member cluster is already registered in Pull mode before running its controllers; registration-only flags are rejected in this mode. ([#7821](https://github.com/karmada-io/karmada/pull/7821), @driegel1)
- `karmada-controller-manager`: Added propagation of the preemption policy from Kubernetes `PriorityClass` to `ResourceBinding` when priority-based preemptive scheduling is enabled. ([#7978](https://github.com/karmada-io/karmada/pull/7978), @asarj)
- `karmada-controller-manager`/`karmada-agent`: Updated `PodDisruptionBudget` status aggregation so it now exposes at most one `DisruptionAllowed` condition derived from member reports, for tools such as Argo CD. ([#8161](https://github.com/karmada-io/karmada/pull/8161), @cmontemuino)
- `karmada-scheduler`: Added support for rescheduling multi-template workloads when component replicas change. ([#7830](https://github.com/karmada-io/karmada/pull/7830), @ranxi2001)
- `karmada-scheduler`: Enhanced rescheduling of multi-template workloads to estimate only the additional replicas on the currently assigned cluster when scaling up, and to skip capacity estimation on that cluster when scaling down. ([#8140](https://github.com/karmada-io/karmada/pull/8140), @zhzhuang-zju)
- `karmada-scheduler`: Added estimator-based victim selection and graceful eviction for eligible bindings when `PriorityBasedPreemptiveScheduling` is enabled. ([#8215](https://github.com/karmada-io/karmada/pull/8215), @asarj)
- `karmada-scheduler-estimator`: Implemented the `SelectVictims` RPC for binding preemption. ([#8173](https://github.com/karmada-io/karmada/pull/8173), @asarj)
- `karmadactl`: Introduced the `--report-secrets` flag to the `register` command to control which secrets `karmada-agent` reports to the Karmada control plane. ([#8085](https://github.com/karmada-io/karmada/pull/8085), @brenth-monad)

### Deprecation
- `Karmada`: Image publication to the Huawei Cloud SWR registry (`swr.ap-southeast-1.myhuaweicloud.com/karmada`) has been discontinued starting with release 1.20. Users should pull images from DockerHub (`docker.io/karmada`) instead. ([#7950](https://github.com/karmada-io/karmada/pull/7950), @RainbowMango)
- `karmada-controller-manager`: The `recreate` label of the `create_resource_to_cluster` metric, which was deprecated in v1.19 and always reported `false`, has been removed. Users should update any PromQL queries, alerts, and dashboards that filter on or group by this label. ([#7855](https://github.com/karmada-io/karmada/pull/7855), @zach593)

### Bug Fixes
- `Helm chart`/`karmadactl`/`karmada-operator`: Fixed the missing `ClusterTaintPolicy` validating webhook registration. `karmada-webhook` now denies create and update requests for a `ClusterTaintPolicy` with a `NoExecute` taint unless it runs with `--allow-no-execute-taint-policy=true`. Users managing such policies must set the flag before upgrading (`webhook.extraCommandArgs` for the Helm chart, `--karmada-webhook-extra-args` for `karmadactl init`, or `spec.components.karmadaWebhook.extraArgs` for `karmada-operator`). ([#7963](https://github.com/karmada-io/karmada/pull/7963), @cmontemuino)
- `karmada-controller-manager`: Fixed an issue where the built-in `MPIJob` interpreter could return components in a different order for the same object. ([#7970](https://github.com/karmada-io/karmada/pull/7970), @Sarthak-Shreshtha01)
- `karmada-controller-manager`: Fixed a panic in `CronFederatedHPA` when `failedHistoryLimit` is 0 and a rule fails. ([#7971](https://github.com/karmada-io/karmada/pull/7971), @Sarthak-Shreshtha01)
- `karmada-controller-manager`: Fixed an issue where Ingress dependencies could not be propagated when a `spec.tls` entry omitted `secretName`. ([#8029](https://github.com/karmada-io/karmada/pull/8029), @lbarrosby)
- `karmada-scheduler`: Fixed the handling of insufficient cluster capacity so that bindings are reported as unschedulable and enter the unschedulable queue when priority-based scheduling is enabled. ([#8024](https://github.com/karmada-io/karmada/pull/8024), @asarj)
- `karmada-search`: Fixed request count and latency metrics that reported proxied `LIST` requests as `GET`, and corrected the scope labels for proxied requests. ([#7985](https://github.com/karmada-io/karmada/pull/7985), @xiangji2333)

### Security
- `Karmada`: Upgraded the Alpine base image from `alpine:3.24.1` to `alpine:3.25.1` to address security concerns. ([#7912](https://github.com/karmada-io/karmada/pull/7912), [#8016](https://github.com/karmada-io/karmada/pull/8016), [#8068](https://github.com/karmada-io/karmada/pull/8068), [#8178](https://github.com/karmada-io/karmada/pull/8178), [#8204](https://github.com/karmada-io/karmada/pull/8204), @dependabot)

## Other

### Dependencies
- `Karmada`: Upgraded the Go build toolchain to v1.26.12. ([#7893](https://github.com/karmada-io/karmada/pull/7893), [#7932](https://github.com/karmada-io/karmada/pull/7932), [#7959](https://github.com/karmada-io/karmada/pull/7959), @FengyuanYin; [#8196](https://github.com/karmada-io/karmada/pull/8196), @RainbowMango)
- `Karmada`: Updated Kubernetes dependencies to v1.37.4 and `golang.org/x/net` to v0.65.0 to resolve potential CVEs. ([#7974](https://github.com/karmada-io/karmada/pull/7974), [#8251](https://github.com/karmada-io/karmada/pull/8251), @RainbowMango)

### Helm Charts
- `Helm chart`: Introduced `extraCommandArgs` for the `scheduler`, `descheduler`, `schedulerEstimator`, `agent`, `aggregatedApiServer`, `apiServer`, `metricsAdapter`, and `search` components, allowing users to pass extra command-line arguments. ([#7639](https://github.com/karmada-io/karmada/pull/7639), @rakshityadav1868)
- `Helm chart`: Added helm index for `v1.19.0`. ([#7871](https://github.com/karmada-io/karmada/pull/7871), @github-actions)
- `Helm chart`: Added the opt-in `certs.auto.provisionOnUpgrade` option to support initial certificate provisioning when enabling Karmada as a subchart during an upgrade. ([#7930](https://github.com/karmada-io/karmada/pull/7930), @brenth-monad)
- `Helm chart`: Added `webhook.extraCommandArgs` to pass extra command-line flags to `karmada-webhook`. ([#7953](https://github.com/karmada-io/karmada/pull/7953), @cmontemuino)
- `Helm chart`: Fixed an issue where the `FederatedHPA` and `CronFederatedHPA` validating webhooks were not registered, allowing invalid objects to be created. ([#8014](https://github.com/karmada-io/karmada/pull/8014), @AarohiSharma5)
- `Helm chart`: Updated the default `kube-apiserver` and `kube-controller-manager` images from v1.36.2 to v1.37.1, and the default etcd image from `3.6.8-0` to `3.7.0-0`. ([#8025](https://github.com/karmada-io/karmada/pull/8025), @AarohiSharma5)
- `Helm chart`: Fixed bootstrapping of new internal etcd installations when `etcd.internal.replicaCount` is greater than 1. Existing StatefulSets using `OrderedReady` cannot switch to `Parallel` in place because `podManagementPolicy` is immutable; growing a running single-member cluster remains unsupported. ([#8086](https://github.com/karmada-io/karmada/pull/8086), @brenth-monad)

### Instrumentation
None.

### Performance
- `karmada-search`: Enabled incremental JSON encoding for `LIST` responses served by the cache proxy to avoid buffering the entire encoded list. ([#8021](https://github.com/karmada-io/karmada/pull/8021), @xiangji2333)

## Contributors

Thank you to everyone who contributed to this release!

Users whose commits are in this release (alphabetically by username)

- @AarohiSharma5
- @Arbaaz123676
- @asarj
- @brenth-monad
- @cmontemuino
- @driegel1
- @FAUST-BENCHOU
- @FengyuanYin
- @Himanshu-singh04
- @hnrydvd
- @lbarrosby
- @luynbv
- @MannXo
- @RainbowMango
- @rakshityadav1868
- @ranxi2001
- @Sarthak-Shreshtha01
- @seanlaii
- @Swaim-Sahay
- @Tej-Katika
- @vshalpnjabi
- @xiangji2333
- @zach593
- @zhzhuang-zju

# v1.20.0-rc.0
## Downloads for v1.20.0-rc.0

Download v1.20.0-rc.0 from the [v1.20.0-rc.0 release page](https://github.com/karmada-io/karmada/releases/tag/v1.20.0-rc.0).

## Changelog since v1.20.0-beta.0

## Urgent Update Notes
None.

## Changes by Kind

### API Changes
None.

### Features & Enhancements
None.

### Deprecation
None.

### Bug Fixes
- `karmada-scheduler`: Fixed the handling of insufficient cluster capacity so that bindings are marked as unschedulable and enter the unschedulable queue when priority-based scheduling is enabled. ([#8024](https://github.com/karmada-io/karmada/pull/8024), @asarj)
- `karmada-search`: Fixed request count and latency metrics that reported proxied `LIST` requests as `GET`, and corrected the scope labels for proxied requests. ([#7985](https://github.com/karmada-io/karmada/pull/7985), @xiangji2333)
- `karmada-controller-manager`: Fixed Ingress dependency propagation when a `spec.tls` entry omits `secretName`. ([#8029](https://github.com/karmada-io/karmada/pull/8029), @lbarrosby)

### Security
None.

## Other

### Dependencies
- `Karmada`: Upgraded the Alpine base image from `alpine:3.24.2` to `alpine:3.24.4` to address security concerns. ([#8016](https://github.com/karmada-io/karmada/pull/8016), [#8068](https://github.com/karmada-io/karmada/pull/8068), @dependabot)

### Helm Charts
- `Helm chart`: Added the opt-in `certs.auto.provisionOnUpgrade` option to provision certificates when enabling Karmada as a subchart during an upgrade. ([#7930](https://github.com/karmada-io/karmada/pull/7930), @brenth-monad)
- `Helm chart`: Registered the `FederatedHPA` and `CronFederatedHPA` validating webhooks so that invalid objects are rejected. ([#8014](https://github.com/karmada-io/karmada/pull/8014), @AarohiSharma5)
- `Helm chart`: Updated the default `kube-apiserver` and `kube-controller-manager` images from v1.36.2 to v1.37.1 and the default etcd image from `3.6.8-0` to `3.7.0-0`. ([#8025](https://github.com/karmada-io/karmada/pull/8025), @AarohiSharma5)
- `Helm chart`: Fixed bootstrapping of new internal etcd installations when `etcd.internal.replicaCount` is greater than 1. Existing StatefulSets using `OrderedReady` cannot switch to `Parallel` in place because `podManagementPolicy` is immutable; growing a running single-member cluster remains unsupported. ([#8086](https://github.com/karmada-io/karmada/pull/8086), @brenth-monad)

### Instrumentation
None.

### Performance
- `karmada-search`: Streamed JSON encoding for LIST responses served by the cache proxy instead of buffering the entire encoded list. ([#8021](https://github.com/karmada-io/karmada/pull/8021), @xiangji2333)

# v1.20.0-beta.0
## Downloads for v1.20.0-beta.0

Download v1.20.0-beta.0 in the [v1.20.0-beta.0 release page](https://github.com/karmada-io/karmada/releases/tag/v1.20.0-beta.0).

## Changelog since v1.20.0-alpha.1

## Urgent Update Notes
None.

## Changes by Kind

### API Changes
- `ResourceBinding`: Introduced `spec.schedulePriority.preemptionPolicy` to both the `ResourceBinding` and `ClusterResourceBinding` APIs to specify whether a binding may preempt lower-priority bindings. ([#7954](https://github.com/karmada-io/karmada/pull/7954), @RainbowMango)

### Features & Enhancements
- `karmada-agent`: Introduced the `--enable-cluster-registration` flag (default `true`). When set to `false`, the agent skips self-registration and validates that the member cluster is already registered in Pull mode before running its controllers. Registration-only flags are rejected in this mode. ([#7821](https://github.com/karmada-io/karmada/pull/7821), @driegel1)
- `karmada-scheduler`: Added support for rescheduling multi-template workloads when component replicas change. ([#7830](https://github.com/karmada-io/karmada/pull/7830), @ranxi2001)
- `karmada-controller-manager`: Added propagation of the preemption policy from Kubernetes `PriorityClass` to `ResourceBinding` when priority-based preemptive scheduling is enabled. ([#7978](https://github.com/karmada-io/karmada/pull/7978), @asarj)

### Deprecation
- `Karmada`: Image publication to the Huawei Cloud SWR registry (`swr.ap-southeast-1.myhuaweicloud.com/karmada`) has been discontinued starting with release 1.20. Users should pull images from DockerHub (`docker.io/karmada`) instead. ([#7950](https://github.com/karmada-io/karmada/pull/7950), @RainbowMango)

### Bug Fixes
- `karmadactl`: Fixed the missing `ClusterTaintPolicy` validating webhook registration in installations created by `karmadactl init`. The webhook denies create and update requests for policies with a `NoExecute` taint unless `karmada-webhook` runs with `--allow-no-execute-taint-policy=true`; users managing these policies must set the flag before upgrading. ([#7963](https://github.com/karmada-io/karmada/pull/7963), @cmontemuino)
- `karmada-operator`: Fixed the missing `ClusterTaintPolicy` validating webhook registration in operator-managed installations. The webhook denies create and update requests for policies with a `NoExecute` taint unless `karmada-webhook` runs with `--allow-no-execute-taint-policy=true`; users managing these policies must set the flag before upgrading. ([#7963](https://github.com/karmada-io/karmada/pull/7963), @cmontemuino)
- `karmada-controller-manager`: Fixed an issue where the built-in `MPIJob` interpreter could return components in a different order for the same object. ([#7970](https://github.com/karmada-io/karmada/pull/7970), @Sarthak-Shreshtha01)
- `karmada-controller-manager`: Fixed a panic in `CronFederatedHPA` when `failedHistoryLimit` is 0 and a rule fails. ([#7971](https://github.com/karmada-io/karmada/pull/7971), @Sarthak-Shreshtha01)

### Security
None.

## Other

### Dependencies
- `Karmada`: Upgraded the Go build toolchain to v1.26.9. ([#7932](https://github.com/karmada-io/karmada/pull/7932), @FengyuanYin)
- `Karmada`: Upgraded the Go build toolchain to v1.26.10. ([#7959](https://github.com/karmada-io/karmada/pull/7959), @FengyuanYin)
- `Karmada`: Upgraded the Alpine base image from `alpine:3.24.1` to `alpine:3.24.2` to address security concerns. ([#7912](https://github.com/karmada-io/karmada/pull/7912), @dependabot)
- `Karmada`: Updated Kubernetes dependencies to v1.37.1. ([#7974](https://github.com/karmada-io/karmada/pull/7974), @RainbowMango)

### Helm Charts
- `Helm chart`: Introduced `extraCommandArgs` for the `scheduler`, `descheduler`, `schedulerEstimator`, `agent`, `aggregatedApiServer`, `apiServer`, `metricsAdapter`, and `search` components, allowing users to pass extra command-line arguments. ([#7639](https://github.com/karmada-io/karmada/pull/7639), @rakshityadav1868)
- `Helm chart`: Added `webhook.extraCommandArgs` to pass extra command-line flags to `karmada-webhook`. ([#7953](https://github.com/karmada-io/karmada/pull/7953), @cmontemuino)
- `Helm chart`: Fixed the missing `ClusterTaintPolicy` validating webhook registration in Helm installations. The webhook denies create and update requests for policies with a `NoExecute` taint unless `karmada-webhook` runs with `--allow-no-execute-taint-policy=true`; users managing these policies must set the flag before upgrading. ([#7963](https://github.com/karmada-io/karmada/pull/7963), @cmontemuino)

### Instrumentation
None.

### Performance
None.

# v1.20.0-alpha.1
## Downloads for v1.20.0-alpha.1

Download v1.20.0-alpha.1 in the [v1.20.0-alpha.1 release page](https://github.com/karmada-io/karmada/releases/tag/v1.20.0-alpha.1).

## Changelog since v1.20.0-alpha.0

## Urgent Update Notes
None.

## Changes by Kind

### API Changes
None.

### Features & Enhancements
None.

### Deprecation
- `karmada-controller-manager`: The `recreate` label of the `create_resource_to_cluster` metric, which was deprecated in v1.19 and always reported `false`, has been removed. Users should update any PromQL queries, alerts, and dashboards that filter on or group by this label. ([#7855](https://github.com/karmada-io/karmada/pull/7855), @zach593)

### Bug Fixes
None.

### Security
None.

## Other

### Dependencies
- Karmada is now built with Golang v1.26.8. ([#7893](https://github.com/karmada-io/karmada/pull/7893), @FengyuanYin)

### Helm Charts
- `Helm chart`: Added helm index for `v1.19.0`. ([#7871](https://github.com/karmada-io/karmada/pull/7871), @github-actions)

### Instrumentation
None.

### Performance
None.
