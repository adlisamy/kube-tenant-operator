package controller

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1apply "k8s.io/client-go/applyconfigurations/core/v1"
	metav1apply "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
)

const reasonResourceQuotaConflict = "ResourceQuotaConflict"

// resourceQuotaConflictError means a ResourceQuota with our name exists but another owner controls it.
type resourceQuotaConflictError struct{ message string }

func (e *resourceQuotaConflictError) Error() string { return e.message }

// reconcileResourceQuota makes the ResourceQuotas in the cluster match spec.quota.
// It runs after reconcileNamespaces: a quota can only be created inside an existing namespace.
//
// The same four steps as for namespaces (LIFECYCLE-PATTERN.md section 2):
// build desired, check ownership, apply, prune.
func (r *TenantReconciler) reconcileResourceQuota(ctx context.Context, tenant *platformv1alpha1.Tenant) error {
	// 1. Build. Empty when spec.quota is not set, so step 4 deletes any quota we created before.
	resourceQuotas := tenantbuilder.DesiredResourceQuotas(tenant)

	// A quota is identified by namespace AND name: every environment has its own "tenant-quota".
	wanted := make(map[client.ObjectKey]struct{}, len(resourceQuotas))
	for _, quota := range resourceQuotas {
		wanted[client.ObjectKeyFromObject(quota)] = struct{}{}
		// 2 and 3. Check ownership, then apply.
		if err := r.applyResourceQuota(ctx, tenant, quota); err != nil {
			return err
		}
	}

	// 4. Prune. List across all namespaces by label (a search key only), then delete what is
	// no longer wanted, but only if this Tenant's owner reference proves we created it.
	var existing corev1.ResourceQuotaList
	if err := r.List(ctx, &existing, client.MatchingLabels{tenantbuilder.TenantLabel: tenant.Name}); err != nil {
		return err
	}
	for i := range existing.Items {
		quota := &existing.Items[i]
		if _, ok := wanted[client.ObjectKeyFromObject(quota)]; ok {
			continue
		}
		if !metav1.IsControlledBy(quota, tenant) {
			continue
		}
		if err := r.Delete(ctx, quota); client.IgnoreNotFound(err) != nil {
			return err
		}
		r.event(tenant, corev1.EventTypeNormal, "ResourceQuotaDeleted", "DeleteResourceQuota",
			fmt.Sprintf("Deleted ResourceQuota %s/%s", quota.Namespace, quota.Name))
	}
	return nil
}

func (r *TenantReconciler) applyResourceQuota(ctx context.Context, tenant *platformv1alpha1.Tenant, quota *corev1.ResourceQuota) error {
	// Ownership check from the cache. Refuse to take over a quota someone else created with the
	// same name: ForceOwnership below would otherwise silently overwrite their limits.
	var current corev1.ResourceQuota
	err := r.Get(ctx, client.ObjectKeyFromObject(quota), &current)
	created := apierrors.IsNotFound(err)
	switch {
	case created:
	case err != nil:
		return err
	case !metav1.IsControlledBy(&current, tenant):
		return &resourceQuotaConflictError{message: fmt.Sprintf(
			"ResourceQuota %s/%s already exists and is not controlled by Tenant %q", quota.Namespace, quota.Name, tenant.Name)}
	}

	// Server-Side Apply: send the full desired state every time. Labels, owner reference and
	// spec.hard are owned by our field manager; a limit removed from spec.quota disappears, and
	// a value edited by hand is set back.
	applyConfiguration := corev1apply.ResourceQuota(quota.Name, quota.Namespace).
		WithLabels(quota.Labels).
		WithOwnerReferences(tenantOwnerReference(tenant)).
		WithSpec(corev1apply.ResourceQuotaSpec().WithHard(quota.Spec.Hard))
	if err := r.Apply(ctx, applyConfiguration, client.FieldOwner(applyFieldOwner), client.ForceOwnership); err != nil {
		return err
	}
	if created {
		r.event(tenant, corev1.EventTypeNormal, "ResourceQuotaCreated", "CreateResourceQuota",
			fmt.Sprintf("Created ResourceQuota %s/%s", quota.Namespace, quota.Name))
	}
	return nil
}

// tenantOwnerReference makes the Tenant the controller of a child object. Garbage collection then
// deletes the child when the Tenant is deleted, and Owns() maps child events back to the Tenant.
// Allowed across namespaces because the Tenant is cluster-scoped. Reuse it for every owned child.
func tenantOwnerReference(tenant *platformv1alpha1.Tenant) *metav1apply.OwnerReferenceApplyConfiguration {
	return metav1apply.OwnerReference().
		WithAPIVersion(platformv1alpha1.GroupVersion.String()).
		WithKind("Tenant").
		WithName(tenant.Name).
		WithUID(tenant.UID).
		WithController(true).
		WithBlockOwnerDeletion(true)
}

// markResourceQuotasFailed reports a quota error in status. ResourceQuotas are covered by the
// NamespacesReady condition (see the condition comments in api/v1alpha1/tenant_types.go).
func (r *TenantReconciler) markResourceQuotasFailed(ctx context.Context, tenant *platformv1alpha1.Tenant, err error) error {
	reason := reasonReconcileFailed
	if _, isConflict := errors.AsType[*resourceQuotaConflictError](err); isConflict {
		reason = reasonResourceQuotaConflict
	}
	return r.markFailed(ctx, tenant, reason, err)
}
