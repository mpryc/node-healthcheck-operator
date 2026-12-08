package controller

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	coordv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/medik8s/node-healthcheck-operator/v5/api/v1alpha1"
)

var _ = Describe("SBR BlockPerNode interop", func() {
	const (
		nodeName  = "sbr-unhealthy-worker"
		leaseName = "node-" + nodeName
	)
	var (
		nhc     *v1alpha1.NodeHealthCheck
		objects []client.Object
	)

	BeforeEach(func() {
		nhc = newNodeHealthCheck()
		nhc.Name = "sbr-interop"
		nhc.Spec.UnhealthyConditions = []v1alpha1.UnhealthyCondition{{
			Type:     corev1.NodeConditionType("SBRStorageUnhealthy"),
			Status:   corev1.ConditionTrue,
			Duration: metav1.Duration{Duration: unhealthyConditionDuration},
		}}
	})

	setup := func(unhealthyNow bool, healthyCount int) {
		unhealthy := newNode(nodeName, corev1.NodeConditionType("SBRStorageUnhealthy"), corev1.ConditionTrue, false, unhealthyNow).(*corev1.Node)
		// Real Node objects always carry Ready; NHC's Node update predicate
		// ignores status updates from Nodes without it.
		unhealthy.Status.Conditions = append(unhealthy.Status.Conditions, corev1.NodeCondition{
			Type: corev1.NodeReady, Status: corev1.ConditionTrue, LastTransitionTime: metav1.Now(),
		})
		objects = []client.Object{unhealthy}
		for i := 1; i <= healthyCount; i++ {
			objects = append(objects, newNode(fmt.Sprintf("sbr-healthy-%d", i), corev1.NodeReady, corev1.ConditionTrue, false, true))
		}
		objects = append(objects, nhc)
		for _, object := range objects {
			Expect(k8sClient.Create(context.Background(), object)).To(Succeed())
		}
	}

	setSBRCondition := func(status corev1.ConditionStatus) {
		node := &corev1.Node{}
		Expect(k8sClient.Get(context.Background(), client.ObjectKey{Name: nodeName}, node)).To(Succeed())
		for i := range node.Status.Conditions {
			if node.Status.Conditions[i].Type == corev1.NodeConditionType("SBRStorageUnhealthy") {
				node.Status.Conditions[i].Status = status
				node.Status.Conditions[i].LastTransitionTime = metav1.Now()
			}
		}
		Expect(k8sClient.Status().Update(context.Background(), node)).To(Succeed())
	}

	AfterEach(func() {
		for i := len(objects) - 1; i >= 0; i-- {
			if err := k8sClient.Delete(context.Background(), objects[i]); err != nil && !errors.IsNotFound(err) {
				Expect(err).NotTo(HaveOccurred())
			}
		}
		for _, templateCR := range newBaseCRs(nhc) {
			crList := &unstructured.UnstructuredList{Object: templateCR.Object}
			if err := k8sClient.List(context.Background(), crList); err == nil {
				for _, item := range crList.Items {
					item.SetFinalizers(nil)
					if err := k8sClient.Update(context.Background(), &item); err != nil && !errors.IsNotFound(err) {
						Expect(err).NotTo(HaveOccurred())
					}
					if err := k8sClient.Delete(context.Background(), &item); err != nil && !errors.IsNotFound(err) {
						Expect(err).NotTo(HaveOccurred())
					}
				}
			}
		}
		lease := &coordv1.Lease{}
		if err := k8sClient.Get(context.Background(), client.ObjectKey{Namespace: leaseNs, Name: leaseName}, lease); err == nil {
			Expect(k8sClient.Delete(context.Background(), lease)).To(Succeed())
		}
		clearEvents()
		time.Sleep(time.Second)
	})

	It("creates a remediation CR for SBRStorageUnhealthy=True", func() {
		setup(true, 2)
		Eventually(func(g Gomega) {
			g.Expect(findRemediationCRForNHC(nodeName, nhc)).NotTo(BeNil(), fmt.Sprintf("no remediation CR for %s", nodeName))
		}, "10s", "200ms").Should(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(k8sClient.Get(context.Background(), client.ObjectKeyFromObject(nhc), nhc)).To(Succeed())
			g.Expect(meta.FindStatusCondition(nhc.Status.Conditions, v1alpha1.ConditionTypeStormCooldownActive)).To(BeNil(),
				"an unset stormCooldownDuration must not activate storm cooldown")
		}, "5s", "200ms").Should(Succeed())
	})

	It("waits for the configured condition duration before remediating", func() {
		setup(false, 2)
		node := &corev1.Node{}
		Expect(k8sClient.Get(context.Background(), client.ObjectKey{Name: nodeName}, node)).To(Succeed())
		node.Status.Conditions[0].LastTransitionTime = metav1.Now()
		Expect(k8sClient.Status().Update(context.Background(), node)).To(Succeed())
		Consistently(func() *unstructured.Unstructured {
			return findRemediationCRForNHC(nodeName, nhc)
		}, 2*time.Second, "200ms").Should(BeNil(), "remediation started before the SBR condition duration elapsed")
		Eventually(func(g Gomega) {
			g.Expect(findRemediationCRForNHC(nodeName, nhc)).NotTo(BeNil())
		}, "15s", "200ms").Should(Succeed())
	})

	It("honors healthyDelay before deleting the remediation CR", func() {
		nhc.Spec.HealthyDelay = &metav1.Duration{Duration: 2 * time.Second}
		setup(true, 2)
		var cr *unstructured.Unstructured
		Eventually(func(g Gomega) {
			cr = findRemediationCRForNHC(nodeName, nhc)
			g.Expect(cr).NotTo(BeNil())
		}, "10s", "200ms").Should(Succeed())

		setSBRCondition(corev1.ConditionFalse)
		Consistently(func(g Gomega) {
			g.Expect(findRemediationCRForNHC(nodeName, nhc)).NotTo(BeNil())
		}, time.Second, "200ms").Should(Succeed(), "remediation was deleted before healthyDelay elapsed")
		Eventually(func(g Gomega) {
			g.Expect(findRemediationCRForNHC(nodeName, nhc)).To(BeNil())
		}, "5s", "200ms").Should(Succeed())
	})

	It("does not remediate below minHealthy", func() {
		// One unhealthy and one healthy node is 50%, below the 51% reference
		// minHealthy. NHC must not create a request.
		setup(true, 1)
		Consistently(func() *unstructured.Unstructured {
			return findRemediationCRForNHC(nodeName, nhc)
		}, 2*time.Second, "200ms").Should(BeNil())
	})

	It("does not remediate while pauseRequests is set", func() {
		nhc.Spec.PauseRequests = []string{"SBR maintenance window"}
		setup(true, 2)
		Consistently(func() *unstructured.Unstructured {
			return findRemediationCRForNHC(nodeName, nhc)
		}, 2*time.Second, "200ms").Should(BeNil())
	})
})
