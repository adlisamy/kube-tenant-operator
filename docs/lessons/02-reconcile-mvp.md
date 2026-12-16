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

## Go-specific learnings
- A small error type (`namespaceConflictError`) plus `errors.As` lets the caller pick a status reason.
- `client.Patch` updates the object in place, so the same reconcile can continue after adding a finalizer.

## What I'd do differently

## Interview story (STAR, 3 lines)

## Open questions → carried to the next phase
- Should adoption of a retained namespace require an explicit annotation instead of the Tenant name?
- Phase 3: deleting a namespace by hand is covered by the watch; add an e2e test on kind, since envtest has no namespace controller.
