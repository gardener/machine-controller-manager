---
title: FAQ
description: Commonly asked questions about MCM
weight: 5
persona: Operators
---

# Frequently Asked Questions

The answers in this FAQ apply to the newest (HEAD) version of Machine Controller Manager. If
you're using an older version of MCM please refer to corresponding version of
this document. Few of the answers assume that the MCM being used is in conjunction with [cluster-autoscaler](https://github.com/gardener/autoscaler):

# Table of Contents:
<!--- TOC BEGIN -->
- [Frequently Asked Questions](#frequently-asked-questions)
- [Table of Contents:](#table-of-contents)
- [Basics](#basics)
    - [What is Machine Controller Manager?](#what-is-machine-controller-manager)
    - [Why is my machine deleted?](#why-is-my-machine-deleted)
    - [What are the different sub-controllers in MCM?](#what-are-the-different-sub-controllers-in-mcm)
    - [What is Safety Controller in MCM?](#what-is-safety-controller-in-mcm)
- [How to?](#how-to)
    - [How to install MCM in a Kubernetes cluster?](#how-to-install-mcm-in-a-kubernetes-cluster)
    - [How to run MCM in different cluster setups?](#how-to-run-mcm-in-different-cluster-setups)
    - [How to better control the rollout process of the worker nodes?](#how-to-better-control-the-rollout-process-of-the-worker-nodes)
    - [How to scale down MachineDeployment by selective deletion of machines?](#how-to-scale-down-machinedeployment-by-selective-deletion-of-machines)
    - [How to force delete a machine?](#how-to-force-delete-a-machine)
    - [How to pause the ongoing rolling-update of the machinedeployment?](#how-to-pause-the-ongoing-rolling-update-of-the-machinedeployment)
    - [How to delete machine object immediately if I don't have access to it?](#how-to-delete-machine-object-immediately-if-i-dont-have-access-to-it)
    - [How to avoid garbage collection of your node?](#how-to-avoid-garbage-collection-of-your-node)
    - [How to trigger rolling update of a machinedeployment?](#how-to-trigger-rolling-update-of-a-machinedeployment)
    - [How to override a MachineDeployment's MachineCreationTimeout ?](#how-to-override-a-machinedeployments-machinecreationtimeout)
- [Internals](#internals)
    - [What is the high level design of MCM?](#what-is-the-high-level-design-of-mcm)
    - [What are the different configuration options in MCM?](#what-are-the-different-configuration-options-in-mcm)
    - [What are the different timeouts/configurations in a machine's lifecycle?](#what-are-the-different-timeoutsconfigurations-in-a-machines-lifecycle)
    - [How is the drain of a machine implemented?](#how-is-the-drain-of-a-machine-implemented)
    - [How are the stateful applications drained during machine deletion?](#how-are-the-stateful-applications-drained-during-machine-deletion)
    - [How does `maxEvictRetries` configuration work with `drainTimeout` configuration?](#how-does-maxevictretries-configuration-work-with-draintimeout-configuration)
    - [What are the different phases of a machine?](#what-are-the-different-phases-of-a-machine)
    - [What health checks are performed on a machine?](#what-health-checks-are-performed-on-a-machine)
    - [How does rate limiting replacement of machine work in MCM? How is it related to meltdown protection?](#how-does-rate-limiting-replacement-of-machine-work-in-mcm-how-is-it-related-to-meltdown-protection)
    - [How MCM responds when scale-out/scale-in is done during rolling update of a machinedeployment?](#how-mcm-responds-when-scale-outscale-in-is-done-during-rolling-update-of-a-machinedeployment)
    - [How does MCM prioritize the machines for deletion on scale-down of machinedeployment?](#how-does-mcm-prioritize-the-machines-for-deletion-on-scale-down-of-machinedeployment)
  - [How some unhealthy machines are drained quickly?](#how-some-unhealthy-machines-are-drained-quickly)
    - [How does MCM automatically adjust the effective-creation-timeout when machines repeatedly fail to join?](#how-does-mcm-automatically-adjust-the-effective-creation-timeout-when-machines-repeatedly-fail-to-join)
    - [How can I stress-test the simulated-provider integration tests?](#how-can-i-stress-test-the-simulated-provider-integration-tests)
- [Troubleshooting](#troubleshooting)
    - [My machine is stuck in deletion for 1 hr, why?](#my-machine-is-stuck-in-deletion-for-1-hr-why)
    - [My machine is not joining the cluster, why?](#my-machine-is-not-joining-the-cluster-why)
    - [My machine failed to register within the MachineCreationTimeout, what can I expect?](#my-machine-failed-to-register-within-the-machinecreationtimeout-what-can-i-expect)
    - [My rolling update is stuck, why?](#my-rolling-update-is-stuck-why)
    - [Why are some preserved failed machines deleted even though they haven't passed their preserve expiry time yet?](#why-are-some-preserved-failed-machines-deleted-even-though-they-havent-passed-their-preserve-expiry-time-yet)
- [Developer](#developer)
    - [How should I test my code before submitting a PR?](#how-should-i-test-my-code-before-submitting-a-pr)
    - [I need to change the APIs, what are the recommended steps?](#i-need-to-change-the-apis-what-are-the-recommended-steps)
    - [How can I update the dependencies of MCM?](#how-can-i-update-the-dependencies-of-mcm)
- [In the context of Gardener](#in-the-context-of-gardener)
    - [How can I configure MCM using Shoot resource?](#how-can-i-configure-mcm-using-shoot-resource)
    - [How is my worker-pool spread across zones?](#how-is-my-worker-pool-spread-across-zones)

<!--- TOC END -->

# Basics

### What is Machine Controller Manager?

Machine Controller Manager aka MCM is a bunch of controllers used for the lifecycle management of the worker machines. It reconciles a set of CRDs such as `Machine`, `MachineSet`, `MachineDeployment` which depicts the functionality of `Pod`, `Replicaset`, `Deployment` of the core Kubernetes respectively. Read more about it at [README](https://github.com/gardener/machine-controller-manager/tree/master/docs).

- Gardener uses MCM to manage its Kubernetes nodes of the shoot cluster. However, by design, MCM can be used independent of Gardener.

### Why is my machine deleted?

A machine is deleted by MCM generally for 2 reasons-

- Machine is unhealthy for at least `MachineHealthTimeout` period. The default `MachineHealthTimeout` is 10 minutes.
  - By default, a machine is considered unhealthy if any of the following node conditions - `DiskPressure`, `KernelDeadlock`, `FileSystem`, `Readonly` is set to `true`, or `KubeletReady` is set to `false`. However, this is something that is configurable using the following [flag](../kubernetes/deployment/out-of-tree/deployment.yaml#L30).
- Machine is scaled down by the `MachineDeployment` resource.
  - This is very usual when an external controller cluster-autoscaler (aka CA) is used with MCM. CA deletes the under-utilized machines by scaling down the `MachineDeployment`. Read more about cluster-autoscaler's scale down behavior [here](https://github.com/gardener/autoscaler/blob/machine-controller-manager-provider/cluster-autoscaler/FAQ.md#how-does-scale-down-work).

### What are the different sub-controllers in MCM?

MCM mainly contains the following sub-controllers:

- `MachineDeployment Controller`: Responsible for reconciling the `MachineDeployment` objects. It manages the lifecycle of the `MachineSet` objects.
- `MachineSet Controller`: Responsible for reconciling the `MachineSet` objects. It manages the lifecycle of the `Machine` objects.
- `Machine Controller`: responsible for reconciling the `Machine` objects. It manages the lifecycle of the actual VMs/machines created in cloud/on-prem. This controller has been moved out of tree. Please refer an AWS machine controller for more info - [link](https://github.com/gardener/machine-controller-manager-provider-gcp).
- Safety-controller: Responsible for handling the unidentified/unknown behaviors from the cloud providers. Please read more about its functionality [below](#what-is-safety-controller-in-mcm).

### What is Safety Controller in MCM?

`Safety Controller` contains following functions:

- Orphan VM handler:
  - It lists all the VMs in the cloud matching the `tag` of given cluster name and maps the VMs with the `machine` objects using the `ProviderID` field. VMs without any backing `machine` objects are logged and deleted after confirmation.
  - This handler runs every 30 minutes and is configurable via [machine-safety-orphan-vms-period](https://github.com/gardener/machine-controller-manager/blob/master/cmd/machine-controller-manager/app/options/options.go#L112) flag.
- Freeze mechanism:
  - `Safety Controller` freezes the `MachineDeployment` and `MachineSet` controller if the number of `machine` objects goes beyond a certain threshold on top of `Spec.Replicas`. It can be configured by the flag [--safety-up or --safety-down](https://github.com/gardener/machine-controller-manager/blob/master/cmd/machine-controller-manager/app/options/options.go#L102-L103) and also [machine-safety-overshooting-period](https://github.com/gardener/machine-controller-manager/blob/master/cmd/machine-controller-manager/app/options/options.go#L113).
  - `Safety Controller` freezes the functionality of the MCM if either of the `target-apiserver` or the `control-apiserver` is not reachable.
  - `Safety Controller` unfreezes the MCM automatically once situation is resolved to normal. A `freeze` label is applied on `MachineDeployment`/`MachineSet` to enforce the freeze condition.

# How to?

### How to install MCM in a Kubernetes cluster?

MCM can be installed in a cluster with following steps:

- Apply all the CRDs from [here](https://github.com/gardener/machine-controller-manager/tree/master/kubernetes/crds)
- Apply all the deployment, role-related objects from [here](https://github.com/gardener/machine-controller-manager/tree/master/kubernetes/deployment/out-of-tree).
  - Control cluster is the one where the `machine-*` objects are stored. Target cluster is where all the node objects are registered.

### How to run MCM in different cluster setups?

In the standard setup, MCM connects to the target cluster, i.e., the cluster that the machines should join. This is configured via the `--target-kubeconfig` flag.
If the flag is omitted or empty, it uses the in-cluster credentials (i.e., the pod's `ServiceAccount`).

By default, MCM works with the `Machine*` resources in the target cluster, unless a different "control cluster" is configured via the `--control-kubeconfig` flag.
In standard [Gardener](https://github.com/gardener/gardener) `Shoot` clusters, MCM uses the `Seed` cluster as the control cluster for managing machines of the `Shoot` cluster (target cluster).

MCM can also be configured to run without a target cluster by specifying `--target-kubeconfig=none`.
This requires explicitly configuring a control cluster via `--control-kubeconfig`.
In this mode, MCM only provisions/deletes machines on the configured infrastructure without considering the target cluster's `Node` objects.
As a consequence, MCM doesn't create bootstrap tokens, doesn't wait for `Nodes` to be registered/drained, and does not perform health checks for `Machines`.
Once the machine has been successfully created in the infrastructure, `Machine.status.currentStatus.phase` transitions to `Available` as a target state (see [this section](#what-are-the-different-phases-of-a-machine)) – in contrast to the standard `Pending` and `Running` phases.
Accordingly, the owning `MachineSet` and `MachineDeployment` objects will have "available" replicas but no "ready" replicas as indicated in the corresponding status fields.
This mode is used for provisioning control plane machines of [autonomous shoot clusters](https://github.com/gardener/gardener/blob/master/docs/deployment/getting_started_locally_with_gardenadm.md) (`gardenadm bootstrap` command, medium-touch scenario).

### How to better control the rollout process of the worker nodes?

MCM allows configuring the rollout of the worker machines using `maxSurge` and `maxUnavailable` fields. These fields are applicable only during the rollout process and means nothing in general scale up/down scenarios.
The overall process is very similar to how the `Deployment Controller` manages pods during `RollingUpdate`.

- `maxSurge` refers to the number of additional machines that can be added on top of the `Spec.Replicas` of MachineDeployment _during rollout process_.
- `maxUnavailable` refers to the number of machines that can be deleted from `Spec.Replicas` field of the MachineDeployment _during rollout process_.

### How to scale down MachineDeployment by selective deletion of machines?

During scale down, triggered via `MachineDeployment`/`MachineSet`, MCM prefers to delete the `machine/s` which have the least priority set.
Each `machine` object has an annotation `machinepriority.machine.sapcloud.io` set to `3` by default. Admin can reduce the priority of the given machines by changing the annotation value to `1`. The next scale down by `MachineDeployment` shall delete the machines with the least priority first.

### How to force delete a machine?

A machine can be force deleted by adding the label `force-deletion: "True"` on the `machine` object before executing the actual delete command. During force deletion, MCM skips the drain function and simply triggers the deletion of the machine. This label should be used with caution as it can violate the PDBs for pods running on the machine.

### How to pause the ongoing rolling-update of the machinedeployment?

An ongoing rolling-update of the machine-deployment can be paused by using `spec.paused` field. See the example below:

```yaml
apiVersion: machine.sapcloud.io/v1alpha1
kind: MachineDeployment
metadata:
  name: test-machine-deployment
spec:
  paused: true
```

It can be unpaused again by removing the `Paused` field from the machine-deployment.

### How to delete machine object immediately if I don't have access to it?

If access to the machine object is available, it can be deleted directly. Alternatively, when the machine object is not accessible, the corresponding node object may be deleted directly. This action immediately marks the associated machine object for deletion and triggers the creation of a replacement machine to maintain the desired replica count specified in the machineDeployment or machineSet.
This can also be used if the user wants to expedite the [replacement of unhealthy nodes](#how-does-rate-limiting-replacement-of-machine-work-in-mcm-how-is-it-related-to-meltdown-protection)

`NOTE`:

- The `node.machine.sapcloud.io/trigger-deletion-by-mcm` annotation is no longer supported on node objects. It is however, still used on the machineDeployment objects (used by the CA-MCM cloud provider integration).
- Setting the annotation to `"false"` is NOT acted upon by MCM and does not prevent machine replacement.
- Deleting a node will trigger machine deletion and replacement. A new machine will be created to maintain the `desired replicas` specified for the machineDeployment/machineSet. Currently if the user doesn't have access to machineDeployment/machineSet then they cannot remove a machine without replacement.

### How to avoid garbage collection of your node?

MCM provides an in-built safety mechanism to garbage collect VMs which have no corresponding machine object. This is done to save costs and is one of the key features of MCM.
However, sometimes users might like to add nodes directly to the cluster without the help of MCM and would prefer MCM to not garbage collect such VMs.
To do so they should remove/not-use tags on their VMs containing the following strings:

1) `kubernetes.io/cluster/`
2) `kubernetes.io/role/`
3) `kubernetes-io-cluster-`
4) `kubernetes-io-role-`

### How to trigger rolling update of a machinedeployment?

Rolling update can be triggered for a machineDeployment by updating one of the following:

- `.spec.template.metadata.annotations`
- `.spec.template.spec.class.name`
 
### How to override a MachineDeployment's MachineCreationTimeout?

In production, the MachineDeployment's `.Spec.Template.Spec.MachineCreationTimeout` is generally
set from an orchestrating controller during its reconcile cycle. (Ex: in gardener, this is the shoot controller.)

As an operator, you would like to override the machine creation timeout for Machines of a bunch of MachineDeployment(s)
without touching the orchestrating controller logic or configuration.

This can be done by setting `.Spec.Template.Spec.MachineCreationTimeout` directly on the `MachineDeployment`.

> **Note:** The annotation `node.machine.sapcloud.io/effective-creation-timeout` is now managed automatically by MCM
> (see [How does MCM automatically adjust the effective-creation-timeout](#how-does-mcm-automatically-adjust-the-effective-creation-timeout-when-machines-repeatedly-fail-to-join)).
> It should not be set manually.

# Internals

### What is the high level design of MCM?

Please refer the following [document](../README.md#design-of-machine-controller-manager).

### What are the different configuration options in MCM?

MCM allows configuring many knobs to fine-tune its behavior according to the user's need. 
Please refer to the [link](https://github.com/gardener/machine-controller-manager/blob/master/cmd/machine-controller-manager/app/options/options.go) to check the exact configuration options.

### What are the different timeouts/configurations in a machine's lifecycle?

A machine's lifecycle is governed by mainly following timeouts, which can be configured [here](https://github.com/gardener/machine-controller-manager/blob/master/kubernetes/machine_objects/machine-deployment.yaml#L30-L34).

- `MachineDrainTimeout`: Amount of time after which drain times out and the machine is force deleted. Default ~2 hours.
- `MachineHealthTimeout`: Amount of time after which an unhealthy machine is declared `Failed` and the machine is replaced by `MachineSet` controller.
- `MachineCreationTimeout`: Amount of time after which a machine creation is declared `Failed` and the machine is replaced by the `MachineSet` controller. MCM can automatically grow this timeout when machines repeatedly fail to join — see [How does MCM automatically adjust the effective-creation-timeout](#how-does-mcm-automatically-adjust-the-effective-creation-timeout-when-machines-repeatedly-fail-to-join). The global growth behaviour is tunable via `--machine-replace-cycle-count-threshold` and `--machine-creation-timeout-growth-percent`.
- `NodeConditions`: List of node conditions which if set to true for `MachineHealthTimeout` period, the machine is declared `Failed` and replaced by `MachineSet` controller.
- `MaxEvictRetries`: An integer number depicting the number of times a failed _eviction_ should be retried on a pod during drain process. A pod is _deleted_ after `max-retries`.

### How is the drain of a machine implemented?

MCM imports the functionality from the upstream Kubernetes-drain library. Although, few parts have been modified to make it work best in the context of MCM. Drain is executed before machine deletion for graceful migration of the applications. 
Drain internally uses the `EvictionAPI` to evict the pods and triggers the `Deletion` of pods after `MachineDrainTimeout`. Please note:

- Stateless pods are evicted in parallel.
- Stateful applications (with PVCs) are serially evicted. Please find more info in this [answer below](#how-are-the-stateful-applications-drained-during-machine-deletion).

### How are the stateful applications drained during machine deletion?

Drain function serially evicts the stateful-pods. It is observed that serial eviction of stateful pods yields better overall availability of pods as the underlying cloud in most cases detaches and reattaches disks serially anyways.
It is implemented in the following manner:

- Drain lists all the pods with attached volumes. It evicts very first stateful-pod and waits for its related entry in Node object's `.status.volumesAttached` to be removed by KCM. It does the same for all the stateful-pods.
- It waits for `PvDetachTimeout` (default 2 minutes) for a given pod's PVC to be removed, else moves forward.

### How does `maxEvictRetries` configuration work with `drainTimeout` configuration?

It is recommended to only set `MachineDrainTimeout`. It satisfies the related requirements. `MaxEvictRetries` is auto-calculated based on `MachineDrainTimeout`, if `maxEvictRetries` is not provided. Following will be the overall behavior of both configurations together:

- If `maxEvictRetries` isn't set and only `maxDrainTimeout` is set:
  - MCM auto calculates the `maxEvictRetries` based on the `drainTimeout`.
- If `drainTimeout` isn't set and only `maxEvictRetries` is set:
  - Default `drainTimeout` and user provided `maxEvictRetries` for each pod is considered.
- If both `maxEvictRetries` and `drainTimeout` are set:
  - Then both will be respected.
- If none are set:
  - Defaults are respected.

### What are the different phases of a machine?

A phase of a `machine` can be identified with `Machine.Status.CurrentStatus.Phase`. Following are the possible phases of a `machine` object:

- `Pending`: Machine creation call has succeeded. MCM is waiting for machine to join the cluster.
- `Available`: Machine creation call has succeeded. MCM is running without a target cluster and does not wait for the machine to join the cluster.
- `CrashLoopBackOff`: Machine creation call has failed. MCM will retry the operation after a minor delay.
- `Running`: Machine creation call has succeeded. Machine has joined the cluster successfully and corresponding node doesn't have `node.gardener.cloud/critical-components-not-ready` taint.
- `Unknown`: Machine [health checks](#what-health-checks-are-performed-on-a-machine) are failing, e.g., `kubelet` has stopped posting the status.

- `Failed`: Machine health checks have failed for a prolonged time. Hence it is declared failed by `Machine` controller in a [rate limited fashion](#how-does-rate-limiting-replacement-of-machine-work-in-mcm-how-is-it-related-to-meltdown-protection). `Failed` machines get replaced immediately.  

- `Terminating`: Machine is being terminated. Terminating state is set immediately when the deletion is triggered for the `machine` object. It also includes time when it's being drained.

`NOTE`: No phase means the machine is being created on the cloud-provider.

Below is a simple phase transition diagram:
![image](images/machine_phase_transition.png)

### What health checks are performed on a machine?

Health check performed on a machine are:

- Existence of corresponding node obj
- Status of certain user-configurable node conditions.
  - These conditions can be specified using the flag `--node-conditions` for OOT MCM provider or can be specified per machine object.
  - The default user configurable node conditions can be found [here](https://github.com/gardener/machine-controller-manager/blob/91eec24516b8339767db5a40e82698f9fe0daacd/pkg/util/provider/app/options/options.go#L60)
- `True` status of `NodeReady` condition . This condition shows kubelet's status

If any of the above checks fails , the machine turns to `Unknown` phase.

### How does rate limiting replacement of machine work in MCM? How is it related to meltdown protection?

Currently MCM replaces only `1` `Unknown` machine at a time per machinedeployment. This means until the particular `Unknown` machine get terminated and its replacement joins, no other `Unknown` machine would be removed.

The above is achieved by enabling `Machine` controller to turn machine from `Unknown` -> `Failed` only if the above condition is met. `MachineSet` controller on the other hand marks `Failed` machine as `Terminating` immediately.

One reason for this rate limited replacement was to ensure that in case of network failures , where node's kubelet can't reach out to kube-apiserver , all nodes are not removed together i.e. `meltdown protection`.
In gardener context however, [DWD](https://github.com/gardener/dependency-watchdog/blob/master/docs/concepts/prober.md#origin) is deployed to deal with this scenario, but to stay protected from corner cases, this mechanism has been introduced in MCM.

`NOTE`: Rate limiting replacement is not yet configurable

### How MCM responds when scale-out/scale-in is done during rolling update of a machinedeployment?

`Machinedeployment` controller executes the logic of `scaling` BEFORE logic of `rollout`. It identifies `scaling` by comparing the `deployment.kubernetes.io/desired-replicas` of each machineset under the machinedeployment with machinedeployment's `.spec.replicas`. If the difference is found for any machineSet, a scaling event is detected.

- Case `scale-out` -> ONLY New machineSet is scaled out
- Case `scale-in`  -> ALL machineSets(new or old) are scaled in , in proportion to their replica count , any leftover is adjusted in the largest machineSet.

During update for scaling event, a machineSet is updated if any of the below is true for it:

- `.spec.Replicas` needs update
- `deployment.kubernetes.io/desired-replicas` needs update

Once scaling is achieved, rollout continues.

### How does MCM prioritize the machines for deletion on scale-down of machinedeployment?

There could be many machines under a machinedeployment with different phases, creationTimestamp. When a scale down is triggered, MCM decides to remove the machine using the following logic:

- Machine with least value of `machinepriority.machine.sapcloud.io` annotation is picked up.
- If all machines have equal priorities, then following precedence is followed:
  - Terminating > Failed > CrashloopBackoff > Unknown > Pending > Available > Running
- If still there is no match, the machine with oldest creation time (.i.e. creationTimestamp) is picked up.

## How some unhealthy machines are drained quickly?

If a node is unhealthy for more than the `machine-health-timeout` specified for the `machine-controller`, the controller
health-check moves the machine phase to `Failed`. By default, the `machine-health-timeout` is 10` minutes.

`Failed` machines have their deletion timestamp set and the machine then moves to the `Terminating` phase. The node
drain process is initiated. The drain process is invoked either _gracefully_ or _forcefully_.

The usual drain process is graceful. Pods are evicted from the node and the drain process waits until any existing
attached volumes are mounted on new node. However, if the node `Ready` is `False` or the `ReadonlyFilesystem` is `True`
for greater than `5` minutes (non-configurable), then a forceful drain is initiated. In a forceful drain, pods are deleted
and `VolumeAttachment` objects associated with the old node are also marked for deletion. This is followed by the deletion of the
cloud provider VM associated with the `Machine` and then finally ending with the `Node` object deletion.

During the deletion of the VM we only delete the local data disks and boot disks associated with the VM. The disks associated
with persistent volumes are left un-touched as their attach/de-detach, mount/unmount processes are handled by k8s
attach-detach controller in conjunction with the CSI driver.

### How does MCM automatically adjust the effective-creation-timeout when machines repeatedly fail to join?

MCM tracks _replace cycles_ per `MachineDeployment`, where each cycle is when at least one machine failed to join within the current effective creation timeout. Once the number of such cycles within a window reaches the threshold set by `--machine-replace-cycle-count-threshold` (default: `2`), MCM grows the effective creation timeout by the percentage set by `--machine-creation-timeout-growth-percent` (default: `50`, i.e. a 1.5× factor). The timeout ceiling is at `specTimeout × (1 + growthPercent/100)^4` and the cycle counter resets to 0 upon timeout increase, so breaching the threshold again is required before the next growth step.

The timeout shrinks back towards the spec timeout once at least 2 machines join successfully within the current timeout window, setting the effective timeout to `max(specTimeout, maxJoinDurationInWindow)`. Using the maximum join duration (rather than average) keeps the annotation stable and minimises etcd writes. If no machines join or fail for a full max-timeout window (i.e. the MachineDeployment is idle), all adjustment annotations are cleared and the timeout resets to the spec value.

The state is persisted as annotations on the `MachineDeployment`. Both thresholds can be overridden per `MachineDeployment` via `.spec.template.spec.machineConfiguration`:

```yaml
apiVersion: machine.sapcloud.io/v1alpha1
kind: MachineDeployment
spec:
  template:
    spec:
      machineConfiguration:
        creationTimeoutGrowthPercent: 50    # percentage growth per step; 50 means 1.5× factor. Must be >= 0.
        replaceCycleCountThreshold: 2       # consecutive failure cycles before growing. Must be >= 2.
```

# Troubleshooting

### My machine is stuck in deletion for 1 hr, why?

In most cases, the `Machine.Status.LastOperation` provides information around why a machine can't be deleted.
Though following could be the reasons but not limited to:

- Pod/s with misconfigured PDBs block the drain operation. PDBs with `maxUnavailable` set to 0, doesn't allow the eviction of the pods. Hence, drain/eviction is retried till `MachineDrainTimeout`. Default `MachineDrainTimeout` could be as large as ~2hours. Hence, blocking the machine deletion.
  - Short term: User can manually delete the pod in the question, _with caution_.
  - Long term: Please set more appropriate PDBs which allow disruption of at least one pod.
- Expired cloud credentials can block the deletion of the machine from infrastructure.
- Cloud provider can't delete the machine due to internal errors. Such situations are best debugged by using cloud provider specific CLI or cloud console.
- A controller may intentionally suspend VM deletion by adding an annotation such as `node.machine.sapcloud.io.suspend-instance-deletion/<my-reason>: <my-controller>`. Check the `Machine`'s annotations and `.status.conditions` for `type: InstanceDeletionSuspended` with `status: "True"`; remove the suspension annotation once the controller's work is complete so MCM can continue deletion.

### My machine is not joining the cluster, why?

In most cases, the `Machine.Status.LastOperation` provides information around why a machine can't be created.
It could possibly be debugged with following steps:

- Firstly make sure all the relevant controllers like `kube-controller-manager` , `cloud-controller-manager` are running.
- Verify if the machine is actually created in the cloud. User can use the `Machine.Spec.ProviderId` to query the machine in cloud.
- A Kubernetes node is generally bootstrapped with the cloud-config. Please verify, if `MachineDeployment` is pointing the correct `MachineClass`, and `MachineClass` is pointing to the correct `Secret`. The secret object contains the actual cloud-config in `base64` format which will be used to boot the machine.
- User must also check the logs of the MCM pod to understand any broken logical flow of reconciliation.

### My machine failed to register within the MachineCreationTimeout, what can I expect?

When a machine's backing node does not register with the cluster within the effective `MachineCreationTimeout`, the machine
is declared `Failed`. If the machine is eligible for preservation, it is intentionally retained instead of being terminated
and replaced:

- **Auto-preservation of failed machines.** If the owning `MachineDeployment` has `autoPreserveFailedMachineMax` configured and
  that limit has not been breached, such a `Failed` machine is **auto-preserved** (annotated with
  `node.machine.sapcloud.io/preserve: auto-preserved`) instead of being terminated and replaced.

- **The machine is not re-created while preserved.** A preserved machine that failed during creation is not re-created by the
  `MachineSet` controller. The operator is expected to inspect and recover it (or explicitly stop preservation) before the
  effective `machinePreserveTimeout` elapses.

- The backing VM of a preserved machine (PreserveExpiryTime set) is not treated as an orphaned resource and is therefore not deleted while preservation is in effect. As a result, even if a machine transitions to Failed before its providerID has been persisted to the machine spec, its backing VM will not be deleted as long as the machine is preserved.

> Note: The bootstrap token for a machine is valid only for the `MachineCreationTimeout`. If a node fails to register within that window and the machine is preserved, its bootstrap token will already have expired. Because the token cannot be renewed automatically, the node **cannot** join the cluster on its own and the machine **cannot** recover to `Running` by itself. The preserved machine and its backing VM are retained solely for operator inspection, not for the node to eventually join.

### My rolling update is stuck, why?

The following can be the reason:

- Insufficient capacity for the new instance type the machineClass mentions.
- [Old machines are stuck in deletion](#my-machine-is-stuck-in-deletion-for-1-hr-why)
- If you are using Gardener for setting up kubernetes cluster, then machine object won't turn to `Running` state until `node-critical-components` are ready. Refer [this](https://github.com/gardener/gardener/blob/master/docs/usage/advanced/node-readiness.md) for more details.

### Why are some preserved failed machines deleted even though they haven't passed their preserve expiry time yet?

The most likely reason would be due to a rolling or inPlace upgrade that happened, since preservation is not honoured during upgrades.

This can also happen if either of the following values have been reduced
1. `machineDeployment.spec.autoPreserveFailedMachineMax`
2. `machineDeployment.spec.Replicas`

When `spec.autoPreserveFailedMachineMax` is reduced and there are more auto-preserved machines than the max count, MCM will sort the machines according to their `PreserveExpiryTime`s and remove machines that have the nearest expiry time. This is done to keep machines who have the potential for longer preservation and hence additional time for debugging.
In the case where `spec.Replicas` has been reduced, MCM will always prioritize keeping preserved machines. If this is not possible due to all non-preserved machines being deleted already, then MCM uses the same mechanism as above. Additionally, MCM will also prioritize keeping manually preserved failed machines over auto-preserved failed machines. This might lead to a case where MCM deleted all auto preserved failed machines if `spec.Replicas` is reduced accordingly.

### How can I stress-test the simulated-provider integration tests?

The `pkg/simulatedprovider/hack/stress.sh` script runs the simulated-provider integration test suite (`pkg/simulatedprovider/test/integration/controller`) repeatedly and collects a pass/fail summary. Use it when you want to detect flaky tests or confirm that a fix holds across many consecutive runs.

**Prerequisites**: `ginkgo` and `kwokctl` must be on your `PATH`.

**Typical usage** (run from anywhere in the repo):

```sh
# Run the suite 20 times, stop on the first failure, stream output
pkg/simulatedprovider/hack/stress.sh -n 20 -s -v

# Run 50 times, only specs matching "MachineDeployment", logs in /tmp/stress
pkg/simulatedprovider/hack/stress.sh -n 50 -f "MachineDeployment" -o /tmp/stress
```

Per-run logs and a summary are written to `./logs/<timestamp>/` relative to the directory you invoke the script from (override with `-o`). The summary shows pass/fail counts, pass rate, wall-clock time, and per-run durations.

**When to use it**:

- On changes to the simulated-provider tests or the controller reconcile logic, if any test flakes are suspected.
- After fixing a flaky test, to verify the fix holds reliably.
- During local debugging, to reproduce an intermittent failure by running many iterations.

# Developer

### How should I test my code before submitting a PR?

- Developer can locally setup the MCM using following [guide](https://github.com/gardener/machine-controller-manager/blob/master/docs/development/local_setup.md)
- Developer must also enhance the unit tests related to the incoming changes.
- Developer can run the unit test locally by executing:

  ```sh
  make test-unit
  ```

- Developer can locally run [integration tests](development/integration_tests.md) to ensure basic functionality of MCM is not altered.

### I need to change the APIs, what are the recommended steps?

Developer should add/update the API fields at both of the following places:

- [types.go](https://github.com/gardener/machine-controller-manager/blob/master/pkg/apis/machine/types.go)
- [v1alpha1](https://github.com/gardener/machine-controller-manager/tree/master/pkg/apis/machine/v1alpha1)

Once API changes are done, auto-generate the code using following command:

```sh
make generate
```

Please ignore the API-violation errors for now.

### How can I update the dependencies of MCM?

MCM uses `gomod` for dependency management.
Developer should add/udpate dependency in the go.mod file. Please run following command to automatically tidy the dependencies.

```sh
make tidy
```

# In the context of Gardener

### How can I configure MCM using Shoot resource?

All of the knobs of MCM can be configured by the `workers` [section](https://github.com/gardener/gardener/blob/master/example/90-shoot.yaml#L29-L126) of the shoot resource.

- Gardener creates a `MachineDeployment` per zone for each worker-pool under `workers` section. 
- `workers.dataVolumes` allows to attach multiple disks to a machine during creation. Refer the [link](https://github.com/gardener/gardener/blob/master/example/90-shoot.yaml#L29-L126).
- `workers.machineControllerManager` allows configuration of multiple knobs of the `MachineDeployment` from the shoot resource.

### How is my worker-pool spread across zones?

Shoot resource allows the worker-pool to spread across multiple zones using the field `workers.zones`. Refer [link](https://github.com/gardener/gardener/blob/master/example/90-shoot.yaml#L115).

- Gardener creates one `MachineDeployment` per zone. Each `MachineDeployment` is initiated with the following replica:

  ```yaml
  MachineDeployment.Spec.Replicas = (Workers.Minimum)/(Number of availability zones)
  ```
