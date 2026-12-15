// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

// WARNING!
// IF YOU MODIFY ANY OF THE TYPES HERE COPY THEM TO ../types.go
// AND RUN `make generate`

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
)

// WARNING!
// IF YOU MODIFY ANY OF THE TYPES HERE COPY THEM TO ../types.go
// AND RUN  ./hack/generate-code

// NodeLabelKey is the key for node label on machine object
const (
	NodeLabelKey string = "node"
)

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:resource:shortName="mc"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Status",type=string,JSONPath=`.status.currentStatus.phase`,description="Current status of the machine."
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`,description="CreationTimestamp is a timestamp representing the server time when this object was created. It is not guaranteed to be set in happens-before order across separate operations. Clients may not set this value. It is represented in RFC3339 form and is in UTC.\nPopulated by the system. Read-only. Null for lists. More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#metadata"
// +kubebuilder:printcolumn:name="Node",type=string,JSONPath=`.metadata.labels.node`,description="Node backing the machine object"
// +kubebuilder:printcolumn:name="ProviderID",type=string,JSONPath=`.spec.providerID`,description="ProviderID of the infra instance backing the machine object",priority=1

// Machine is the representation of a physical or virtual machine.
type Machine struct {
	// ObjectMeta for machine object
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// TypeMeta for machine object
	metav1.TypeMeta `json:",inline"`

	// Spec contains the specification of the machine
	Spec MachineSpec `json:"spec,omitempty"`

	// Status contains fields depicting the status
	Status MachineStatus `json:"status,omitempty"`
}

// MachineSpec is the specification of a Machine.
type MachineSpec struct {

	// Class contains the machineclass attributes of a machine
	// +optional
	Class ClassSpec `json:"class,omitempty"`

	// ProviderID represents the provider's unique ID given to a machine
	// +optional
	ProviderID string `json:"providerID,omitempty"`

	// NodeTemplateSpec describes the data a node should have when created from a template
	// +optional
	NodeTemplateSpec NodeTemplateSpec `json:"nodeTemplate,omitempty"`

	// Configuration for the machine-controller.
	// +optional
	*MachineConfiguration `json:",inline"`
}

// ClassSpec is the class specification of machine
type ClassSpec struct {
	// API group to which it belongs
	APIGroup string `json:"apiGroup,omitempty"`

	// Kind for machine class
	Kind string `json:"kind,omitempty"`

	// Name of machine class
	Name string `json:"name,omitempty"`
}

// NodeTemplateSpec describes the data a node should have when created from a template
type NodeTemplateSpec struct {
	// +kubebuilder:validation:XPreserveUnknownFields
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// NodeSpec describes the attributes that a node is created with.
	// +optional
	Spec corev1.NodeSpec `json:"spec,omitempty"`
}

// MachineStatus holds the most recently observed status of Machine.
type MachineStatus struct {
	// Addresses contains the network addresses of this machine as reported by the cloud provider.
	// It is always populated from the `CreateMachine`/`InitializeMachine` responses, regardless of whether
	// MCM runs with or without a target cluster. When a target cluster is present, this field may differ
	// from `Node.status.addresses` — the node object may carry additional addresses added by the kubelet
	// or CNI, and their order may change. Clients must not assume this field stays in sync with
	// `Node.status.addresses` after the node registers.
	// +optional
	Addresses []corev1.NodeAddress `json:"addresses,omitempty"`

	// Conditions of this machine, same as node
	Conditions []corev1.NodeCondition `json:"conditions,omitempty"`

	// Last operation refers to the status of the last operation performed
	LastOperation LastOperation `json:"lastOperation,omitempty"`

	// Current status of the machine object
	CurrentStatus CurrentStatus `json:"currentStatus,omitempty"`

	// LastKnownState can store details of the last known state of the VM by the plugins.
	// It can be used by future operation calls to determine current infrastucture state
	// +optional
	LastKnownState string `json:"lastKnownState,omitempty"`
}

// LastOperation suggests the last operation performed on the object
type LastOperation struct {
	// Description of the current operation
	Description string `json:"description,omitempty"`

	// ErrorCode of the current operation if any
	// +optional
	ErrorCode string `json:"errorCode,omitempty"`

	// Last update time of current operation
	LastUpdateTime metav1.Time `json:"lastUpdateTime,omitempty"`

	// State of operation
	State MachineState `json:"state,omitempty"`

	// Type of operation
	Type MachineOperationType `json:"type,omitempty"`
}

// MachinePhase is a label for the condition of a machine at the current time.
type MachinePhase string

// These are the valid phases of machines.
const (
	// MachinePending means that the machine is being created
	MachinePending MachinePhase = "Pending"

	// MachineAvailable means that machine is present on provider but hasn't joined cluster yet
	MachineAvailable MachinePhase = "Available"

	// MachineRunning means node is ready and running successfully
	MachineRunning MachinePhase = "Running"

	// MachineTerminating means node is terminating
	MachineTerminating MachinePhase = "Terminating"

	// MachineUnknown indicates that the node is not ready at the movement
	MachineUnknown MachinePhase = "Unknown"

	// MachineFailed means operation timed out
	MachineFailed MachinePhase = "Failed"

	// MachineCrashLoopBackOff means machine creation is failing. It means that machine object is present but there is no corresponding VM.
	MachineCrashLoopBackOff MachinePhase = "CrashLoopBackOff"

	// MachineInPlaceUpdating means machine is being updated in-place
	MachineInPlaceUpdating MachinePhase = "InPlaceUpdating"

	// MachineInPlaceUpdateSuccessful means machine in-place update was successful
	MachineInPlaceUpdateSuccessful MachinePhase = "InPlaceUpdateSuccessful"

	// MachineInPlaceUpdateFailed means machine in-place update failed
	MachineInPlaceUpdateFailed MachinePhase = "InPlaceUpdateFailed"
)

// MachineState is a current state of the operation.
type MachineState string

// These are the valid states of operations performed on the machine.
const (
	// MachineStateProcessing means operation is not yet complete
	MachineStateProcessing MachineState = "Processing"

	// MachineStateFailed means operation failed
	MachineStateFailed MachineState = "Failed"

	// MachineStateSuccessful means operation completed successfully
	MachineStateSuccessful MachineState = "Successful"
)

// MachineOperationType is a label for the operation performed on a machine object.
type MachineOperationType string

// These are the valid statuses of machines.
const (
	// MachineOperationCreate indicates that the operation was a create
	MachineOperationCreate MachineOperationType = "Create"

	// MachineOperationUpdate indicates that the operation was an update
	MachineOperationUpdate MachineOperationType = "Update"

	// MachineOperationInPlaceUpdate indicates that the operation was an in-place update
	MachineOperationInPlaceUpdate MachineOperationType = "InPlaceUpdate"

	// MachineOperationDrainNode indicates that the operation was a drain node
	MachineOperationDrainNode MachineOperationType = "DrainNode"

	// MachineOperationHealthCheck indicates that the operation was a health check of node object
	MachineOperationHealthCheck MachineOperationType = "HealthCheck"

	// MachineOperationDelete indicates that the operation was a delete
	MachineOperationDelete MachineOperationType = "Delete"
)

// The below types are used by kube_client and api_server.

// ConditionStatus are valid condition statuses
type ConditionStatus string

// These are valid condition statuses. "ConditionTrue" means a resource is in the condition;
// "ConditionFalse" means a resource is not in the condition; "ConditionUnknown" means kubernetes
// can't decide if a resource is in the condition or not. In the future, we could add other
// intermediate conditions, e.g. ConditionDegraded.
const (
	ConditionTrue    ConditionStatus = "True"
	ConditionFalse   ConditionStatus = "False"
	ConditionUnknown ConditionStatus = "Unknown"
)

const (
	// NodeInPlaceUpdate is a node condition type for in-place update
	NodeInPlaceUpdate corev1.NodeConditionType = "InPlaceUpdate"

	// CandidateForUpdate is a constant for reason in condition that indicates node is candidate for update
	CandidateForUpdate string = "CandidateForUpdate"

	// SelectedForUpdate is a constant for reason in condition that indicates node is selected for update
	SelectedForUpdate string = "SelectedForUpdate"

	// ReadyForUpdate is a constant for reason in condition that indicates node is ready for update
	ReadyForUpdate string = "ReadyForUpdate"

	// DrainSuccessful is a constant for reason in condition that indicates node drain is successful
	DrainSuccessful string = "DrainSuccessful"

	// UpdateSuccessful is a constant for reason in condition that indicates update succeeded
	UpdateSuccessful string = "UpdateSuccessful"

	// UpdateFailed is a constant for reason in condition that indicates update failed
	UpdateFailed string = "UpdateFailed"
)

const (
	// ConditionMachineJoined is a node condition type set on Machine status conditions
	// to indicate whether the machine has successfully joined the cluster for the first time
	// after creation. Status True means the initial join succeeded; Status False means it failed.
	ConditionMachineJoined corev1.NodeConditionType = "MachineJoined"
)

const (
	// NodePreserved is a node condition type for preservation of machines to allow end-user to know that a node is preserved
	NodePreserved corev1.NodeConditionType = "Preserved"

	// PreservedByMCM is a node condition reason for preservation of machines to indicate that the node is auto-preserved by MCM
	PreservedByMCM string = "Preserved by MCM."

	// PreservedByUser is a node condition reason to indicate that a machine/node has been preserved due to explicit annotation by user
	PreservedByUser string = "Preserved by user."

	// PreservationStopped is a node condition reason to indicate that a machine/node preservation has been stopped due to annotation update or timeout
	PreservationStopped string = "Preservation stopped."

	// PreservedNodeDrainSuccessful is a constant for the message in condition that indicates that the preserved node's drain is successful
	PreservedNodeDrainSuccessful string = "Preserved node drained successfully."

	// PreservedNodeDrainUnsuccessful is a constant for the message in condition that indicates that the preserved node's drain was not successful
	PreservedNodeDrainUnsuccessful string = "Preserved node could not be drained."
)

const (
	// ConditionInstanceDeletionSuspended is a node condition type to allow end-users to know that the deletion of the VM instance is suspended
	ConditionInstanceDeletionSuspended corev1.NodeConditionType = "InstanceDeletionSuspended"

	// InstanceDeletionSuspended indicates that instance deletion is suspended by one or more owners
	InstanceDeletionSuspended string = "InstanceDeletionSuspended"

	// InstanceDeletionResumed indicates that instance deletion is no longer suspended
	InstanceDeletionResumed string = "InstanceDeletionResumed"

	// NodeReadonlyFilesystem is a node condition type set by the kubelet when a kernel-detected read-only filesystem is observed
	NodeReadonlyFilesystem corev1.NodeConditionType = "ReadonlyFilesystem"

	// NodeKernelDeadlock is a node condition type set by node-problem-detector when a kernel deadlock is observed
	NodeKernelDeadlock corev1.NodeConditionType = "KernelDeadlock"
)

// AllowedNodeConditionTypes is the set of condition types MCM copies from Node into Machine.Status.
var AllowedNodeConditionTypes = sets.New(
	corev1.NodeReady,
	corev1.NodeMemoryPressure,
	corev1.NodeDiskPressure,
	corev1.NodePIDPressure,
	corev1.NodeNetworkUnavailable,
	NodeInPlaceUpdate,
	NodePreserved,
	NodeReadonlyFilesystem,
	NodeKernelDeadlock,
)

// MachineOnlyConditionTypes is the set of condition types that are set by MCM directly on
// Machine.Status and are not reported by the backing Node.
var MachineOnlyConditionTypes = sets.New(
	ConditionMachineJoined,
	ConditionInstanceDeletionSuspended,
)

// CurrentStatus contains information about the current status of Machine.
type CurrentStatus struct {
	Phase MachinePhase `json:"phase,omitempty"`

	TimeoutActive bool `json:"timeoutActive,omitempty"`

	// Last update time of current status
	LastUpdateTime metav1.Time `json:"lastUpdateTime,omitempty"`

	// PreserveExpiryTime is the time at which MCM will stop preserving the machine
	PreserveExpiryTime *metav1.Time `json:"preserveExpiryTime,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object
// +kubebuilder:object:root=true

// MachineList is a collection of Machines.
type MachineList struct {
	// ObjectMeta for MachineList object
	metav1.TypeMeta `json:",inline"`

	// TypeMeta for MachineList object
	metav1.ListMeta `json:"metadata,omitempty"`

	// Items contains the list of machines
	Items []Machine `json:"items"`
}
