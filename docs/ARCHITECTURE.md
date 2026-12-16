# What we're building

`kube-tenant-operator` adds one cluster-scoped resource, `Tenant` (`platform.learn.dev/v1alpha1`).
A Tenant describes a team. The operator turns it into everything the team needs to work in the
cluster, keeps those objects as declared, and reports progress in `status`.

The Tenant only declares intent. Users never create the child objects by hand.

## Tenancy model

**One shared cluster, many tenants, isolated by namespaces** (namespace-based or "soft" multi-tenancy).

- Isolation comes from Kubernetes objects: RBAC (who can act), ResourceQuota (how much they use)
  and NetworkPolicy (what can talk to what).
- Tenants share the control plane, the nodes, cluster-wide resources (CRDs, StorageClasses,
  IngressClasses) and the cluster's Kubernetes version and upgrade schedule.
- Intended for internal teams of one organisation that trust each other reasonably.

Not covered by this design:

| Model | Why not here |
|---|---|
| Cluster per tenant (for example with Cluster API) | Needs many clusters to provision and upgrade; the operator would mostly drive infrastructure APIs. Use it for external customers or regulated workloads. |
| Virtual clusters (for example vCluster) | Gives each tenant its own API server inside a shared cluster. A possible later extension, not needed to learn the operator pattern. |

Consequence: a tenant cannot install its own CRDs or cluster-wide objects, and a kernel or
control-plane problem can affect every tenant.

## The picture

```
Tenant "payments"   (environments: [dev, staging])
│
├── per environment ──► Namespace payments-dev          Namespace payments-staging
│                       ├── RoleBinding    owners → ClusterRole admin
│                       ├── ResourceQuota  from spec.quota            (only if quota is set)
│                       ├── LimitRange     default requests           (only if quota is set)
│                       └── NetworkPolicy  from spec.networkIsolation (only if Strict)
│
└── once per tenant ──► Argo CD AppProject "payments"   (only if argoCD.enabled)
                        Vault policy + Kubernetes auth role (only if vault.enabled)
```

| Child object | Lives in | Created when | Cleaned up by |
|---|---|---|---|
| Namespace `<tenant>-<env>` | cluster | always, one per environment | `namespaceDeletionPolicy` (Retain or Delete). No owner reference: ownership is the `platform.learn.dev/tenant-uid` annotation (ADR 0002) |
| RoleBinding `tenant-owners` | each namespace | always | namespace deletion, or owner reference |
| ResourceQuota `tenant-quota` | each namespace | `spec.quota` is set | owner reference |
| LimitRange `tenant-defaults` | each namespace | `spec.quota` is set | owner reference |
| NetworkPolicy `tenant-isolation` | each namespace | `networkIsolation: Strict` | owner reference |
| AppProject `<tenant>` | Argo CD namespace | `argoCD.enabled: true` | owner reference (allowed because the Tenant is cluster-scoped) |
| Vault policy + role `<tenant>` | Vault (outside the cluster) | `vault.enabled: true` | finalizer on the Tenant |

Why a LimitRange with a quota: once a ResourceQuota sets `requests.cpu`, the API server rejects
every pod that does not declare CPU requests. The LimitRange gives such pods a default.

Why Vault needs a finalizer: Kubernetes garbage collection only removes objects inside the cluster.
Anything outside it (the Vault policy) must be removed by the operator before the Tenant disappears.

## Supported setups

| Setup | Sample | Spec highlights | Objects created |
|---|---|---|---|
| Minimal | `config/samples/platform_v1alpha1_tenant.yaml` | 1 owner, `environments: [dev]` | 1 namespace, RoleBinding, NetworkPolicy |
| Standard team | `..._tenant_standard.yaml` | dev + staging, quota, tags | 2 namespaces, each with RoleBinding, ResourceQuota, LimitRange, NetworkPolicy, tag labels |
| GitOps team | `..._tenant_gitops.yaml` | standard + `argoCD` | standard + 1 AppProject |
| Full | `..._tenant_full.yaml` | dev + staging + prod, Argo CD, Vault, `namespaceDeletionPolicy: Delete` | 3 namespaces with all children, AppProject, Vault policy and role |

The same four setups are the reference cases for envtest and e2e tests.

## Spec reference

| Field | Type | Default | Meaning |
|---|---|---|---|
| `metadata.name` | string | – | Tenant name. DNS label, at most 55 characters so `<name>-staging` fits in 63. |
| `owners[]` | `{kind, name, namespace?}` | – | Subjects bound to `admin` in every namespace. `kind` is User, Group or ServiceAccount; `namespace` only for ServiceAccount. At least 1, at most 20. |
| `environments[]` | `dev` \| `staging` \| `prod` | – | One namespace each. At least 1. `prod` cannot be removed once added. |
| `namespaceDeletionPolicy` | `Retain` \| `Delete` | `Retain` | What happens to a namespace when its environment is removed or the Tenant is deleted. Retain keeps it and its tags, removes the tenant labels and UID annotation, and adds `platform.learn.dev/retained-from` so the environment can be added back. |
| `networkIsolation` | `Strict` \| `None` | `Strict` | Strict: deny all, then allow traffic between the tenant's namespaces and DNS egress. None: no NetworkPolicy. |
| `quota.cpu` / `quota.memory` | quantity | unset | `requests.cpu` / `requests.memory` per namespace. Same value for every environment. |
| `quota.pods` | int | unset | Maximum pods per namespace. |
| `argoCD.enabled` / `argoCD.sourceRepos[]` | bool / strings | disabled | AppProject restricted to the tenant namespaces and these repositories. Repos required when enabled. |
| `vault.enabled` / `vault.path` | bool / string | disabled | Policy and auth role granting the tenant namespaces read access to `path`. Path required when enabled. The Vault address is operator configuration. |
| `tags` | map | – | Copied as labels onto every namespace. Keys and values follow label rules. At most 20. |

## Status reference

| Field | Meaning |
|---|---|
| `observedGeneration` | The `metadata.generation` the status was computed from. If it is lower than the current generation, the status is stale. |
| `namespaces[]` | Namespaces currently managed for the tenant. |
| `conditions[]` | `Ready` (everything reconciled), `NamespacesReady`, `ArgoProjectReady`, `VaultReady`. Each has `status`, a CamelCase `reason` and a human `message`. |

`kubectl get tenants` shows Ready, Environments and Age.

## Behaviour rules

- Reconcile is idempotent: running it twice in a row changes nothing.
- The operator writes `status` only; it never edits `spec`.
- Manual edits to child objects are reverted on the next reconcile (drift correction).
- Removing an environment applies `namespaceDeletionPolicy` to that namespace only.
- A disabled integration (Argo CD, Vault) reports its condition as `False` with reason `Disabled`
  and creates nothing. A missing dependency (Argo CD not installed) reports reason `CRDNotInstalled`
  instead of failing the whole Tenant.

## Out of scope for v1alpha1

- Per-environment quotas (one quota applies to every namespace).
- Custom environment names beyond dev, staging and prod.
- Tenants spanning several clusters.

Decisions behind this shape: [ADR-0001](adr/0001-api-shape.md).
