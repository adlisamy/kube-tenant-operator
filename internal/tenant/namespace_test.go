package tenant

import (
	"reflect"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

func TestDesiredNamespaces(t *testing.T) {
	const name = "payments"
	tenant := &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: "uid-1234"},
		Spec: platformv1alpha1.TenantSpec{
			Environments: []platformv1alpha1.Environment{
				platformv1alpha1.EnvironmentDev,
				platformv1alpha1.EnvironmentProd,
			},
			Tags: map[string]platformv1alpha1.TagValue{"team": "platform"},
		},
	}

	namespaces := DesiredNamespaces(tenant)
	if len(namespaces) != 2 {
		t.Fatalf("expected 2 namespaces, got %d", len(namespaces))
	}

	wantNames := []string{"payments-dev", "payments-prod"}
	for i, namespace := range namespaces {
		if namespace.Name != wantNames[i] {
			t.Errorf("namespace %d name = %q, want %q", i, namespace.Name, wantNames[i])
		}
		wantLabels := map[string]string{
			ManagedByLabel:   "kube-tenant-operator",
			TenantLabel:      name,
			EnvironmentLabel: string(tenant.Spec.Environments[i]),
			"team":           "platform",
		}
		if !reflect.DeepEqual(namespace.Labels, wantLabels) {
			t.Errorf("namespace %q labels = %#v, want %#v", namespace.Name, namespace.Labels, wantLabels)
		}
		if got := namespace.Annotations[TenantUIDAnnotation]; got != "uid-1234" {
			t.Errorf("namespace %q %s = %q, want %q", namespace.Name, TenantUIDAnnotation, got, "uid-1234")
		}
	}
}

// API validation forbids such tags today; this guards the builder if validation is loosened.
func TestDesiredNamespacesTagsCannotOverrideReservedLabels(t *testing.T) {
	tenant := &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "payments"},
		Spec: platformv1alpha1.TenantSpec{
			Environments: []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev},
			Tags:         map[string]platformv1alpha1.TagValue{TenantLabel: "someone-else"},
		},
	}

	if got := DesiredNamespaces(tenant)[0].Labels[TenantLabel]; got != "payments" {
		t.Fatalf("%s = %q, want %q", TenantLabel, got, "payments")
	}
}

func TestDesiredNamespacesNilTenant(t *testing.T) {
	if namespaces := DesiredNamespaces(nil); namespaces != nil {
		t.Fatalf("expected nil for a nil Tenant, got %#v", namespaces)
	}
}
