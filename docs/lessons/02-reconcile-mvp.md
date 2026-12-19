# Phase 2 — MVP reconcile: namespaces
Dates: 2026-12-15 → · Time spent: · Commit:

## Goal (one line)
Create one namespace per environment, prune removed ones by policy, and report the result in status.

## Lessons
### L-2.1 An owner reference is a deletion order
- Context: namespaces had a controller owner reference to the Tenant; Retain relied on the finalizer removing it.
- Expected: Retain keeps namespaces whatever happens.
- Actually happened (review): removing the finalizer by hand would let garbage collection delete every namespace.
- Root cause: garbage collection follows owner references, not my deletion policy.
- Fix: no owner reference on namespaces; UID annotation plus `Watches()` mapping (ADR 0002).
- Rule I'll keep: Never put an owner reference on a child I may need to keep.
- Evidence: `retains namespaces when a Tenant is deleted with Retain policy`.
- Source checked: https://kubernetes.io/docs/concepts/architecture/garbage-collection/

### L-2.2 A label finds objects; it does not prove ownership
- Context: pruning and adoption trusted `platform.learn.dev/tenant=<name>`.
- Actually happened (review): a hand-labelled namespace would have been deleted under the Delete policy.
- Fix: `isManagedBy` compares the `tenant-uid` annotation with the Tenant UID.
- Rule I'll keep: Check a UID before deleting or adopting anything.
- Evidence: `does not delete a namespace that only copies the tenant label`.

### L-2.3 Read the signature of the API I call
- Context: `Recorder.Eventf(tenant, nil, "Normal", reason, "%s", message)`.
- Actually happened: compiled and passed tests, but `"%s"` became the event action and the message the note.
- Root cause: the events.k8s.io recorder takes `regarding, related, type, reason, action, note, args`.
- Fix: pass an action (`CreateNamespace`, `Reconcile`, ...) and use `corev1.EventTypeNormal/Warning`.
- Rule I'll keep: Test events with `events.NewFakeRecorder`; a wrong argument order compiles fine.
- Evidence: `emits an event when it creates a namespace`.

### L-2.4 `make run` hides missing RBAC
- Context: events had no RBAC marker.
- Root cause: `make run` uses my admin kubeconfig; only the deployed ServiceAccount uses `role.yaml`.
- Fix: `+kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch`.
- Rule I'll keep: Every new API call gets an RBAC marker in the same commit; verify with `make deploy` on kind.

### L-2.5 Errors belong in status, not only in logs
- Fix: `markNamespacesFailed` sets NamespacesReady/Ready False with reason `NamespaceConflict` or `ReconcileFailed` plus a Warning event, then returns the error to keep backoff.
- Rule I'll keep: Every error path updates a condition users can see with `kubectl describe`.
- Evidence: `refuses an existing unmanaged namespace and reports it in status`.

### L-2.6 SSA removes what I stop sending
- Context: removed tags, the retained-from marker and the old owner reference all had to disappear.
- Fix: no delete code at all; applying with the same field manager and omitting a field removes it.
- Rule I'll keep: With SSA, build the full desired state every time and let the server compute removals.
- Evidence: `restores managed labels removed by hand and drops removed tags`, `adopts a retained namespace...`.
- Source checked: https://book.kubebuilder.io/reference/server-side-apply

### L-2.7 Merge patches replace whole lists
- Context: adding and removing the finalizer with `client.MergeFrom`.
- Root cause: JSON merge patch sends the full `finalizers` array; a concurrent change by another controller is lost.
- Fix: `client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})`.
- Rule I'll keep: Use an optimistic lock when patching lists other controllers also write.

### L-2.8 Owner references are right for disposable children
- Context: ResourceQuota `tenant-quota` and LimitRange `tenant-defaults` in every environment namespace.
- Decision: unlike namespaces (L-2.1), losing them loses no user data, so they get a controller owner
  reference to the Tenant. GC deletes them with the Tenant, and `Owns()` re-runs reconcile on hand edits.
- Allowed across namespaces only because the Tenant is cluster-scoped.
- Rule I'll keep: Disposable children get a controller owner reference plus `Owns()`; one shared
  `tenantOwnerReference` helper for all of them.
