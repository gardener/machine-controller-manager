// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

// Package machineutils contains the consts and global vaariables for machine operation
package machineutils

import (
	"context"
	"errors"
	"time"

	"github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	v1alpha1client "github.com/gardener/machine-controller-manager/pkg/client/clientset/versioned/typed/machine/v1alpha1"
	v1alpha1listers "github.com/gardener/machine-controller-manager/pkg/client/listers/machine/v1alpha1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	errorsutil "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
)

const (
	// GetVMStatus sets machine status to terminating and specifies next step as getting VMs
	GetVMStatus = "Set machine status to termination. Now, getting VM Status"

	// InstanceInitialization is a step that represents initialization of a VM instance (post-creation).
	InstanceInitialization = "Initialize VM Instance"

	// InitiateDrain specifies next step as initiate node drain
	InitiateDrain = "Initiate node drain"

	// NodeReadyForUpdate specifies next step as node ready for update.
	NodeReadyForUpdate = "Node drain successful. Node is ready for update"

	// DelVolumesAttachments specifies next step as deleting volume attachments
	DelVolumesAttachments = "Delete Volume Attachments"

	// InitiateVMDeletion specifies next step as initiate VM deletion
	InitiateVMDeletion = "Initiate VM deletion"

	// InitiateNodeDeletion specifies next step as node object deletion
	InitiateNodeDeletion = "Initiate node object deletion"

	// InitiateFinalizerRemoval specifies next step as machine finalizer removal
	InitiateFinalizerRemoval = "Initiate machine object finalizer removal"

	// LastAppliedALTAnnotation contains the last configuration of annotations, labels & taints applied on the node object
	LastAppliedALTAnnotation = "node.machine.sapcloud.io/last-applied-anno-labels-taints"

	// LastAppliedVirtualCapacityAnnotation contains the last configuration of MachineClass.NodeTemplate.VirtualCapacity applied on the node object
	LastAppliedVirtualCapacityAnnotation = "node.machine.sapcloud.io/last-applied-virtual-capacity"

	// MachinePriority is the annotation used to specify priority
	// associated with a machine while deleting it. The less its
	// priority the more likely it is to be deleted first
	// Default priority for a machine is set to 3
	MachinePriority = "machinepriority.machine.sapcloud.io"

	// MachineClassKind is used to identify the machineClassKind for generic machineClasses
	MachineClassKind = "MachineClass"

	// NotManagedByMCM annotation helps in identifying the nodes which are not handled by MCM
	NotManagedByMCM = "node.machine.sapcloud.io/not-managed-by-mcm"

	// TriggerDeletionByMCM is the annotation set on the MachineDeployment by the CA-MCM cloud provider. It contains the machine names
	// for which deletion should be triggered along with the time when CA decided to scale-down those machines.
	// Expected format for this annotation value is [M1~T1,M2~T2,...]
	TriggerDeletionByMCM = "node.machine.sapcloud.io/trigger-deletion-by-mcm"

	// MarkedForDeletionTime is the annotation used to specify the time when machine was marked for deletion.
	// This is used by MCS to delete the machines which were marked for deletion before the MCS saw the replica change.
	MarkedForDeletionTime = "machine.sapcloud.io/marked-for-deletion-time"

	// LastDeploymentReplicaChangeByScalerTime is the annotation used to specify the time when machineDeployment replica change was triggered by a scaler.
	LastDeploymentReplicaChangeByScalerTime = "machine.sapcloud.io/last-deployment-replica-change-by-scaler-time"

	// NodeUnhealthy is a node termination reason for failed machines
	NodeUnhealthy = "Unhealthy"

	// NodeScaledDown is a node termination reason for healthy deleted machines
	NodeScaledDown = "ScaleDown"

	// NodeTerminationCondition describes nodes that are terminating
	NodeTerminationCondition v1.NodeConditionType = "Terminating"

	// TaintNodeCriticalComponentsNotReady is the name of a gardener taint
	// indicating that a node is not yet ready to have user workload scheduled
	TaintNodeCriticalComponentsNotReady = "node.gardener.cloud/critical-components-not-ready"

	// MachineLabelKey defines the labels which contains the name of the machine of a node
	MachineLabelKey = "node.gardener.cloud/machine-name"

	// LabelKeyMachineSetScaleUpDisabled is the label key that indicates scaling up of the machine set is disabled.
	LabelKeyMachineSetScaleUpDisabled = "node.machine.sapcloud.io/scale-up-disabled"

	// PreserveMachineAnnotationKey is the annotation used to explicitly request that a Machine be preserved
	PreserveMachineAnnotationKey = "node.machine.sapcloud.io/preserve"

	// LastAppliedNodePreserveValueAnnotationKey is the annotation used to store the last preserve value applied by MCM
	LastAppliedNodePreserveValueAnnotationKey = "node.machine.sapcloud.io/last-applied-node-preserve-value"

	// PreserveMachineAnnotationValueNow is the annotation value used to explicitly request that
	// a Machine be preserved immediately, irrespective of its current phase, and its phase is not changed
	// on preservation
	PreserveMachineAnnotationValueNow = "now"

	// PreserveMachineAnnotationValueWhenFailed is the annotation value used to explicitly request that
	// a Machine be preserved if and when it enters Failed phase
	PreserveMachineAnnotationValueWhenFailed = "when-failed"

	// PreserveMachineAnnotationValueAutoPreserved is the annotation value used by the machineset controller to
	// indicate to the machine controller that the machine must be auto-preserved.
	// The AutoPreserveFailedMachineMax, set on the MCD, is enforced based on the number of machines annotated with this value.
	PreserveMachineAnnotationValueAutoPreserved = "auto-preserved"

	// PreserveMachineAnnotationValueFalse is the annotation value used to
	// 1) indicate to MCM that a machine must not be auto-preserved on failure
	// and, 2) to stop preservation of a machine that is already preserved by MCM.
	PreserveMachineAnnotationValueFalse = "false"

	// NodePreservedTaintKey is used to cordon a node when a Failed machine is preserved.
	// This taint is added to the node before draining it, and removed when the machine is unpreserved.
	NodePreservedTaintKey = "node.machine.sapcloud.io/preserved"
)

