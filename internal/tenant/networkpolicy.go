package tenant

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

// NetworkPolicyName network policy default name
const NetworkPolicyName = "tenant-isolation"

// DNS is reached through the cluster DNS pods (CoreDNS keeps the k8s-app=kube-dns label on kubeadm
// and k3s). Make these operator flags if a cluster differs.
const (
	dnsNamespace = "kube-system"
	dnsPodLabel  = "k8s-app"
	dnsPodValue  = "kube-dns"
)

// DesiredNetworkPolicies builds one NetworkPolicy per environment namespace when networkIsolation
// is Strict (see NetworkIsolationStrict in api/v1alpha1):
//   - all pods in the namespace are selected and both directions are restricted (deny by default);
//   - ingress and egress are allowed to and from the tenant's own namespaces;
//   - egress to cluster DNS (UDP and TCP 53) is allowed, otherwise no name resolves.
//
// It returns nil for None, so the reconcile step deletes any policy it created before.
func DesiredNetworkPolicies(t *platformv1alpha1.Tenant) []*networkingv1.NetworkPolicy {
	// Go has no ternary operator: decide with an early return, then build.
	// An empty value is treated as Strict: the API defaults to Strict, and failing closed is safer.
	if t == nil || t.Spec.NetworkIsolation == platformv1alpha1.NetworkIsolationNone {
		return nil
	}

	tenantNamespaces := make([]string, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		tenantNamespaces = append(tenantNamespaces, NamespaceName(t, env))
	}

	networkPolicies := make([]*networkingv1.NetworkPolicy, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		networkPolicies = append(networkPolicies, &networkingv1.NetworkPolicy{
			TypeMeta: metav1.TypeMeta{
				APIVersion: networkingv1.SchemeGroupVersion.String(), // networking.k8s.io/v1, not v1
				Kind:       "NetworkPolicy",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      NetworkPolicyName,
				Namespace: NamespaceName(t, env),
				Labels:    commonLabels(t, env),
			},
			Spec: strictSpec(tenantNamespaces),
		})
	}
	return networkPolicies
}

// strictSpec builds a fresh spec per call, so the objects never share slices or pointers.
func strictSpec(tenantNamespaces []string) networkingv1.NetworkPolicySpec {
	udp, tcp := corev1.ProtocolUDP, corev1.ProtocolTCP
	dnsPort := intstr.FromInt32(53)

	return networkingv1.NetworkPolicySpec{
		// An empty selector selects every pod in the namespace.
		PodSelector: metav1.LabelSelector{},
		// Listing both types turns on deny-by-default for both directions. Without Egress here, the
		// egress rules below would be ignored and all egress would stay open.
		PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress},
		Ingress: []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{tenantPeer(tenantNamespaces)},
		}},
		Egress: []networkingv1.NetworkPolicyEgressRule{
			{To: []networkingv1.NetworkPolicyPeer{tenantPeer(tenantNamespaces)}},
			{
				// One peer with both selectors means "DNS pods IN kube-system" (AND).
				// Two separate peers would mean "any pod in kube-system OR any DNS-labelled pod".
				To: []networkingv1.NetworkPolicyPeer{{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{corev1.LabelMetadataName: dnsNamespace},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{dnsPodLabel: dnsPodValue},
					},
				}},
				Ports: []networkingv1.NetworkPolicyPort{
					{Protocol: &udp, Port: &dnsPort},
					{Protocol: &tcp, Port: &dnsPort},
				},
			},
		},
	}
}

// tenantPeer matches the tenant's namespaces by kubernetes.io/metadata.name. The API server sets
// that label to the namespace name and nobody can change it, unlike the tenant label, which anyone
// allowed to label a namespace could copy to join the tenant's network.
func tenantPeer(tenantNamespaces []string) networkingv1.NetworkPolicyPeer {
	return networkingv1.NetworkPolicyPeer{
		NamespaceSelector: &metav1.LabelSelector{
			MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key:      corev1.LabelMetadataName,
				Operator: metav1.LabelSelectorOpIn,
				Values:   append([]string(nil), tenantNamespaces...),
			}},
		},
	}
}
