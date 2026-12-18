package tenant

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

// DesiredNamespaces builds the namespaces managed for a Tenant without making API calls.
func DesiredNamespaces(t *platformv1alpha1.Tenant) []*corev1.Namespace {
	if t == nil {
		return nil
	}

	namespaces := make([]*corev1.Namespace, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		namespaces = append(namespaces, &corev1.Namespace{
			// Go types don't know their kind (corev1.Namespace{}.Kind is ""), so it's written out.
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "Namespace",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:        NamespaceName(t, env),
				Labels:      commonLabels(t, env),
				Annotations: map[string]string{TenantUIDAnnotation: string(t.UID)},
			},
		})
	}

	return namespaces
}
