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
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/recorder"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

// TenantReconciler reconciles a Tenant object
type TenantReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder recorder.EventRecorder
}

// +kubebuilder:rbac:groups=platform.learn.dev,resources=tenants,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=platform.learn.dev,resources=tenants/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=platform.learn.dev,resources=tenants/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch
// +kubebuilder:rbac:groups="",resources=resourcequotas;limitranges,verbs=get;list;watch;create;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;patch;delete

// Reconcile applies Tenant state and releases managed namespaces before deletion.
func (r *TenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var tenant platformv1alpha1.Tenant
	if err := r.Get(ctx, req.NamespacedName, &tenant); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if !tenant.DeletionTimestamp.IsZero() {
		// Keep the Tenant until its namespaces have been deleted or detached by policy.
		if !controllerutil.ContainsFinalizer(&tenant, tenantNamespaceFinalizer) {
			return ctrl.Result{}, nil
		}
		pending, err := r.cleanupTenantNamespaces(ctx, &tenant)
		if err != nil {
			return ctrl.Result{}, err
		}
		if pending {
			return ctrl.Result{RequeueAfter: time.Second}, nil
		}

		before := tenant.DeepCopy()
		controllerutil.RemoveFinalizer(&tenant, tenantNamespaceFinalizer)
		// A merge patch replaces the whole finalizers list; the optimistic lock turns a concurrent
		// change by another controller into a conflict and a retry instead of silently dropping it.
		if err := r.Patch(ctx, &tenant, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			// A queued reconcile can read a stale cached Tenant after an earlier pass already removed
			// the finalizer and the API server deleted it. NotFound means the work is done.
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
		r.event(&tenant, corev1.EventTypeNormal, "NamespacesReleased", "Delete", "Handled managed namespaces during Tenant deletion")
		return ctrl.Result{}, nil
	}

	// Persist the finalizer before creating children so deletion can honor the cleanup policy.
	if !controllerutil.ContainsFinalizer(&tenant, tenantNamespaceFinalizer) {
		before := tenant.DeepCopy()
		controllerutil.AddFinalizer(&tenant, tenantNamespaceFinalizer)
		if err := r.Patch(ctx, &tenant, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, err
		}
		// Patch updated tenant in place (new resourceVersion), so we can continue in this pass.
	}

	if err := r.reconcileNamespaces(ctx, &tenant); err != nil {
		if statusErr := r.markNamespacesFailed(ctx, &tenant, err); statusErr != nil {
			logf.FromContext(ctx).Error(statusErr, "Failed to report reconcile error in status")
		}
		// Returning the error keeps exponential backoff (capped at about 16 minutes) for conflicts too.
		return ctrl.Result{}, err
	}

	// LimitRange before ResourceQuota: the defaults must exist before the quota starts rejecting
	// pods that declare no requests (see reconcileLimitRange).
	if err := r.reconcileLimitRange(ctx, &tenant); err != nil {
		if statusErr := r.markLimitRangeFailed(ctx, &tenant, err); statusErr != nil {
			logf.FromContext(ctx).Error(statusErr, "Failed to report reconcile error in status")
		}
		return ctrl.Result{}, err
	}

	if err := r.reconcileResourceQuota(ctx, &tenant); err != nil {
		if statusErr := r.markResourceQuotasFailed(ctx, &tenant, err); statusErr != nil {
			logf.FromContext(ctx).Error(statusErr, "Failed to report reconcile error in status")
		}
		// Returning the error keeps exponential backoff (capped at about 16 minutes) for conflicts too.
		return ctrl.Result{}, err
	}

	if err := r.reconcileNetworkPolicy(ctx, &tenant); err != nil {
		if statusErr := r.markNetworkPolicyFailed(ctx, &tenant, err); statusErr != nil {
			logf.FromContext(ctx).Error(statusErr, "Failed to report reconcile error in status")
		}
		// Returning the error keeps exponential backoff (capped at about 16 minutes) for conflicts too.
		return ctrl.Result{}, err
	}

	// Status is written once, after every step succeeded. If each step wrote its own success,
	// a later failing step would flip the condition True, then False, on every retry, and each
	// status write would trigger yet another reconcile.
	if err := r.updateNamespaceStatus(ctx, &tenant); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *TenantReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&platformv1alpha1.Tenant{}).
		// No Owns(): namespaces carry no owner reference, so garbage collection can never delete them
		// behind the Retain policy (ADR 0002). Events are mapped back to the Tenant by label instead.
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(namespaceToTenant)).
		Owns(&corev1.ResourceQuota{}).
		Owns(&corev1.LimitRange{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Named("tenant").
		Complete(r)
}
