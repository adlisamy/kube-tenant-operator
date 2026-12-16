# 0001 — Shape of the Tenant API (v1alpha1)
Status: Proposed · Date: 2026-12-16

## Context
The first draft of `TenantSpec` had a separate `spec.name`, plain-string owners, a single-value
network mode, a per-tenant Vault address and an Argo CD Application name. Several of these either
duplicated Kubernetes features or put information at the wrong level.

## Decisions

| # | Decision | Options considered | Why |
|---|---|---|---|
| 0 | Shared cluster, namespace-based tenancy | cluster per tenant (Cluster API); virtual clusters (vCluster) | Internal teams with reasonable trust; runs in the homelab and kind; the operator pattern is the same in every model. Stronger isolation can be added later without changing the Tenant concept. |
| 1 | Tenant name is `metadata.name`; no `spec.name` | keep both; spec only | A cluster-scoped name is already unique. Two names can disagree. |
| 2 | Name at most 55 characters, DNS label (CEL on the Tenant type) | 63 and truncate; hash suffix | `<name>-staging` must fit the 63-character namespace limit. Rejecting early is clearer than renaming. |
| 3 | Owners are `{kind, name, namespace?}` | plain strings with a `group:` prefix | Maps 1:1 to a RoleBinding subject; no string parsing. |
| 4 | `prod` cannot be removed (CEL transition rule) and `namespaceDeletionPolicy` defaults to `Retain` | delete always; finalizer prompt | Removing an environment would delete a namespace and its data. The safe default is to keep it. |
| 5 | One quota applied to every namespace; `cpu`/`memory` mean `requests.*` | per-environment quotas; limits | Simplest useful model. Per-environment can be added in v1beta1 without breaking. |
| 6 | `networkIsolation: Strict \| None`, default Strict | Strict only | A one-value enum is not a choice. Strict must allow DNS or every pod breaks. |
| 7 | Argo CD creates an **AppProject**, configured by `sourceRepos` | create an Application | The AppProject is the platform boundary; Applications belong to the team. |
| 8 | Vault address is operator configuration; tenant gives only `path` | address per tenant | There is one Vault per platform. Per-tenant addresses would let a tenant point the operator anywhere. |
| 9 | Optional sub-objects are pointers (`*QuotaConfig`, `*int32`, `*resource.Quantity`) | value types with `omitempty` | `omitempty` does not omit structs, and `0` cannot be told apart from "not set". |
| 10 | Lists use `listType=set` / `listType=map`, not `uniqueItems` | `+kubebuilder:validation:UniqueItems=true` | Structural CRD schemas reject `uniqueItems: true`; `listType` gives uniqueness and enables merge semantics. |
| 11 | Integrations keep an explicit `enabled` flag and are optional | presence means enabled | Readable in YAML and allows "configured but switched off". Same pattern for Argo CD and Vault. |

## Consequences
- Easier: validation happens in the API server, so the reconciler can trust the spec.
- Easier: status (`observedGeneration`, `namespaces`, typed conditions) tells users what happened without reading logs.
- Harder: changing the name rules or the environment list later is a breaking change and needs a new API version.
- Open: whether `Retain` should also keep the RoleBinding and quota in the retained namespace (decide in phase 2).
