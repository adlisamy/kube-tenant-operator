# Child-resource lifecycle pattern

How the Tenant controller manages one kind of child resource from creation to deletion, using
namespaces (phase 2) as the worked example. Every later component (RoleBinding, ResourceQuota,
NetworkPolicy, AppProject, Vault) follows the same cycle. Section 7 is the checklist to reuse.

Code references point to `internal/controller/tenant_controller.go`,
`internal/controller/tenant_namespace.go` and `internal/tenant/namespace.go`.

## 1. The loop: what makes Reconcile run

Reconcile never receives "what changed". It receives a name, reads the current state and makes the
world match the spec. That is why it must be safe to run any number of times (idempotent).

```mermaid
flowchart LR
    subgraph Triggers
        A["Tenant created, updated, deleted<br/>For(&Tenant{})"]
        B["Namespace changed or deleted<br/>Watches + namespaceToTenant"]
        C["Error returned<br/>exponential backoff"]
        D["RequeueAfter<br/>e.g. waiting for deletion"]
    end
    A --> Q[("Work queue<br/>key = Tenant name<br/>duplicates merged")]
    B --> Q
    C --> Q
    D --> Q
    Q --> R["Reconcile(name)"]
    R -->|"read from cache"| K[("Informer cache")]
    R -->|"apply / delete / status patch"| API[("API server")]
    API -->|"watch events"| K
    K --> A
    K --> B
```

Points to remember:
- The queue holds names, not events. Ten changes to one Tenant can become a single reconcile.
- Reads go to the cache, writes go to the API server. The cache can lag by a few milliseconds.
- Every write the controller makes comes back as a watch event and triggers another reconcile.
  This is why status writes are skipped when nothing changed (`patchStatus`).

## 2. The shape of one reconcile

```mermaid
flowchart TD
    S([Reconcile name]) --> G{Get Tenant}
    G -->|NotFound| E1([Done: object is gone])
    G -->|found| DEL{deletionTimestamp set?}

    DEL -->|yes| F1{Has our finalizer?}
    F1 -->|no| E2([Done])
    F1 -->|yes| CL["Cleanup each component<br/>by policy (Delete or Retain)"]
    CL --> P{Anything still terminating?}
    P -->|yes| RQ([RequeueAfter 1s])
    P -->|no| RF["Remove finalizer<br/>optimistic lock"]
    RF --> E3([Done: API server deletes Tenant])

    DEL -->|no| F2{Has our finalizer?}
    F2 -->|no| AF["Add finalizer<br/>optimistic lock"]
    AF --> C
    F2 -->|yes| C

    subgraph C["For each component (namespaces today)"]
        direction TB
        B1["1. Build desired objects<br/>pure function, no API calls"] --> B2
        B2["2. Ownership check on existing<br/>managed / adoptable / conflict"] --> B3
        B3["3. Server-Side Apply<br/>field owner + force"] --> B4
        B4["4. Prune: list by label,<br/>verify UID, apply policy"]
    end

    C -->|ok| ST["5. Status: conditions True,<br/>observedGeneration, list"]
    C -->|error| SF["5. Status: condition False + reason<br/>Warning event"]
    ST --> E4([Return nil])
    SF --> E5([Return error: backoff])
```

The order matters:
- **Finalizer before children.** If the operator created a child first and crashed, a Tenant
  deleted at that moment would disappear without its deletion policy ever running.
- **Apply before prune.** A failed apply stops the reconcile before anything is deleted.
- **Status last.** Status describes what was just observed and done, never what is planned.

## 3. Creation: the first reconcile

```mermaid
sequenceDiagram
    actor U as User
    participant API as API server
    participant Q as Work queue
    participant R as Reconcile
    U->>API: kubectl apply Tenant payments (dev, prod)
    API-->>Q: Tenant added
    Q->>R: payments
    R->>API: patch finalizer (resourceVersion lock)
    Note over R: continue in the same pass
    R->>R: DesiredNamespaces(t) gives payments-dev, payments-prod
    R->>API: SSA apply payments-dev (labels + tenant-uid)
    R->>API: SSA apply payments-prod
    R->>R: list namespaces with tenant=payments (cache), nothing to prune
    R->>API: status patch, NamespacesReady=True, Ready=True
    API-->>Q: Tenant updated, namespaces added
    Q->>R: payments (second pass)
    R->>API: SSA apply, no change, resourceVersion unchanged
    Note over R: status identical, no write, the loop stops
```

The second pass is normal. It proves idempotency: same input, no writes. The test
"should successfully reconcile the resource" checks this by comparing `resourceVersion`.

## 4. One namespace's states

```mermaid
stateDiagram-v2
    direction LR
    [*] --> Absent
    Absent --> Managed: T1 create
    Managed --> Managed: T2 drift
    Managed --> Retained: T3 Retain
    Managed --> Terminating: T4 Delete
    Terminating --> Absent: T5 gone
    Retained --> Managed: T6 adopt
    Retained --> [*]: T7 human
    [*] --> Conflict: T8 not ours
    Conflict --> Managed: T9 human fix
```

