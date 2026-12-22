// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	machineapi "github.com/gardener/machine-controller-manager/pkg/apis/machine"
	"github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/gardener/machine-controller-manager/pkg/apis/machine/validation"
	fakemachineapi "github.com/gardener/machine-controller-manager/pkg/client/clientset/versioned/typed/machine/v1alpha1/fake"
	customfake "github.com/gardener/machine-controller-manager/pkg/fakeclient"
	annotationsutils "github.com/gardener/machine-controller-manager/pkg/util/annotations"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/driver"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/machinecodes/codes"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/machinecodes/status"
	"github.com/gardener/machine-controller-manager/pkg/util/provider/machineutils"
	taintutils "github.com/gardener/machine-controller-manager/pkg/util/taints"
	"github.com/gardener/machine-controller-manager/pkg/util/worker"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"
)

const (
	testNamespace          = "test"
	terminationHookOwner   = "my-controller"
	terminationHookPurpose = "my-purpose"
)

var _ = Describe("machine", func() {
	var (
		fakeMachineClient *fakemachineapi.FakeMachineV1alpha1
		c                 *controller
		testMachine       v1alpha1.Machine
		testNode          corev1.Node
	)

	Describe("#isHealthy", func() {
		BeforeEach(func() {
			fakeMachineClient = &fakemachineapi.FakeMachineV1alpha1{
				Fake: &k8stesting.Fake{},
			}
			c = &controller{
				controlMachineClient: fakeMachineClient,
				nodeConditions:       "ReadonlyFilesystem,KernelDeadlock,DiskPressure,NetworkUnavailable",
			}
			testMachine = v1alpha1.Machine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "testmachine",
					Namespace: testNamespace,
				},
				Status: v1alpha1.MachineStatus{
					Conditions: []corev1.NodeCondition{
						{
							Type:   corev1.NodeDiskPressure,
							Status: corev1.ConditionFalse,
						},
						{
							Type:   corev1.NodeMemoryPressure,
							Status: corev1.ConditionFalse,
						},
						{
							Type:   corev1.NodeNetworkUnavailable,
							Status: corev1.ConditionFalse,
						},
						{
							Type:   corev1.NodeReady,
							Status: corev1.ConditionTrue,
						},
					},
				},
			}
		})

		DescribeTable("Checking health of the machine",
			func(conditionType corev1.NodeConditionType, conditionStatus corev1.ConditionStatus, expected bool) {
				for i, condition := range testMachine.Status.Conditions {
					if condition.Type == conditionType {
						testMachine.Status.Conditions[i].Status = conditionStatus
						break
					}
				}
				Expect(c.isHealthy(&testMachine)).Should(BeIdenticalTo(expected))
			},
			Entry("with NodeReady is True", corev1.NodeReady, corev1.ConditionTrue, true),
			Entry("with NodeReady is False", corev1.NodeReady, corev1.ConditionFalse, false),
			Entry("with NodeReady is Unknown", corev1.NodeReady, corev1.ConditionUnknown, false),

			Entry("with NodeDiskPressure is True", corev1.NodeDiskPressure, corev1.ConditionTrue, false),
			Entry("with NodeDiskPressure is False", corev1.NodeDiskPressure, corev1.ConditionFalse, true),
			Entry("with NodeDiskPressure is Unknown", corev1.NodeDiskPressure, corev1.ConditionUnknown, false),

			Entry("with NodeMemoryPressure is True", corev1.NodeMemoryPressure, corev1.ConditionTrue, true),
			Entry("with NodeMemoryPressure is False", corev1.NodeMemoryPressure, corev1.ConditionFalse, true),
			Entry("with NodeMemoryPressure is Unknown", corev1.NodeMemoryPressure, corev1.ConditionUnknown, true),

			Entry("with NodeNetworkUnavailable is True", corev1.NodeNetworkUnavailable, corev1.ConditionTrue, false),
			Entry("with NodeNetworkUnavailable is False", corev1.NodeNetworkUnavailable, corev1.ConditionFalse, true),
			Entry("with NodeNetworkUnavailable is Unknown", corev1.NodeNetworkUnavailable, corev1.ConditionUnknown, false),

			Entry("with NodeReady is True", corev1.NodeReady, corev1.ConditionTrue, true),
			Entry("with NodeReady is False", corev1.NodeReady, corev1.ConditionFalse, false),
			Entry("with NodeReady is Unknown", corev1.NodeReady, corev1.ConditionUnknown, false),
		)
	})

	Describe("#criticalComponentsNotReadyTaintPresent", func() {
		BeforeEach(func() {
			c = &controller{
				controlMachineClient: fakeMachineClient,
				nodeConditions:       "ReadonlyFilesystem,KernelDeadlock,DiskPressure,NetworkUnavailable",
			}
			testNode = corev1.Node{
				ObjectMeta: metav1.ObjectMeta{
					Name: "testnode",
				},
				Spec: corev1.NodeSpec{
					Taints: []corev1.Taint{},
				},
			}
		})

		DescribeTable("Checking readiness of the node",
			func(nodeTaints []corev1.Taint, expected bool) {
				testNode.Spec.Taints = nodeTaints
				Expect(criticalComponentsNotReadyTaintPresent(&testNode)).Should(BeIdenticalTo(expected))
			},
			Entry("with no taints is False", nil, false),
			Entry("with empty taints is False", []corev1.Taint{}, false),
			Entry("with unrelated taints is False", []corev1.Taint{{Key: "unrelated", Effect: corev1.TaintEffectNoSchedule}}, false),
			Entry("with critical-components-not-ready taint is True", []corev1.Taint{{Key: "node.gardener.cloud/critical-components-not-ready", Effect: corev1.TaintEffectNoSchedule}}, true),
		)
	})

	Describe("addedInPlaceUpdateLabels", func() {
		type testCase struct {
			oldNode  *corev1.Node
			node     *corev1.Node
			expected bool
		}

		DescribeTable("##table",
			func(tc testCase) {
				result := inPlaceUpdateLabelsChanged(tc.oldNode, tc.node)
				Expect(result).To(Equal(tc.expected))
			},
			Entry("both nodes are nil", testCase{
				oldNode:  nil,
				node:     nil,
				expected: false,
			}),
			Entry("oldNode is nil", testCase{
				oldNode:  nil,
				node:     &corev1.Node{},
				expected: false,
			}),
			Entry("node is nil", testCase{
				oldNode:  &corev1.Node{},
				node:     nil,
				expected: false,
			}),
			Entry("no labels added or changed", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"someLabel": "someValue"}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"someLabel": "someValue"}}},
				expected: false,
			}),
			Entry("LabelKeyNodeCandidateForUpdate added", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeCandidateForUpdate: "true"}}},
				expected: true,
			}),
			Entry("LabelKeyNodeSelectedForUpdate added", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeSelectedForUpdate: "true"}}},
				expected: true,
			}),
			Entry("LabelKeyNodeUpdateResult added", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeUpdateResult: "success"}}},
				expected: true,
			}),
			Entry("LabelKeyNodeUpdateResult changed", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeUpdateResult: "failure"}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeUpdateResult: "success"}}},
				expected: true,
			}),
			Entry("LabelKeyNodeUpdateResult unchanged", testCase{
				oldNode:  &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeUpdateResult: "success"}}},
				node:     &corev1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{v1alpha1.LabelKeyNodeUpdateResult: "success"}}},
				expected: false,
			}),
		)
	})

	Describe("#ValidateMachine", func() {
		type data struct {
			action machineapi.Machine
			expect field.ErrorList
		}
		DescribeTable("#happy path",
			func(data *data) {
				errList := validation.ValidateMachine(&data.action)
				Expect(errList).To(Equal(data.expect))
			},
			Entry("aws", &data{
				action: machineapi.Machine{
					Spec: machineapi.MachineSpec{
						Class: machineapi.ClassSpec{
							Kind: "MachineClass",
							Name: "aws",
						},
					},
				},
				expect: field.ErrorList{},
			}),
		)
		DescribeTable("#machine validation fails with no class name",
			func(data *data) {
				errList := validation.ValidateMachine(&data.action)
				Expect(errList).To(Equal(data.expect))
			},
			Entry("aws", &data{
				action: machineapi.Machine{
					Spec: machineapi.MachineSpec{
						Class: machineapi.ClassSpec{
							Kind: "MachineClass",
							Name: "",
						},
					},
				},
				expect: field.ErrorList{
					{
						Type:     "FieldValueRequired",
						Field:    "spec.class.name",
						BadValue: "",
						Detail:   "Name is required",
					},
				},
			}),
		)
	})

	Describe("#ValidateMachineClass", func() {
		type setup struct {
			machineClass []*v1alpha1.MachineClass
			secrets      []*corev1.Secret
		}
		type expect struct {
			machineClass any
			secretData   map[string][]byte
			err          bool
		}
		type data struct {
			setup  setup
			action *v1alpha1.ClassSpec
			expect expect
		}

		objMeta := &metav1.ObjectMeta{
			GenerateName: "class",
			Namespace:    testNamespace,
			Finalizers:   []string{MCMFinalizerName},
		}

		objMetaWithoutFinalizer := &metav1.ObjectMeta{
			GenerateName: "class",
			Namespace:    testNamespace,
		}

		DescribeTable("##table",
			func(data *data) {
				stop := make(chan struct{})
				defer close(stop)

				controlObjects := []runtime.Object{}
				for _, machineClass := range data.setup.machineClass {
					controlObjects = append(controlObjects, machineClass)
				}

				coreObjects := []runtime.Object{}
				for _, o := range data.setup.secrets {
					coreObjects = append(coreObjects, o)
				}

				controller, trackers := createController(stop, objMeta.Namespace, controlObjects, coreObjects, nil, nil, false)
				defer trackers.Stop()

				waitForCacheSync(stop, controller)
				machineClass, secretData, _, err := controller.ValidateMachineClass(context.TODO(), data.action)

				if data.expect.machineClass == nil {
					Expect(machineClass).To(BeNil())
				} else {
					Expect(machineClass).To(Equal(data.expect.machineClass))
				}
				if data.expect.secretData == nil {
					Expect(secretData).To(BeNil())
				} else {
					Expect(secretData).To(Equal(data.expect.secretData))
				}
				if !data.expect.err {
					Expect(err).To(BeNil())
				} else {
					Expect(err).To(HaveOccurred())
				}
			},
			Entry("non-existing machine class", &data{
				setup: setup{
					machineClass: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
				},
				action: &v1alpha1.ClassSpec{
					Kind: "MachineClass",
					Name: "non-existing",
				},
				expect: expect{
					err: true,
				},
			}),
			Entry("non-existing secret", &data{
				setup: setup{
					secrets: []*corev1.Secret{},
					machineClass: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
				},
				action: &v1alpha1.ClassSpec{
					Kind: "MachineClass",
					Name: "class-0",
				},
				expect: expect{
					machineClass: &v1alpha1.MachineClass{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						SecretRef:  newSecretReference(objMeta, 0),
					},
					err: false, //TODO Why? Create issue
				},
			}),
			Entry("valid machineClass", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"foo": []byte("bar")},
						},
					},
					machineClass: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
				},
				action: &v1alpha1.ClassSpec{
					Kind: "MachineClass",
					Name: "class-0",
				},
				expect: expect{
					machineClass: &v1alpha1.MachineClass{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						SecretRef:  newSecretReference(objMeta, 0),
					},
					secretData: map[string][]byte{"foo": []byte("bar")},
					err:        false,
				},
			}),
			Entry("machineClass without Finalizer", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"foo": []byte("bar")},
						},
					},
					machineClass: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMetaWithoutFinalizer, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
				},
				action: &v1alpha1.ClassSpec{
					Kind: "MachineClass",
					Name: "class-0",
				},
				expect: expect{
					err: true,
				},
			}),
		)
	})

	Describe("#triggerCreationFlow", func() {
		type setup struct {
			machineClasses         []*v1alpha1.MachineClass
			machines               []*v1alpha1.Machine
			secrets                []*corev1.Secret
			nodes                  []*corev1.Node
			fakeResourceActions    *customfake.ResourceActions
			noTargetCluster        bool
			resourceExhaustedRetry machineutils.RetryPeriod
		}
		type action struct {
			machine    string
			fakeDriver *driver.FakeDriver
		}
		type expect struct {
			machine *v1alpha1.Machine
			err     error
			retry   machineutils.RetryPeriod
		}
		type data struct {
			setup  setup
			action action
			expect expect
		}
		objMeta := &metav1.ObjectMeta{
			GenerateName: "machine",
			Namespace:    "test",
		}
		DescribeTable("##table",
			func(data *data) {
				stop := make(chan struct{})
				defer close(stop)

				machineObjects := []runtime.Object{}
				for _, o := range data.setup.machineClasses {
					machineObjects = append(machineObjects, o)
				}
				for _, o := range data.setup.machines {
					machineObjects = append(machineObjects, o)
				}

				controlCoreObjects := []runtime.Object{}
				for _, o := range data.setup.secrets {
					controlCoreObjects = append(controlCoreObjects, o)
				}

				targetCoreObjects := []runtime.Object{}
				for _, o := range data.setup.nodes {
					targetCoreObjects = append(targetCoreObjects, o)
				}

				fakedriver := driver.NewFakeDriver(
					data.action.fakeDriver.VMExists,
					data.action.fakeDriver.ProviderID,
					data.action.fakeDriver.NodeName,
					data.action.fakeDriver.LastKnownState,
					data.action.fakeDriver.Addresses,
					data.action.fakeDriver.Err,
					nil,
				)

				controller, trackers := createController(stop, objMeta.Namespace, machineObjects, controlCoreObjects, targetCoreObjects, fakedriver, data.setup.noTargetCluster)

				defer trackers.Stop()

				waitForCacheSync(stop, controller)

				if data.setup.resourceExhaustedRetry != 0 {
					controller.resourceExhaustedRetry = data.setup.resourceExhaustedRetry
				}

				action := data.action
				machine, err := controller.controlMachineClient.Machines(objMeta.Namespace).Get(context.TODO(), action.machine, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				machineClass, err := controller.controlMachineClient.MachineClasses(objMeta.Namespace).Get(context.TODO(), machine.Spec.Class.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				secret, err := controller.controlCoreClient.CoreV1().Secrets(objMeta.Namespace).Get(context.TODO(), machineClass.SecretRef.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				retry, err := controller.triggerCreationFlow(
					context.TODO(),
					&driver.CreateMachineRequest{
						Machine:      machine,
						MachineClass: machineClass,
						Secret:       secret,
					},
				)

				if data.expect.err != nil || err != nil {
					Expect(err).To(HaveOccurred())
					Expect(err).To(Equal(data.expect.err))
				}

				actual, err := controller.controlMachineClient.Machines(machine.Namespace).Get(context.TODO(), machine.Name, metav1.GetOptions{})
				Expect(err).To(BeNil())
				Expect(actual.Spec.ProviderID).To(Equal(data.expect.machine.Spec.ProviderID))
				Expect(actual.Finalizers).To(Equal(data.expect.machine.Finalizers))
				Expect(retry).To(Equal(data.expect.retry))
				Expect(actual.Status.CurrentStatus.Phase).To(Equal(data.expect.machine.Status.CurrentStatus.Phase))
				Expect(actual.Status.Addresses).To(Equal(data.expect.machine.Status.Addresses))

				if data.expect.machine.Labels == nil {
					Expect(actual.Labels).To(BeNil())
				} else {
					Expect(actual.Labels).To(Equal(data.expect.machine.Labels))
				}
				if data.expect.machine.Status.LastOperation.ErrorCode != "" {
					Expect(actual.Status.LastOperation.ErrorCode).To(Equal(data.expect.machine.Status.LastOperation.ErrorCode))
				} else {
					Expect(actual.Status.LastOperation.ErrorCode).To(Equal(""))
				}
				if data.expect.machine.Status.LastOperation.Description != "" {
					Expect(actual.Status.LastOperation.Description).To(Equal(data.expect.machine.Status.LastOperation.Description))
				}
			},

			Entry("Machine creation succeeds with object UPDATE", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   false,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
							ProviderID: "fakeID",
						},
					}, &v1alpha1.MachineStatus{
						Addresses: []corev1.NodeAddress{{
							Type:    corev1.NodeHostName,
							Address: "fakeNode-0",
						}},
					}, nil, nil, map[string]string{v1alpha1.NodeLabelKey: "fakeNode-0"}, true, metav1.Now()),
					err:   fmt.Errorf("machine creation in process. Machine initialization (if required) is successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("Machine creation succeeds with status UPDATE", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						nil,
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachinePending,
							},
							Addresses: []corev1.NodeAddress{{
								Type:    corev1.NodeHostName,
								Address: "fakeNode-0",
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
					err:   fmt.Errorf("machine creation in process. Machine/Status UPDATE successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("Machine creation has already succeeded, so no update", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachinePending,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "VM created on cloud provider. Waiting for node registration",
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachinePending,

								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "VM created on cloud provider. Waiting for node registration",
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
					err:   nil,
					retry: machineutils.LongRetry,
				},
			}),
			Entry("Machine creation fails with CrashLoopBackOff due to Internal error", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists: false,
						Err:      status.Error(codes.Internal, "Provider is returning error on create call"),
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineCrashLoopBackOff,
						},
						LastOperation: v1alpha1.LastOperation{
							ErrorCode: codes.Internal.String(),
						},
					}, nil, nil, nil, true, metav1.Now()),
					err:   status.Error(codes.Internal, "Provider is returning error on create call"),
					retry: machineutils.MediumRetry,
				},
			}),
			Entry("Machine creation fails with CrashLoopBackOff due to resource exhaustion", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists: false,
						Err:      status.Error(codes.ResourceExhausted, "Provider does not have capacity to create VM"),
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineCrashLoopBackOff,
						},
						LastOperation: v1alpha1.LastOperation{
							ErrorCode: codes.ResourceExhausted.String(),
						},
					}, nil, nil, nil, true, metav1.Now()),
					err:   status.Error(codes.ResourceExhausted, "Provider does not have capacity to create VM"),
					retry: machineutils.LongRetry,
				},
			}),
			Entry("Machine creation fails with CrashLoopBackOff due to resource exhaustion with configured retry period", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
					resourceExhaustedRetry: machineutils.RetryPeriod(9 * time.Minute),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists: false,
						Err:      status.Error(codes.ResourceExhausted, "Provider does not have capacity to create VM"),
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineCrashLoopBackOff,
						},
						LastOperation: v1alpha1.LastOperation{
							ErrorCode: codes.ResourceExhausted.String(),
						},
					}, nil, nil, nil, true, metav1.Now()),
					err:   status.Error(codes.ResourceExhausted, "Provider does not have capacity to create VM"),
					retry: machineutils.RetryPeriod(9 * time.Minute),
				},
			}),
			Entry("Machine creation fails with Failure due to timeout", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.NewTime(metav1.Now().Add(-time.Hour))),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists: false,
						Err:      status.Error(codes.Internal, "Provider is returning error on create call"),
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineFailed,
						},
						LastOperation: v1alpha1.LastOperation{
							ErrorCode: codes.Internal.String(),
						},
					}, nil, nil, nil, true, metav1.NewTime(metav1.Now().Add(-time.Hour))),
					err:   status.Error(codes.Internal, "Provider is returning error on create call"),
					retry: machineutils.MediumRetry,
				},
			}),
			Entry("Machine creation fails with Failure due to VM using stale node obj (case is for Provider AWS only)", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeNode-0",
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   false,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineFailed,
						},
					}, nil, nil, nil, true, metav1.Now()),
					err:   nil,
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("CLBF machine turns to Pending if VM is present", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachineCrashLoopBackOff,
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachinePending,
							},
							Addresses: []corev1.NodeAddress{{
								Type:    corev1.NodeHostName,
								Address: "fakeNode-0",
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
					err:   fmt.Errorf("machine creation in process. Machine/Status UPDATE successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("Machine initialization failed due to VM instance initialization error", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeNode-0",
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        status.Error(codes.Uninitialized, "VM instance could not be initialized"),
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machineClass",
							},
							ProviderID: "fakeID",
						},
					}, &v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase: v1alpha1.MachineCrashLoopBackOff,
						},
						LastOperation: v1alpha1.LastOperation{
							Description: fmt.Sprintf("Provider error: %s %s", codes.Uninitialized.Description(), machineutils.InstanceInitialization),
							ErrorCode:   codes.Uninitialized.String(),
							State:       v1alpha1.MachineStateFailed,
							Type:        v1alpha1.MachineOperationCreate,
						},
					}, nil, nil, map[string]string{v1alpha1.NodeLabelKey: "fakeNode-0"}, true, metav1.Now()),
					err:   status.Error(codes.Uninitialized, "VM instance could not be initialized"),
					retry: machineutils.ShortRetry,
				},
			}),
			/*
				Entry("Machine creation success even on temporary APIServer disruption", &data{
					setup: setup{
						secrets: []*corev1.Secret{
							{
								ObjectMeta: *newObjectMeta(objMeta, 0),
							},
						},
						aws: []*v1alpha1.MachineClass{
							{
								ObjectMeta: *newObjectMeta(objMeta, 0),
								SecretRef:  newSecretReference(objMeta, 0),
							},
						},
						machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "AWSMachineClass",
									Name: "machine-0",
								},
							},
						}, nil, nil, nil, nil),
						fakeResourceActions: &customfake.ResourceActions{
							Machine: customfake.Actions{
								Get: "Failed to GET machine",
							},
						},
					},
					action: action{
						machine:        "machine-0",
						fakeProviderID: "fakeID-0",
						fakeNodeName:   "fakeNode-0",
						fakeError:      nil,
					},
					expect: expect{
						machine: newMachine(&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "AWSMachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						}, &v1alpha1.MachineStatus{
							Node: "fakeNode",
							//TODO conditions
						}, nil, nil, nil),
						err: false,
					},
				}),
			*/
			Entry("without target cluster: machine creation and initialization succeeds", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   false,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Addresses: []corev1.NodeAddress{{
							Type:    corev1.NodeInternalIP,
							Address: "10.0.0.1",
						}},
						Err: nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machineClass",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							Addresses: []corev1.NodeAddress{
								{
									Type:    corev1.NodeHostName,
									Address: "fakeNode-0",
								},
								{
									Type:    corev1.NodeInternalIP,
									Address: "10.0.0.1",
								},
							},
						},
						nil, nil, map[string]string{}, true, metav1.Now(),
					),
					err:   fmt.Errorf("machine creation in process. Machine initialization (if required) is successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("without target cluster: machine transitions to Available", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						nil,
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachineAvailable,
							},
							LastOperation: v1alpha1.LastOperation{
								State:       v1alpha1.MachineStateSuccessful,
								Description: "Created machine on cloud provider",
							},
							Addresses: []corev1.NodeAddress{{
								Type:    corev1.NodeHostName,
								Address: "fakeNode-0",
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{}, // expect empty labels – no node label
						true,
						metav1.Now(),
					),
					err:   fmt.Errorf("machine creation in process. Machine/Status UPDATE successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("without target cluster: Machine is already Available, so no update", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineAvailable,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Created machine on cloud provider",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
							Addresses: []corev1.NodeAddress{{
								Type:    corev1.NodeHostName,
								Address: "fakeNode-0",
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase: v1alpha1.MachineAvailable,

								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Created machine on cloud provider",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
							Addresses: []corev1.NodeAddress{{
								Type:    corev1.NodeHostName,
								Address: "fakeNode-0",
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{},
						true,
						metav1.Now(),
					),
					err:   nil,
					retry: machineutils.LongRetry,
				},
			}),
		)
	})

	Describe("#triggerDeletionFlow", func() {
		type setup struct {
			secrets             []*corev1.Secret
			machineClasses      []*v1alpha1.MachineClass
			machines            []*v1alpha1.Machine
			nodes               []*corev1.Node
			fakeResourceActions *customfake.ResourceActions
			noTargetCluster     bool
		}
		type action struct {
			machine                 string
			forceDeleteLabelPresent bool
			fakeMachineStatus       *v1alpha1.MachineStatus
			fakeDriver              *driver.FakeDriver
		}
		type expect struct {
			machine                       *v1alpha1.Machine
			err                           error
			nodeTerminationConditionIsSet bool
			nodeDeleted                   bool
			retry                         machineutils.RetryPeriod
		}
		type data struct {
			setup  setup
			action action
			expect expect
		}
		objMeta := &metav1.ObjectMeta{
			GenerateName:      "machine",
			Namespace:         "test",
			CreationTimestamp: metav1.Now(),
		}
		DescribeTable("##table",
			func(data *data) {
				stop := make(chan struct{})
				defer close(stop)

				machineObjects := []runtime.Object{}
				for _, o := range data.setup.machineClasses {
					machineObjects = append(machineObjects, o)
				}
				for _, o := range data.setup.machines {
					machineObjects = append(machineObjects, o)
				}

				controlCoreObjects := []runtime.Object{}
				targetCoreObjects := []runtime.Object{}

				for _, o := range data.setup.secrets {
					controlCoreObjects = append(controlCoreObjects, o)
				}
				for _, o := range data.setup.nodes {
					targetCoreObjects = append(targetCoreObjects, o)
				}

				fakeDriver := driver.NewFakeDriver(
					data.action.fakeDriver.VMExists,
					data.action.fakeDriver.ProviderID,
					data.action.fakeDriver.NodeName,
					data.action.fakeDriver.LastKnownState,
					data.action.fakeDriver.Addresses,
					data.action.fakeDriver.Err,
					nil,
				)

				controller, trackers := createController(stop, objMeta.Namespace, machineObjects, controlCoreObjects, targetCoreObjects, fakeDriver, data.setup.noTargetCluster)

				defer trackers.Stop()
				waitForCacheSync(stop, controller)

				action := data.action
				machine, err := controller.controlMachineClient.Machines(objMeta.Namespace).Get(context.TODO(), action.machine, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				machineClass, err := controller.controlMachineClient.MachineClasses(objMeta.Namespace).Get(context.TODO(), machine.Spec.Class.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				secret, err := controller.controlCoreClient.CoreV1().Secrets(objMeta.Namespace).Get(context.TODO(), machineClass.SecretRef.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				if data.setup.fakeResourceActions != nil {
					_ = trackers.TargetCore.SetFakeResourceActions(data.setup.fakeResourceActions, math.MaxInt32)
				}

				// Deletion of machine is triggered
				retry, err := controller.triggerDeletionFlow(context.TODO(), &driver.DeleteMachineRequest{
					Machine:      machine,
					MachineClass: machineClass,
					Secret:       secret,
				})
				if err != nil || data.expect.err != nil {
					Expect(err).To(Equal(data.expect.err))
				}
				Expect(retry).To(Equal(data.expect.retry))

				machine, err = controller.controlMachineClient.Machines(objMeta.Namespace).Get(context.TODO(), action.machine, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())
				Expect(machine.Spec).To(Equal(data.expect.machine.Spec))
				Expect(machine.Status.CurrentStatus.Phase).To(Equal(data.expect.machine.Status.CurrentStatus.Phase))
				Expect(machine.Status.LastOperation.State).To(Equal(data.expect.machine.Status.LastOperation.State))
				Expect(machine.Status.LastOperation.Type).To(Equal(data.expect.machine.Status.LastOperation.Type))
				Expect(machine.Status.LastOperation.Description).To(Equal(data.expect.machine.Status.LastOperation.Description))
				Expect(machine.Finalizers).To(Equal(data.expect.machine.Finalizers))

				if expectedCondition := machineutils.GetMachineCondition(data.expect.machine, v1alpha1.ConditionInstanceDeletionSuspended); expectedCondition != nil {
					actualCondition := machineutils.GetMachineCondition(machine, v1alpha1.ConditionInstanceDeletionSuspended)
					Expect(actualCondition).ToNot(BeNil())
					Expect(actualCondition.Type).To(Equal(expectedCondition.Type))
					Expect(actualCondition.Status).To(Equal(expectedCondition.Status))
					Expect(actualCondition.Message).To(Equal(expectedCondition.Message))
					Expect(actualCondition.Reason).To(Equal(expectedCondition.Reason))
				}

				if _, suspended := annotationsutils.IsInstanceDeletionSuspended(machine); suspended {
					actualCondition := machineutils.GetMachineCondition(machine, v1alpha1.ConditionInstanceDeletionSuspended)
					Expect(actualCondition).ToNot(BeNil())
					Expect(actualCondition.Type).To(Equal(v1alpha1.ConditionInstanceDeletionSuspended))
					Expect(actualCondition.Status).To(Equal(corev1.ConditionTrue))
					Expect(actualCondition.Message).To(Equal(fmt.Sprintf("Instance Deletion suspended by %s for %s.", terminationHookOwner, terminationHookPurpose)))
					Expect(actualCondition.Reason).To(Equal(v1alpha1.InstanceDeletionSuspended))
				}

				if data.expect.nodeDeleted {
					_, nodeErr := controller.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), machine.Labels[v1alpha1.NodeLabelKey], metav1.GetOptions{})
					Expect(nodeErr).To(HaveOccurred())
				}
				if data.expect.nodeTerminationConditionIsSet {
					node, nodeErr := controller.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), machine.Labels[v1alpha1.NodeLabelKey], metav1.GetOptions{})
					Expect(nodeErr).To(Not(HaveOccurred()))
					Expect(len(node.Status.Conditions)).To(Equal(1))
					Expect(node.Status.Conditions[0].Type).To(Equal(machineutils.NodeTerminationCondition))
					Expect(node.Status.Conditions[0].Status).To(Equal(corev1.ConditionTrue))
				}

			},
			Entry("Do not process machine deletion for object without finalizer", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineRunning,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Machine machine-0 successfully joined the cluster",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						false,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Machine \"machine-0\" is missing finalizers. Deletion cannot proceed"),
					retry: machineutils.LongRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineRunning,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Machine machine-0 successfully joined the cluster",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						false,
						metav1.Now(),
					),
				},
			}),
			Entry("Change machine phase to termination successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineRunning,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Machine machine-0 successfully joined the cluster",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Machine deletion in process. Phase set to termination"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.GetVMStatus,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Checking existance of VM at provider successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.GetVMStatus,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("machine deletion in process. VM with matching ID found"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain machine successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeNode-0",
						},
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeNode-0",
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:                           fmt.Errorf("Drain successful. %s", machineutils.InitiateVMDeletion),
					retry:                         machineutils.ShortRetry,
					nodeTerminationConditionIsSet: true,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain skipping as nodeName is not valid", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionUnknown,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Skipping drain as nodeName is not a valid one for machine. Initiate VM deletion"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Skipping drain as nodeName is not a valid one for machine. Initiate VM deletion",
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Force Drain as machine is NotReady for a long time (5 minutes)", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionUnknown,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("%s", fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments)),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Force Drain as machine is in ReadonlyFilesystem for a long time (5 minutes)", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               "ReadonlyFilesystem",
									Status:             corev1.ConditionTrue,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("%s", fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments)),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Force Drain as machine is NotReady for a long time(5 min) ,also ReadonlyFilesystem is true for a long time (5 minutes)", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               "ReadonlyFilesystem",
									Status:             corev1.ConditionTrue,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionFalse,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("%s", fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments)),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("No Drain skipping as ReadonlyFilesystem is true for a short time(<5min)", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               "ReadonlyFilesystem",
									Status:             corev1.ConditionTrue,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-2 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Drain successful. %s", machineutils.InitiateVMDeletion),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("No Drain skipping as ReadonlyFilesystem is false", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               "ReadonlyFilesystem",
									Status:             corev1.ConditionFalse,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Drain successful. %s", machineutils.InitiateVMDeletion),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Force Drain when live node is NotReady for over 5 minutes despite stale Ready machine condition", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
							Status: corev1.NodeStatus{
								Conditions: []corev1.NodeCondition{
									{
										Type:               corev1.NodeReady,
										Status:             corev1.ConditionFalse,
										LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
									},
								},
							},
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionTrue,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-10 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Force Drain when live node is in ReadonlyFilesystem for over 5 minutes despite stale healthy machine condition", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
							Status: corev1.NodeStatus{
								Conditions: []corev1.NodeCondition{
									{
										Type:               "ReadonlyFilesystem",
										Status:             corev1.ConditionTrue,
										LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
									},
								},
							},
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionTrue,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-10 * time.Minute)),
								},
								{
									Type:               "ReadonlyFilesystem",
									Status:             corev1.ConditionFalse,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-10 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Force Drain successful. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Normal Drain when live node is Ready despite stale NotReady machine condition", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
							Status: corev1.NodeStatus{
								Conditions: []corev1.NodeCondition{
									{
										Type:               corev1.NodeReady,
										Status:             corev1.ConditionTrue,
										LastTransitionTime: metav1.NewTime(time.Now().Add(-1 * time.Minute)),
									},
								},
							},
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{
								{
									Type:               corev1.NodeReady,
									Status:             corev1.ConditionFalse,
									LastTransitionTime: metav1.NewTime(time.Now().Add(-6 * time.Minute)),
								},
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Drain successful. %s", machineutils.InitiateVMDeletion),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain machine failure, but since force deletion label is present deletion continues", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
							"force-deletion":      "True",
						},
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
						},
					},
					fakeResourceActions: &customfake.ResourceActions{
						Node: customfake.Actions{
							Update: "Failed to update node",
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Failed to update node"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain failed due to - Failed to update node. However, since it's a force deletion shall continue deletion of VM. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain machine failure before drain timeout, hence deletion fails", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.NewTime(time.Now().Add(-3 * time.Minute)),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.NewTime(time.Now().Add(-3 * time.Minute)),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.NewTime(time.Now().Add(-3*time.Minute)),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
						},
					},
					fakeResourceActions: &customfake.ResourceActions{
						Node: customfake.Actions{
							Update: "Failed to update node",
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("failed to create/update conditions on node \"fakeID-0\": Failed to update node"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain failed due to failure in update of node conditions - %s. Will retry in next sync. %s", "failed to create/update conditions on node \"fakeID-0\": Failed to update node", machineutils.InitiateDrain),
								State:          v1alpha1.MachineStateFailed,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain machine failure after drain timeout, hence deletion continues", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.NewTime(time.Now().Add(-2 * time.Hour)),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.NewTime(time.Now().Add(-2 * time.Hour)),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.NewTime(time.Now().Add(-3*time.Hour)),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
						},
					},
					fakeResourceActions: &customfake.ResourceActions{
						Node: customfake.Actions{
							Update: "Failed to update node",
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Failed to update node"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain failed due to - Failed to update node. However, since it's a force deletion shall continue deletion of VM. %s", machineutils.DelVolumesAttachments),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Drain machine failure due to node update failure", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateDrain,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeNode-0",
						},
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeNode-0",
							},
						},
					},
					fakeResourceActions: &customfake.ResourceActions{
						Node: customfake.Actions{
							Update: "Failed to update node",
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("failed to create/update conditions on node \"fakeNode-0\": Failed to update node"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain failed due to failure in update of node conditions - %s. Will retry in next sync. %s", "failed to create/update conditions on node \"fakeNode-0\": Failed to update node", machineutils.InitiateDrain),
								State:          v1alpha1.MachineStateFailed,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Delete VM successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Machine deletion in process. VM deletion was successful. " + machineutils.InitiateNodeDeletion),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("VM deletion was successful. %s", machineutils.InitiateNodeDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Deletion suspension annotation adds condition InstanceDeletionSuspended=True after drain and blocks VM deletion", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
							v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					retry: machineutils.LongRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
							v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Removing the deletion suspension annotation clears InstanceDeletionSuspended before VM deletion", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{{
								Type:    v1alpha1.ConditionInstanceDeletionSuspended,
								Status:  corev1.ConditionTrue,
								Message: fmt.Sprintf("Instance Deletion suspended by %s for %s.", terminationHookOwner, terminationHookPurpose),
								Reason:  v1alpha1.InstanceDeletionSuspended,
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("instance deletion suspension cleared; retrying VM deletion"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Drain successful. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{{
								Type:    v1alpha1.ConditionInstanceDeletionSuspended,
								Status:  corev1.ConditionFalse,
								Message: "Instance Deletion is no longer suspended.",
								Reason:  v1alpha1.InstanceDeletionResumed,
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Existing InstanceDeletionSuspended=True blocks VM deletion after volume attachments are detached", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Node Volumes for node: fakeNode-0 are already detached. Moving to VM Deletion. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
							Conditions: []corev1.NodeCondition{{
								Type:    v1alpha1.ConditionInstanceDeletionSuspended,
								Status:  corev1.ConditionTrue,
								Message: fmt.Sprintf("Instance Deletion suspended by %s for %s.", terminationHookOwner, terminationHookPurpose),
								Reason:  v1alpha1.InstanceDeletionSuspended,
							}},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
							v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					retry: machineutils.LongRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Node Volumes for node: fakeNode-0 are already detached. Moving to VM Deletion. %s", machineutils.InitiateVMDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
							v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Delete node object successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("VM deletion was successful. %s", machineutils.InitiateNodeDeletion),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
								Finalizers: []string{
									NodeFinalizerName,
								},
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:         fmt.Errorf("machine deletion in process: Deletion of Node Object %q is successful. %s", "fakeID-0", machineutils.InitiateFinalizerRemoval),
					retry:       machineutils.ShortRetry,
					nodeDeleted: true,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Deletion of Node Object %q is successful. %s", "fakeID-0", machineutils.InitiateFinalizerRemoval),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Delete machine finalizer successfully", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Deletion of Node Object %q is successful. %s", "fakeID-0", machineutils.InitiateFinalizerRemoval),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					retry: machineutils.LongRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Deletion of Node Object %q is successful. %s", "fakeID-0", machineutils.InitiateFinalizerRemoval),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						false,
						metav1.Now(),
					),
				},
			}),
			Entry("Unable to decode deletion flow state for machine", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Some random last op description",
								State:          v1alpha1.MachineStateFailed,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:   fmt.Errorf("Machine deletion in process. Phase set to termination"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.GetVMStatus,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("without target cluster: checking existence of VM, then jump to VM deletion", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.GetVMStatus,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{}, // no node label
						true,
						metav1.Now(),
					),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Running without target cluster, skipping node drain and volume attachment deletion. " + machineutils.InitiateVMDeletion,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{}, // no node label
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("without target cluster: Delete node object successfully", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateNodeDeletion,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{}, // no node label
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:         fmt.Errorf("machine deletion in process: no node label found"),
					retry:       machineutils.ShortRetry,
					nodeDeleted: false,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Label %q not present on machine %q, continuing deletion flow. %s", v1alpha1.NodeLabelKey, "machine-0", machineutils.InitiateFinalizerRemoval),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{}, // no node label
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("without target cluster: skip node deletion of machine with node label", &data{
				setup: setup{
					noTargetCluster: true,
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(
						1,
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.InitiateNodeDeletion,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{v1alpha1.NodeLabelKey: "fakeID-0"},
						true,
						metav1.Now(),
					),
					nodes: []*corev1.Node{
						{
							ObjectMeta: metav1.ObjectMeta{
								Name: "fakeID-0",
							},
						},
					},
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
				},
				expect: expect{
					err:         fmt.Errorf("machine deletion in process: running without target cluster"),
					retry:       machineutils.ShortRetry,
					nodeDeleted: false,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    fmt.Sprintf("Running without target cluster, skipping node deletion. %s", machineutils.InitiateFinalizerRemoval),
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{v1alpha1.NodeLabelKey: "fakeID-0"},
						true,
						metav1.Now(),
					),
				},
			}),
		)
	})

	Describe("#pendingMachineCreationMap tests", func() {
		type setup struct {
			secrets             []*corev1.Secret
			machineClasses      []*v1alpha1.MachineClass
			machines            []*v1alpha1.Machine
			nodes               []*corev1.Node
			fakeResourceActions *customfake.ResourceActions
			controller          *controller
			noTargetCluster     bool
		}
		type machineActionRequest struct {
			machine      *v1alpha1.Machine
			machineClass *v1alpha1.MachineClass
			secret       *corev1.Secret
		}
		type action struct {
			machine                 string
			forceDeleteLabelPresent bool
			fakeMachineStatus       *v1alpha1.MachineStatus
			fakeDriver              *driver.FakeDriver
			// These fields are used to change the test scenario (add to pending map, call creation/deletion flow)
			isCreation bool
			testFunc   func(setup, machineActionRequest) (machineutils.RetryPeriod, error)
		}
		type expect struct {
			machine                       *v1alpha1.Machine
			err                           error
			nodeTerminationConditionIsSet bool
			nodeDeleted                   bool
			retry                         machineutils.RetryPeriod
		}
		type data struct {
			setup  setup
			action action
			expect expect
		}
		objMeta := &metav1.ObjectMeta{
			GenerateName:      "machine",
			Namespace:         "test",
			CreationTimestamp: metav1.Now(),
		}
		commonSetup := setup{
			secrets: []*corev1.Secret{
				{
					ObjectMeta: *newObjectMeta(objMeta, 0),
				},
			},
			machineClasses: []*v1alpha1.MachineClass{
				{
					ObjectMeta: *newObjectMeta(objMeta, 0),
					SecretRef:  newSecretReference(objMeta, 0),
				},
			},
			machines: newMachines(
				1,
				&v1alpha1.MachineTemplateSpec{
					ObjectMeta: *newObjectMeta(objMeta, 0),
					Spec: v1alpha1.MachineSpec{
						Class: v1alpha1.ClassSpec{
							Kind: "MachineClass",
							Name: "machine-0",
						},
						ProviderID: "fakeID",
					},
				},
				&v1alpha1.MachineStatus{
					CurrentStatus: v1alpha1.CurrentStatus{
						Phase:          v1alpha1.MachineRunning,
						LastUpdateTime: metav1.Now(),
					},
					LastOperation: v1alpha1.LastOperation{
						Description:    "Machine machine-0 successfully joined the cluster",
						State:          v1alpha1.MachineStateSuccessful,
						Type:           v1alpha1.MachineOperationCreate,
						LastUpdateTime: metav1.Now(),
					},
				},
				nil,
				map[string]string{
					machineutils.MachinePriority: "3",
				},
				map[string]string{
					v1alpha1.NodeLabelKey: "fakeID-0",
				},
				true,
				metav1.Now(),
			),
		}
		DescribeTable("##table",
			func(data *data) {
				stop := make(chan struct{})
				defer close(stop)

				machineObjects := []runtime.Object{}
				for _, o := range data.setup.machineClasses {
					machineObjects = append(machineObjects, o)
				}
				for _, o := range data.setup.machines {
					machineObjects = append(machineObjects, o)
				}

				controlCoreObjects := []runtime.Object{}
				targetCoreObjects := []runtime.Object{}

				for _, o := range data.setup.secrets {
					controlCoreObjects = append(controlCoreObjects, o)
				}
				for _, o := range data.setup.nodes {
					targetCoreObjects = append(targetCoreObjects, o)
				}

				fakeDriver := driver.NewFakeDriver(
					data.action.fakeDriver.VMExists,
					data.action.fakeDriver.ProviderID,
					data.action.fakeDriver.NodeName,
					data.action.fakeDriver.LastKnownState,
					data.action.fakeDriver.Addresses,
					data.action.fakeDriver.Err,
					nil,
				)

				var trackers *customfake.FakeObjectTrackers
				data.setup.controller, trackers = createController(stop, objMeta.Namespace, machineObjects, controlCoreObjects, targetCoreObjects, fakeDriver, data.setup.noTargetCluster)

				defer trackers.Stop()
				waitForCacheSync(stop, data.setup.controller)

				action := data.action
				machine, err := data.setup.controller.controlMachineClient.Machines(objMeta.Namespace).Get(context.TODO(), action.machine, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				machineClass, err := data.setup.controller.controlMachineClient.MachineClasses(objMeta.Namespace).Get(context.TODO(), machine.Spec.Class.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				secret, err := data.setup.controller.controlCoreClient.CoreV1().Secrets(objMeta.Namespace).Get(context.TODO(), machineClass.SecretRef.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())

				if data.setup.fakeResourceActions != nil {
					_ = trackers.TargetCore.SetFakeResourceActions(data.setup.fakeResourceActions, math.MaxInt32)
				}

				// ******************************************************
				// This is changing the setup in accordance with the test
				retry, err := data.action.testFunc(data.setup, machineActionRequest{
					machine:      machine,
					machineClass: machineClass,
					secret:       secret,
				})
				// ******************************************************

				if err != nil || data.expect.err != nil {
					Expect(err).To(Equal(data.expect.err))
				}
				Expect(retry).To(Equal(data.expect.retry))

				if data.action.isCreation {
					_, found := data.setup.controller.pendingMachineCreationMap.Load(data.expect.machine.Name)
					Expect(found).To(Equal(false))
				}

				machine, err = data.setup.controller.controlMachineClient.Machines(objMeta.Namespace).Get(context.TODO(), action.machine, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())
				Expect(machine.Spec).To(Equal(data.expect.machine.Spec))
				Expect(machine.Status.CurrentStatus.Phase).To(Equal(data.expect.machine.Status.CurrentStatus.Phase))
				Expect(machine.Status.LastOperation.State).To(Equal(data.expect.machine.Status.LastOperation.State))
				Expect(machine.Status.LastOperation.Type).To(Equal(data.expect.machine.Status.LastOperation.Type))
				Expect(machine.Status.LastOperation.Description).To(Equal(data.expect.machine.Status.LastOperation.Description))
				Expect(machine.Finalizers).To(Equal(data.expect.machine.Finalizers))

				if data.expect.nodeDeleted {
					_, nodeErr := data.setup.controller.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), machine.Labels[v1alpha1.NodeLabelKey], metav1.GetOptions{})
					Expect(nodeErr).To(HaveOccurred())
				}
				if data.expect.nodeTerminationConditionIsSet {
					node, nodeErr := data.setup.controller.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), machine.Labels[v1alpha1.NodeLabelKey], metav1.GetOptions{})
					Expect(nodeErr).To(Not(HaveOccurred()))
					Expect(len(node.Status.Conditions)).To(Equal(1))
					Expect(node.Status.Conditions[0].Type).To(Equal(machineutils.NodeTerminationCondition))
					Expect(node.Status.Conditions[0].Status).To(Equal(corev1.ConditionTrue))
				}
			},
			Entry("Remove machine from pendingMachineCreationMap after it exits creation flow", &data{
				setup: setup{
					secrets: []*corev1.Secret{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Data:       map[string][]byte{"userData": []byte("test")},
						},
					},
					machineClasses: []*v1alpha1.MachineClass{
						{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							SecretRef:  newSecretReference(objMeta, 0),
						},
					},
					machines: newMachines(1, &v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
						},
					}, nil, nil, nil, nil, true, metav1.Now()),
				},
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
					isCreation: true,
					testFunc: func(setUp setup, req machineActionRequest) (machineutils.RetryPeriod, error) {
						return setUp.controller.triggerCreationFlow(context.TODO(), &driver.CreateMachineRequest{
							Machine:      req.machine,
							MachineClass: req.machineClass,
							Secret:       req.secret,
						})
					},
				},
				expect: expect{
					machine: newMachine(&v1alpha1.MachineTemplateSpec{
						ObjectMeta: *newObjectMeta(objMeta, 0),
						Spec: v1alpha1.MachineSpec{
							Class: v1alpha1.ClassSpec{
								Kind: "MachineClass",
								Name: "machine-0",
							},
							ProviderID: "fakeID",
						},
					}, nil, nil, nil, map[string]string{v1alpha1.NodeLabelKey: "fakeNode-0"}, true, metav1.Now()),
					err:   fmt.Errorf("machine creation in process. Machine labels/annotations update is successful"),
					retry: machineutils.ShortRetry,
				},
			}),
			Entry("Do not process machine deletion for machine present in pendingMachineCreationMap", &data{
				setup: commonSetup,
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
					isCreation: false,
					testFunc: func(setUp setup, req machineActionRequest) (machineutils.RetryPeriod, error) {
						setUp.controller.pendingMachineCreationMap.Store("test/machine-0", "")
						return setUp.controller.triggerDeletionFlow(context.TODO(), &driver.DeleteMachineRequest{
							Machine:      req.machine,
							MachineClass: req.machineClass,
							Secret:       req.secret,
						})
					},
				},
				expect: expect{
					err:   fmt.Errorf("machine \"machine-0\" is in creation flow. Deletion cannot proceed"),
					retry: machineutils.MediumRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineRunning,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    "Machine machine-0 successfully joined the cluster",
								State:          v1alpha1.MachineStateSuccessful,
								Type:           v1alpha1.MachineOperationCreate,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
			Entry("Proceed with machine deletion for machine not present in pendingMachineCreationMap", &data{
				setup: commonSetup,
				action: action{
					machine: "machine-0",
					fakeDriver: &driver.FakeDriver{
						VMExists:   true,
						ProviderID: "fakeID-0",
						NodeName:   "fakeNode-0",
						Err:        nil,
					},
					isCreation: false,
					testFunc: func(setUp setup, req machineActionRequest) (machineutils.RetryPeriod, error) {
						setUp.controller.pendingMachineCreationMap.Store("machine-xyz", "")
						return setUp.controller.triggerDeletionFlow(context.TODO(), &driver.DeleteMachineRequest{
							Machine:      req.machine,
							MachineClass: req.machineClass,
							Secret:       req.secret,
						})
					},
				},
				expect: expect{
					err:   fmt.Errorf("Machine deletion in process. Phase set to termination"),
					retry: machineutils.ShortRetry,
					machine: newMachine(
						&v1alpha1.MachineTemplateSpec{
							ObjectMeta: *newObjectMeta(objMeta, 0),
							Spec: v1alpha1.MachineSpec{
								Class: v1alpha1.ClassSpec{
									Kind: "MachineClass",
									Name: "machine-0",
								},
								ProviderID: "fakeID",
							},
						},
						&v1alpha1.MachineStatus{
							CurrentStatus: v1alpha1.CurrentStatus{
								Phase:          v1alpha1.MachineTerminating,
								LastUpdateTime: metav1.Now(),
							},
							LastOperation: v1alpha1.LastOperation{
								Description:    machineutils.GetVMStatus,
								State:          v1alpha1.MachineStateProcessing,
								Type:           v1alpha1.MachineOperationDelete,
								LastUpdateTime: metav1.Now(),
							},
						},
						nil,
						map[string]string{
							machineutils.MachinePriority: "3",
						},
						map[string]string{
							v1alpha1.NodeLabelKey: "fakeID-0",
						},
						true,
						metav1.Now(),
					),
				},
			}),
		)
	})
	Describe("#getEffectivePreservationAnnotations", func() {
		type setup struct {
			nodeAnnotationValue string
			machineAnnotations  map[string]string
		}
		type expect struct {
			effectivePreserveValue string
			machineAnnotations     map[string]string
		}

		type testCase struct {
			setup  setup
			expect expect
		}

		DescribeTable("getEffectivePreservationAnnotations scenarios",
			func(tc testCase) {
				info := &preserveStateInfo{
					nodeValue:            tc.setup.nodeAnnotationValue,
					machineValue:         tc.setup.machineAnnotations[machineutils.PreserveMachineAnnotationKey],
					lastAppliedNodeValue: tc.setup.machineAnnotations[machineutils.LastAppliedNodePreserveValueAnnotationKey],
				}
				preserveValue := getEffectivePreservationAnnotations(info, nil)
				Expect(preserveValue).To(Equal(tc.expect.effectivePreserveValue))
			},
			Entry("when node is not annotated and laNodeAnnotationValue is empty, should return machine's annotation value and empty string", testCase{
				setup: setup{
					nodeAnnotationValue: "",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "A",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
				expect: expect{
					effectivePreserveValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "A",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
			}),
			Entry("when neither node nor machine is not annotated and laNodeAnnotationValue is empty, should return two empty strings", testCase{
				setup: setup{
					nodeAnnotationValue: "",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
				expect: expect{
					effectivePreserveValue: "",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
			}),
			Entry("when neither node nor machine is annotated and laNodeAnnotationValue is \"A\", should return two empty strings", testCase{
				setup: setup{
					nodeAnnotationValue: "",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
				expect: expect{
					effectivePreserveValue: "",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
			}),
			Entry("when node is annotated, laNodeAnnotationValue is empty, and machine is not annotated, should return node's annotation value as effective value and last applied value", testCase{
				setup: setup{
					nodeAnnotationValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
				expect: expect{
					effectivePreserveValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
			}),
			Entry("when node is annotated, laNodeAnnotationValue is empty, and machine is annotated differently, should return node's annotation value as effective value and last applied value", testCase{
				setup: setup{
					nodeAnnotationValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "B",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "",
					},
				},
				expect: expect{
					effectivePreserveValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
			}),
			Entry("when node, machine annotation values and laNodeAnnotationValue are the same, should return node's annotation value as effective value and last applied value", testCase{
				setup: setup{
					nodeAnnotationValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "A",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
				expect: expect{
					effectivePreserveValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
			}),
			Entry("when node, machine annotation values are the same and laNodeAnnotationValue differs, should return node's annotation value as effective value and last applied value", testCase{
				setup: setup{
					nodeAnnotationValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "A",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "B",
					},
				},
				expect: expect{
					effectivePreserveValue: "A",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              "",
						machineutils.LastAppliedNodePreserveValueAnnotationKey: "A",
					},
				},
			}),
		)

	})
	Describe("#manageMachinePreservation", func() {
		type setup struct {
			machineAnnotationValue string
			machineAnnotated       bool
			nodeAnnotationValue    string
			nodeAnnotated          bool
			laNodePreserveValue    string
			nodeName               string
			machinePhase           v1alpha1.MachinePhase
			preserveExpiryTime     *metav1.Time
			nodeTainted            bool
			noTargetCluster        bool
		}
		type expect struct {
			retry                   machineutils.RetryPeriod
			preserveExpiryTimeIsSet bool
			nodeCondition           *corev1.NodeCondition
			machineAnnotationValue  string
			laNodePreserveValue     string
			err                     error
			nodeTainted             bool
		}
		type testCase struct {
			setup  setup
			expect expect
		}

		DescribeTable("manageMachinePreservation behavior scenarios",
			func(tc testCase) {

				stop := make(chan struct{})
				defer close(stop)

				var controlMachineObjects []runtime.Object
				var targetCoreObjects []runtime.Object

				// Build machine
				machineAnnotations := map[string]string{}
				if tc.setup.machineAnnotated {
					machineAnnotations[machineutils.PreserveMachineAnnotationKey] = tc.setup.machineAnnotationValue
				}
				if tc.setup.laNodePreserveValue != "" {
					machineAnnotations[machineutils.LastAppliedNodePreserveValueAnnotationKey] = tc.setup.laNodePreserveValue
				}
				machine := &v1alpha1.Machine{
					ObjectMeta: metav1.ObjectMeta{
						Namespace:   testNamespace,
						Name:        "m1",
						Labels:      map[string]string{v1alpha1.NodeLabelKey: tc.setup.nodeName},
						Annotations: machineAnnotations,
					}, Status: v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							Phase:              tc.setup.machinePhase,
							LastUpdateTime:     metav1.Now(),
							PreserveExpiryTime: tc.setup.preserveExpiryTime,
						},
					},
				}

				controlMachineObjects = append(controlMachineObjects, machine)
				if tc.setup.nodeName != "" && tc.setup.nodeName != "invalid" {
					nodeAnnotations := map[string]string{}
					if tc.setup.nodeAnnotated {
						nodeAnnotations[machineutils.PreserveMachineAnnotationKey] = tc.setup.nodeAnnotationValue
					}
					node := &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name:        tc.setup.nodeName,
							Annotations: nodeAnnotations,
						},
						Spec: corev1.NodeSpec{
							Taints: []corev1.Taint{},
						},
						Status: corev1.NodeStatus{
							Conditions: []corev1.NodeCondition{},
						},
					}
					if tc.setup.nodeTainted {
						node.Spec.Taints = []corev1.Taint{
							{
								Key:    machineutils.NodePreservedTaintKey,
								Effect: corev1.TaintEffectNoSchedule,
							},
						}
					}
					targetCoreObjects = append(targetCoreObjects, node)
				}
				c, trackers := createController(stop, testNamespace, controlMachineObjects, nil, targetCoreObjects, nil, tc.setup.noTargetCluster)
				defer trackers.Stop()
				waitForCacheSync(stop, c)
				retry, err := c.manageMachinePreservation(context.TODO(), machine)

				Expect(retry).To(Equal(tc.expect.retry))
				if tc.expect.err != nil {
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(Equal(tc.expect.err.Error()))
					return
				}
				Expect(err).ToNot(HaveOccurred())
				waitForCacheSync(stop, c)
				updatedMachine, err := c.controlMachineClient.Machines(testNamespace).Get(context.TODO(), machine.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())
				if tc.expect.preserveExpiryTimeIsSet {
					Expect(updatedMachine.Status.CurrentStatus.PreserveExpiryTime.IsZero()).To(BeFalse())
				} else {
					Expect(updatedMachine.Status.CurrentStatus.PreserveExpiryTime.IsZero()).To(BeTrue())
				}
				if !tc.setup.noTargetCluster && tc.setup.nodeName != "" && tc.setup.nodeName != "invalid" {
					updatedNode, err := c.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), tc.setup.nodeName, metav1.GetOptions{})
					Expect(err).ToNot(HaveOccurred())
					found := false
					if tc.expect.nodeCondition != nil {
						for _, cond := range updatedNode.Status.Conditions {
							if cond.Type == tc.expect.nodeCondition.Type {
								found = true
								Expect(cond.Status).To(Equal(tc.expect.nodeCondition.Status))
								break
							}
						}
					}
					if tc.expect.nodeCondition != nil {
						Expect(found).To(BeTrue())
					} else {
						Expect(found).To(BeFalse())
					}
					Expect(taintutils.TaintExists(updatedNode.Spec.Taints, &corev1.Taint{Key: machineutils.NodePreservedTaintKey, Effect: corev1.TaintEffectNoSchedule})).To(Equal(tc.expect.nodeTainted))
				}
				Expect(updatedMachine.Annotations[machineutils.PreserveMachineAnnotationKey]).To(Equal(tc.expect.machineAnnotationValue))
				Expect(updatedMachine.Annotations[machineutils.LastAppliedNodePreserveValueAnnotationKey]).To(Equal(tc.expect.laNodePreserveValue))
			},
			Entry("when no preserve annotation is set on machine and node, should return LongRetry", testCase{
				setup: setup{
					nodeName: "node-1",
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when preserve annotation 'now' is added to node of Running machine, should successfully start preservation", testCase{
				setup: setup{
					nodeAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					nodeAnnotated:       true,
					nodeName:            "node-1",
					machinePhase:        v1alpha1.MachineRunning,
				},
				expect: expect{
					laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueNow,
					preserveExpiryTimeIsSet: true,
					nodeCondition: &corev1.NodeCondition{
						Type:   v1alpha1.NodePreserved,
						Status: corev1.ConditionTrue},
					retry: machineutils.LongRetry,
				},
			}),
			Entry("when preserve annotation 'when-failed' added to node of Running machine, should not start preservation", testCase{
				setup: setup{
					nodeAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					nodeAnnotated:       true,
					nodeName:            "node-1",
					machinePhase:        v1alpha1.MachineRunning,
				},
				expect: expect{
					laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueWhenFailed,
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when node of Failed machine has annotation `when-failed`, should start preservation", testCase{
				setup: setup{
					nodeAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					nodeAnnotated:       true,
					nodeName:            "node-1",
					machinePhase:        v1alpha1.MachineFailed,
				},
				expect: expect{
					laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueWhenFailed,
					preserveExpiryTimeIsSet: true,
					nodeCondition: &corev1.NodeCondition{
						Type:   v1alpha1.NodePreserved,
						Status: corev1.ConditionTrue},
					retry:       machineutils.LongRetry,
					nodeTainted: true,
				},
			}),
			Entry("when node of preserved machine is annotated with preserve value 'false', should stop preservation", testCase{
				setup: setup{
					nodeAnnotationValue: machineutils.PreserveMachineAnnotationValueFalse,
					nodeAnnotated:       true,
					nodeName:            "node-1",
					machinePhase:        v1alpha1.MachineRunning,
					preserveExpiryTime:  &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
				},
				expect: expect{
					laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueFalse,
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when machine is annotated for auto-preservation by MCM, should start preservation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueAutoPreserved,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineFailed,
				},
				expect: expect{
					preserveExpiryTimeIsSet: true,
					nodeCondition: &corev1.NodeCondition{
						Type:   v1alpha1.NodePreserved,
						Status: corev1.ConditionTrue},
					retry:                  machineutils.LongRetry,
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueAutoPreserved,
					nodeTainted:            true,
				},
			}),
			Entry("when machine is annotated with preserve=now and preservation times out, should stop preservation, and remove annotation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(-1 * time.Minute)},
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when machine is annotated with preserve=when-failed and preservation times out, should stop preservation, and remove annotation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineFailed,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(-1 * time.Minute)},
					nodeTainted:            true,
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when invalid preserve annotation is added on machine of un-preserved machine, and node is not annotated should do nothing  ", testCase{
				setup: setup{
					machineAnnotationValue: "invalidValue",
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
				},
				expect: expect{
					machineAnnotationValue:  "invalidValue",
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when invalid preserve annotation is added on node of un-preserved machine, should do nothing", testCase{
				setup: setup{
					nodeAnnotationValue: "invalidValue",
					nodeAnnotated:       true,
					nodeName:            "node-1",
					machinePhase:        v1alpha1.MachineRunning,
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when a machine is annotated with preserve=now, but has no backing node, should start preservation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "",
					machinePhase:           v1alpha1.MachineUnknown,
				},
				expect: expect{
					preserveExpiryTimeIsSet: true,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					machineAnnotationValue:  machineutils.PreserveMachineAnnotationValueNow,
					err:                     nil,
				},
			}),
			Entry("when preservation times out for a machine annotated with preserve=now, but has no backing node, should stop preservation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "",
					machinePhase:           v1alpha1.MachineUnknown,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(-1 * time.Minute)},
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when running without target cluster and a machine with node label is annotated with preserve=now, should start preservation without node", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
					noTargetCluster:        true,
				},
				expect: expect{
					preserveExpiryTimeIsSet: true,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					machineAnnotationValue:  machineutils.PreserveMachineAnnotationValueNow,
					err:                     nil,
				},
			}),
			Entry("when running without target cluster and preservation times out for a machine with node label, should stop preservation without node", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(-1 * time.Minute)},
					noTargetCluster:        true,
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when running without target cluster and a machine with node label is not annotated, should do nothing", testCase{
				setup: setup{
					nodeName:        "node-1",
					machinePhase:    v1alpha1.MachineAvailable,
					noTargetCluster: true,
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           nil,
					retry:                   machineutils.LongRetry,
				},
			}),
			Entry("when a machine has a backing node, but node retrieval fails", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:       true,
					nodeName:               "invalid",
					machinePhase:           v1alpha1.MachineUnknown,
				},
				expect: expect{
					preserveExpiryTimeIsSet: true,
					nodeCondition:           nil,
					machineAnnotationValue:  machineutils.PreserveMachineAnnotationValueNow,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when auto-preserved machine moves to Running, should stop preservation and remove auto-preserve annotation", testCase{
				setup: setup{
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueAutoPreserved,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
					nodeTainted:            true,
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
					machineAnnotationValue:  "",
					nodeTainted:             false,
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when node is annotated with 'now' and machine is annotated with 'when-failed', should start preservation and remove preserve annotation from machine", testCase{
				setup: setup{
					nodeAnnotationValue:    machineutils.PreserveMachineAnnotationValueNow,
					nodeAnnotated:          true,
					machineAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
				},
				expect: expect{
					laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueNow,
					preserveExpiryTimeIsSet: true,
					nodeCondition: &corev1.NodeCondition{
						Type:   v1alpha1.NodePreserved,
						Status: corev1.ConditionTrue},
					machineAnnotationValue: "",
					retry:                  machineutils.LongRetry,
					err:                    nil,
				},
			}),
			// case possible when MCM goes down and node annotation value is cleared and machine is annotated
			Entry("when node and machine are found to be annotated with \"\", and 'now', respectively and last applied node preserve value is 'now', should stop preservation", testCase{
				setup: setup{
					laNodePreserveValue:    "now",
					machineAnnotationValue: "now",
					machineAnnotated:       true,
					nodeName:               "node-1",
					machinePhase:           v1alpha1.MachineRunning,
					preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
				},
				expect: expect{
					preserveExpiryTimeIsSet: false,
					nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
					machineAnnotationValue:  "",
					laNodePreserveValue:     "",
					retry:                   machineutils.LongRetry,
					err:                     nil,
				},
			}),
			Entry("when preserved machine with preserve=when-failed recovers to Running, should stop preservation and untaint node", func() testCase {
				return testCase{
					setup: setup{
						machineAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
						machineAnnotated:       true,
						nodeName:               "node-1",
						machinePhase:           v1alpha1.MachineRunning,
						preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
						nodeTainted:            true,
					},
					expect: expect{
						preserveExpiryTimeIsSet: false,
						nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
						machineAnnotationValue:  machineutils.PreserveMachineAnnotationValueWhenFailed,
						retry:                   machineutils.LongRetry,
						nodeTainted:             false,
					},
				}
			}()),
			Entry("when preserved machine with preserve=when-failed has expired preservation while in Failed phase, should stop preservation and untaint node", func() testCase {
				return testCase{
					setup: setup{
						machineAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
						machineAnnotated:       true,
						nodeName:               "node-1",
						machinePhase:           v1alpha1.MachineFailed,
						preserveExpiryTime:     &metav1.Time{Time: metav1.Now().Add(-1 * time.Minute)},
						nodeTainted:            true,
					},
					expect: expect{
						preserveExpiryTimeIsSet: false,
						nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionFalse},
						machineAnnotationValue:  "",
						retry:                   machineutils.LongRetry,
						nodeTainted:             false,
					},
				}
			}()),
			Entry("when preserve=when-failed machine is in Failed phase with active preservation and tainted node, node should stay tainted", func() testCase {
				return testCase{
					setup: setup{
						nodeAnnotationValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
						nodeAnnotated:       true,
						nodeName:            "node-1",
						machinePhase:        v1alpha1.MachineFailed,
						nodeTainted:         true,
					},
					expect: expect{
						laNodePreserveValue:     machineutils.PreserveMachineAnnotationValueWhenFailed,
						preserveExpiryTimeIsSet: true,
						nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionTrue},
						retry:                   machineutils.LongRetry,
						nodeTainted:             true,
					},
				}
			}()),
			Entry("when preserve=now machine is Failed with active preservation and tainted node, node should stay tainted", func() testCase {
				return testCase{
					setup: setup{
						machineAnnotationValue: machineutils.PreserveMachineAnnotationValueNow,
						machineAnnotated:       true,
						nodeName:               "node-1",
						machinePhase:           v1alpha1.MachineFailed,
						nodeTainted:            true,
					},
					expect: expect{
						preserveExpiryTimeIsSet: true,
						nodeCondition:           &corev1.NodeCondition{Type: v1alpha1.NodePreserved, Status: corev1.ConditionTrue},
						machineAnnotationValue:  machineutils.PreserveMachineAnnotationValueNow,
						retry:                   machineutils.LongRetry,
						nodeTainted:             true,
					},
				}
			}()),
		)

		DescribeTable("when machine is not preservation-bound, should return early without modifying the machine",
			func(nodeUnschedulable bool, includeNode bool) {
				stop := make(chan struct{})
				defer close(stop)

				machine := &v1alpha1.Machine{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: testNamespace,
						Name:      "m1",
						Labels:    map[string]string{v1alpha1.NodeLabelKey: "node-1"},
					},
					Status: v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{Phase: v1alpha1.MachineRunning},
					},
				}

				var targetCoreObjects []runtime.Object
				if includeNode {
					targetCoreObjects = append(targetCoreObjects, &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
						Spec:       corev1.NodeSpec{Unschedulable: nodeUnschedulable},
					})
				}

				c, trackers := createController(stop, testNamespace, []runtime.Object{machine}, nil, targetCoreObjects, nil, false)
				defer trackers.Stop()
				waitForCacheSync(stop, c)

				retry, err := c.manageMachinePreservation(context.TODO(), machine)

				Expect(err).ToNot(HaveOccurred())
				Expect(retry).To(Equal(machineutils.LongRetry))

				updatedMachine, err := c.controlMachineClient.Machines(testNamespace).Get(context.TODO(), machine.Name, metav1.GetOptions{})
				Expect(err).ToNot(HaveOccurred())
				Expect(updatedMachine.Annotations).To(Equal(machine.Annotations))
				Expect(updatedMachine.Labels).To(Equal(machine.Labels))
				Expect(updatedMachine.Spec).To(Equal(machine.Spec))
				Expect(updatedMachine.Status).To(Equal(machine.Status))

				if includeNode {
					updatedNode, err := c.targetCoreClient.CoreV1().Nodes().Get(context.TODO(), "node-1", metav1.GetOptions{})
					Expect(err).ToNot(HaveOccurred())
					Expect(updatedNode.Spec.Unschedulable).To(Equal(nodeUnschedulable))
				}
			},
			Entry("node is tainted", true, true),
			Entry("node is untainted", false, true),
			Entry("node retrieval fails (node not found)", false, false),
		)
	})

	Describe("#isMachinePreservationBound", func() {
		type setup struct {
			machineAnnotations map[string]string
			preserveExpiryTime *metav1.Time
			nodeName           string
			nodeAnnotations    map[string]string
			includeNode        bool
		}
		type expect struct {
			bound bool
			err   error
		}
		type testCase struct {
			setup  setup
			expect expect
		}

		DescribeTable("isMachinePreservationBound scenarios",
			func(tc testCase) {
				stop := make(chan struct{})
				defer close(stop)

				machine := &v1alpha1.Machine{
					ObjectMeta: metav1.ObjectMeta{
						Namespace:   testNamespace,
						Name:        "m1",
						Labels:      map[string]string{v1alpha1.NodeLabelKey: tc.setup.nodeName},
						Annotations: tc.setup.machineAnnotations,
					},
					Status: v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							PreserveExpiryTime: tc.setup.preserveExpiryTime,
						},
					},
				}

				var targetCoreObjects []runtime.Object
				if tc.setup.includeNode {
					targetCoreObjects = append(targetCoreObjects, &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name:        tc.setup.nodeName,
							Annotations: tc.setup.nodeAnnotations,
						},
					})
				}

				c, trackers := createController(stop, testNamespace, []runtime.Object{machine}, nil, targetCoreObjects, nil, false)
				defer trackers.Stop()
				waitForCacheSync(stop, c)

				preserveInfo, err := c.getPreserveStateInfo(machine)
				if tc.expect.err != nil {
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(Equal(tc.expect.err.Error()))
				} else {
					Expect(err).ToNot(HaveOccurred())
				}
				bound := isMachinePreservationBound(&preserveInfo)
				Expect(bound).To(Equal(tc.expect.bound))
			},
			Entry("machine has no annotations, no preserveExpiryTime, and node has no preservation annotation", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: true,
				},
				expect: expect{bound: false},
			}),
			Entry("machine has no node label and no other preservation markers", testCase{
				setup: setup{
					nodeName: "",
				},
				expect: expect{bound: false},
			}),
			Entry("machine has preserve annotation set", testCase{
				setup: setup{
					nodeName: "node-1",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
					includeNode: true,
				},
				expect: expect{bound: true},
			}),
			Entry("machine has a non-nil preserveExpiryTime", testCase{
				setup: setup{
					nodeName:           "node-1",
					preserveExpiryTime: &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
					includeNode:        true,
				},
				expect: expect{bound: true},
			}),
			Entry("machine's node has a preservation annotation", testCase{
				setup: setup{
					nodeName: "node-1",
					nodeAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
					includeNode: true,
				},
				expect: expect{bound: true},
			}),
			Entry("machine has last-applied node preserve value annotation", testCase{
				setup: setup{
					nodeName: "node-1",
					machineAnnotations: map[string]string{
						machineutils.LastAppliedNodePreserveValueAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
					includeNode: true,
				},
				expect: expect{bound: true},
			}),
			Entry("node is not found and machine has no preservation markers", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: false,
				},
				expect: expect{
					bound: false,
					err:   fmt.Errorf("node %q not found", "node-1"),
				},
			}),
		)
	})

	Describe("#getPreserveStateInfo", func() {
		type setup struct {
			machineAnnotations map[string]string
			preserveExpiryTime *metav1.Time
			nodeName           string
			nodeAnnotations    map[string]string
			includeNode        bool
			noTargetCluster    bool
		}
		type expect struct {
			machineAnnotated      bool
			machineValue          string
			nodeAnnotated         bool
			nodeValue             string
			lastAppliedNodeValue  string
			preserveExpiryTimeSet bool
			err                   error
		}
		type testCase struct {
			setup  setup
			expect expect
		}

		DescribeTable("getPreserveStateInfo scenarios",
			func(tc testCase) {
				stop := make(chan struct{})
				defer close(stop)

				machine := &v1alpha1.Machine{
					ObjectMeta: metav1.ObjectMeta{
						Namespace:   testNamespace,
						Name:        "m1",
						Labels:      map[string]string{v1alpha1.NodeLabelKey: tc.setup.nodeName},
						Annotations: tc.setup.machineAnnotations,
					},
					Status: v1alpha1.MachineStatus{
						CurrentStatus: v1alpha1.CurrentStatus{
							PreserveExpiryTime: tc.setup.preserveExpiryTime,
						},
					},
				}

				var targetCoreObjects []runtime.Object
				if tc.setup.includeNode {
					targetCoreObjects = append(targetCoreObjects, &corev1.Node{
						ObjectMeta: metav1.ObjectMeta{
							Name:        tc.setup.nodeName,
							Annotations: tc.setup.nodeAnnotations,
						},
					})
				}

				c, trackers := createController(stop, testNamespace, []runtime.Object{machine}, nil, targetCoreObjects, nil, tc.setup.noTargetCluster)
				defer trackers.Stop()
				waitForCacheSync(stop, c)

				info, err := c.getPreserveStateInfo(machine)
				if tc.expect.err != nil {
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring(tc.expect.err.Error()))
				} else {
					Expect(err).ToNot(HaveOccurred())
				}
				Expect(info.machineAnnotated).To(Equal(tc.expect.machineAnnotated))
				Expect(info.machineValue).To(Equal(tc.expect.machineValue))
				Expect(info.nodeAnnotated).To(Equal(tc.expect.nodeAnnotated))
				Expect(info.nodeValue).To(Equal(tc.expect.nodeValue))
				Expect(info.lastAppliedNodeValue).To(Equal(tc.expect.lastAppliedNodeValue))
				Expect(info.preserveExpiryTimeSet).To(Equal(tc.expect.preserveExpiryTimeSet))
			},
			Entry("machine has no annotations and no node label", testCase{
				setup:  setup{},
				expect: expect{},
			}),
			Entry("running without target cluster, machine has node label and preserve annotation", testCase{
				setup: setup{
					nodeName: "node-1",
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
					noTargetCluster: true,
				},
				expect: expect{
					machineAnnotated: true,
					machineValue:     machineutils.PreserveMachineAnnotationValueNow,
				},
			}),
			Entry("machine has preserve annotation and node is not annotated", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: true,
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				expect: expect{
					machineAnnotated: true,
					machineValue:     machineutils.PreserveMachineAnnotationValueNow,
				},
			}),
			Entry("machine has last-applied node preserve value annotation but no preserve annotations on node or machine", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: true,
					machineAnnotations: map[string]string{
						machineutils.LastAppliedNodePreserveValueAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				expect: expect{
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueNow,
				},
			}),
			Entry("machine has a non-nil preserveExpiryTime", testCase{
				setup: setup{
					nodeName:           "node-1",
					includeNode:        true,
					preserveExpiryTime: &metav1.Time{Time: metav1.Now().Add(1 * time.Hour)},
				},
				expect: expect{
					preserveExpiryTimeSet: true,
				},
			}),
			Entry("node has preserve annotation", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: true,
					nodeAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueWhenFailed,
					},
				},
				expect: expect{
					nodeAnnotated: true,
					nodeValue:     machineutils.PreserveMachineAnnotationValueWhenFailed,
				},
			}),
			Entry("node not found returns error and partial info", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: false,
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				expect: expect{
					machineAnnotated: true,
					machineValue:     machineutils.PreserveMachineAnnotationValueNow,
					err:              fmt.Errorf("node-1"),
				},
			}),
			Entry("both machine and node have preserve annotations", testCase{
				setup: setup{
					nodeName:    "node-1",
					includeNode: true,
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              machineutils.PreserveMachineAnnotationValueNow,
						machineutils.LastAppliedNodePreserveValueAnnotationKey: machineutils.PreserveMachineAnnotationValueWhenFailed,
					},
					nodeAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueAutoPreserved,
					},
				},
				expect: expect{
					machineAnnotated:     true,
					machineValue:         machineutils.PreserveMachineAnnotationValueNow,
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					nodeAnnotated:        true,
					nodeValue:            machineutils.PreserveMachineAnnotationValueAutoPreserved,
				},
			}),
		)
	})

	Describe("#shouldAnnotationsBeUpdatedOnMachine", func() {
		type testCase struct {
			removeAnnotations bool
			preserveInfo      *preserveStateInfo
			expect            bool
		}

		DescribeTable("shouldAnnotationsBeUpdatedOnMachine scenarios",
			func(tc testCase) {
				Expect(shouldAnnotationsBeUpdatedOnMachine(tc.removeAnnotations, tc.preserveInfo)).To(Equal(tc.expect))
			},
			Entry("removeAnnotations=true: always returns false", testCase{
				removeAnnotations: true,
				preserveInfo:      &preserveStateInfo{nodeAnnotated: true, nodeValue: machineutils.PreserveMachineAnnotationValueNow},
				expect:            false,
			}),
			Entry("node not annotated and no lastAppliedNodeValue: returns false", testCase{
				removeAnnotations: false,
				preserveInfo:      &preserveStateInfo{nodeAnnotated: false, lastAppliedNodeValue: ""},
				expect:            false,
			}),
			Entry("node value unchanged and machine not annotated: returns false", testCase{
				removeAnnotations: false,
				preserveInfo: &preserveStateInfo{
					nodeAnnotated:        true,
					nodeValue:            machineutils.PreserveMachineAnnotationValueNow,
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:     false,
				},
				expect: false,
			}),
			Entry("node value changed: returns true", testCase{
				removeAnnotations: false,
				preserveInfo: &preserveStateInfo{
					nodeAnnotated:        true,
					nodeValue:            machineutils.PreserveMachineAnnotationValueNow,
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
					machineAnnotated:     false,
				},
				expect: true,
			}),
			Entry("node value unchanged but machine is annotated: returns true", testCase{
				removeAnnotations: false,
				preserveInfo: &preserveStateInfo{
					nodeAnnotated:        true,
					nodeValue:            machineutils.PreserveMachineAnnotationValueNow,
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:     true,
				},
				expect: true,
			}),
			Entry("lastAppliedNodeValue set without node annotation: returns true (machine annotation present)", testCase{
				removeAnnotations: false,
				preserveInfo: &preserveStateInfo{
					nodeAnnotated:        false,
					nodeValue:            "",
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:     true,
				},
				expect: true,
			}),
			Entry("lastAppliedNodeValue set without node annotation and machine not annotated: returns true (node value drifted from last-applied)", testCase{
				removeAnnotations: false,
				preserveInfo: &preserveStateInfo{
					nodeAnnotated:        false,
					nodeValue:            "",
					lastAppliedNodeValue: machineutils.PreserveMachineAnnotationValueNow,
					machineAnnotated:     false,
				},
				expect: true,
			}),
		)
	})

	Describe("#updatePreserveAnnotationOnMachine", func() {
		type setup struct {
			machineAnnotations map[string]string
		}
		type expect struct {
			lastAppliedNodeValue   string
			preserveAnnotationGone bool
			err                    error
		}
		type testCase struct {
			setup     setup
			nodeValue string
			expect    expect
		}

		DescribeTable("updatePreserveAnnotationOnMachine scenarios",
			func(tc testCase) {
				stop := make(chan struct{})
				defer close(stop)

				machine := &v1alpha1.Machine{
					ObjectMeta: metav1.ObjectMeta{
						Namespace:   testNamespace,
						Name:        "m1",
						Annotations: tc.setup.machineAnnotations,
					},
				}

				c, trackers := createController(stop, testNamespace, []runtime.Object{machine}, nil, nil, nil, false)
				defer trackers.Stop()
				waitForCacheSync(stop, c)

				err := c.updatePreserveAnnotationOnMachine(context.TODO(), tc.nodeValue, machine)
				if tc.expect.err != nil {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
					updated, getErr := c.controlMachineClient.Machines(testNamespace).Get(context.TODO(), machine.Name, metav1.GetOptions{})
					Expect(getErr).ToNot(HaveOccurred())
					Expect(updated.Annotations[machineutils.LastAppliedNodePreserveValueAnnotationKey]).To(Equal(tc.expect.lastAppliedNodeValue))
					_, hasPreserve := updated.Annotations[machineutils.PreserveMachineAnnotationKey]
					Expect(hasPreserve).To(Equal(!tc.expect.preserveAnnotationGone))
				}
			},
			Entry("machine has no annotations and nodeValue='now': should set last-applied='now' and leave no preserve annotation", testCase{
				setup:     setup{machineAnnotations: nil},
				nodeValue: machineutils.PreserveMachineAnnotationValueNow,
				expect: expect{
					lastAppliedNodeValue:   machineutils.PreserveMachineAnnotationValueNow,
					preserveAnnotationGone: true,
				},
			}),
			Entry("machine has preserve='now' and nodeValue='now': should clear preserve annotation and set last-applied='now'", testCase{
				setup: setup{
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				nodeValue: machineutils.PreserveMachineAnnotationValueNow,
				expect: expect{
					lastAppliedNodeValue:   machineutils.PreserveMachineAnnotationValueNow,
					preserveAnnotationGone: true,
				},
			}),
			Entry("machine has preserve='now' and last-applied='now' and nodeValue='': should clear preserve annotation and set last-applied=''", testCase{
				setup: setup{
					machineAnnotations: map[string]string{
						machineutils.PreserveMachineAnnotationKey:              machineutils.PreserveMachineAnnotationValueNow,
						machineutils.LastAppliedNodePreserveValueAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				nodeValue: "",
				expect: expect{
					lastAppliedNodeValue:   "",
					preserveAnnotationGone: true,
				},
			}),
			Entry("machine has last-applied='now' and nodeValue='when-failed': should clear preserve annotation and overwrite last-applied='when-failed'", testCase{
				setup: setup{
					machineAnnotations: map[string]string{
						machineutils.LastAppliedNodePreserveValueAnnotationKey: machineutils.PreserveMachineAnnotationValueNow,
					},
				},
				nodeValue: machineutils.PreserveMachineAnnotationValueWhenFailed,
				expect: expect{
					lastAppliedNodeValue:   machineutils.PreserveMachineAnnotationValueWhenFailed,
					preserveAnnotationGone: true,
				},
			}),
		)
	})

	// Regression test for https://github.com/gardener/machine-controller-manager/issues/1141
	// A new Machine can get permanently stuck with empty phase when the worker retry budget is
	// exhausted by 409 Conflict errors from addMachineFinalizers.
	Describe("#reconcileClusterMachineKey", func() {
		It("should not look up the node of a machine with node label when running without target cluster", func() {
			stop := make(chan struct{})
			defer close(stop)

			// A machine restored from another cluster carries the node label, although the machine controller doesn't
			// manage any nodes without a target cluster.
			machine := &v1alpha1.Machine{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "machine-0",
					Namespace:  testNamespace,
					Labels:     map[string]string{v1alpha1.NodeLabelKey: "node-0"},
					Finalizers: []string{MCMFinalizerName},
				},
				Spec: v1alpha1.MachineSpec{
					Class:      v1alpha1.ClassSpec{Kind: "MachineClass", Name: "machine-class-0"},
					ProviderID: "fakeID-0",
				},
				Status: v1alpha1.MachineStatus{
					CurrentStatus: v1alpha1.CurrentStatus{Phase: v1alpha1.MachineAvailable, LastUpdateTime: metav1.Now()},
				},
			}
			machineClass := &v1alpha1.MachineClass{
				ObjectMeta: metav1.ObjectMeta{Name: "machine-class-0", Namespace: testNamespace, Finalizers: []string{MCMFinalizerName}},
				SecretRef:  &corev1.SecretReference{Name: "secret-0", Namespace: testNamespace},
			}
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "secret-0", Namespace: testNamespace}}

			c, trackers := createController(stop, testNamespace, []runtime.Object{machine, machineClass}, []runtime.Object{secret}, nil, nil, true)
			defer trackers.Stop()
			waitForCacheSync(stop, c)

			var (
				retry machineutils.RetryPeriod
				err   error
			)
			Expect(func() { retry, err = c.reconcileClusterMachine(context.TODO(), machine) }).NotTo(Panic())
			Expect(err).NotTo(HaveOccurred())
			Expect(retry).To(Equal(machineutils.LongRetry))
		})

		It("machine should have finalizer even after MaxRetries 409 conflicts on finalizer addition", func() {
			stop := make(chan struct{})
			defer close(stop)

			// Machine with no finalizer and empty phase — as created by MachineSet
			machine := &v1alpha1.Machine{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-machine",
					Namespace: testNamespace,
				},
			}

			c, trackers := createController(stop, testNamespace, []runtime.Object{machine}, nil, nil, nil, false)
			defer trackers.Stop()
			waitForCacheSync(stop, c)

			// Inject 409 Conflict on the first DefaultMaxRetries finalizer Update calls, then allow
			// subsequent calls to succeed.
			conflictErr := apierrors.NewConflict(
				schema.GroupResource{Group: "machine.sapcloud.io", Resource: "machines"},
				machine.Name,
				errors.New("the object has been modified; please apply your changes to the latest version and try again"),
			)
			conflictCallCount := 0
			fakeClient := c.controlMachineClient.(*fakemachineapi.FakeMachineV1alpha1)
			fakeClient.Fake.PrependReactor("update", "machines", func(action k8stesting.Action) (bool, runtime.Object, error) {
				// Allow UpdateStatus (subresource "status") through unconditionally.
				if action.GetSubresource() == "status" {
					return false, nil, nil
				}
				// Return a 409 for the first DefaultMaxRetries finalizer updates, then pass through.
				if conflictCallCount < worker.DefaultMaxRetries {
					conflictCallCount++
					return true, nil, conflictErr
				}
				return false, nil, nil
			})

			key := cache.MetaObjectToName(machine).String()

			// Run DefaultMaxRetries+5 iterations — without the fix this would exhaust the worker's
			// retry budget on the first DefaultMaxRetries calls and permanently strand the machine.
			for i := 0; i < worker.DefaultMaxRetries+5; i++ {
				_ = c.reconcileClusterMachineKey(key)
			}

			// Sync the lister so it reflects what the fake API server now holds.
			waitForCacheSync(stop, c)

			// The machine must have the finalizer; without the fix it would not (the key would have
			// been dropped from the queue before the Update could succeed).
			updatedMachine, err := c.controlMachineClient.Machines(testNamespace).Get(
				context.TODO(), machine.Name, metav1.GetOptions{},
			)
			Expect(err).NotTo(HaveOccurred())
			Expect(updatedMachine.Finalizers).To(
				ContainElement(MCMFinalizerName),
				"machine must have the MCM finalizer — 409 conflict errors must not prevent finalizer addition",
			)
		})
	})
})

