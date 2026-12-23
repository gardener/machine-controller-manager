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
	steadyConditions := func() []v1.NodeCondition {
		return []v1.NodeCondition{
			{Type: v1.NodeReady, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeMemoryPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeDiskPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodePIDPressure, Status: v1.ConditionUnknown, Reason: "NodeStatusUnknown"},
			{Type: v1.NodeNetworkUnavailable, Status: v1.ConditionFalse, Reason: "RouteCreated"},
		}
	}

	It("does not report a change when conditions are identical", func() {
		conds := steadyConditions()

		Expect(nodeops.NodeConditionsHaveChanged(conds, conds)).To(BeFalse())
	})

	It("detects a status change on a condition", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Status = v1.ConditionTrue

		Expect(nodeops.NodeConditionsHaveChanged(old, updated)).To(BeTrue())
	})

	It("ignores a Reason change on a non-InPlaceUpdate condition", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Reason = "SomethingElse"

		Expect(nodeops.NodeConditionsHaveChanged(old, updated)).To(BeFalse())
	})

	It("detects a Reason change on the InPlaceUpdate condition", func() {
		old := []v1.NodeCondition{{Type: v1alpha1.NodeInPlaceUpdate, Status: v1.ConditionTrue, Reason: "UpdateFailed"}}
		updated := []v1.NodeCondition{{Type: v1alpha1.NodeInPlaceUpdate, Status: v1.ConditionTrue, Reason: v1alpha1.UpdateSuccessful}}

		Expect(nodeops.NodeConditionsHaveChanged(old, updated)).To(BeTrue())
	})

	It("detects an added and a removed condition", func() {
		old := []v1.NodeCondition{
			{Type: v1.NodeReady, Status: v1.ConditionTrue},
			{Type: v1.NodeDiskPressure, Status: v1.ConditionFalse},
		}
		updated := []v1.NodeCondition{
			{Type: v1.NodeReady, Status: v1.ConditionTrue},
			{Type: v1.NodeMemoryPressure, Status: v1.ConditionFalse}, // DiskPressure removed, MemoryPressure added
		}

		Expect(nodeops.NodeConditionsHaveChanged(old, updated)).To(BeTrue())
	})
})