| Transition | Trigger | What the controller does |
|---|---|---|
| T1 create | environment in spec, no namespace | SSA apply creates it with labels and `tenant-uid` |
| T2 drift | label removed or changed by hand, tag changed in spec | next apply restores the desired state |
| T3 Retain | environment removed, or Tenant deleted, policy Retain | apply tags + `retained-from`; managed fields drop |
| T4 Delete | environment removed, or Tenant deleted, policy Delete | delete the namespace |
| T5 gone | Kubernetes namespace controller empties and removes it | deletion finishes (envtest needs the manual finalize) |
| T6 adopt | environment added back, `retained-from` = tenant name | apply again; `retained-from` drops |
| T7 human | someone deletes a retained namespace | nothing: it's no longer ours |
| T8 not ours | a same-named namespace exists without our UID | `NamespaceConflict` in status, Warning event, no write |
| T9 human fix | a human deletes, renames, or marks it adoptable | next reconcile creates or adopts it |

What marks each state on the namespace:

| State | `platform.learn.dev/tenant` label | `tenant-uid` annotation | `retained-from` annotation |
|---|---|---|---|
| Managed | tenant name | Tenant UID | absent |
| Retained | absent | absent | tenant name |
| Conflict | anything | absent or another UID | absent or another name |

## 5. Deletion: the finalizer flow

```mermaid
sequenceDiagram
    actor U as User
    participant API as API server
    participant R as Reconcile
    participant NC as Namespace controller
    U->>API: kubectl delete tenant payments
    Note over API: finalizer present, so only<br/>deletionTimestamp is set
    API-->>R: Tenant updated
    alt policy Delete
        R->>API: delete payments-dev, payments-prod
        R-->>R: pending, RequeueAfter 1s
        NC->>API: empty namespace, remove it
        API-->>R: namespace deleted (watch)
        R->>R: list (cache), nothing left
    else policy Retain
        R->>API: SSA apply tags + retained-from (drops managed fields)
    end
    R->>API: remove finalizer (optimistic lock)
    API->>API: finalizers empty, Tenant removed
```

Why namespaces have no owner reference (ADR 0002): an owner reference is a deletion order for the
garbage collector. With one, removing the finalizer by hand would delete every namespace, whatever
the policy. Children inside a namespace (RoleBinding, quota) can keep owner references, because they
die with the namespace anyway and losing them is harmless.

## 6. Ownership: the decision for each new component

```mermaid
flowchart TD
    Q1{"Would losing the object<br/>lose user data or work?"}
    Q1 -->|"no: RoleBinding, quota,<br/>LimitRange, NetworkPolicy"| OR["Controller owner reference<br/>Owns(&T{})<br/>GC cleans up"]
    Q1 -->|"yes: Namespace"| UID["No owner reference<br/>UID annotation + label<br/>Watches + map function"]
    Q1 -->|"outside the cluster: Vault"| FIN["Finalizer step<br/>call the external API<br/>status reflects external state"]
    OR --> Q2{"Cluster-scoped owner,<br/>child in any namespace?"}
    Q2 -->|"yes (Tenant is cluster-scoped)"| OK["Allowed"]
    Q2 -->|"namespaced owner, child elsewhere"| NO["Not allowed:<br/>use labels instead"]
```

| Component | Phase | Ownership | Watch | Prune when | Condition |
|---|---|---|---|---|---|
| Namespace | 2 | UID annotation | `Watches` + map | env removed (policy) | `NamespacesReady` |
| RoleBinding `tenant-owners` | 2 | owner reference | `Owns` | never (one per namespace) | `NamespacesReady` or own |
| LimitRange `tenant-defaults` | 2 | owner reference | `Owns` | quota sets no CPU/memory | `NamespacesReady` |
| ResourceQuota `tenant-quota` | 2 | owner reference | `Owns` | `spec.quota` removed | `NamespacesReady` |
| NetworkPolicy | 3 | owner reference | `Owns` | `networkIsolation: None` | `NetworkReady` (new) |
| AppProject | 4 | owner reference | `Owns` (unstructured or typed) | `argoCD.enabled: false` | `ArgoProjectReady` |
| Vault policy + role | 5 | finalizer + status | none (poll with RequeueAfter) | `vault.enabled: false` | `VaultReady` |

## 7. The pattern: checklist for a new component