var _ = Describe("#updateMachine", func() {
	DescribeTable("instance deletion suspension annotation changes", func(oldAnnotations, newAnnotations map[string]string) {
		stop := make(chan struct{})
		defer close(stop)

		deletionTimestamp := metav1.Now()
		oldMachine := &v1alpha1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "machine-0",
				Namespace:         testNamespace,
				DeletionTimestamp: &deletionTimestamp,
				Annotations:       oldAnnotations,
			},
		}
		newMachine := oldMachine.DeepCopy()
		newMachine.Annotations = newAnnotations

		c, trackers := createController(stop, testNamespace, nil, nil, nil, nil, true)
		defer trackers.Stop()

		c.updateMachine(oldMachine, newMachine)

		Expect(c.machineTerminationQueue.Len()).To(Equal(1))
		Expect(c.machineQueue.Len()).To(Equal(0))
	},
		Entry("annotation added", nil, map[string]string{
			v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
		}),
		Entry("annotation removed", map[string]string{
			v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
		}, nil),
	)

	It("does not enqueue a non-terminating machine when the annotation changes", func() {
		stop := make(chan struct{})
		defer close(stop)

		oldMachine := &v1alpha1.Machine{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "machine-0",
				Namespace: testNamespace,
			},
		}
		newMachine := oldMachine.DeepCopy()
		newMachine.Annotations = map[string]string{
			v1alpha1.AnnotationKeySuspendInstanceDeletionPrefix + "/" + terminationHookPurpose: terminationHookOwner,
		}

		c, trackers := createController(stop, testNamespace, nil, nil, nil, nil, true)
		defer trackers.Stop()

		c.updateMachine(oldMachine, newMachine)

		Expect(c.machineTerminationQueue.Len()).To(Equal(0))
		Expect(c.machineQueue.Len()).To(Equal(0))
	})
})
