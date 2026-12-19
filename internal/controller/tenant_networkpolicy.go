package controller

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metav1apply "k8s.io/client-go/applyconfigurations/meta/v1"
	networkv1apply "k8s.io/client-go/applyconfigurations/networking/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
)

const reasonNetworkPolicyConflict = "NetworkPolicyConflict"

// networkPolicyConflictError means a NetworkPolicy with our name exists but another owner controls it.
type networkPolicyConflictError struct{ message string }

func (e *networkPolicyConflictError) Error() string { return e.message }

// reconcileNetworkPolicy makes the NetworkPolicies in the cluster match spec.networkIsolation.
// It runs after reconcileNamespaces: a NetworkPolicy lives inside a namespace. It has no ordering
// dependency on the quota or the LimitRange.
//
// The same four steps as for namespaces (LIFECYCLE-PATTERN.md section 2):
// build desired, check ownership, apply, prune.
func (r *TenantReconciler) reconcileNetworkPolicy(ctx context.Context, tenant *platformv1alpha1.Tenant) error {
	// 1. Build. Empty when networkIsolation is None, so step 4 deletes any NetworkPolicy we created
	// before and the namespaces are open again.
	networkPolicies := tenantbuilder.DesiredNetworkPolicies(tenant)

	// A NetworkPolicy is identified by namespace AND name: every environment has its own "tenant-isolation".
	wanted := make(map[client.ObjectKey]struct{}, len(networkPolicies))
	for _, networkPolicy := range networkPolicies {
		wanted[client.ObjectKeyFromObject(networkPolicy)] = struct{}{}
		// 2 and 3. Check ownership, then apply.
		if err := r.applyNetworkPolicy(ctx, tenant, networkPolicy); err != nil {
			return err
		}
	}

	// 4. Prune. List across all namespaces by label (a search key only), then delete what is
	// no longer wanted, but only if this Tenant's owner reference proves we created it.
	var existing networkingv1.NetworkPolicyList
	if err := r.List(ctx, &existing, client.MatchingLabels{tenantbuilder.TenantLabel: tenant.Name}); err != nil {
		return err
	}
	for i := range existing.Items {
		networkPolicy := &existing.Items[i]
		if _, ok := wanted[client.ObjectKeyFromObject(networkPolicy)]; ok {
			continue
		}
		if !metav1.IsControlledBy(networkPolicy, tenant) {
			continue
		}
		if err := r.Delete(ctx, networkPolicy); client.IgnoreNotFound(err) != nil {
			return err
		}
		r.event(tenant, corev1.EventTypeNormal, "NetworkPolicyDeleted", "DeleteNetworkPolicy",
			fmt.Sprintf("Deleted NetworkPolicy %s/%s", networkPolicy.Namespace, networkPolicy.Name))
	}
	return nil
}

func (r *TenantReconciler) applyNetworkPolicy(ctx context.Context, tenant *platformv1alpha1.Tenant, networkPolicy *networkingv1.NetworkPolicy) error {
	// Ownership check from the cache. Refuse to take over a NetworkPolicy someone else created with the
	// same name: ForceOwnership below would otherwise silently overwrite their rules.
	var current networkingv1.NetworkPolicy
	err := r.Get(ctx, client.ObjectKeyFromObject(networkPolicy), &current)
	created := apierrors.IsNotFound(err)
	switch {
	case created:
	case err != nil:
		return err
	case !metav1.IsControlledBy(&current, tenant):
		return &networkPolicyConflictError{message: fmt.Sprintf(
			"NetworkPolicy %s/%s already exists and is not controlled by Tenant %q", networkPolicy.Namespace, networkPolicy.Name, tenant.Name)}
	}

	// Server-Side Apply: send the full desired state every time. Labels, owner reference and the
	// spec fields set by networkPolicySpecApply are owned by our field manager; a rule removed from
	// the builder disappears, and a rule edited by hand is set back.
	applyConfiguration := networkv1apply.NetworkPolicy(networkPolicy.Name, networkPolicy.Namespace).
		WithLabels(networkPolicy.Labels).
		WithOwnerReferences(tenantOwnerReference(tenant)).
		WithSpec(networkPolicySpecApply(networkPolicy.Spec))
	if err := r.Apply(ctx, applyConfiguration, client.FieldOwner(applyFieldOwner), client.ForceOwnership); err != nil {
		return err
	}
	if created {
		r.event(tenant, corev1.EventTypeNormal, "NetworkPolicyCreated", "CreateNetworkPolicy",
			fmt.Sprintf("Created NetworkPolicy %s/%s", networkPolicy.Namespace, networkPolicy.Name))
	}
	return nil
}