```mermaid
flowchart TB
    subgraph Design["Design and wiring"]
        direction LR
        A["1 Builder<br/>internal/tenant"] --> B["2 Unit test<br/>table-driven"] --> C["3 Ownership<br/>section 6"] --> D["4 RBAC marker<br/>make manifests"] --> E["5 Watch<br/>Owns or Watches"]
    end
    subgraph Loop["Reconcile, tests, records"]
        direction LR
        F["6 Apply<br/>SSA"] --> G["7 Prune<br/>verify owner"] --> H["8 Status<br/>+ events"] --> I["9 envtest<br/>cases"] --> J["10 ADR<br/>+ lessons"]
    end
    Design --> Loop
```

1. **Builder.** `DesiredX(t *Tenant) []*X` in `internal/tenant/x.go`. Pure: no client, no context.
   Set the common labels (`managed-by`, `tenant`) after any user-provided values.
2. **Unit test.** One table row per spec variation, including "feature disabled gives no objects".
3. **Ownership.** Pick a row from section 6. If it's new, write an ADR.
4. **RBAC.** One `+kubebuilder:rbac` marker per verb set; `patch` for SSA, `delete` only if you prune.
   Run `make manifests` and check the diff of `config/rbac/role.yaml`.
5. **Watch.** Add `Owns(&X{})` or `Watches(...)` in `SetupWithManager`. Without it, drift is only
   fixed when the Tenant itself changes.
6. **Apply.** Server-Side Apply with `client.FieldOwner(applyFieldOwner)` and `client.ForceOwnership`.
   Send the full desired state every time; anything you stop sending is removed.
7. **Prune.** List by the tenant label, keep the ones still desired, and verify ownership (owner UID
   or annotation) before deleting. Never delete on a label alone.
8. **Status and events.** One condition per component, True or False with a reason. `Ready` is the
   summary of all component conditions. Normal events for create/delete/adopt, Warning for errors.
9. **envtest cases.** Create, idempotent second run, update, drift fixed, feature disabled prunes,
   foreign object untouched, conflict reported in status, events emitted.
10. **Record it.** Lessons in `docs/lessons/NN-*.md`, index line in `LESSONS.md`, ADR if you chose
   something with a trade-off.

### Skeleton for the next component

```go
// internal/controller/tenant_<x>.go — fill in for each component
func (r *TenantReconciler) reconcileX(ctx context.Context, t *platformv1alpha1.Tenant) error {
	desired := tenantbuilder.DesiredX(t) // 1. pure builder

	wanted := map[string]struct{}{}
	for _, obj := range desired {
		wanted[key(obj)] = struct{}{}
		// 2. ownership check on the existing object (skip if Owns + owner ref and it's new)
		// 3. SSA apply with field owner + force
	}

	// 4. prune: list by tenant label, skip wanted, verify owner, delete
	// 5. return an error; Reconcile sets the condition False (markFailed)
	return nil
}
```

Then call it from `Reconcile` after `reconcileNamespaces`, set its condition, and recompute `Ready`.

### Variant: owned child (owner reference)

`tenant_quota.go` is the reference implementation; `tenant_limitrange.go` is a copy of it.

```go
func (r *TenantReconciler) applyX(ctx context.Context, t *platformv1alpha1.Tenant, obj *X) error {
	var current X
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), &current)
	created := apierrors.IsNotFound(err)
	switch {
	case created:
	case err != nil:
		return err
	case !metav1.IsControlledBy(&current, t): // someone else's object: never force over it
		return &xConflictError{...}
	}
	ac := applyconfig.X(obj.Name, obj.Namespace).
		WithLabels(obj.Labels).
		WithOwnerReferences(tenantOwnerReference(t)). // shared helper, tenant_quota.go
		WithSpec(...)                                  // convert API types to apply configurations
	return r.Apply(ctx, ac, client.FieldOwner(applyFieldOwner), client.ForceOwnership)
}
```

Prune deletes only objects where `metav1.IsControlledBy(obj, t)` is true. Failures go through
`markXFailed` → `markFailed` with a reason picked by `errors.AsType`; success is written once at the
end of `Reconcile` (L-2.10).

### Dependencies between components

If component B only works when A exists, reconcile A first so a failure in A stops B (L-2.11).
Example: LimitRange before ResourceQuota, because the quota rejects pods that the LimitRange would
have given default requests. Any value one component derives from another must fit inside it (L-2.12).

## 8. Rules that hold for every component

| Rule | Why | Where it shows today |
|---|---|---|
| Level-based, not edge-based | the queue merges events; you only get a name | `Reconcile` reads everything again |
| Idempotent | it runs many times for one change | `resourceVersion` test |
| Finalizer first, removed last | the deletion policy must always run | `Reconcile` |
| Labels find, UIDs prove | labels can be copied | `isManagedBy` |
| SSA with one field owner | removal is computed by the server | `applyNamespace`, `releaseNamespace` |
| Skip no-op status writes | each write triggers a reconcile | `patchStatus` |
| Errors visible in status | users read `kubectl describe`, not logs | `markNamespacesFailed` |
| Every API call has an RBAC marker | `make run` uses your admin kubeconfig | `role.yaml` |
