package controller

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	corev1apply "k8s.io/client-go/applyconfigurations/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
)

const (
	// Keep the Tenant until its managed namespaces have been handled by its deletion policy.
	tenantNamespaceFinalizer = "platform.learn.dev/namespace-cleanup"
	applyFieldOwner          = "kube-tenant-operator"

	reasonReconciled        = "Reconciled"
	reasonNamespaceConflict = "NamespaceConflict"
	reasonReconcileFailed   = "ReconcileFailed"
)

// namespaceConflictError means a namespace exists that this Tenant may not take over.
// Retrying will not fix it; a human has to rename, delete or adopt the namespace.
type namespaceConflictError struct{ message string }

func (e *namespaceConflictError) Error() string { return e.message }

// reconcileNamespaces applies desired namespaces before pruning ones no longer in the Tenant spec.
func (r *TenantReconciler) reconcileNamespaces(ctx context.Context, tenant *platformv1alpha1.Tenant) error {
	desiredNamespaces := tenantbuilder.DesiredNamespaces(tenant)
	desiredNames := make(map[string]struct{}, len(desiredNamespaces))
	for _, namespace := range desiredNamespaces {
		desiredNames[namespace.Name] = struct{}{}
		result, err := r.applyNamespace(ctx, tenant, namespace)
		if err != nil {
			return err
		}
		switch result {
		case namespaceCreated:
			r.event(tenant, corev1.EventTypeNormal, "NamespaceCreated", "CreateNamespace", fmt.Sprintf("Created Namespace %q", namespace.Name))
		case namespaceAdopted:
			r.event(tenant, corev1.EventTypeNormal, "NamespaceAdopted", "AdoptNamespace", fmt.Sprintf("Adopted retained Namespace %q", namespace.Name))
		}
	}

	// The tenant label only finds candidates; isManagedBy decides whether we may touch them.
	var namespaces corev1.NamespaceList
	if err := r.List(ctx, &namespaces, client.MatchingLabels{tenantbuilder.TenantLabel: tenant.Name}); err != nil {
		return err
	}
	for i := range namespaces.Items {
		namespace := &namespaces.Items[i]
		if _, wanted := desiredNames[namespace.Name]; wanted {
			continue
		}
		if !isManagedBy(namespace, tenant) {
			r.event(tenant, corev1.EventTypeWarning, "NamespaceNotOwned", "PruneNamespace",
				fmt.Sprintf("Namespace %q has the tenant label but no matching %s annotation; leaving it untouched", namespace.Name, tenantbuilder.TenantUIDAnnotation))
			continue
		}

		switch tenant.Spec.NamespaceDeletionPolicy {
		case platformv1alpha1.NamespaceDeletionPolicyDelete:
			if namespace.DeletionTimestamp.IsZero() {
				if err := r.Delete(ctx, namespace); err != nil && !apierrors.IsNotFound(err) {
					return err
				}
				r.event(tenant, corev1.EventTypeNormal, "NamespaceDeletionRequested", "DeleteNamespace", fmt.Sprintf("Requested deletion of Namespace %q", namespace.Name))
			}
		default:
			if err := r.releaseNamespace(ctx, namespace, tenant); err != nil {
				return err
			}
			r.event(tenant, corev1.EventTypeNormal, "NamespaceRetained", "ReleaseNamespace", fmt.Sprintf("Retained Namespace %q without Tenant ownership", namespace.Name))
		}
	}

	logf.FromContext(ctx).Info("Reconciled Tenant namespaces", "tenant", tenant.Name, "count", len(desiredNamespaces))
	return nil
}

type applyResult int

const (
	namespaceUpdated applyResult = iota
	namespaceCreated
	namespaceAdopted
)

