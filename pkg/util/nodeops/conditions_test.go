// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package nodeops_test

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	v1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	"github.com/gardener/machine-controller-manager/pkg/util/nodeops"
)

func TestNodeOps(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "NodeOps Suite")
}

var _ = Describe("NodeConditionsHaveChanged", func() {
	noneRelevant := sets.New[v1.NodeConditionType]()

	// changed returns only the "has changed" bool, discarding the health summary.
	changed := func(old, updated []v1.NodeCondition) bool {
		c, _ := nodeops.NodeConditionsHaveChanged(old, updated, noneRelevant)
		return c
	}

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

		Expect(changed(conds, conds)).To(BeFalse())
	})

	It("detects a status change on a condition", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Status = v1.ConditionTrue

		Expect(changed(old, updated)).To(BeTrue())
	})

	It("ignores a Reason change on a non-InPlaceUpdate condition", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Reason = "SomethingElse"

		Expect(changed(old, updated)).To(BeFalse())
	})

	It("detects a Reason change on the InPlaceUpdate condition", func() {
		old := []v1.NodeCondition{{Type: v1alpha1.NodeInPlaceUpdate, Status: v1.ConditionTrue, Reason: "UpdateFailed"}}
		updated := []v1.NodeCondition{{Type: v1alpha1.NodeInPlaceUpdate, Status: v1.ConditionTrue, Reason: v1alpha1.UpdateSuccessful}}

		Expect(changed(old, updated)).To(BeTrue())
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

		Expect(changed(old, updated)).To(BeTrue())
	})

	It("summarizes only the status transitions of health-relevant conditions", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[0].Status = v1.ConditionTrue          // NodeReady: Unknown -> True (health-relevant)
		updated[1].Status = v1.ConditionTrue          // MemoryPressure: changes but not health-relevant
		relevant := sets.New(v1.NodeReady)

		isChanged, summary := nodeops.NodeConditionsHaveChanged(old, updated, relevant)

		Expect(isChanged).To(BeTrue())
		Expect(summary).To(Equal("Ready: changed from Unknown to True"))
	})

	It("returns an empty summary when no health-relevant condition changed status", func() {
		old := steadyConditions()
		updated := steadyConditions()
		updated[1].Status = v1.ConditionTrue // only a non-relevant condition changes
		relevant := sets.New(v1.NodeReady)

		isChanged, summary := nodeops.NodeConditionsHaveChanged(old, updated, relevant)

		Expect(isChanged).To(BeTrue())
		Expect(summary).To(BeEmpty())
	})
})
