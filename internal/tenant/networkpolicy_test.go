package tenant

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

func isolationTenant(mode platformv1alpha1.NetworkIsolation) *platformv1alpha1.Tenant {
	tenant := quotaTenant(nil) // payments, dev and prod
	tenant.Spec.NetworkIsolation = mode
	return tenant
}

func TestDesiredNetworkPoliciesMode(t *testing.T) {
	tests := []struct {
		name string
		mode platformv1alpha1.NetworkIsolation
		want int
	}{
		{name: "strict", mode: platformv1alpha1.NetworkIsolationStrict, want: 2},
		{name: "empty is treated as strict", mode: "", want: 2},
		{name: "none creates nothing", mode: platformv1alpha1.NetworkIsolationNone, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := len(DesiredNetworkPolicies(isolationTenant(tt.mode))); got != tt.want {
				t.Fatalf("got %d network policies, want %d", got, tt.want)
			}
		})
	}
	if DesiredNetworkPolicies(nil) != nil {
		t.Fatal("expected nil for a nil Tenant")
	}
}

func TestDesiredNetworkPoliciesStrict(t *testing.T) {
	policies := DesiredNetworkPolicies(isolationTenant(platformv1alpha1.NetworkIsolationStrict))
	wantNamespaces := []string{"payments-dev", "payments-prod"}

	for i, policy := range policies {
		if policy.Name != NetworkPolicyName || policy.Namespace != wantNamespaces[i] {
			t.Errorf("policy %d = %s/%s, want %s/%s", i, policy.Namespace, policy.Name, wantNamespaces[i], NetworkPolicyName)
		}
		if policy.APIVersion != "networking.k8s.io/v1" {
			t.Errorf("apiVersion = %q", policy.APIVersion)
		}
		if policy.Labels[TenantLabel] != "payments" {
			t.Errorf("tenant label = %q", policy.Labels[TenantLabel])
		}

		spec := policy.Spec
		if len(spec.PodSelector.MatchLabels)+len(spec.PodSelector.MatchExpressions) != 0 {
			t.Errorf("podSelector must select every pod, got %v", spec.PodSelector)
		}
		wantTypes := []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}
		if !reflect.DeepEqual(spec.PolicyTypes, wantTypes) {
			t.Errorf("policyTypes = %v, want %v", spec.PolicyTypes, wantTypes)
		}

		// Ingress: only from the tenant's namespaces, matched by the immutable name label.
		if len(spec.Ingress) != 1 || len(spec.Ingress[0].From) != 1 {
			t.Fatalf("ingress = %+v", spec.Ingress)
		}
		selector := spec.Ingress[0].From[0].NamespaceSelector
		if selector == nil || len(selector.MatchExpressions) != 1 ||
			selector.MatchExpressions[0].Key != corev1.LabelMetadataName ||
			!reflect.DeepEqual(selector.MatchExpressions[0].Values, wantNamespaces) {
			t.Errorf("ingress namespace selector = %+v", selector)
		}

		// Egress: the tenant's namespaces, plus DNS on UDP and TCP 53.
		if len(spec.Egress) != 2 {
			t.Fatalf("expected 2 egress rules, got %d", len(spec.Egress))
		}
		dns := spec.Egress[1]
		if len(dns.To) != 1 || dns.To[0].NamespaceSelector == nil || dns.To[0].PodSelector == nil {
			t.Fatalf("DNS peer must combine namespace and pod selector: %+v", dns.To)
		}
		gotPorts := map[corev1.Protocol]int32{}
		for _, port := range dns.Ports {
			gotPorts[*port.Protocol] = port.Port.IntVal
		}
		if !reflect.DeepEqual(gotPorts, map[corev1.Protocol]int32{corev1.ProtocolUDP: 53, corev1.ProtocolTCP: 53}) {
			t.Errorf("DNS ports = %v", gotPorts)
		}
	}

	// Each object gets its own selector values: changing one must not change the other.
	policies[0].Spec.Ingress[0].From[0].NamespaceSelector.MatchExpressions[0].Values[0] = "changed"
	if policies[1].Spec.Ingress[0].From[0].NamespaceSelector.MatchExpressions[0].Values[0] == "changed" {
		t.Error("network policies share selector values")
	}
}
