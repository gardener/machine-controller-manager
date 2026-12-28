/*
Copyright 2016 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.

This file was copied and modified from the kubernetes/kubernetes project
https://github.com/kubernetes/kubernetes/blob/release-1.8/pkg/controller/deployment/util/replicaset_util.go

Modifications Contributors to the Gardener project
*/

// Package controller is used to provide the core functionalities of machine-controller-manager
package controller

import (
	"context"
	"fmt"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	errorsutil "k8s.io/apimachinery/pkg/util/errors"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"

	"github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	v1alpha1client "github.com/gardener/machine-controller-manager/pkg/client/clientset/versioned/typed/machine/v1alpha1"
	v1alpha1listers "github.com/gardener/machine-controller-manager/pkg/client/listers/machine/v1alpha1"
	labelsutil "github.com/gardener/machine-controller-manager/pkg/util/labels"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/machineutils"
)

// TODO: use client library instead when it starts to support update retries
//
//	see https://github.com/kubernetes/kubernetes/issues/21479
type updateISFunc func(is *v1alpha1.MachineSet) error

// UpdateISWithRetries updates a RS with given applyUpdate function. Note that RS not found error is ignored.
// The returned bool value can be used to tell if the RS is actually updated.
func UpdateISWithRetries(ctx context.Context, isClient v1alpha1client.MachineSetInterface, isLister v1alpha1listers.MachineSetLister, namespace, name string, applyUpdate updateISFunc) (*v1alpha1.MachineSet, error) {
	var is *v1alpha1.MachineSet

	retryErr := retry.RetryOnConflict(retry.DefaultBackoff, func() error {
		var err error
		is, err = isLister.MachineSets(namespace).Get(name)
		if err != nil {
			return err
		}
		is = is.DeepCopy()
		// Apply the update, then attempt to push it to the apiserver.
		if applyErr := applyUpdate(is); applyErr != nil {
			return applyErr
		}
		is, err = isClient.Update(ctx, is, metav1.UpdateOptions{})
		return err
	})

	// Ignore the precondition violated error, but the RS isn't updated.
	if retryErr == errorsutil.ErrPreconditionViolated {
		klog.V(4).Infof("Machine set %s precondition doesn't hold, skip updating it.", name)
		retryErr = nil
	}

	return is, retryErr
}

// GetMachineSetHash returns the hash of a machineSet
func GetMachineSetHash(is *v1alpha1.MachineSet, uniquifier *int32) (string, error) {
	isTemplate := is.Spec.Template.DeepCopy()
	isTemplate.Labels = labelsutil.CloneAndRemoveLabel(isTemplate.Labels, v1alpha1.DefaultMachineDeploymentUniqueLabelKey)
	return fmt.Sprintf("%d", ComputeHash(isTemplate, uniquifier)), nil
}

// syncMachinesNodeTemplates updates all machines in the given machineList with the new nodeTemplate if required.
func (c *controller) syncMachinesNodeTemplates(ctx context.Context, machineList []*v1alpha1.Machine, machineSet *v1alpha1.MachineSet) error {
	for i, machine := range machineList {
		// Ignore inactive Machines.
		if !machineutils.IsActive(machine) {
			continue
		}

		// Only sync the machine that doesn't already have the latest nodeTemplate.
		if nodeTemplateOutOfSync(machineSet, machine) {
			updatedMachine, err := machineutils.PatchMachine(ctx, c.controlMachineClient.Machines(machine.Namespace), machine, func(m *v1alpha1.Machine) error {
				m.Spec.NodeTemplateSpec = machineSet.Spec.Template.Spec.NodeTemplateSpec
				return nil
			}, true)
			if err != nil {
				return fmt.Errorf("error in updating nodeTemplateSpec to machine %q: %v", machine.Name, err)
			}
			machineList[i] = updatedMachine
			klog.V(2).Infof("Updated machine %s/%s of MachineSet %s/%s with latest nodeTemplate.", machine.Namespace, machine.Name, machineSet.Namespace, machineSet.Name)
		}
	}
	return nil
}

// syncMachinesClassKind updates all machines in the given machineList with the new classKind if required.
func (c *controller) syncMachinesClassKind(ctx context.Context, machineList []*v1alpha1.Machine, machineSet *v1alpha1.MachineSet) error {
	for i, machine := range machineList {
		// Only sync the machine that doesn't already have the matching classKind.
		if classKindOutOfSync(machineSet, machine) {
			updatedMachine, err := machineutils.PatchMachine(ctx, c.controlMachineClient.Machines(machine.Namespace), machine, func(m *v1alpha1.Machine) error {
				m.Spec.Class.Kind = machineSet.Spec.Template.Spec.Class.Kind
				return nil
			}, true)
			if err != nil {
				return fmt.Errorf("error in updating classKind to machine %q: %v", machine.Name, err)
			}
			machineList[i] = updatedMachine
			klog.V(2).Infof("Updated Machine %s/%s of MachineSet %s/%s with latest classKind.", machine.Namespace, machine.Name, machineSet.Namespace, machineSet.Name)
		}
	}
	return nil
}

// nodeTemplateOutOfSync returns true if machine's nodeTemplate is changed.
func nodeTemplateOutOfSync(machineset *v1alpha1.MachineSet, machine *v1alpha1.Machine) bool {
	machineSetNodeTemplate := machineset.Spec.Template.Spec.NodeTemplateSpec
	machineNodeTemplate := machine.Spec.NodeTemplateSpec

	return !(apiequality.Semantic.DeepEqual(machineSetNodeTemplate, machineNodeTemplate))
}