func (r *TenantReconciler) applyNamespace(ctx context.Context, tenant *platformv1alpha1.Tenant, namespace *corev1.Namespace) (applyResult, error) {
	result := namespaceUpdated
	var existing corev1.Namespace
	// This Get reads the informer cache, which can lag a little: a "created" event may repeat. Harmless.
	err := r.Get(ctx, types.NamespacedName{Name: namespace.Name}, &existing)
	switch {
	case apierrors.IsNotFound(err):
		result = namespaceCreated
	case err != nil:
		return result, err
	case isManagedBy(&existing, tenant):
	case canAdopt(&existing, tenant):
		result = namespaceAdopted
	default:
		return result, &namespaceConflictError{message: fmt.Sprintf(
			"namespace %q already exists and is not managed by Tenant %q", namespace.Name, tenant.Name)}
	}

	// SSA: we send only the fields we own. Fields this field manager applied before and omits now
	// are removed by the API server: removed tags, the retained-from annotation after adoption,
	// and the owner reference written by the first version of this controller.
	applyConfiguration := corev1apply.Namespace(namespace.Name).
		WithLabels(namespace.Labels).
		WithAnnotations(namespace.Annotations)
	if err := r.Apply(ctx, applyConfiguration, client.FieldOwner(applyFieldOwner), client.ForceOwnership); err != nil {
		return result, err
	}
	return result, nil
}

// releaseNamespace detaches a namespace from the Tenant but keeps it and its tags (Retain policy).
func (r *TenantReconciler) releaseNamespace(ctx context.Context, namespace *corev1.Namespace, tenant *platformv1alpha1.Tenant) error {
	labels := map[string]string{}
	for key := range tenant.Spec.Tags {
		if value, ok := namespace.Labels[key]; ok {
			labels[key] = value
		}
	}
	// Applying a smaller configuration with the same field manager drops the managed labels and the
	// UID annotation, and adds the marker that lets a Tenant with this name adopt the namespace again.
	applyConfiguration := corev1apply.Namespace(namespace.Name).
		WithLabels(labels).
		WithAnnotations(map[string]string{tenantbuilder.RetainedFromAnnotation: tenant.Name})
	return r.Apply(ctx, applyConfiguration, client.FieldOwner(applyFieldOwner), client.ForceOwnership)
}

func (r *TenantReconciler) cleanupTenantNamespaces(ctx context.Context, tenant *platformv1alpha1.Tenant) (bool, error) {
	var namespaces corev1.NamespaceList
	if err := r.List(ctx, &namespaces, client.MatchingLabels{tenantbuilder.TenantLabel: tenant.Name}); err != nil {
		return false, err
	}

	pending := false
	for i := range namespaces.Items {
		namespace := &namespaces.Items[i]
		if !isManagedBy(namespace, tenant) {
			continue
		}
		if tenant.Spec.NamespaceDeletionPolicy == platformv1alpha1.NamespaceDeletionPolicyDelete {
			if namespace.DeletionTimestamp.IsZero() {
				if err := r.Delete(ctx, namespace); err != nil && !apierrors.IsNotFound(err) {
					return false, err
				}
			}
			// Wait for deletion to finish before removing the Tenant finalizer.
			pending = true
			continue
		}
		if err := r.releaseNamespace(ctx, namespace, tenant); err != nil {
			return false, err
		}
	}
	return pending, nil
}

// isManagedBy is the only proof of ownership: the label is just a search key.
func isManagedBy(namespace *corev1.Namespace, tenant *platformv1alpha1.Tenant) bool {
	if namespace.Annotations[tenantbuilder.TenantUIDAnnotation] == string(tenant.UID) {
		return true
	}
	// Namespaces created by the first version of this controller carry a controller owner reference instead.
	owner := metav1.GetControllerOf(namespace)
	return owner != nil && owner.UID == tenant.UID
}

// canAdopt allows taking back a namespace this Tenant name released earlier with the Retain policy.
func canAdopt(namespace *corev1.Namespace, tenant *platformv1alpha1.Tenant) bool {
	return namespace.Annotations[tenantbuilder.RetainedFromAnnotation] == tenant.Name &&
		namespace.Annotations[tenantbuilder.TenantUIDAnnotation] == "" &&
		namespace.Labels[tenantbuilder.TenantLabel] == ""
}