// tenantOwnerReference is shared with the quota step and lives in tenant_quota.go.

// markNetworkPolicyFailed reports a NetworkPolicy error in status. NetworkPolicies are covered by the
// NamespacesReady condition (see the condition comments in api/v1alpha1/tenant_types.go).
func (r *TenantReconciler) markNetworkPolicyFailed(ctx context.Context, tenant *platformv1alpha1.Tenant, err error) error {
	reason := reasonReconcileFailed
	if _, isConflict := errors.AsType[*networkPolicyConflictError](err); isConflict {
		reason = reasonNetworkPolicyConflict
	}
	return r.markFailed(ctx, tenant, reason, err)
}

// networkPolicySpecApply converts the typed spec from the builder into an apply configuration.
// Only fields set here are sent, so only these fields are owned by our field manager. If the builder
// starts using a new field (IPBlock, EndPort...), add it here too: TestNetworkPolicySpecApply fails
// until you do.
func networkPolicySpecApply(spec networkingv1.NetworkPolicySpec) *networkv1apply.NetworkPolicySpecApplyConfiguration {
	ac := networkv1apply.NetworkPolicySpec().
		WithPodSelector(labelSelectorApply(spec.PodSelector)). // required: sent even when empty
		WithPolicyTypes(spec.PolicyTypes...)
	for _, rule := range spec.Ingress {
		ac.WithIngress(networkv1apply.NetworkPolicyIngressRule().
			WithFrom(peersApply(rule.From)...).
			WithPorts(portsApply(rule.Ports)...))
	}
	for _, rule := range spec.Egress {
		ac.WithEgress(networkv1apply.NetworkPolicyEgressRule().
			WithTo(peersApply(rule.To)...).
			WithPorts(portsApply(rule.Ports)...))
	}
	return ac
}

func peersApply(peers []networkingv1.NetworkPolicyPeer) []*networkv1apply.NetworkPolicyPeerApplyConfiguration {
	out := make([]*networkv1apply.NetworkPolicyPeerApplyConfiguration, 0, len(peers))
	for _, p := range peers {
		peer := networkv1apply.NetworkPolicyPeer()
		if p.NamespaceSelector != nil {
			peer.WithNamespaceSelector(labelSelectorApply(*p.NamespaceSelector))
		}
		if p.PodSelector != nil {
			peer.WithPodSelector(labelSelectorApply(*p.PodSelector))
		}
		out = append(out, peer)
	}
	return out
}

func portsApply(ports []networkingv1.NetworkPolicyPort) []*networkv1apply.NetworkPolicyPortApplyConfiguration {
	out := make([]*networkv1apply.NetworkPolicyPortApplyConfiguration, 0, len(ports))
	for _, p := range ports {
		port := networkv1apply.NetworkPolicyPort()
		if p.Protocol != nil {
			port.WithProtocol(*p.Protocol)
		}
		if p.Port != nil {
			port.WithPort(*p.Port)
		}
		out = append(out, port)
	}
	return out
}

// labelSelectorApply is generic: reuse it wherever a selector shows up (AppProject, RoleBinding...).
func labelSelectorApply(s metav1.LabelSelector) *metav1apply.LabelSelectorApplyConfiguration {
	ac := metav1apply.LabelSelector().WithMatchLabels(s.MatchLabels)
	for _, e := range s.MatchExpressions {
		ac.WithMatchExpressions(metav1apply.LabelSelectorRequirement().
			WithKey(e.Key).
			WithOperator(e.Operator).
			WithValues(e.Values...))
	}
	return ac
}
