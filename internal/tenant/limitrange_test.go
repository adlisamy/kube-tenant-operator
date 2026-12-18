package tenant

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	platformv1alpha1 "github.com/adlisamy/kube-tenant-operator/api/v1alpha1"
)

func TestDesiredLimitRangesMetadata(t *testing.T) {
	const name = "payments"
	tenant := &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: name, UID: "uid-1234"},
		Spec: platformv1alpha1.TenantSpec{
			Environments: []platformv1alpha1.Environment{
				platformv1alpha1.EnvironmentDev,
				platformv1alpha1.EnvironmentProd,
			},
			Tags:  map[string]platformv1alpha1.TagValue{"team": "platform"},
			Quota: &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse("2"))},
		},
	}

	limitRanges := DesiredLimitRanges(tenant)
	if len(limitRanges) != 2 {
		t.Fatalf("expected 2 limit ranges, got %d", len(limitRanges))
	}

	wantNamespaces := []string{"payments-dev", "payments-prod"}
	for i, limitRange := range limitRanges {
		// Fixed name inside each environment namespace.
		if limitRange.Name != LimitRangeName || limitRange.Namespace != wantNamespaces[i] {
			t.Errorf("limitRange %d = %s/%s, want %s/%s", i, limitRange.Namespace, limitRange.Name, wantNamespaces[i], LimitRangeName)
		}
		wantLabels := map[string]string{
			ManagedByLabel:   "kube-tenant-operator",
			TenantLabel:      name,
			EnvironmentLabel: string(tenant.Spec.Environments[i]),
			"team":           "platform",
		}
		if !reflect.DeepEqual(limitRange.Labels, wantLabels) {
			t.Errorf("limitRange %q labels = %#v, want %#v", limitRange.Namespace, limitRange.Labels, wantLabels)
		}
		// Ownership is an owner reference added at apply time, not the namespace UID annotation.
		if _, ok := limitRange.Annotations[TenantUIDAnnotation]; ok {
			t.Errorf("limitRange %q must not carry %s", limitRange.Namespace, TenantUIDAnnotation)
		}
	}
}

// API validation forbids such tags today; this guards the builder if validation is loosened.
func TestDesiredLimitRangesTagsCannotOverrideReservedLabels(t *testing.T) {
	tenant := &platformv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: "payments"},
		Spec: platformv1alpha1.TenantSpec{
			Environments: []platformv1alpha1.Environment{platformv1alpha1.EnvironmentDev},
			Tags:         map[string]platformv1alpha1.TagValue{TenantLabel: "someone-else"},
			Quota:        &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse("2"))},
		},
	}

	if got := DesiredLimitRanges(tenant)[0].Labels[TenantLabel]; got != "payments" {
		t.Fatalf("%s = %q, want %q", TenantLabel, got, "payments")
	}
}

func TestDesiredLimitRangesNilTenant(t *testing.T) {
	if limitRanges := DesiredLimitRanges(nil); limitRanges != nil {
		t.Fatalf("expected nil for a nil Tenant, got %#v", limitRanges)
	}
}

func TestDesiredLimitRanges(t *testing.T) {
	tests := []struct {
		name         string
		quota        *platformv1alpha1.QuotaConfig
		wantDefaults []corev1.ResourceName // nil means no objects
	}{
		{name: "no quota", quota: nil},
		{name: "pods only", quota: &platformv1alpha1.QuotaConfig{Pods: new(int32(10))}},
		{name: "cpu only", quota: &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse("2"))}, wantDefaults: []corev1.ResourceName{corev1.ResourceCPU}},
		{
			name:         "cpu and memory",
			quota:        &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse("2")), Memory: new(resource.MustParse("4Gi"))},
			wantDefaults: []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limitRanges := DesiredLimitRanges(quotaTenant(tt.quota))
			if tt.wantDefaults == nil {
				if len(limitRanges) != 0 {
					t.Fatalf("expected no limit ranges, got %d", len(limitRanges))
				}
				return
			}
			if len(limitRanges) != 2 {
				t.Fatalf("expected 2 limit ranges, got %d", len(limitRanges))
			}
			for _, limitRange := range limitRanges {
				if limitRange.Name != LimitRangeName || limitRange.Namespace == "" {
					t.Errorf("limit range = %s/%s", limitRange.Namespace, limitRange.Name)
				}
				defaults := limitRange.Spec.Limits[0].DefaultRequest
				if len(defaults) != len(tt.wantDefaults) {
					t.Errorf("default requests = %v, want keys %v", defaults, tt.wantDefaults)
				}
				for _, key := range tt.wantDefaults {
					if _, ok := defaults[key]; !ok {
						t.Errorf("missing default request for %s", key)
					}
				}
			}
		})
	}
}

// A default request larger than the quota would make every pod without requests exceed the quota.
func TestDesiredLimitRangesDefaultFitsInQuota(t *testing.T) {
	tests := []struct {
		name                string
		cpu, memory         string
		wantCPU, wantMemory string
	}{
		{name: "quota larger than defaults", cpu: "2", memory: "4Gi", wantCPU: "100m", wantMemory: "128Mi"},
		{name: "quota equal to defaults", cpu: "100m", memory: "128Mi", wantCPU: "100m", wantMemory: "128Mi"},
		{name: "quota smaller than defaults", cpu: "50m", memory: "64Mi", wantCPU: "50m", wantMemory: "64Mi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			quota := &platformv1alpha1.QuotaConfig{CPU: new(resource.MustParse(tt.cpu)), Memory: new(resource.MustParse(tt.memory))}
			defaults := DesiredLimitRanges(quotaTenant(quota))[0].Spec.Limits[0].DefaultRequest
			if got := defaults[corev1.ResourceCPU]; got.Cmp(resource.MustParse(tt.wantCPU)) != 0 {
				t.Errorf("cpu default = %s, want %s", got.String(), tt.wantCPU)
			}
			if got := defaults[corev1.ResourceMemory]; got.Cmp(resource.MustParse(tt.wantMemory)) != 0 {
				t.Errorf("memory default = %s, want %s", got.String(), tt.wantMemory)
			}
		})
	}
}
