// SPDX-FileCopyrightText: Contributors to the Gardener project
//
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	bootstraptokenapi "k8s.io/cluster-bootstrap/token/api"
	bootstraptokenutil "k8s.io/cluster-bootstrap/token/util"

	"github.com/gardener/machine-controller-manager/pkg/apis/machine/v1alpha1"
)

var _ = Describe("userdata", func() {
	var (
		ctx               context.Context
		targetCoreClient  kubernetes.Interface
		machineController *controller

		machine         *v1alpha1.Machine
		tokenSecretName string
		userDataSecret  *corev1.Secret
	)

	const userDataTemplate = `"#!/bin/bash

mkdir -p "/var/lib/gardener-node-agent/credentials"

cat << EOF > "/var/lib/gardener-node-agent/credentials/bootstrap-token"
%s
	EOF
chmod "0640" "/var/lib/gardener-node-agent/credentials/bootstrap-token"
mkdir -p "/var/lib/gardener-node-agent"

mkdir -p "/var/lib/gardener-node-agent/credentials"

cat << EOF > "/var/lib/gardener-node-agent/credentials/machine-name"
%s
	EOF
chmod "0640" "/var/lib/gardener-node-agent/credentials/machine-name"
`

	getBootstrapToken := func() string {
		tokenSecret, err := targetCoreClient.CoreV1().Secrets(metav1.NamespaceSystem).Get(ctx, tokenSecretName, metav1.GetOptions{})
		Expect(err).NotTo(HaveOccurred())
		token := bootstraptokenutil.TokenFromIDAndSecret(
			string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenIDKey]),
			string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenSecretKey]),
		)
		return token
	}

	BeforeEach(func() {
		ctx = context.Background()
		targetCoreClient = fake.NewSimpleClientset()
		machineController = &controller{
			targetCoreClient: targetCoreClient,
		}

		machine = &v1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Name: "foo-machine", ResourceVersion: "1"}}
		_, tokenSecretName = getTokenIDAndSecretName(machine.Name)
		userDataSecret = &corev1.Secret{
			Data: map[string][]byte{
				"userData": fmt.Appendf(nil, userDataTemplate, "<<BOOTSTRAP_TOKEN>>", "<<MACHINE_NAME>>"),
			},
		}
	})

	Describe("#prepareUserDataForMachineCreation", func() {
		It("should generate a bootstrap token and replace the magic strings with the token and machine name", func() {
			Expect(machineController.prepareUserDataForMachineCreation(ctx, machine, userDataSecret)).To(Succeed())
			Expect(userDataSecret.Data["userData"]).To(Equal(fmt.Appendf(nil, userDataTemplate, getBootstrapToken(), machine.Name)))
		})

		It("should do nothing if there is no magic string", func() {
			userDataSecret.Data["userData"] = []byte("foobar")
			Expect(machineController.prepareUserDataForMachineCreation(ctx, machine, userDataSecret)).To(Succeed())
			Expect(userDataSecret.Data["userData"]).To(Equal([]byte("foobar")))
		})

		It("should fail if the secret does not contain a userData key", func() {
			delete(userDataSecret.Data, "userData")
			Expect(machineController.prepareUserDataForMachineCreation(ctx, machine, userDataSecret)).To(MatchError(ContainSubstring("userdata field not found in secret for machine")))
		})

		When("running without target cluster", func() {
			BeforeEach(func() {
				machineController.targetCoreClient = nil
			})

			It("should not generate a bootstrap token and keep the bootstrap token magic string but replace the machine name", func() {
				Expect(machineController.prepareUserDataForMachineCreation(ctx, machine, userDataSecret)).To(Succeed())
				Expect(userDataSecret.Data["userData"]).To(Equal(fmt.Appendf(nil, userDataTemplate, "<<BOOTSTRAP_TOKEN>>", machine.Name)))
			})

			It("should do nothing if there is no magic string", func() {
				userDataSecret.Data["userData"] = []byte("foobar")
				Expect(machineController.prepareUserDataForMachineCreation(ctx, machine, userDataSecret)).To(Succeed())
				Expect(userDataSecret.Data["userData"]).To(Equal([]byte("foobar")))
			})
		})
	})

	Describe("#createOrRefreshBootstrapToken", func() {
		const creationTimeout = 20 * time.Minute

		BeforeEach(func() {
			machineController.safetyOptions.MachineCreationTimeout = metav1.Duration{Duration: creationTimeout}
		})

		It("should create a new bootstrap token secret with all required fields", func() {
			tokenSecret, err := machineController.createOrRefreshBootstrapToken(ctx, machine)
			Expect(err).NotTo(HaveOccurred())
			Expect(tokenSecret.Namespace).To(Equal(metav1.NamespaceSystem))
			Expect(tokenSecret.Name).To(Equal(tokenSecretName))
			Expect(tokenSecret.Type).To(Equal(bootstraptokenapi.SecretTypeBootstrapToken))

			tokenID, _ := getTokenIDAndSecretName(machine.Name)
			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenIDKey])).To(Equal(tokenID))

			secretKey := string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenSecretKey])
			Expect(secretKey).To(HaveLen(16))
			Expect(secretKey).To(MatchRegexp(`^[0-9a-z]+$`))

			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenDescriptionKey])).To(ContainSubstring(machine.Name))
			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenUsageAuthentication])).To(Equal("true"))
			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenUsageSigningKey])).To(Equal("true"))

			expiry, parseErr := time.Parse(time.RFC3339, string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenExpirationKey]))
			Expect(parseErr).NotTo(HaveOccurred())
			Expect(expiry).To(BeTemporally("~", time.Now().Add(creationTimeout), time.Minute))

			_, getErr := targetCoreClient.CoreV1().Secrets(metav1.NamespaceSystem).Get(ctx, tokenSecretName, metav1.GetOptions{})
			Expect(getErr).NotTo(HaveOccurred())
		})

		It("should set BootstrapTokenExtraGroupsKey from bootstrapTokenAuthExtraGroups", func() {
			machineController.bootstrapTokenAuthExtraGroups = "system:bootstrappers:gardener:machine-controller-manager"

			tokenSecret, err := machineController.createOrRefreshBootstrapToken(ctx, machine)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenExtraGroupsKey])).To(Equal("system:bootstrappers:gardener:machine-controller-manager"))
		})

		It("should update an existing secret and regenerate the token secret key", func() {
			tokenID, _ := getTokenIDAndSecretName(machine.Name)
			existingSecret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:            tokenSecretName,
					Namespace:       metav1.NamespaceSystem,
					ResourceVersion: "42",
				},
				Type: bootstraptokenapi.SecretTypeBootstrapToken,
				Data: map[string][]byte{
					bootstraptokenapi.BootstrapTokenIDKey:     []byte(tokenID),
					bootstraptokenapi.BootstrapTokenSecretKey: []byte("oldsecretkey1234"),
				},
			}
			_, err := targetCoreClient.CoreV1().Secrets(metav1.NamespaceSystem).Create(ctx, existingSecret, metav1.CreateOptions{})
			Expect(err).NotTo(HaveOccurred())

			tokenSecret, err := machineController.createOrRefreshBootstrapToken(ctx, machine)
			Expect(err).NotTo(HaveOccurred())
			Expect(tokenSecret.Name).To(Equal(tokenSecretName))
			Expect(string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenIDKey])).To(Equal(tokenID))

			newSecretKey := string(tokenSecret.Data[bootstraptokenapi.BootstrapTokenSecretKey])
			Expect(newSecretKey).To(HaveLen(16))
			Expect(newSecretKey).To(MatchRegexp(`^[0-9a-z]+$`))
			Expect(newSecretKey).NotTo(Equal("oldsecretkey1234"))
		})

		It("should return an error when the Get call fails with a non-404 error", func() {
			fakeClient := targetCoreClient.(*fake.Clientset)
			fakeClient.PrependReactor("get", "secrets", func(_ k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, fmt.Errorf("unexpected get error")
			})

			_, err := machineController.createOrRefreshBootstrapToken(ctx, machine)
			Expect(err).To(MatchError("unexpected get error"))
		})
	})
})
