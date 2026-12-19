/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
)

// validSpec returns the smallest spec the API accepts.
func validSpec(envs ...platformv1alpha1.Environment) platformv1alpha1.TenantSpec {
	return platformv1alpha1.TenantSpec{
		Owners: []platformv1alpha1.TenantOwner{
			{Kind: platformv1alpha1.OwnerKindUser, Name: "alice@example.com"},
		},
		Environments: envs,
	}
}

func newTestReconciler(recorder *events.FakeRecorder) *TenantReconciler {
	reconciler := &TenantReconciler{
		Client: k8sClient,
		Scheme: k8sClient.Scheme(),
	}
	if recorder != nil {
		reconciler.Recorder = recorder
	}
	return reconciler
}

func reconcileTenant(ctx context.Context, name string) {
	reconcileTenantWith(ctx, newTestReconciler(nil), name)
}

func reconcileTenantWith(ctx context.Context, reconciler *TenantReconciler, name string) {
	for range 20 {
		result, err := reconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: name}})
		Expect(err).NotTo(HaveOccurred())
		if result.RequeueAfter == 0 {
			return
		}
		if result.RequeueAfter > 0 {
			var namespaces corev1.NamespaceList
			Expect(k8sClient.List(ctx, &namespaces, client.MatchingLabels{"platform.learn.dev/tenant": name})).To(Succeed())
			for i := range namespaces.Items {
				namespace := &namespaces.Items[i]
				if !namespace.DeletionTimestamp.IsZero() && len(namespace.Spec.Finalizers) > 0 {
					namespace.Spec.Finalizers = nil
					Expect(k8sClient.SubResource("finalize").Update(ctx, namespace)).To(Succeed())
				}
			}
			time.Sleep(result.RequeueAfter)
		}
	}
	Fail("Tenant reconciliation did not finish within 20 attempts")
}

func deleteTenantAndReconcile(ctx context.Context, name string) {
	var tenant platformv1alpha1.Tenant
	err := k8sClient.Get(ctx, types.NamespacedName{Name: name}, &tenant)
	if errors.IsNotFound(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient.Delete(ctx, &tenant)).To(Succeed())
	reconcileTenant(ctx, name)
}

func cleanupNamespace(ctx context.Context, name string) {
	var namespace corev1.Namespace
	err := k8sClient.Get(ctx, types.NamespacedName{Name: name}, &namespace)
	if errors.IsNotFound(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient.Delete(ctx, &namespace)).To(Succeed())
}