// GetMachineCondition returns a condition matching the type from the machine's status.
func GetMachineCondition(machine *v1alpha1.Machine, conditionType v1.NodeConditionType) *v1.NodeCondition {
	for _, cond := range machine.Status.Conditions {
		if cond.Type == conditionType {
			return &cond
		}
	}
	return nil
}

// AllowedPreserveAnnotationValues contains the allowed values for the preserve annotation
var AllowedPreserveAnnotationValues = sets.New(PreserveMachineAnnotationValueNow, PreserveMachineAnnotationValueWhenFailed, PreserveMachineAnnotationValueAutoPreserved, PreserveMachineAnnotationValueFalse)

// RetryPeriod is an alias for specifying the retry period
type RetryPeriod time.Duration

// These are the valid values for RetryPeriod
const (
	// ConflictRetry tells the controller to retry quickly - 200 milliseconds
	ConflictRetry RetryPeriod = RetryPeriod(200 * time.Millisecond)
	// ShortRetry tells the controller to retry after a short duration - 5 seconds
	ShortRetry RetryPeriod = RetryPeriod(5 * time.Second)
	// MediumRetry tells the controller to retry after a medium duration - 3 minutes
	MediumRetry RetryPeriod = RetryPeriod(3 * time.Minute)
	// LongRetry tells the controller to retry after a long duration - 10 minutes
	LongRetry RetryPeriod = RetryPeriod(10 * time.Minute)
)

// EssentialTaints are taints on node object which if added/removed, require an immediate reconcile by machine controller
// TODO: update this when taints for ALT updation and PostCreate operations is introduced.
var EssentialTaints = []string{TaintNodeCriticalComponentsNotReady}

// IsFailedOrTerminating returns true if machine is Failed or already being Terminated.
func IsFailedOrTerminating(machine *v1alpha1.Machine) bool {
	if !machine.GetDeletionTimestamp().IsZero() || machine.Status.CurrentStatus.Phase == v1alpha1.MachineFailed {
		return true
	}
	return false
}

