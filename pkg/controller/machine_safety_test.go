// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"

	machinev1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
)

var _ = Describe("machine_safety", func() {
	Describe("#checkAndFreezeOrUnfreezeMachineSets", func() {
		type setup struct {
			machineSets        []*machinev1.MachineSet
			machines           []*machinev1.Machine
			machineDeployments []*machinev1.MachineDeployment
		}
		type expect struct {
			machineSetName            string
			machineSetFreezeLabel     bool
			machineSetFrozenCondition bool
			err                       bool
		}
		type data struct {
			setup  setup
			expect expect
		}

		specTemplate := &machinev1.MachineTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: map[string]string{"key": "value"},
			},
			Spec: machinev1.MachineSpec{
				Class: machinev1.ClassSpec{
					Kind: "MachineClassTest",
					Name: "test-machine-class",
				},
			},
		}

		// createController uses SafetyUp=2, SafetyDown=1 by default; we override SafetyDown to 2
		// so both thresholds are non-consecutive, giving a natural "between" region.
		//   higherThreshold = 2*3 + 2 = 8
		//   lowerThreshold  = 8 - 2   = 6
		const (
			msName      = "machineset-0"
			msReplicas  = int32(3)
			lowerThresh = 6
			upperThresh = 8
		)

		// makeMachineSet creates a machineset with optional freeze label and/or frozen condition.
		makeMachineSet := func(name string, replicas int32, freezeLabel bool, frozenCondition bool) *machinev1.MachineSet {
			msLabels := map[string]string{"key": "value"}
			if freezeLabel {
				msLabels["freeze"] = "True"
			}
			var statusTemplate *machinev1.MachineSetStatus
			if frozenCondition {
				cond := NewMachineSetCondition(machinev1.MachineSetFrozen, machinev1.ConditionTrue, OverShootingReplicaCount, "test")
				statusTemplate = &machinev1.MachineSetStatus{
					Conditions: []machinev1.MachineSetCondition{cond},
				}
			}
			return newMachineSet(specTemplate, name, replicas, 0, statusTemplate, nil, nil, msLabels)
		}

		DescribeTable("##table",
			func(data *data) {
				stop := make(chan struct{})
				defer close(stop)

				controlMachineObjects := []runtime.Object{}
				for _, o := range data.setup.machineSets {
					controlMachineObjects = append(controlMachineObjects, o)
				}
				for _, o := range data.setup.machines {
					controlMachineObjects = append(controlMachineObjects, o)
				}
				for _, o := range data.setup.machineDeployments {
					controlMachineObjects = append(controlMachineObjects, o)
				}

				controller, trackers := createController(stop, testNamespace, controlMachineObjects, nil, nil)
				defer trackers.Stop()
				waitForCacheSync(stop, controller)
				// Override SafetyDown so lowerThreshold = higherThreshold - 2 = 6, creating a natural gap between thresholds.
				controller.safetyOptions.SafetyDown = 2

				err := controller.checkAndFreezeOrUnfreezeMachineSets(context.TODO())

				if data.expect.err {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
				}

				if data.expect.machineSetName == "" {
					return
				}

				ms, getErr := controller.controlMachineClient.MachineSets(testNamespace).Get(
					context.TODO(), data.expect.machineSetName, metav1.GetOptions{},
				)
				Expect(getErr).ToNot(HaveOccurred())
				Expect(ms.Labels["freeze"] == "True").To(Equal(data.expect.machineSetFreezeLabel), "freeze label mismatch")
				Expect(GetCondition(&ms.Status, machinev1.MachineSetFrozen) != nil).To(Equal(data.expect.machineSetFrozenCondition), "frozen condition mismatch")
			},

			Entry("no machineSets - returns nil and does nothing", &data{
				setup:  setup{},
				expect: expect{err: false},
			}),

			// --- no freeze state, count within safe range: neither branch triggers ---

			Entry("machines below lowerThreshold, not frozen - no action", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh-2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines at lowerThreshold, not frozen - no action", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines strictly between lowerThreshold and higherThreshold, not frozen - no action", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh-1, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			// --- freeze triggered: count >= higherThreshold and freeze label absent ---

			Entry("machines at higherThreshold, not frozen - freezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines at higherThreshold, frozen by condition only - freeze fires and adds missing label", func() *data {
				// The freeze branch checks only label != "True". A condition-only frozen MS has no
				// freeze label, so the branch fires and repairs the state by adding the label.
				ms := makeMachineSet(msName, msReplicas, false, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines above higherThreshold, not frozen - freezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh+2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines above higherThreshold, frozen by condition only - freeze fires and adds missing label", func() *data {
				// The freeze branch checks only label != "True". A condition-only frozen MS has no
				// freeze label, so the branch fires and repairs the state by adding the label.
				ms := makeMachineSet(msName, msReplicas, false, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh+2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			// --- already frozen, count above lowerThreshold: neither branch triggers ---

			Entry("machines strictly between lowerThreshold and higherThreshold, frozen - no action (stays frozen)", func() *data {
				// lowerThresh=6, upperThresh=8: 7 is strictly between, so neither freeze nor unfreeze is triggered.
				ms := makeMachineSet(msName, msReplicas, true, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh-1, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines at higherThreshold, already frozen by label only - no action", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines at higherThreshold, frozen by label and condition - no action (stays frozen)", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines above higherThreshold, already frozen by label only - no action", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh+2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines above higherThreshold, already frozen by label and condition - no action (stays frozen)", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(upperThresh+2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			// --- unfreeze triggered: count <= lowerThreshold and frozen by label or condition ---

			Entry("machines at lowerThreshold, frozen by label only - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines at lowerThreshold, frozen by condition only - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines at lowerThreshold, frozen by label and condition - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines below lowerThreshold, frozen by label only - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh-2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines below lowerThreshold, frozen by condition only - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh-2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines below lowerThreshold, frozen by label and condition - unfreezes machineset", func() *data {
				ms := makeMachineSet(msName, msReplicas, true, true)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachinesFromMachineSet(lowerThresh-2, ms, &machinev1.MachineStatus{}, nil, nil),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			// --- MachineDeployment threshold override ---

			Entry("machineset backed by MachineDeployment uses deployment-based threshold", func() *data {
				// Without MachineDeployment: higherThreshold = 2*3+2 = 8 (would NOT freeze at 6 machines)
				// With MachineDeployment (Replicas=3, maxSurge=1): higherThreshold = 3+1+2 = 6 (DOES freeze at 6 machines)
				ms := makeMachineSet(msName, msReplicas, false, false)
				md := newMachineDeployment(specTemplate, msReplicas, 0, 1, 1, nil, nil, nil, nil)
				return &data{
					setup: setup{
						machineSets:        []*machinev1.MachineSet{ms},
						machines:           newMachinesFromMachineSet(6, ms, &machinev1.MachineStatus{}, nil, nil),
						machineDeployments: []*machinev1.MachineDeployment{md},
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     true,
						machineSetFrozenCondition: true,
					},
				}
			}()),

			Entry("machines with matching labels but no owner ref are not counted (no freeze)", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachines(upperThresh, specTemplate, &machinev1.MachineStatus{}, nil, nil, map[string]string{"key": "value"}),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines with owner ref Controller=nil are not counted (no freeze)", func() *data {
				// GetControllerOf requires Controller != nil && *Controller == true; a nil Controller is ignored.
				ms := makeMachineSet(msName, msReplicas, false, false)
				nonControllerRef := &metav1.OwnerReference{
					APIVersion:         ms.TypeMeta.APIVersion,
					Kind:               ms.TypeMeta.Kind,
					Name:               ms.Name,
					UID:                ms.UID,
					BlockOwnerDeletion: ptr.To(true),
					Controller:         nil,
				}
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachines(upperThresh, specTemplate, &machinev1.MachineStatus{}, nonControllerRef, nil, map[string]string{"key": "value"}),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines with owner ref Controller=false are not counted (no freeze)", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				nonControllerRef := &metav1.OwnerReference{
					APIVersion:         ms.TypeMeta.APIVersion,
					Kind:               ms.TypeMeta.Kind,
					Name:               ms.Name,
					UID:                ms.UID,
					BlockOwnerDeletion: ptr.To(true),
					Controller:         ptr.To(false),
				}
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachines(upperThresh, specTemplate, &machinev1.MachineStatus{}, nonControllerRef, nil, map[string]string{"key": "value"}),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines with controller ref to a different MachineSet UID are not counted (no freeze)", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				differentUID := &metav1.OwnerReference{
					APIVersion:         ms.TypeMeta.APIVersion,
					Kind:               ms.TypeMeta.Kind,
					Name:               ms.Name,
					UID:                "other-machineset-uid",
					BlockOwnerDeletion: ptr.To(true),
					Controller:         ptr.To(true),
				}
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachines(upperThresh, specTemplate, &machinev1.MachineStatus{}, differentUID, nil, map[string]string{"key": "value"}),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),

			Entry("machines with controller ref to MachineSet but non-matching labels are not counted (no freeze)", func() *data {
				ms := makeMachineSet(msName, msReplicas, false, false)
				ownerRef := &metav1.OwnerReference{
					APIVersion:         ms.TypeMeta.APIVersion,
					Kind:               ms.TypeMeta.Kind,
					Name:               ms.Name,
					UID:                ms.UID,
					BlockOwnerDeletion: ptr.To(true),
					Controller:         ptr.To(true),
				}
				return &data{
					setup: setup{
						machineSets: []*machinev1.MachineSet{ms},
						machines:    newMachines(upperThresh, specTemplate, &machinev1.MachineStatus{}, ownerRef, nil, map[string]string{"other": "labels"}),
					},
					expect: expect{
						machineSetName:            msName,
						machineSetFreezeLabel:     false,
						machineSetFrozenCondition: false,
					},
				}
			}()),
		)
	})
})
