package controller

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1apply "k8s.io/client-go/applyconfigurations/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
)

const reasonLimitRangeConflict = "LimitRangeConflict"

// limitRangeConflictError means a LimitRange with our name exists but another owner controls it.
type limitRangeConflictError struct{ message string }

func (e *limitRangeConflictError) Error() string { return e.message }

// reconcileLimitRange makes the LimitRanges in the cluster match spec.quota.
// It runs after reconcileNamespaces (a LimitRange lives inside a namespace) and BEFORE
// reconcileResourceQuota: once a quota limits requests.cpu or requests.memory, the API server
// rejects pods without those requests, and the LimitRange is what fills them in. Applying it first
// means there is no window where such pods are rejected.
//
// The same four steps as for namespaces (LIFECYCLE-PATTERN.md section 2):
// build desired, check ownership, apply, prune.
func (r *TenantReconciler) reconcileLimitRange(ctx context.Context, tenant *platformv1alpha1.Tenant) error {
	// 1. Build. Empty when spec.quota sets neither CPU nor memory, so step 4 deletes any LimitRange
	// we created before. When spec.quota is removed, this step deletes the LimitRange a moment before
	// the quota step deletes the quota; that gap only affects pods created in those milliseconds.
	limitRanges := tenantbuilder.DesiredLimitRanges(tenant)

	// A LimitRange is identified by namespace AND name: every environment has its own "tenant-defaults".
	wanted := make(map[client.ObjectKey]struct{}, len(limitRanges))
	for _, limitRange := range limitRanges {
		wanted[client.ObjectKeyFromObject(limitRange)] = struct{}{}
		// 2 and 3. Check ownership, then apply.
		if err := r.applyLimitRange(ctx, tenant, limitRange); err != nil {
			return err
		}
	}

	// 4. Prune. List across all namespaces by label (a search key only), then delete what is
	// no longer wanted, but only if this Tenant's owner reference proves we created it.
	var existing corev1.LimitRangeList
	if err := r.List(ctx, &existing, client.MatchingLabels{tenantbuilder.TenantLabel: tenant.Name}); err != nil {
		return err
	}
	for i := range existing.Items {
		limitRange := &existing.Items[i]
		if _, ok := wanted[client.ObjectKeyFromObject(limitRange)]; ok {
			continue
		}
		if !metav1.IsControlledBy(limitRange, tenant) {
			continue
		}
		if err := r.Delete(ctx, limitRange); client.IgnoreNotFound(err) != nil {
			return err
		}
		r.event(tenant, corev1.EventTypeNormal, "LimitRangeDeleted", "DeleteLimitRange",
			fmt.Sprintf("Deleted LimitRange %s/%s", limitRange.Namespace, limitRange.Name))
	}
	return nil
}

func (r *TenantReconciler) applyLimitRange(ctx context.Context, tenant *platformv1alpha1.Tenant, limitRange *corev1.LimitRange) error {
	// Ownership check from the cache. Refuse to take over a LimitRange someone else created with the
	// same name: ForceOwnership below would otherwise silently overwrite their defaults.
	var current corev1.LimitRange
	err := r.Get(ctx, client.ObjectKeyFromObject(limitRange), &current)
	created := apierrors.IsNotFound(err)
	switch {
	case created:
	case err != nil:
		return err
	case !metav1.IsControlledBy(&current, tenant):
		return &limitRangeConflictError{message: fmt.Sprintf(
			"LimitRange %s/%s already exists and is not controlled by Tenant %q", limitRange.Namespace, limitRange.Name, tenant.Name)}
	}

	// The apply configuration types mirror the API types but every field is a pointer, so a field we
	// don't set is not sent (and not owned). Convert each item; only Type and DefaultRequest are ours.
	limits := make([]*corev1apply.LimitRangeItemApplyConfiguration, 0, len(limitRange.Spec.Limits))
	for _, item := range limitRange.Spec.Limits {
		limits = append(limits, corev1apply.LimitRangeItem().
			WithType(item.Type).
			WithDefaultRequest(item.DefaultRequest))
	}

	// Server-Side Apply: send the full desired state every time. Labels, owner reference and
	// spec.limits are owned by our field manager; a default removed from the build disappears, and
	// a value edited by hand is set back.
	applyConfiguration := corev1apply.LimitRange(limitRange.Name, limitRange.Namespace).
		WithLabels(limitRange.Labels).
		WithOwnerReferences(tenantOwnerReference(tenant)).
		WithSpec(corev1apply.LimitRangeSpec().WithLimits(limits...))
	if err := r.Apply(ctx, applyConfiguration, client.FieldOwner(applyFieldOwner), client.ForceOwnership); err != nil {
		return err
	}
	if created {
		r.event(tenant, corev1.EventTypeNormal, "LimitRangeCreated", "CreateLimitRange",
			fmt.Sprintf("Created LimitRange %s/%s", limitRange.Namespace, limitRange.Name))
	}
	return nil
}

// tenantOwnerReference is shared with the quota step and lives in tenant_quota.go.

// markLimitRangeFailed reports a LimitRange error in status. LimitRanges are covered by the
// NamespacesReady condition (see the condition comments in api/v1alpha1/tenant_types.go).
func (r *TenantReconciler) markLimitRangeFailed(ctx context.Context, tenant *platformv1alpha1.Tenant, err error) error {
	reason := reasonReconcileFailed
	if _, isConflict := errors.AsType[*limitRangeConflictError](err); isConflict {
		reason = reasonLimitRangeConflict
	}
	return r.markFailed(ctx, tenant, reason, err)
}