var _ = Describe("Tenant Controller", func() {
	Context("When reconciling a resource", func() {
		// Tenant is cluster-scoped: no namespace.
		const resourceName = "test-resource"

		ctx := context.Background()

		typeNamespacedName := types.NamespacedName{Name: resourceName}
		tenant := &platformv1alpha1.Tenant{}

		BeforeEach(func() {
			By("creating the custom resource for the Kind Tenant")
			err := k8sClient.Get(ctx, typeNamespacedName, tenant)
			if err != nil && errors.IsNotFound(err) {
				resource := &platformv1alpha1.Tenant{
					ObjectMeta: metav1.ObjectMeta{Name: resourceName},
					Spec:       validSpec(platformv1alpha1.EnvironmentDev),
				}
				Expect(k8sClient.Create(ctx, resource)).To(Succeed())
			}
		})

		AfterEach(func() {
			By("Cleanup the specific resource instance Tenant")
			deleteTenantAndReconcile(ctx, resourceName)
		})

		It("should successfully reconcile the resource", func() {
			By("Reconciling the created resource")
			reconcileTenant(ctx, resourceName)

			namespace := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "test-resource-dev"}, namespace)).To(Succeed())
			Expect(namespace.Labels).To(HaveKeyWithValue("platform.learn.dev/tenant", resourceName))

			currentTenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, typeNamespacedName, currentTenant)).To(Succeed())
			// Ownership is proven by the UID annotation, not an owner reference (ADR 0002).
			Expect(namespace.Annotations).To(HaveKeyWithValue("platform.learn.dev/tenant-uid", string(currentTenant.UID)))
			Expect(namespace.OwnerReferences).To(BeEmpty())
			Expect(currentTenant.Status.Namespaces).To(Equal([]string{"test-resource-dev"}))
			condition := meta.FindStatusCondition(currentTenant.Status.Conditions, platformv1alpha1.ConditionNamespacesReady)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionTrue))

			resourceVersion := namespace.ResourceVersion
			reconcileTenant(ctx, resourceName)
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: namespace.Name}, namespace)).To(Succeed())
			Expect(namespace.ResourceVersion).To(Equal(resourceVersion))
		})
	})

	Context("Namespace reconciliation", func() {
		ctx := context.Background()

		createAndReconcile := func(name string, policy platformv1alpha1.NamespaceDeletionPolicy, environments ...platformv1alpha1.Environment) {
			tenant := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       validSpec(environments...),
			}
			tenant.Spec.NamespaceDeletionPolicy = policy
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, name)
		}

		It("retains a removed environment without Tenant ownership", func() {
			const tenantName = "retain-environment"
			const retainedNamespace = "retain-environment-staging"
			createAndReconcile(tenantName, platformv1alpha1.NamespaceDeletionPolicyRetain,
				platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentStaging)
			DeferCleanup(func() { cleanupNamespace(ctx, retainedNamespace) })
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: tenantName}, tenant)).To(Succeed())
			tenant.Spec.Environments = []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, tenantName)

			namespace := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: retainedNamespace}, namespace)).To(Succeed())
			Expect(namespace.Labels).NotTo(HaveKey("platform.learn.dev/tenant"))
			Expect(namespace.Labels).NotTo(HaveKey("platform.learn.dev/environment"))
			Expect(namespace.Labels).NotTo(HaveKey("app.kubernetes.io/managed-by"))
			Expect(metav1.GetControllerOf(namespace)).To(BeNil())
		})

		It("deletes a removed environment when policy is Delete", func() {
			const tenantName = "delete-environment"
			const obsoleteNamespace = "delete-environment-staging"
			createAndReconcile(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete,
				platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentStaging)
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: tenantName}, tenant)).To(Succeed())
			tenant.Spec.Environments = []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, tenantName)

			namespace := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: obsoleteNamespace}, namespace)).To(Succeed())
			Expect(namespace.DeletionTimestamp).NotTo(BeZero())
		})

		It("retains namespaces when a Tenant is deleted with Retain policy", func() {
			const tenantName = "retain-tenant-delete"
			const retainedNamespace = "retain-tenant-delete-dev"
			createAndReconcile(tenantName, platformv1alpha1.NamespaceDeletionPolicyRetain, platformv1alpha1.EnvironmentDev)
			DeferCleanup(func() { cleanupNamespace(ctx, retainedNamespace) })
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			deleteTenantAndReconcile(ctx, tenantName)

			namespace := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: retainedNamespace}, namespace)).To(Succeed())
			Expect(namespace.Labels).NotTo(HaveKey("platform.learn.dev/tenant"))
			Expect(metav1.GetControllerOf(namespace)).To(BeNil())
		})

		It("deletes namespaces when a Tenant is deleted with Delete policy", func() {
			const tenantName = "delete-tenant-delete"
			const deletedNamespace = "delete-tenant-delete-dev"
			createAndReconcile(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete, platformv1alpha1.EnvironmentDev)
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			deleteTenantAndReconcile(ctx, tenantName)

			namespace := &corev1.Namespace{}
			err := k8sClient.Get(ctx, types.NamespacedName{Name: deletedNamespace}, namespace)
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})
	})

	Context("Namespace ownership and drift", func() {
		ctx := context.Background()

		createTenant := func(name string, policy platformv1alpha1.NamespaceDeletionPolicy, environments ...platformv1alpha1.Environment) *platformv1alpha1.Tenant {
			tenant := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       validSpec(environments...),
			}
			tenant.Spec.NamespaceDeletionPolicy = policy
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
			return tenant
		}
		getTenant := func(name string) *platformv1alpha1.Tenant {
			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			return tenant
		}
		getNamespace := func(name string) *corev1.Namespace {
			namespace := &corev1.Namespace{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, namespace)).To(Succeed())
			return namespace
		}

		It("refuses an existing unmanaged namespace and reports it in status", func() {
			const tenantName = "conflict"
			const namespaceName = "conflict-dev"
			existing := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespaceName, Labels: map[string]string{"owner": "someone"}}}
			Expect(k8sClient.Create(ctx, existing)).To(Succeed())
			DeferCleanup(func() { cleanupNamespace(ctx, namespaceName) })
			createTenant(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete, platformv1alpha1.EnvironmentDev)
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			recorder := events.NewFakeRecorder(10)
			_, err := newTestReconciler(recorder).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: tenantName}})
			Expect(err).To(HaveOccurred())

			condition := meta.FindStatusCondition(getTenant(tenantName).Status.Conditions, platformv1alpha1.ConditionNamespacesReady)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal("NamespaceConflict"))
			Expect(recorder.Events).To(Receive(HavePrefix("Warning NamespaceConflict")))

			namespace := getNamespace(namespaceName)
			Expect(namespace.Labels).To(Equal(map[string]string{"owner": "someone", "kubernetes.io/metadata.name": namespaceName}))
			Expect(namespace.Annotations).NotTo(HaveKey("platform.learn.dev/tenant-uid"))
		})

		It("does not delete a namespace that only copies the tenant label", func() {
			const tenantName = "label-only"
			const foreignNamespace = "label-only-foreign"
			foreign := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
				Name:   foreignNamespace,
				Labels: map[string]string{"platform.learn.dev/tenant": tenantName},
			}}
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
			DeferCleanup(func() { cleanupNamespace(ctx, foreignNamespace) })
			createTenant(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete, platformv1alpha1.EnvironmentDev)
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			reconcileTenant(ctx, tenantName)
			Expect(getNamespace(foreignNamespace).DeletionTimestamp).To(BeNil())

			deleteTenantAndReconcile(ctx, tenantName)
			Expect(getNamespace(foreignNamespace).DeletionTimestamp).To(BeNil())
		})

		It("restores managed labels removed by hand and drops removed tags", func() {
			const tenantName = "drift"
			const namespaceName = "drift-dev"
			tenant := createTenant(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete, platformv1alpha1.EnvironmentDev)
			tenant = getTenant(tenant.Name)
			tenant.Spec.Tags = map[string]platformv1alpha1.TagValue{"team": "payments"}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })
			reconcileTenant(ctx, tenantName)
			Expect(getNamespace(namespaceName).Labels).To(HaveKeyWithValue("team", "payments"))

			By("removing the environment label by hand")
			namespace := getNamespace(namespaceName)
			before := namespace.DeepCopy()
			delete(namespace.Labels, "platform.learn.dev/environment")
			Expect(k8sClient.Patch(ctx, namespace, client.MergeFrom(before))).To(Succeed())
			reconcileTenant(ctx, tenantName)
			Expect(getNamespace(namespaceName).Labels).To(HaveKeyWithValue("platform.learn.dev/environment", "dev"))

			By("removing the tag from the spec")
			tenant = getTenant(tenantName)
			tenant.Spec.Tags = nil
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, tenantName)
			Expect(getNamespace(namespaceName).Labels).NotTo(HaveKey("team"))
		})

		It("adopts a retained namespace when its environment is added back", func() {
			const tenantName = "readd"
			const namespaceName = "readd-staging"
			createTenant(tenantName, platformv1alpha1.NamespaceDeletionPolicyRetain,
				platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentStaging)
			DeferCleanup(func() { cleanupNamespace(ctx, namespaceName) })
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })
			reconcileTenant(ctx, tenantName)

			tenant := getTenant(tenantName)
			tenant.Spec.Environments = []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, tenantName)
			Expect(getNamespace(namespaceName).Annotations).To(HaveKeyWithValue("platform.learn.dev/retained-from", tenantName))

			tenant = getTenant(tenantName)
			tenant.Spec.Environments = []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentStaging}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			recorder := events.NewFakeRecorder(10)
			reconcileTenantWith(ctx, newTestReconciler(recorder), tenantName)

			namespace := getNamespace(namespaceName)
			Expect(namespace.Labels).To(HaveKeyWithValue("platform.learn.dev/tenant", tenantName))
			Expect(namespace.Annotations).To(HaveKeyWithValue("platform.learn.dev/tenant-uid", string(tenant.UID)))
			Expect(namespace.Annotations).NotTo(HaveKey("platform.learn.dev/retained-from"))
			Expect(recorder.Events).To(Receive(HavePrefix("Normal NamespaceAdopted")))
		})

		It("emits an event when it creates a namespace", func() {
			const tenantName = "events"
			createTenant(tenantName, platformv1alpha1.NamespaceDeletionPolicyDelete, platformv1alpha1.EnvironmentDev)
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, tenantName) })

			recorder := events.NewFakeRecorder(10)
			reconcileTenantWith(ctx, newTestReconciler(recorder), tenantName)
			Expect(recorder.Events).To(Receive(Equal("Normal NamespaceCreated Created Namespace \"events-dev\"")))
		})
	})

	Context("ResourceQuota reconciliation", func() {
		ctx := context.Background()

		quantity := func(value string) *resource.Quantity {
			q := resource.MustParse(value)
			return &q
		}
		getQuota := func(namespace string) (*corev1.ResourceQuota, error) {
			quota := &corev1.ResourceQuota{}
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: tenantbuilder.ResourceQuotaName}, quota)
			return quota, err
		}
		updateTenant := func(name string, mutate func(*platformv1alpha1.Tenant)) {
			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			mutate(tenant)
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, name)
		}
		createTenant := func(name string, quota *platformv1alpha1.QuotaConfig) *platformv1alpha1.Tenant {
			tenant := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev),
			}
			tenant.Spec.NamespaceDeletionPolicy = platformv1alpha1.NamespaceDeletionPolicyDelete
			tenant.Spec.Quota = quota
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, name) })
			reconcileTenant(ctx, name)
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			return tenant
		}

		It("creates a quota owned by the Tenant, and a second run changes nothing", func() {
			tenant := createTenant("quota-create", &platformv1alpha1.QuotaConfig{CPU: quantity("4"), Pods: new(int32(20))})

			quota, err := getQuota("quota-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(metav1.IsControlledBy(quota, tenant)).To(BeTrue())
			// The quota limits requests.cpu (what pods ask for), not limits.cpu.
			Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsCPU, resource.DecimalSI).String()).To(Equal("4"))
			Expect(quota.Spec.Hard.Name(corev1.ResourcePods, resource.DecimalSI).String()).To(Equal("20"))
			Expect(quota.Labels).To(HaveKeyWithValue("platform.learn.dev/tenant", "quota-create"))

			resourceVersion := quota.ResourceVersion
			reconcileTenant(ctx, "quota-create")
			quota, err = getQuota("quota-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(quota.ResourceVersion).To(Equal(resourceVersion))
		})

		It("updates the quota, restores a hand edit, and deletes it when spec.quota is removed", func() {
			createTenant("quota-update", &platformv1alpha1.QuotaConfig{CPU: quantity("4"), Memory: quantity("8Gi")})

			By("changing the CPU limit and dropping the memory limit in the spec")
			updateTenant("quota-update", func(t *platformv1alpha1.Tenant) {
				t.Spec.Quota = &platformv1alpha1.QuotaConfig{CPU: quantity("2")}
			})
			quota, err := getQuota("quota-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsCPU, resource.DecimalSI).String()).To(Equal("2"))
			Expect(quota.Spec.Hard).NotTo(HaveKey(corev1.ResourceRequestsMemory))

			By("editing the quota by hand")
			before := quota.DeepCopy()
			quota.Spec.Hard[corev1.ResourceRequestsCPU] = resource.MustParse("100")
			Expect(k8sClient.Patch(ctx, quota, client.MergeFrom(before))).To(Succeed())
			reconcileTenant(ctx, "quota-update")
			quota, err = getQuota("quota-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(quota.Spec.Hard.Name(corev1.ResourceRequestsCPU, resource.DecimalSI).String()).To(Equal("2"))

			By("removing spec.quota")
			updateTenant("quota-update", func(t *platformv1alpha1.Tenant) { t.Spec.Quota = nil })
			_, err = getQuota("quota-update-dev")
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("refuses a quota with the same name created by someone else", func() {
			createTenant("quota-conflict", nil)
			foreign := &corev1.ResourceQuota{
				ObjectMeta: metav1.ObjectMeta{Namespace: "quota-conflict-dev", Name: tenantbuilder.ResourceQuotaName},
				Spec:       corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("5")}},
			}
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())

			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "quota-conflict"}, tenant)).To(Succeed())
			tenant.Spec.Quota = &platformv1alpha1.QuotaConfig{CPU: quantity("4")}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			_, err := newTestReconciler(nil).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "quota-conflict"}})
			Expect(err).To(HaveOccurred())

			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "quota-conflict"}, tenant)).To(Succeed())
			condition := meta.FindStatusCondition(tenant.Status.Conditions, platformv1alpha1.ConditionNamespacesReady)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal("ResourceQuotaConflict"))

			quota, err := getQuota("quota-conflict-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(quota.Spec.Hard).To(HaveLen(1))
			Expect(quota.Spec.Hard.Name(corev1.ResourcePods, resource.DecimalSI).String()).To(Equal("5"))
		})
	})

	Context("LimitRange reconciliation", func() {
		ctx := context.Background()

		quantity := func(value string) *resource.Quantity {
			q := resource.MustParse(value)
			return &q
		}
		getLimitRange := func(namespace string) (*corev1.LimitRange, error) {
			limitRange := &corev1.LimitRange{}
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: tenantbuilder.LimitRangeName}, limitRange)
			return limitRange, err
		}
		defaultCPU := func(limitRange *corev1.LimitRange) string {
			Expect(limitRange.Spec.Limits).To(HaveLen(1))
			return limitRange.Spec.Limits[0].DefaultRequest.Name(corev1.ResourceCPU, resource.DecimalSI).String()
		}
		updateTenant := func(name string, mutate func(*platformv1alpha1.Tenant)) {
			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			mutate(tenant)
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, name)
		}
		createTenant := func(name string, quota *platformv1alpha1.QuotaConfig) *platformv1alpha1.Tenant {
			tenant := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev),
			}
			tenant.Spec.NamespaceDeletionPolicy = platformv1alpha1.NamespaceDeletionPolicyDelete
			tenant.Spec.Quota = quota
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, name) })
			reconcileTenant(ctx, name)
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			return tenant
		}

		It("creates a LimitRange owned by the Tenant, and a second run changes nothing", func() {
			tenant := createTenant("limits-create", &platformv1alpha1.QuotaConfig{CPU: quantity("4"), Memory: quantity("8Gi")})

			limitRange, err := getLimitRange("limits-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(metav1.IsControlledBy(limitRange, tenant)).To(BeTrue())
			Expect(limitRange.Spec.Limits[0].Type).To(Equal(corev1.LimitTypeContainer))
			Expect(defaultCPU(limitRange)).To(Equal("100m"))
			Expect(limitRange.Spec.Limits[0].DefaultRequest.Name(corev1.ResourceMemory, resource.BinarySI).String()).To(Equal("128Mi"))

			resourceVersion := limitRange.ResourceVersion
			reconcileTenant(ctx, "limits-create")
			limitRange, err = getLimitRange("limits-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(limitRange.ResourceVersion).To(Equal(resourceVersion))
		})

		It("creates no LimitRange for a pods-only quota", func() {
			createTenant("limits-pods", &platformv1alpha1.QuotaConfig{Pods: new(int32(10))})
			_, err := getLimitRange("limits-pods-dev")
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("clamps the default to a small quota, restores a hand edit, and deletes it when spec.quota is removed", func() {
			createTenant("limits-update", &platformv1alpha1.QuotaConfig{CPU: quantity("4")})

			By("lowering the CPU quota below the 100m default")
			updateTenant("limits-update", func(t *platformv1alpha1.Tenant) {
				t.Spec.Quota = &platformv1alpha1.QuotaConfig{CPU: quantity("50m")}
			})
			limitRange, err := getLimitRange("limits-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(defaultCPU(limitRange)).To(Equal("50m"))

			By("editing the LimitRange by hand")
			before := limitRange.DeepCopy()
			limitRange.Spec.Limits[0].DefaultRequest[corev1.ResourceCPU] = resource.MustParse("1")
			Expect(k8sClient.Patch(ctx, limitRange, client.MergeFrom(before))).To(Succeed())
			reconcileTenant(ctx, "limits-update")
			limitRange, err = getLimitRange("limits-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(defaultCPU(limitRange)).To(Equal("50m"))

			By("removing spec.quota")
			updateTenant("limits-update", func(t *platformv1alpha1.Tenant) { t.Spec.Quota = nil })
			_, err = getLimitRange("limits-update-dev")
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("refuses a LimitRange with the same name created by someone else", func() {
			createTenant("limits-conflict", nil)
			foreign := &corev1.LimitRange{
				ObjectMeta: metav1.ObjectMeta{Namespace: "limits-conflict-dev", Name: tenantbuilder.LimitRangeName},
				Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{
					Type:           corev1.LimitTypeContainer,
					DefaultRequest: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1")},
				}}},
			}
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())

			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "limits-conflict"}, tenant)).To(Succeed())
			tenant.Spec.Quota = &platformv1alpha1.QuotaConfig{CPU: quantity("4")}
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			_, err := newTestReconciler(nil).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "limits-conflict"}})
			Expect(err).To(HaveOccurred())

			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "limits-conflict"}, tenant)).To(Succeed())
			condition := meta.FindStatusCondition(tenant.Status.Conditions, platformv1alpha1.ConditionNamespacesReady)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal("LimitRangeConflict"))

			limitRange, err := getLimitRange("limits-conflict-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(defaultCPU(limitRange)).To(Equal("1"))

			By("not creating the quota while the LimitRange step fails")
			quota := &corev1.ResourceQuota{}
			err = k8sClient.Get(ctx, types.NamespacedName{Namespace: "limits-conflict-dev", Name: tenantbuilder.ResourceQuotaName}, quota)
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})
	})

	Context("NetworkPolicy reconciliation", func() {
		ctx := context.Background()

		getPolicy := func(namespace string) (*networkingv1.NetworkPolicy, error) {
			policy := &networkingv1.NetworkPolicy{}
			err := k8sClient.Get(ctx, types.NamespacedName{Namespace: namespace, Name: tenantbuilder.NetworkPolicyName}, policy)
			return policy, err
		}
		updateTenant := func(name string, mutate func(*platformv1alpha1.Tenant)) {
			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			mutate(tenant)
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			reconcileTenant(ctx, name)
		}
		createTenant := func(name string, mode platformv1alpha1.NetworkIsolation) *platformv1alpha1.Tenant {
			tenant := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: name},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev),
			}
			tenant.Spec.NamespaceDeletionPolicy = platformv1alpha1.NamespaceDeletionPolicyDelete
			tenant.Spec.NetworkIsolation = mode
			Expect(k8sClient.Create(ctx, tenant)).To(Succeed())
			DeferCleanup(func() { deleteTenantAndReconcile(ctx, name) })
			reconcileTenant(ctx, name)
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, tenant)).To(Succeed())
			return tenant
		}

		It("defaults to Strict and creates an owned policy, and a second run changes nothing", func() {
			tenant := createTenant("netpol-create", "") // empty: the API server applies the Strict default
			Expect(tenant.Spec.NetworkIsolation).To(Equal(platformv1alpha1.NetworkIsolationStrict))

			policy, err := getPolicy("netpol-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(metav1.IsControlledBy(policy, tenant)).To(BeTrue())
			Expect(policy.Spec.PolicyTypes).To(ConsistOf(networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress))
			Expect(policy.Spec.Ingress).To(HaveLen(1))
			Expect(policy.Spec.Egress).To(HaveLen(2))

			resourceVersion := policy.ResourceVersion
			reconcileTenant(ctx, "netpol-create")
			policy, err = getPolicy("netpol-create-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(policy.ResourceVersion).To(Equal(resourceVersion))
		})

		It("creates no policy for None", func() {
			createTenant("netpol-none", platformv1alpha1.NetworkIsolationNone)
			_, err := getPolicy("netpol-none-dev")
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("follows the environments, restores a hand edit, and deletes the policy when switched to None", func() {
			createTenant("netpol-update", platformv1alpha1.NetworkIsolationStrict)

			By("adding an environment")
			updateTenant("netpol-update", func(t *platformv1alpha1.Tenant) {
				t.Spec.Environments = append(t.Spec.Environments, platformv1alpha1.EnvironmentStaging)
			})
			policy, err := getPolicy("netpol-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(policy.Spec.Ingress[0].From[0].NamespaceSelector.MatchExpressions[0].Values).
				To(ConsistOf("netpol-update-dev", "netpol-update-staging"))
			_, err = getPolicy("netpol-update-staging")
			Expect(err).NotTo(HaveOccurred())

			By("removing the egress rules by hand")
			before := policy.DeepCopy()
			policy.Spec.Egress = nil
			Expect(k8sClient.Patch(ctx, policy, client.MergeFrom(before))).To(Succeed())
			reconcileTenant(ctx, "netpol-update")
			policy, err = getPolicy("netpol-update-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(policy.Spec.Egress).To(HaveLen(2))

			By("switching to None")
			updateTenant("netpol-update", func(t *platformv1alpha1.Tenant) {
				t.Spec.NetworkIsolation = platformv1alpha1.NetworkIsolationNone
			})
			_, err = getPolicy("netpol-update-dev")
			Expect(errors.IsNotFound(err)).To(BeTrue())
			_, err = getPolicy("netpol-update-staging")
			Expect(errors.IsNotFound(err)).To(BeTrue())
		})

		It("refuses a policy with the same name created by someone else", func() {
			createTenant("netpol-conflict", platformv1alpha1.NetworkIsolationNone)
			foreign := &networkingv1.NetworkPolicy{
				ObjectMeta: metav1.ObjectMeta{Namespace: "netpol-conflict-dev", Name: tenantbuilder.NetworkPolicyName},
				Spec:       networkingv1.NetworkPolicySpec{PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress}},
			}
			Expect(k8sClient.Create(ctx, foreign)).To(Succeed())

			tenant := &platformv1alpha1.Tenant{}
			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "netpol-conflict"}, tenant)).To(Succeed())
			tenant.Spec.NetworkIsolation = platformv1alpha1.NetworkIsolationStrict
			Expect(k8sClient.Update(ctx, tenant)).To(Succeed())
			_, err := newTestReconciler(nil).Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: "netpol-conflict"}})
			Expect(err).To(HaveOccurred())

			Expect(k8sClient.Get(ctx, types.NamespacedName{Name: "netpol-conflict"}, tenant)).To(Succeed())
			condition := meta.FindStatusCondition(tenant.Status.Conditions, platformv1alpha1.ConditionNamespacesReady)
			Expect(condition).NotTo(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal("NetworkPolicyConflict"))

			policy, err := getPolicy("netpol-conflict-dev")
			Expect(err).NotTo(HaveOccurred())
			Expect(policy.Spec.PolicyTypes).To(Equal([]networkingv1.PolicyType{networkingv1.PolicyTypeIngress}))
			Expect(policy.Spec.Egress).To(BeEmpty())
		})
	})

	// These tests check the validation rules in api/v1alpha1/tenant_types.go.
	// They run against the real API server started by envtest.
	Context("API validation", func() {
		ctx := context.Background()

		It("applies the defaults", func() {
			t := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: "defaults"},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev),
			}
			Expect(k8sClient.Create(ctx, t)).To(Succeed())
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, t)).To(Succeed()) })

			Expect(t.Spec.NetworkIsolation).To(Equal(platformv1alpha1.NetworkIsolationStrict))
			Expect(t.Spec.NamespaceDeletionPolicy).To(Equal(platformv1alpha1.NamespaceDeletionPolicyRetain))
		})

		It("rejects a name longer than 55 characters", func() {
			t := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: strings.Repeat("a", 56)},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev),
			}
			Expect(k8sClient.Create(ctx, t)).NotTo(Succeed())
		})

		It("rejects a ServiceAccount owner without a namespace", func() {
			spec := validSpec(platformv1alpha1.EnvironmentDev)
			spec.Owners = []platformv1alpha1.TenantOwner{
				{Kind: platformv1alpha1.OwnerKindServiceAccount, Name: "ci"},
			}
			t := &platformv1alpha1.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "sa-owner"}, Spec: spec}
			Expect(k8sClient.Create(ctx, t)).NotTo(Succeed())
		})

		It("rejects Argo CD enabled without sourceRepos", func() {
			spec := validSpec(platformv1alpha1.EnvironmentDev)
			spec.ArgoCD = &platformv1alpha1.ArgoCDConfig{Enabled: true}
			t := &platformv1alpha1.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "argo-no-repos"}, Spec: spec}
			Expect(k8sClient.Create(ctx, t)).NotTo(Succeed())
		})

		It("refuses to remove the prod environment", func() {
			t := &platformv1alpha1.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: "keeps-prod"},
				Spec:       validSpec(platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentProd),
			}
			Expect(k8sClient.Create(ctx, t)).To(Succeed())
			DeferCleanup(func() { Expect(k8sClient.Delete(ctx, t)).To(Succeed()) })

			t.Spec.Environments = []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev}
			Expect(k8sClient.Update(ctx, t)).NotTo(Succeed())
		})
	})
})
