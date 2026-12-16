/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// OwnerKind is the kind of subject that owns a tenant.
// +kubebuilder:validation:Enum=User;Group;ServiceAccount
type OwnerKind string

const (
	OwnerKindUser           OwnerKind = "User"
	OwnerKindGroup          OwnerKind = "Group"
	OwnerKindServiceAccount OwnerKind = "ServiceAccount"
)

// TenantOwner is a subject that gets admin rights in every tenant namespace.
// It maps directly to a RoleBinding subject.
// +kubebuilder:validation:XValidation:rule="self.kind == 'ServiceAccount' ? (has(self.namespace) && size(self.namespace) > 0) : !has(self.namespace)",message="namespace is required for ServiceAccount owners and not allowed for User or Group"
type TenantOwner struct {
	// kind is the subject kind: User, Group or ServiceAccount.
	// +required
	Kind OwnerKind `json:"kind"`

	// name is the user name, group name or service account name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name"`

	// namespace of the service account. Only for kind ServiceAccount.
	// +optional
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`
}

// Environment is one tenant environment. Each one becomes a namespace named <tenant>-<environment>.
// +kubebuilder:validation:Enum=dev;staging;prod
type Environment string

const (
	EnvironmentDev     Environment = "dev"
	EnvironmentStaging Environment = "staging"
	EnvironmentProd    Environment = "prod"
)

// ArgoCDConfig defines the Argo CD integration for a tenant.
// When enabled, the operator creates one AppProject named after the tenant,
// limited to the tenant namespaces and to the listed source repositories.
// +kubebuilder:validation:XValidation:rule="!self.enabled || (has(self.sourceRepos) && size(self.sourceRepos) > 0)",message="sourceRepos is required when Argo CD is enabled"
type ArgoCDConfig struct {
	// enabled turns the Argo CD integration on or off.
	// +required
	Enabled bool `json:"enabled"`

	// sourceRepos are the Git repositories (glob patterns allowed) the tenant may deploy from.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MaxItems=20
	// +kubebuilder:validation:items:MaxLength=2048
	SourceRepos []string `json:"sourceRepos,omitempty"`
}

// VaultConfig defines the Vault integration for a tenant.
// The Vault server address is operator configuration, not part of the tenant.
// When enabled, the operator creates a Vault policy and a Kubernetes auth role
// that give the tenant namespaces access to path.
// +kubebuilder:validation:XValidation:rule="!self.enabled || (has(self.path) && size(self.path) > 0)",message="path is required when Vault is enabled"
type VaultConfig struct {
	// enabled turns the Vault integration on or off.
	// +required
	Enabled bool `json:"enabled"`

	// path is the secret path the tenant may read, for example "kv/tenants/payments".
	// +optional
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:Pattern=`^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$`
	Path string `json:"path,omitempty"`
}

// QuotaConfig defines the resource quota applied to each tenant namespace.
// The same values are used for every environment.
type QuotaConfig struct {
	// cpu is the total CPU requests allowed per namespace (requests.cpu), for example "4" or "500m".
	// +optional
	CPU *resource.Quantity `json:"cpu,omitempty"`

	// memory is the total memory requests allowed per namespace (requests.memory), for example "8Gi".
	// +optional
	Memory *resource.Quantity `json:"memory,omitempty"`

	// pods is the maximum number of pods per namespace.
	// +optional
	// +kubebuilder:validation:Minimum=0
	Pods *int32 `json:"pods,omitempty"`
}

// NetworkIsolation is the network isolation mode of a tenant.
// +kubebuilder:validation:Enum=Strict;None
type NetworkIsolation string

const (
	// NetworkIsolationStrict denies all traffic by default, then allows traffic between
	// the tenant's own namespaces and DNS egress to kube-system.
	NetworkIsolationStrict NetworkIsolation = "Strict"
	// NetworkIsolationNone creates no NetworkPolicy.
	NetworkIsolationNone NetworkIsolation = "None"
)

// NamespaceDeletionPolicy says what happens to a namespace when its environment
// is removed from the spec or when the Tenant is deleted.
// +kubebuilder:validation:Enum=Retain;Delete
type NamespaceDeletionPolicy string

const (
	// NamespaceDeletionPolicyRetain keeps the namespace and only removes the tenant labels and owner reference.
	NamespaceDeletionPolicyRetain NamespaceDeletionPolicy = "Retain"
	// NamespaceDeletionPolicyDelete deletes the namespace and everything in it.
	NamespaceDeletionPolicyDelete NamespaceDeletionPolicy = "Delete"
)

// TenantSpec defines the desired state of Tenant.
// The tenant name is metadata.name.
type TenantSpec struct {
	// owners get admin rights in every tenant namespace.
	// +required
	// +listType=map
	// +listMapKey=kind
	// +listMapKey=name
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=20
	Owners []TenantOwner `json:"owners"`

	// environments lists the environments of the tenant. Each one becomes a namespace.
	// The prod environment cannot be removed once added.
	// +required
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=3
	// +kubebuilder:validation:XValidation:rule="!('prod' in oldSelf) || ('prod' in self)",message="the prod environment cannot be removed"
	Environments []Environment `json:"environments"`

	// namespaceDeletionPolicy says what happens to a namespace when it is no longer wanted.
	// +optional
	// +kubebuilder:default=Retain
	NamespaceDeletionPolicy NamespaceDeletionPolicy `json:"namespaceDeletionPolicy,omitempty"`

	// networkIsolation sets the network isolation mode.
	// +optional
	// +kubebuilder:default=Strict
	NetworkIsolation NetworkIsolation `json:"networkIsolation,omitempty"`

	// quota defines the resource quota of each tenant namespace. No quota is created when omitted.
	// +optional
	Quota *QuotaConfig `json:"quota,omitempty"`

	// argoCD configures the Argo CD integration. Disabled when omitted.
	// +optional
	ArgoCD *ArgoCDConfig `json:"argoCD,omitempty"`

	// vault configures the Vault integration. Disabled when omitted.
	// +optional
	Vault *VaultConfig `json:"vault,omitempty"`

	// tags are free-form labels copied onto every tenant namespace.
	// Keys follow label name rules without a prefix.
	// +optional
	// +kubebuilder:validation:MaxProperties=20
	// +kubebuilder:validation:XValidation:rule="self.all(k, size(k) <= 63 && k.matches('^[a-z0-9]([-a-z0-9_.]*[a-z0-9])?$'))",message="tag keys must be valid label names of at most 63 characters"
	Tags map[string]TagValue `json:"tags,omitempty"`
}

// TagValue is a tag value. It follows label value rules.
// +kubebuilder:validation:MaxLength=63
// +kubebuilder:validation:Pattern=`^(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])?$`
type TagValue string

// Condition types reported in status.conditions.
const (
	// ConditionReady is True when every component of the tenant is reconciled.
	ConditionReady = "Ready"
	// ConditionNamespacesReady covers the namespaces and their RoleBinding, ResourceQuota, LimitRange and NetworkPolicy.
	ConditionNamespacesReady = "NamespacesReady"
	// ConditionArgoProjectReady covers the Argo CD AppProject.
	ConditionArgoProjectReady = "ArgoProjectReady"
	// ConditionVaultReady covers the Vault policy and auth role.
	ConditionVaultReady = "VaultReady"
)

// TenantStatus defines the observed state of Tenant.
type TenantStatus struct {
	// observedGeneration is the metadata.generation this status was computed from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// namespaces are the namespaces currently managed for this tenant.
	// +optional
	// +listType=set
	Namespaces []string `json:"namespaces,omitempty"`

	// conditions represent the current state of the Tenant resource.
	// Types: Ready, NamespacesReady, ArgoProjectReady, VaultReady.
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Ready",type=string,JSONPath=`.status.conditions[?(@.type=="Ready")].status`
// +kubebuilder:printcolumn:name="Environments",type=string,JSONPath=`.spec.environments`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="size(self.metadata.name) <= 55",message="tenant name must be at most 55 characters so that <name>-staging fits in 63"
// +kubebuilder:validation:XValidation:rule="self.metadata.name.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')",message="tenant name must be a DNS label (lowercase letters, digits and '-')"

// Tenant is the Schema for the tenants API
type Tenant struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of Tenant
	// +required
	Spec TenantSpec `json:"spec"`

	// status defines the observed state of Tenant
	// +optional
	Status TenantStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// TenantList contains a list of Tenant
type TenantList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []Tenant `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &Tenant{}, &TenantList{})
		return nil
	})
}