// updateNamespaceStatus records success once every step of Reconcile has run.
func (r *TenantReconciler) updateNamespaceStatus(ctx context.Context, tenant *platformv1alpha1.Tenant) error {
	namespaces := tenantbuilder.DesiredNamespaces(tenant)
	before := tenant.DeepCopy()
	tenant.Status.Namespaces = make([]string, 0, len(namespaces))
	for _, namespace := range namespaces {
		tenant.Status.Namespaces = append(tenant.Status.Namespaces, namespace.Name)
	}
	slices.Sort(tenant.Status.Namespaces)
	tenant.Status.ObservedGeneration = tenant.Generation
	r.setConditions(tenant, metav1.ConditionTrue, reasonReconciled, "Namespaces and their child objects are reconciled")
	return r.patchStatus(ctx, before, tenant)
}

// markNamespacesFailed reports a reconcile error in status, where kubectl describe shows it.
func (r *TenantReconciler) markNamespacesFailed(ctx context.Context, tenant *platformv1alpha1.Tenant, reconcileErr error) error {
	reason := reasonReconcileFailed
	_, isConflict := errors.AsType[*namespaceConflictError](reconcileErr)
	if isConflict {
		reason = reasonNamespaceConflict
	}
	return r.markFailed(ctx, tenant, reason, reconcileErr)
}

// markFailed sets the conditions False with a reason, emits a Warning event and writes status.
// Shared by every component step (namespaces, resource quotas, ...).
func (r *TenantReconciler) markFailed(ctx context.Context, tenant *platformv1alpha1.Tenant, reason string, reconcileErr error) error {
	r.event(tenant, corev1.EventTypeWarning, reason, "Reconcile", reconcileErr.Error())

	before := tenant.DeepCopy()
	tenant.Status.ObservedGeneration = tenant.Generation
	r.setConditions(tenant, metav1.ConditionFalse, reason, reconcileErr.Error())
	return r.patchStatus(ctx, before, tenant)
}

// setConditions sets NamespacesReady and Ready together. Namespaces and their child objects are the
// only component so far; Ready will become the summary of every component condition in later phases.
func (r *TenantReconciler) setConditions(tenant *platformv1alpha1.Tenant, status metav1.ConditionStatus, reason, message string) {
	for _, conditionType := range []string{platformv1alpha1.ConditionNamespacesReady, platformv1alpha1.ConditionReady} {
		meta.SetStatusCondition(&tenant.Status.Conditions, metav1.Condition{
			Type:               conditionType,
			Status:             status,
			ObservedGeneration: tenant.Generation,
			Reason:             reason,
			Message:            message,
		})
	}
}

// patchStatus skips no-op writes: For(&Tenant{}) watches status too, so every write triggers a reconcile.
func (r *TenantReconciler) patchStatus(ctx context.Context, before, tenant *platformv1alpha1.Tenant) error {
	if reflect.DeepEqual(before.Status, tenant.Status) {
		return nil
	}
	return r.Status().Patch(ctx, tenant, client.MergeFrom(before))
}

// namespaceToTenant maps a namespace event to its Tenant through the tenant label. For updates the
// handler runs on the old and the new object, so removing the label by hand still triggers a reconcile.
func namespaceToTenant(_ context.Context, obj client.Object) []reconcile.Request {
	name := obj.GetLabels()[tenantbuilder.TenantLabel]
	if name == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: name}}}
}

func (r *TenantReconciler) event(tenant *platformv1alpha1.Tenant, eventType, reason, action, message string) {
	if r.Recorder != nil {
		// events.k8s.io signature: regarding, related, type, reason, action, note format, args.
		r.Recorder.Eventf(tenant, nil, eventType, reason, action, "%s", message)
	}
}