// syncMachinesConfig updates all machines in the given machineList with the new config if required.
func (c *controller) syncMachinesConfig(ctx context.Context, machineList []*v1alpha1.Machine, machineSet *v1alpha1.MachineSet) error {
	for i, machine := range machineList {
		// Ignore inactive Machines.
		if !machineutils.IsActive(machine) {
			continue
		}

		// Only sync the machine that doesn't already have the latest config.
		if configOutOfSync(machineSet, machine) {
			updatedMachine, err := machineutils.PatchMachine(ctx, c.controlMachineClient.Machines(machine.Namespace), machine, func(m *v1alpha1.Machine) error {
				m.Spec.MachineConfiguration = machineSet.Spec.Template.Spec.MachineConfiguration
				return nil
			}, true)
			if err != nil {
				return fmt.Errorf("error in updating MachineConfig to machine %q: %v", machine.Name, err)
			}
			machineList[i] = updatedMachine
			klog.V(2).Infof("Updated machine %s/%s of MachineSet %s/%s with latest config.", machine.Namespace, machine.Name, machineSet.Namespace, machineSet.Name)
		}
	}
	return nil
}

// configOutOfSync returns true if machine's config is changed.
func configOutOfSync(machineset *v1alpha1.MachineSet, machine *v1alpha1.Machine) bool {
	machineSetConfig := machineset.Spec.Template.Spec.MachineConfiguration
	machineConfig := machine.Spec.MachineConfiguration

	return !(apiequality.Semantic.DeepEqual(machineSetConfig, machineConfig))
}

// classKindOutOfSync returns true if machine's class.Kind is changed.
func classKindOutOfSync(machineset *v1alpha1.MachineSet, machine *v1alpha1.Machine) bool {
	return machineset.Spec.Template.Spec.Class.Kind != machine.Spec.Class.Kind
}

func logMachinesToDelete(machines []*v1alpha1.Machine) {
	for _, m := range machines {
		priority := m.Annotations[machineutils.MachinePriority]
		markedDeletionTime := m.Annotations[machineutils.MarkedForDeletionTime]
		if priority == "1" {
			klog.V(3).Infof("Machine %q needs to be deleted, since it has %s annotation set to 1 and %s set to %q", m.Name, machineutils.MachinePriority, machineutils.MarkedForDeletionTime, markedDeletionTime)
		} else {
			klog.V(3).Infof("Machine %q needs to be deleted", m.Name)
		}
	}
}

// filterMachinesForAutoPreservation returns 3 slice of machines
// - machines which are auto-preserved
// - machines which are candidates for auto-preservation
// - remaining machines
func (c *controller) filterMachinesForAutoPreservation(machines []*v1alpha1.Machine) ([]*v1alpha1.Machine, []*v1alpha1.Machine, []*v1alpha1.Machine) {
	var autoPreservedMachines, autoPreservationCandidates, remaining []*v1alpha1.Machine
	for _, m := range machines {
		if machineutils.IsAutoPreserved(m) {
			autoPreservedMachines = append(autoPreservedMachines, m)
		} else if c.isAutoPreservationCandidate(m) {
			autoPreservationCandidates = append(autoPreservationCandidates, m)
		} else {
			remaining = append(remaining, m)
		}
	}
	return autoPreservedMachines, autoPreservationCandidates, remaining
}

// isAutoPreservationCandidate returns true if
// - machine does not have deletion-timestamp set and
// - machine is failed and
// - either machine does not have any preservation annotation
// or has auto-preserved annotation but preserve expiry time is not set.
func (c *controller) isAutoPreservationCandidate(machine *v1alpha1.Machine) bool {
	if machine.DeletionTimestamp != nil {
		return false
	}

	if !machineutils.IsFailed(machine) {
		return false
	}

	nodeName := machine.Labels[v1alpha1.NodeLabelKey]
	if c.nodeLister != nil && nodeName != "" {
		node, err := c.nodeLister.Get(nodeName)
		if err == nil {
			if _, ok := node.Annotations[machineutils.PreserveMachineAnnotationKey]; ok {
				return false
			}
			// node exists and is not annotated for preservation; fall through to the machine's own annotations
		} else {
			klog.V(3).Infof("Unable to get the node %q from lister.", nodeName)
			if _, ok := machine.Annotations[machineutils.LastAppliedNodePreserveValueAnnotationKey]; ok {
				return false
			}
		}
	} else if _, ok := machine.Annotations[machineutils.LastAppliedNodePreserveValueAnnotationKey]; ok {
		// no backing node is available (nil lister or empty node name); honour the last-applied node preserve value if present
		return false
	}

	if _, ok := machine.Annotations[machineutils.PreserveMachineAnnotationKey]; !ok {
		return true
	}

	return machine.Annotations[machineutils.PreserveMachineAnnotationKey] == machineutils.PreserveMachineAnnotationValueAutoPreserved && machine.Status.CurrentStatus.PreserveExpiryTime == nil
}

// uniqueMachines returns the input slice with duplicates removed (by MachineKey),
// preserving the first occurrence order.
func uniqueMachines(machines []*v1alpha1.Machine) []*v1alpha1.Machine {
	seen := sets.NewString()
	out := make([]*v1alpha1.Machine, 0, len(machines))
	for _, m := range machines {
		k := MachineKey(m)
		if seen.Has(k) {
			continue
		}
		seen.Insert(k)
		out = append(out, m)
	}
	return out
}
