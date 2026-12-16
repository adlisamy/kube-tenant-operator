# 0002 — Namespace ownership: UID annotation, no owner reference
Status: Proposed · Date: 2026-12-16

## Context
The first namespace implementation set a controller owner reference from each namespace to its
Tenant and trusted the `platform.learn.dev/tenant` label to find, adopt and delete namespaces.
Two problems:
- An owner reference tells the garbage collector to delete the namespace when the Tenant is gone.
  The Retain policy only worked because the finalizer removed the reference first. If someone
  removes the finalizer by hand (the usual fix for a Tenant stuck in Terminating), every namespace
  is deleted, including its workloads and data.
- Anyone who can label a namespace could make the operator adopt or delete it.

## Options considered
1. Keep owner references and document "never remove the finalizer by hand".
2. No owner reference on namespaces; prove ownership with a `platform.learn.dev/tenant-uid`
   annotation and map namespace events back to the Tenant by label.

## Decision
Option 2.
- The label `platform.learn.dev/tenant` is only a search key (List and the watch mapping).
- The operator touches a namespace only when its `tenant-uid` annotation equals the Tenant's UID
  (`isManagedBy`). Namespaces created by the first version, which have an owner reference instead,
  are also accepted; the next apply removes that reference.
- Retain releases a namespace by applying a smaller configuration: tags plus
  `platform.learn.dev/retained-from: <tenant>`. A Tenant with that name can adopt it again.
- Any other existing namespace with the same name is a `NamespaceConflict`, shown in status.
- Other child objects (RoleBinding, quota, NetworkPolicy) keep owner references: losing them is harmless.

## Consequences
- Easier: Retain is safe even without the finalizer or with the operator down; foreign namespaces are never touched.
- Harder: `Owns()` is replaced by `Watches()` with a map function; `kubectl tree`-style tools won't
  show namespaces under the Tenant.
- Accepted risk: a recreated Tenant with the same name can adopt namespaces that an earlier Tenant retained.
