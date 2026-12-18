package tenant

import platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"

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

// NamespaceName is the namespace of one Tenant environment.
func NamespaceName(t *platformv1alpha1.Tenant, env platformv1alpha1.Environment) string {
	return t.Name + "-" + string(env)
}

// commonLabels returns the tags plus the reserved labels shared by every object the operator creates.
// Reserved labels are set last so a tag can never overwrite them.
func commonLabels(t *platformv1alpha1.Tenant, env platformv1alpha1.Environment) map[string]string {
	labels := make(map[string]string, len(t.Spec.Tags)+3)
	for key, value := range t.Spec.Tags {
		labels[key] = string(value)
	}
	labels[ManagedByLabel] = ManagedByValue
	labels[TenantLabel] = t.Name
	labels[EnvironmentLabel] = string(env)
	return labels
}
