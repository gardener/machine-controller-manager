// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

// Package nodeops is used to provide the node functionalities
package nodeops

import (
	"context"
	"fmt"
	"strings"

	v1alpha1 "github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	clientset "k8s.io/client-go/kubernetes"
	clientretry "k8s.io/client-go/util/retry"
)

// CloneAndAddCondition adds condition to the conditions slice if it has changed.
func CloneAndAddCondition(conditions []v1.NodeCondition, condition v1.NodeCondition) ([]v1.NodeCondition, bool) {
	if condition.Type == "" || condition.Status == "" {
		return conditions, false
	}
	// Clone
	var newConditions []v1.NodeCondition
	updated := true

	for _, existingCondition := range conditions {
		if existingCondition.Type != condition.Type { // filter out the condition that is being updated
			newConditions = append(newConditions, existingCondition)
		} else { // condition with this type already exists
			updated = existingCondition.Status != condition.Status || existingCondition.Reason != condition.Reason || existingCondition.Message != condition.Message
			if existingCondition.Status == condition.Status && existingCondition.Reason == condition.Reason {
				// condition status and reason are  the same, keep existing transition time
				condition.LastTransitionTime = existingCondition.LastTransitionTime
			}
		}
	}

	newConditions = append(newConditions, condition)
	return newConditions, updated
}

// AddOrUpdateCondition adds a condition to the condition list. Returns a new copy of updated Node
func AddOrUpdateCondition(node *v1.Node, condition v1.NodeCondition) *v1.Node {
	newNode := node.DeepCopy()
	nodeConditions := newNode.Status.Conditions
	newNode.Status.Conditions, _ = CloneAndAddCondition(nodeConditions, condition)
	return newNode
}

// GetCondition returns a condition matching the type from the node's status
func GetCondition(node *v1.Node, conditionType v1.NodeConditionType) *v1.NodeCondition {
	if node == nil {
		return nil
	}
	for _, c := range node.Status.Conditions {
		if c.Type == conditionType {
			return &c
		}
	}
	return nil
}

// GetNodeCondition get the nodes condition matching the specified type
func GetNodeCondition(ctx context.Context, c clientset.Interface, nodeName string, conditionType v1.NodeConditionType) (*v1.NodeCondition, error) {
	node, err := c.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	return GetCondition(node, conditionType), nil
}

// AddOrUpdateConditionsOnNode adds a condition to the node's status
func AddOrUpdateConditionsOnNode(ctx context.Context, c clientset.Interface, nodeName string, condition v1.NodeCondition) (*v1.Node, error) {
	firstTry := true
	var updatedNode *v1.Node
	err := clientretry.RetryOnConflict(Backoff, func() error {
		var err error
		var oldNode *v1.Node
		// First we try getting node from the API server cache, as it's cheaper. If it fails
		// we get it from etcd to be sure to have fresh data.
		if firstTry {
			oldNode, err = c.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{ResourceVersion: "0"})
			firstTry = false
		} else {
			oldNode, err = c.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
		}

		if err != nil {
			return err
		}

		var newNode *v1.Node
		oldNodeCopy := oldNode
		newNode = AddOrUpdateCondition(oldNodeCopy, condition)
		updatedNode, err = UpdateNodeConditions(ctx, c, nodeName, oldNode, newNode)
		return err
	})
	return updatedNode, err
}

// UpdateNodeConditions is for updating the node conditions from oldNode to the newNode
// using the node's UpdateStatus() method
func UpdateNodeConditions(ctx context.Context, c clientset.Interface, nodeName string, oldNode *v1.Node, newNode *v1.Node) (*v1.Node, error) {
	newNodeClone := oldNode.DeepCopy()
	newNodeClone.Status.Conditions = newNode.Status.Conditions
	updatedNode, err := c.CoreV1().Nodes().UpdateStatus(ctx, newNodeClone, metav1.UpdateOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to create/update conditions on node %q: %v", nodeName, err)
	}
	return updatedNode, nil
}

// NodeConditionsHaveChanged reports whether any node condition was added, removed, or had its
// status changed between oldConditions and newConditions. For [v1alpha1.NodeInPlaceUpdate] a
// Reason change is also treated as a change. Additionally returns a summary of the status
// transitions of conditions belonging to nodeHealthConditions
func NodeConditionsHaveChanged(oldConditions, newConditions []v1.NodeCondition, nodeHealthConditions sets.Set[v1.NodeConditionType]) (bool, string) {
	oldByType := make(map[v1.NodeConditionType]v1.NodeCondition, len(oldConditions))
	for _, c := range oldConditions {
		oldByType[c.Type] = c
	}
	newByType := make(map[v1.NodeConditionType]v1.NodeCondition, len(newConditions))
	for _, c := range newConditions {
		newByType[c.Type] = c
	}

	changed := len(oldConditions) != len(newConditions)
	for _, c := range newConditions {
		if changed {
			break
		}
		oldC, exists := oldByType[c.Type]
		if !exists || oldC.Status != c.Status || (c.Type == v1alpha1.NodeInPlaceUpdate && oldC.Reason != c.Reason) {
			changed = true
		}
	}
	if !changed {
		return false, ""
	}

	status := func(byType map[v1.NodeConditionType]v1.NodeCondition, t v1.NodeConditionType) string {
		if c, ok := byType[t]; ok {
			return string(c.Status)
		}
		return "<none>"
	}
	var conditionChanges []string
	for t := range nodeHealthConditions {
		if from, to := status(oldByType, t), status(newByType, t); from != to {
			conditionChanges = append(conditionChanges, fmt.Sprintf("%s: changed from %s to %s", t, from, to))
		}
	}
	return true, strings.Join(conditionChanges, ", ")
}
