package tenant

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

// ResourceQuotaName is fixed: the namespace already identifies the tenant and environment.
const ResourceQuotaName = "tenant-quota"

// DesiredResourceQuotas builds one ResourceQuota per environment namespace when spec.quota is set.
// Ownership is a controller owner reference added at apply time (see LIFECYCLE-PATTERN.md section 6).
func DesiredResourceQuotas(t *platformv1alpha1.Tenant) []*corev1.ResourceQuota {
	if t == nil || t.Spec.Quota == nil {
		return nil
	}
	hard := quotaHard(t.Spec.Quota)
	if len(hard) == 0 {
		return nil
	}

	resourceQuotas := make([]*corev1.ResourceQuota, 0, len(t.Spec.Environments))
	for _, env := range t.Spec.Environments {
		resourceQuotas = append(resourceQuotas, &corev1.ResourceQuota{
			TypeMeta: metav1.TypeMeta{
				APIVersion: corev1.SchemeGroupVersion.String(),
				Kind:       "ResourceQuota",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      ResourceQuotaName,
				Namespace: NamespaceName(t, env),
				Labels:    commonLabels(t, env),
			},
			// DeepCopy so the objects don't share one map.
			Spec: corev1.ResourceQuotaSpec{Hard: hard.DeepCopy()},
		})
	}
	return resourceQuotas
}

func quotaHard(q *platformv1alpha1.QuotaConfig) corev1.ResourceList {
	hard := corev1.ResourceList{}
	if q.CPU != nil {
		hard[corev1.ResourceRequestsCPU] = *q.CPU
	}
	if q.Memory != nil {
		hard[corev1.ResourceRequestsMemory] = *q.Memory
	}
	if q.Pods != nil {
		hard[corev1.ResourcePods] = *resource.NewQuantity(int64(*q.Pods), resource.DecimalSI)
	}
	return hard
}