// IsActive checks if machine was active
func IsActive(p *v1alpha1.Machine) bool {
	return p.Status.CurrentStatus.Phase != v1alpha1.MachineFailed && p.Status.CurrentStatus.Phase != v1alpha1.MachineTerminating
}

// IsFailed checks if machine has failed
func IsFailed(p *v1alpha1.Machine) bool {
	return p.Status.CurrentStatus.Phase == v1alpha1.MachineFailed
}

// IsTriggeredForDeletion checks if machine was triggered for deletion
func IsTriggeredForDeletion(m *v1alpha1.Machine) bool {
	return m.Annotations[MachinePriority] == "1"
}

// IsAutoPreserved checks whether the machine is auto-preserved:
// it carries the auto-preserved annotation and its PreserveExpiryTime has been set.
func IsAutoPreserved(m *v1alpha1.Machine) bool {
	return (m.Annotations[PreserveMachineAnnotationKey] == PreserveMachineAnnotationValueAutoPreserved) && m.Status.CurrentStatus.PreserveExpiryTime != nil
}

// IsPreserveExpiryTimeSetAndExpired checks if the preserve expiry time has been set and has passed for a machine
func IsPreserveExpiryTimeSetAndExpired(m *v1alpha1.Machine) bool {
	t := m.Status.CurrentStatus.PreserveExpiryTime
	return t != nil && !t.After(time.Now())
}

// IsPreserved returns true if the machine is currently being preserved, i.e. it has a
// PreserveExpiryTime set on its status that lies in the future.
func IsPreserved(m *v1alpha1.Machine) bool {
	t := m.Status.CurrentStatus.PreserveExpiryTime
	return t != nil && t.After(time.Now())
}

// GetMachineDeploymentName gets the name of the MachineDeployment associated with this Machine
func GetMachineDeploymentName(machine *v1alpha1.Machine) string {
	return machine.Labels["name"]
}

// see https://github.com/kubernetes/kubernetes/issues/21479
type updateMachineFunc func(machine *v1alpha1.Machine) error

// UpdateMachineWithRetries updates a machine with given applyUpdate function. Note that machine not found error is ignored.
func UpdateMachineWithRetries(ctx context.Context, machineClient v1alpha1client.MachineInterface, machineLister v1alpha1listers.MachineLister, namespace, name string, applyUpdate updateMachineFunc) (*v1alpha1.Machine, error) {
	var machine *v1alpha1.Machine

	retryErr := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		var err error
		machine, err = machineLister.Machines(namespace).Get(name)
		if err != nil {
			return err
		}
		machine = machine.DeepCopy()
		// Apply the update, then attempt to push it to the apiserver.
		if applyErr := applyUpdate(machine); applyErr != nil {
			return applyErr
		}
		machine, err = machineClient.Update(ctx, machine, metav1.UpdateOptions{})
		return err
	})

	// Ignore the precondition violated error, this machine is already updated
	// with the desired label.
	if retryErr == errorsutil.ErrPreconditionViolated {
		klog.V(4).Infof("Machine %s precondition doesn't hold, skip updating it.", name)
		retryErr = nil
	}

	return machine, retryErr
}

var (
	// ErrMultipleMachineMatch is returned when more than one machine is backed by the same node.
	ErrMultipleMachineMatch = errors.New("multiple machines matching node")
	// ErrNoMachineMatch is returned when no machine is backed by the given node.
	ErrNoMachineMatch = errors.New("no machines matching node found")
)

// GetMachineFromNode returns the single machine backed by the given node using the provided
// machineLister. It returns [ErrNoMachineMatch] when no machine matches the node and
// [ErrMultipleMachineMatch] when more than one does.
func GetMachineFromNode(machineLister v1alpha1listers.MachineLister, nodeName string) (*v1alpha1.Machine, error) {
	machines, err := machineLister.List(labels.SelectorFromSet(labels.Set{v1alpha1.NodeLabelKey: nodeName}))
	if err != nil {
		return nil, err
	}
	if len(machines) > 1 {
		return nil, ErrMultipleMachineMatch
	} else if len(machines) < 1 {
		return nil, ErrNoMachineMatch
	}
	return machines[0], nil
}