- Evidence: `creates a quota owned by the Tenant...`, `updates the quota, restores a hand edit...`.

### L-2.9 ForceOwnership takes over anything with the same name
- Context: an admin had already created `tenant-quota` in the namespace.
- Root cause: `client.ForceOwnership` would silently overwrite their limits with ours.
- Fix: `Get` first; if the object exists and `metav1.IsControlledBy` is false, return a typed
  conflict error (`ResourceQuotaConflict`, `LimitRangeConflict`) and leave the object untouched.
- Rule I'll keep: Check who controls an existing object before applying with `ForceOwnership`.
- Evidence: `refuses a quota with the same name created by someone else`, same for LimitRange.

### L-2.10 Two steps writing one condition make it flap
- Context: the namespace step set `NamespacesReady=True`, then the quota step failed and set it False.
- Root cause: every retry flipped True/False, and each status write triggered another reconcile.
- Fix: steps only return errors; `Reconcile` writes success once at the end, failures go through `markFailed`.
- Rule I'll keep: Write the success status once, at the end of `Reconcile`, after every step succeeded.

### L-2.11 Order children by dependency
- Context: a quota on `requests.cpu` makes the API server reject pods that declare no CPU request;
  the LimitRange is what fills that request in.
- Fix: `reconcileLimitRange` runs before `reconcileResourceQuota`. If it fails, the quota is not created.
- Rule I'll keep: When one child depends on another, reconcile the dependency first.
- Evidence: the conflict test checks that no `tenant-quota` exists while the LimitRange step fails.

### L-2.12 Derived defaults must fit their limit
- Context: with `quota.cpu: 50m`, the fixed 100m default request made every default pod exceed the quota.
- Fix: `defaultRequest(def, quota)` clamps the default to the quota. Trade-off: one such pod can use it all.
- Rule I'll keep: A value derived from the spec must fit the limit it lives under; test the edge.
- Evidence: `TestDesiredLimitRangesDefaultFitsInQuota`, envtest `clamps the default to a small quota...`.

### L-2.13 Cached reads can be stale
- Context: deleting a Retain Tenant logged `Reconciler error ... tenants "sample-standard" not found` on kind.
  Releasing the namespaces fired namespace events that queued the Tenant again; the first pass removed
  the finalizer and the API server deleted the Tenant; the queued pass read the old Tenant from the
  informer cache and its finalizer patch got NotFound.
- Fix: `client.IgnoreNotFound(err)` on the finalizer-removal patch. Not a direct API read: that costs a
  call per reconcile to hide a case that is already correct.
- Rule I'll keep: Reads come from a cache that can be stale; NotFound on the last finalizer removal means done.
- Evidence: e2e `keeps the namespaces when a Retain Tenant is deleted`; envtest cannot show it (one
  process, no real informer lag between passes).

## Go-specific learnings
- A small error type (`namespaceConflictError`) plus `errors.As` lets the caller pick a status reason.
- `client.Patch` updates the object in place, so the same reconcile can continue after adding a finalizer.
- All files in a package share one scope: a helper copied into a second file is a "redeclared" error.
- Apply configurations mirror API types with pointer fields; `[]corev1.LimitRangeItem` must be
  converted item by item (`corev1apply.LimitRangeItem().WithType(...)`), then passed as `limits...`.
- Map values are not addressable, so `hard[key].String()` (pointer method) does not compile; use
  `hard.Name(key, resource.DecimalSI).String()` or copy the value into a variable first.

## What I'd do differently

## Interview story (STAR, 3 lines)

## Open questions → carried to the next phase
- Known limitation: another LimitRange in the namespace (different name) with its own defaults makes
  the default a pod gets undefined. Document for users; detect and warn later if it bites.
- Clamp vs validate: should a quota smaller than the default request be rejected by CEL instead?
- Should adoption of a retained namespace require an explicit annotation instead of the Tenant name?
- Phase 3: deleting a namespace by hand is covered by the watch; add an e2e test on kind, since envtest has no namespace controller.
