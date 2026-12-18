package tenant

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

// LimitRangeName is fixed: the namespace already identifies the tenant and environment.
const LimitRangeName = "tenant-defaults"

// Default container requests. Once a quota limits requests.cpu or requests.memory, the API server
// rejects pods that don't declare them; these defaults let such pods start.
var (
	DefaultCPURequest    = resource.MustParse("100m")
	DefaultMemoryRequest = resource.MustParse("128Mi")
)

// DesiredLimitRanges builds one LimitRange per environment namespace, only when the quota limits
// CPU or memory. A pods-only quota doesn't need default requests.
func DesiredLimitRanges(t *platformv1alpha1.Tenant) []*corev1.LimitRange {
	if t == nil || t.Spec.Quota == nil {
		return nil
	}
	defaults := corev1.ResourceList{}
	if t.Spec.Quota.CPU != nil {
		defaults[corev1.ResourceCPU] = defaultRequest(DefaultCPURequest, *t.Spec.Quota.CPU)
	}
	if t.Spec.Quota.Memory != nil {
		defaults[corev1.ResourceMemory] = defaultRequest(DefaultMemoryRequest, *t.Spec.Quota.Memory)
	}
	if len(defaults) == 0 {
		return nil
	}

	limitRanges := make([]*corev1.LimitRange, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		limitRanges = append(limitRanges, &corev1.LimitRange{
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "LimitRange",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      LimitRangeName,
				Namespace: NamespaceName(t, env),
				Labels:    commonLabels(t, env),
			},
			Spec: corev1.LimitRangeSpec{
				Limits: []corev1.LimitRangeItem{{
					Type:           corev1.LimitTypeContainer,
					DefaultRequest: defaults.DeepCopy(),
				}},
			},
		})
	}
	return limitRanges
}

// defaultRequest never asks for more than the whole quota. With quota.cpu 50m and a 100m default,
// every pod without explicit requests would exceed the quota and none could start. Clamping keeps
// them schedulable; the trade-off is that one such pod can then use the entire quota.
func defaultRequest(def, quota resource.Quantity) resource.Quantity {
	if quota.Cmp(def) < 0 {
		return quota.DeepCopy()
	}
	return def.DeepCopy()
}
