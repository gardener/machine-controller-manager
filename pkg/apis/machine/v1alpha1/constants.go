// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

const (
	// AnnotationKeyMachineUpdateFailedReason is the annotation key that indicates the reason for a machine update failure.
	AnnotationKeyMachineUpdateFailedReason = "node.machine.sapcloud.io/update-failed-reason"
	// AnnotationKeyMachineEffectiveCreationTimeout is the annotation key set on the MachineDeployment that indicates
	// the effective-creation-timeout for all Machine's belonging to this MachineDeployment. If specified, the value for this
	// annotation takes precedence over the MachineDeployment.Spec.Template.Spec.MachineCreationTimeout.
	AnnotationKeyMachineEffectiveCreationTimeout = "node.machine.sapcloud.io/effective-creation-timeout"
	// AnnotationKeySuspendInstanceDeletionPrefix is the annotation key prefix set on the Machine object to indicate that
	// deletion of the VM instance shall be suspended after drain. It must be used with a non-empty purpose suffix and
	// a non-empty owner value. For example:
	//   node.machine.sapcloud.io.suspend-instance-deletion/my-reason: my-controller
	AnnotationKeySuspendInstanceDeletionPrefix = "node.machine.sapcloud.io.suspend-instance-deletion"
	// AnnotationKeyMachineEffectiveCreationTimeoutLastAppliedAt is the annotation key set on the MachineDeployment that indicates
	// the time that the effective-creation-timeout annotation was last applied for this MachineDeployment.
	AnnotationKeyMachineEffectiveCreationTimeoutLastAppliedAt = "node.machine.sapcloud.io/effective-creation-timeout-last-applied-at"
	// AnnotationKeyMachineReplaceCycleCount is the annotation key set on the MachineDeployment that indicates
	// the number of times Machine's in this MachineDeployment have undergone a replace-cycle caused by failure within
	// the current effective-creation-timeout for this machine deployment.
	AnnotationKeyMachineReplaceCycleCount = "node.machine.sapcloud.io/replace-cycle-count"
	// AnnotationKeyMachineReplaceCycleCountLastAppliedAt is the annotation key set on the MachineDeployment that indicates
	// the time that the 'replace-cycle-count' was last applied for this MachineDeployment.
	AnnotationKeyMachineReplaceCycleCountLastAppliedAt = "node.machine.sapcloud.io/replace-cycle-count-last-applied-at"
	// LabelKeyNodeCandidateForUpdate is the label key that indicates a node is a candidate for update.
	LabelKeyNodeCandidateForUpdate = "node.machine.sapcloud.io/candidate-for-update"
	// LabelKeyNodeSelectedForUpdate is the label key that indicates a node has been selected for update.
	LabelKeyNodeSelectedForUpdate = "node.machine.sapcloud.io/selected-for-update"
	// LabelKeyNodeUpdateResult is the label key that indicates the result of the update on the node.
	LabelKeyNodeUpdateResult = "node.machine.sapcloud.io/update-result"

	// LabelValueNodeUpdateSuccessful is the label value that indicates the update on the node has succeeded.
	LabelValueNodeUpdateSuccessful = "successful"
	// LabelValueNodeUpdateFailed is the label value that indicates the update on the node has failed.
	LabelValueNodeUpdateFailed = "failed"

	// AnnotationKeyUpdateMachinePending is the annotation key set on a Machine when ownership is transferred
	// to a new MachineSet, to signal that the UpdateMachine driver call is pending.
	// It is removed by the machine controller after UpdateMachine completes successfully.
	// Using an annotation (rather than the update-result label) ensures the signal persists
	// even if the MachineDeployment controller removes the label before the machine controller reconciles.
	AnnotationKeyUpdateMachinePending = "machine.sapcloud.io/update-machine-pending"
)
