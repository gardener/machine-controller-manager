// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package nodeops_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"

	v1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/gardener/machine-controller-manager/pkg/util/nodeops"
)

func TestNodeOps(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "NodeOps Suite")
}

var _ = Describe("NodeConditionsHaveChanged", func() {
	// steady set as seen on a blocked/Unknown machine: a machine-only condition
	// (MachineJoined) plus the usual node-sourced conditions.
	steadyConditions := func() []v1.NodeCondition {
		return []v1.NodeCondition{
			{Type: v1alpha1.ConditionMachineJoined, Status: v1.ConditionTrue, Reason: "OK"},
			{Type: v1.NodeReady, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeMemoryPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeDiskPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodePIDPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeNetworkUnavailable, Status: v1.ConditionFalse, Reason: "RouteCreated"},
		}
	}

	It("does not report a change when identical conditions include a machine-only condition", func() {
		conds := steadyConditions()

		added, removed, changed := nodeops.NodeConditionsHaveChanged(conds, conds)

		Expect(changed).To(BeFalse(), "identical conditions (incl. machine-only MachineJoined) must not be reported as changed")
		Expect(added).To(BeEmpty())
		Expect(removed).To(BeEmpty())
	})

	It("ignores machine-only conditions even when only those differ", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Status = v1.ConditionFalse

		_, _, changed := nodeops.NodeConditionsHaveChanged(old, updated)

		Expect(changed).To(BeFalse(), "a difference confined to machine-only conditions must not count as a change")
	})

	It("detects a status change on a node-sourced condition", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[1].Status = v1.ConditionTrue

		added, _, changed := nodeops.NodeConditionsHaveChanged(old, updated)

		Expect(changed).To(BeTrue())
		Expect(added).To(HaveLen(1))
		Expect(added[0].Type).To(Equal(v1.NodeReady))
	})

	It("detects an added and a removed node-sourced condition", func() {
		old := []v1.NodeCondition{
			{Type: v1alpha1.ConditionMachineJoined, Status: v1.ConditionTrue},
			{Type: v1.NodeReady, Status: v1.ConditionTrue},
			{Type: v1.NodeDiskPressure, Status: v1.ConditionFalse},
		}
		updated := []v1.NodeCondition{
			{Type: v1alpha1.ConditionMachineJoined, Status: v1.ConditionTrue},
			{Type: v1.NodeReady, Status: v1.ConditionTrue},
			{Type: v1.NodeMemoryPressure, Status: v1.ConditionFalse}, // added
			// DiskPressure removed
		}

		added, removed, changed := nodeops.NodeConditionsHaveChanged(old, updated)

		Expect(changed).To(BeTrue())
		Expect(added).To(HaveLen(1))
		Expect(added[0].Type).To(Equal(v1.NodeMemoryPressure))
		Expect(removed).To(HaveLen(1))
		Expect(removed[0].Type).To(Equal(v1.NodeDiskPressure))
	})
})
