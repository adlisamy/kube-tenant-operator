package tenant

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

const (
	ManagedByLabel   = "app.kubernetes.io/managed-by"
	ManagedByValue   = "kube-tenant-operator"
	TenantLabel      = "platform.learn.dev/tenant"
	EnvironmentLabel = "platform.learn.dev/environment"

	// TenantUIDAnnotation proves which Tenant manages a namespace. A name label can be
	// copied by hand; the UID changes every time a Tenant is recreated. See ADR 0002.
	TenantUIDAnnotation = "platform.learn.dev/tenant-uid"
	// RetainedFromAnnotation marks a namespace released by the Retain policy, so a Tenant
	// with the same name can take it back when the environment is added again.
	RetainedFromAnnotation = "platform.learn.dev/retained-from"
)

// DesiredNamespaces builds the namespaces managed for a Tenant without making API calls.
func DesiredNamespaces(t *platformv1alpha1.Tenant) []*corev1.Namespace {
	if t == nil {
		return nil
	}

	namespaces := make([]*corev1.Namespace, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		labels := make(map[string]string, len(t.Spec.Tags)+3)
		for key, value := range t.Spec.Tags {
			labels[key] = string(value)
		}
		// Reserved labels are set last so a tag can never overwrite them.
		labels[ManagedByLabel] = ManagedByValue
		labels[TenantLabel] = t.Name
		labels[EnvironmentLabel] = string(env)

		namespaces = append(namespaces, &corev1.Namespace{
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "Namespace",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:        fmt.Sprintf("%s-%s", t.Name, env),
				Labels:      labels,
				Annotations: map[string]string{TenantUIDAnnotation: string(t.UID)},
			},
		})
	}

	return namespaces
}
