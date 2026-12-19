package controller

import (
	"encoding/json"
	"testing"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
	tenantbuilder "github.com/adlisamy/kube-tenant-operator/internal/tenant"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The converter must send exactly what the builder built. Comparing the JSON of both catches a field
// the builder sets but the converter forgets: it would compile, and silently never be applied.
func TestNetworkPolicySpecApply(t *testing.T) {
	tenant := &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "payments"},
		Spec: platformv1alpha1.TenantSpec{
			Environments:     []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentProd},
			NetworkIsolation: platformv1alpha1.NetworkIsolationStrict,
		},
	}
	for _, policy := range tenantbuilder.DesiredNetworkPolicies(tenant) {
		want, err := json.Marshal(policy.Spec)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(networkPolicySpecApply(policy.Spec))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("apply configuration differs from the builder\n got: %s\nwant: %s", got, want)
		}
	}
}
