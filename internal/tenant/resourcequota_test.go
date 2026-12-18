package tenant

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

func quotaTenant(q *platformv1alpha1.QuotaConfig) *platformv1alpha1.Tenant {
	return &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "payments"},
		Spec: platformv1alpha1.TenantSpec{
			Environments: []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev, platformv1alpha1.EnvironmentProd},
			Quota:        q,
		},
	}
}

func TestDesiredResourceQuotas(t *testing.T) {
	tests := []struct {
		name     string
		quota    *platformv1alpha1.QuotaConfig
		wantHard corev1.ResourceList // nil means no objects
	}{
		{name: "no quota", quota: nil},
		{name: "empty quota", quota: &platformv1alpha1.QuotaConfig{}},
		{
			name:     "cpu only",
			quota:    &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse("4"))},
			wantHard: corev1.ResourceList{corev1.ResourceRequestsCPU: resource.MustParse("4")},
		},
		{
			name: "all fields",
			quota: &platformv1alpha1.QuotaConfig{
				CPU: new(resource.MustParse("4")), Memory: new(resource.MustParse("8Gi")), Pods: new(int32(20)),
			},
			wantHard: corev1.ResourceList{
				corev1.ResourceRequestsCPU:    resource.MustParse("4"),
				corev1.ResourceRequestsMemory: resource.MustParse("8Gi"),
				corev1.ResourcePods:           resource.MustParse("20"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			quotas := DesiredResourceQuotas(quotaTenant(tt.quota))
			if tt.wantHard == nil {
				if len(quotas) != 0 {
					t.Fatalf("expected no quotas, got %d", len(quotas))
				}
				return
			}
			wantNamespaces := []string{"payments-dev", "payments-prod"}
			if len(quotas) != len(wantNamespaces) {
				t.Fatalf("expected %d quotas, got %d", len(wantNamespaces), len(quotas))
			}
			for i, quota := range quotas {
				if quota.Name != ResourceQuotaName || quota.Namespace != wantNamespaces[i] {
					t.Errorf("quota %d = %s/%s, want %s/%s", i, quota.Namespace, quota.Name, wantNamespaces[i], ResourceQuotaName)
				}
				if len(quota.Spec.Hard) != len(tt.wantHard) {
					t.Errorf("hard = %v, want %v", quota.Spec.Hard, tt.wantHard)
				}
				for key, want := range tt.wantHard {
					if got := quota.Spec.Hard[key]; got.Cmp(want) != 0 {
						t.Errorf("hard[%s] = %s, want %s", key, got.String(), want.String())
					}
				}
				if quota.Labels[EnvironmentLabel] != string(quotaTenant(nil).Spec.Environments[i]) {
					t.Errorf("environment label = %q", quota.Labels[EnvironmentLabel])
				}
			}
		})
	}
}
