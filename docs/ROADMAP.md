# Tenant Operator — Learning Roadmap and Lessons-Learned Log

Owner: Sam · Started: 2026-12-15 · Target: MVP in ~5 weeks, v0.1.0 in ~9 weeks (≈8–10 h/week)
---

## 1. Which operator and why

**Build a `Tenant` operator: a single cluster-scoped custom resource that turns one YAML file into a fully set-up team environment.**

```yaml
apiVersion: platform.tenant.dev/v1alpha1
kind: Tenant
metadata:
  name: team-payments
spec:
  owners: ["alice@corp", "group:payments-admins"]
  environments: ["dev", "staging"]        # -> team-payments-dev, team-payments-staging
  quota: { cpu: "4", memory: 8Gi, pods: 40 }
  networkIsolation: Strict                # default-deny + allow same-tenant
  argocd: { enabled: true, sourceRepos: ["https://github.com/corp/payments-*"] }
  vault:  { enabled: true, path: kv/tenants/team-payments }
status:
  observedGeneration: 3
  namespaces: ["team-payments-dev", "team-payments-staging"]
  conditions:
    - type: Ready            # plus NamespacesReady, RBACReady, ArgoProjectReady, VaultReady
      status: "True"
      reason: AllComponentsReconciled
```

### Why this one as a first operator (and not a database or app operator)

| Criterion | Tenant operator | Stateful app operator (e.g. a Redis/Postgres one) |
|---|---|---|
| Difficulty for a first operator | Gentle: the first version only creates simple objects you already know (Namespace, RoleBinding, ResourceQuota) | Steep: clustering, storage, upgrades and failover all need to work before it is useful |
| Domain knowledge needed | None beyond Kubernetes itself, so your effort goes into Go and the operator pattern | You also have to learn the database's internals |
| Real platform-engineering value | Self-service onboarding is a core platform product (CNPE topic) | Mostly solved already by mature operators |
| Fits your homelab | Uses Argo CD and Vault, which you already run | Adds another memory-hungry workload to a 16 GB laptop |
| Scope control | Each phase adds one child resource, so you can stop at any phase and still have something that works | Hard parts (backups, failover) come all at once |
| Interview story | "I built the onboarding API of an internal developer platform" | "I built a DB operator" (competes with mature projects) |

### What it teaches, layer by layer

| Child resource | Concept it forces you to learn |
|---|---|
| Namespace (cluster-scoped) | Cluster-scoped owner, owner references, garbage collection |
| ResourceQuota, LimitRange, RoleBinding, NetworkPolicy | Idempotent fan-out, Server-Side Apply, drift correction through `Owns()` watches |
| Argo CD `AppProject` | Reconciling a CRD you don't own (unstructured or imported types), optional dependencies |
| Vault policy + Kubernetes auth role | External state, finalizers, retries/backoff, cleanup on delete |
| Webhook / CEL | Validation, defaulting, immutability |
| v1alpha1 → v1beta1 (stretch) | API versioning and conversion |

Tooling: **Kubebuilder** (plain, not Operator SDK). Operator SDK is built on top of Kubebuilder and controller-runtime, so starting with Kubebuilder means one layer less to learn, and the official book and tutorials match what you type. The current controller-runtime release is v0.25.3 ([controller-runtime releases](https://github.com/kubernetes-sigs/controller-runtime/releases)). Pin it and record why in an ADR.

---

## 2. Repository layout and working rules

```
kube-tenant-operator/
├── api/v1alpha1/            # types + markers (the contract)
├── internal/controller/     # TenantReconciler (one controller = one Kind)
├── internal/tenant/         # pure functions: spec -> desired objects (unit-testable, no client)
├── internal/vault/          # small interface + real client + fake
├── config/                  # kustomize (generated)
├── charts/kube-tenant-operator/  # Helm chart (phase 8)
├── test/e2e/                # Chainsaw or Ginkgo e2e on kind
└── docs/
    ├── ROADMAP.md           # this file
    ├── adr/NNNN-title.md    # one decision per file
    ├── lessons/NN-phase.md  # one log per phase (template in §5)
    └── LESSONS.md           # index: one line per lesson ("rule I'll keep")
```

Rules that apply to every phase:
1. Write the scope first, then the plan, then build one task at a time. Check each step against the official docs before you move on.
2. Every phase ends with: green `make lint test`, a tagged commit (`phase-N-done`), and a lessons file.
3. Keep `Reconcile()` thin. Put the "desired state" builders in `internal/tenant` as pure functions with table-driven tests.
4. Never write `spec` from the controller, only `status`.
5. Laptop memory budget: do most testing with **envtest** (no cluster needed). Use one single-node kind cluster for e2e, and deploy to the k3s homelab only in phase 9.

---

## 3. Roadmap

Each phase lists the **goal**, **Go skills**, **operator skills**, **done when**, and **lesson prompts** (questions to answer in that phase's lessons file).

### Phase 0a — Go foundations (≈1 week)
- **Goal:** read and write everyday Go with confidence before touching Kubernetes libraries.
- **Do:** work through "A Tour of Go", then skim "Effective Go". Write one small CLI (for example: read a YAML file of tenants and print the namespaces it would create) with tests.
- **Go skills, in this order:**
  1. Packages, modules (`go mod init`, `go.mod`, `go.sum`), `go build` / `go test` / `go vet`
  2. Structs, methods, pointers vs values, zero values
  3. Slices and maps
  4. Interfaces (implicit, small, defined where they are used)
  5. Errors as values: `if err != nil`, wrapping with `fmt.Errorf("...: %w", err)`, `errors.Is` / `errors.As`
  6. `context.Context` for cancellation and timeouts
  7. Table-driven tests with `testing`
  8. Goroutines and channels: understand them, but you will rarely write them in an operator (the framework does it)
- **Done when:** your CLI has table-driven tests and passes `go vet` and golangci-lint.
- **Lesson prompts:** What surprised me coming from other languages? Which Go idioms do I still copy without understanding?

### Phase 0b — Operator concepts and a warm-up controller (≈1 week)
- **Goal:** understand the pattern on a throwaway project before designing your own API.
- **Concepts to be able to explain in your own words:**

| Term | Plain meaning |
|---|---|
| CRD / custom resource | A new object type you add to the Kubernetes API, and an instance of it |
| Controller | A loop that watches objects and makes the real state match the desired state ([Kubebuilder: What's in a controller?](https://book.kubebuilder.io/cronjob-tutorial/controller-overview.html)) |
| Operator | One or more controllers plus CRDs that encode operational knowledge |
| Reconcile | The function called with an object's name; it reads current state and fixes the difference. It must be safe to run any number of times (idempotent) |
| Level-based | You react to "what is the state now", not to "what event just happened" |
| Manager | The process that hosts controllers and shares the client, cache, metrics and leader election |
| Informer / cache | A local, watched copy of cluster objects; reads come from here, writes go to the API server |
| Work queue | Holds object keys waiting to be reconciled, with rate limiting and retries |
| Owner reference | A link from a child to its parent so children are garbage-collected with the parent |
| Finalizer | A marker that blocks deletion until your controller has cleaned up |
| Status / conditions | What the controller observed, reported back on the object |
| envtest | A real API server + etcd run locally for tests, with no nodes or pods |

- **Do:**
  1. Run the [Kubebuilder quick start](https://book.kubebuilder.io/quick-start) end to end.
  2. Follow the Kubebuilder CronJob tutorial by typing it, not pasting. Its controller loads the object, lists children, updates status, cleans up and requeues, which is the shape every reconciler has ([CronJob controller walkthrough](https://book-v3.book.kubebuilder.io/cronjob-tutorial/controller-implementation); use the latest version of the book when you follow it).
  3. Break it on purpose: delete a child, return an error from `Reconcile`, write status in a loop. Watch the logs.
  4. Then scaffold the real project from inside `kube-tenant-operator/` (the `docs/` folder is already there; current Kubebuilder only warns about a non-empty directory): `kubebuilder init --domain learn.dev --repo github.com/<you>/kube-tenant-operator`; `kubebuilder create api --group platform --version v1alpha1 --kind Tenant --namespaced=false`. Add golangci-lint, a GitHub Actions workflow running lint + test, and Renovate/Dependabot.
- **Done when:** you can explain every file in `cmd/main.go` and the generated controller, and `make test` is green on CI for the empty Tenant project.
- **Lesson prompts:** What does the Manager own? What happens between `kubectl apply` and my `Reconcile` being called? Which generated files should I never edit by hand?
### Phase 1 — API design first (2–3 days)
- **Goal:** a reviewed `Tenant` API before writing any controller logic.
- **Do:** define `TenantSpec`/`TenantStatus`; add markers: `+kubebuilder:validation:*`, CEL rules (`+kubebuilder:validation:XValidation`), e.g. making `environments` entries DNS-1123 and limiting their number; `+kubebuilder:printcolumn`; `+kubebuilder:subresource:status`; use `[]metav1.Condition` with `+listType=map`, `+listMapKey=type`.
- **Best practice:** follow the API conventions: spec is the desired state, status is what was observed; condition `reason` is a one-word CamelCase value and `message` is human-readable ([Kubernetes API conventions](https://github.com/kubernetes/kubernetes/blob/c28ddf9ff8632bf5d545a0de7d84509214f45ea0/docs/devel/api-conventions.md)). Set `observedGeneration` on conditions so clients can tell when status is stale ([Kubernetes API definitions](https://kubernetes.io/docs/reference/kubernetes-api/definitions/_print/)).
- **Go skills:** struct tags, pointers vs values for optional fields (`*int32` + `omitempty`), `zz_generated.deepcopy.go` and why it exists.
- **Done when:** `kubectl apply` rejects bad specs through CEL; ADR-0001 "API shape" written.
- **Lesson prompts:** Which fields could become immutable later? What would a breaking change look like?

### Phase 2 — MVP reconcile: Namespaces + RBAC + Quota (4–5 days)
- **Goal:** create/update namespaces, RoleBinding (owners → `admin` ClusterRole), and ResourceQuota per environment.
- **Do:** pure builders in `internal/tenant`; apply with Server-Side Apply; set controller owner references on in-namespace children (not on namespaces, see ADR 0002); `Owns()` for those, `Watches()` for namespaces; set `Ready` / `NamespacesReady` conditions; emit Events.
- **Best practice:** with SSA, always set a field owner and force ownership of the fields you manage, and send only those fields ([Kubebuilder SSA guide](https://book.kubebuilder.io/reference/server-side-apply)).
- **Go skills:** table-driven tests, slices/maps helpers, `client.Object` interface, generics for a small `applyAll[T client.Object]` helper (optional).
- **Done when:** envtest suite covers create, update quota, remove an environment (namespace gets pruned), and a second run of reconcile changes nothing (idempotency).
- **Lesson prompts:** Why is reconcile level-based, not edge-based? What happens to children when the Tenant is deleted, and why (GC + owner refs)?

```go
// Skeleton — fill in yourself
func (r *TenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
    log := logf.FromContext(ctx)
    var t platformv1alpha1.Tenant
    if err := r.Get(ctx, req.NamespacedName, &t); err != nil {
        return ctrl.Result{}, client.IgnoreNotFound(err)
    }
    // 1. deletion / finalizer branch (phase 5)
    // 2. desired := tenant.Desired(&t)        // pure function
    // 3. for each obj: SetControllerReference + apply (SSA, FieldOwner "kube-tenant-operator")
    // 4. prune objects labelled for this tenant but not in desired
    // 5. meta.SetStatusCondition(&t.Status.Conditions, metav1.Condition{...ObservedGeneration: t.Generation})
    // 6. r.Status().Update/Patch — status only
    _ = log
    return ctrl.Result{}, nil
}
```

### Phase 3 — Drift, watches and failure behaviour (3–4 days)
- **Goal:** the operator heals manual edits and behaves well under errors.
- **Do:** add NetworkPolicy (default-deny + same-tenant allow) and LimitRange; use predicates (`GenerationChangedPredicate` on Tenant, not on children); compare returning an error (backoff) with `RequeueAfter` (periodic); tune `MaxConcurrentReconciles`; handle optimistic-concurrency conflicts.
- **Done when:** a test that deletes a child or edits a quota gets reverted; a test that injects API errors shows backoff and not a hot loop.
- **Lesson prompts:** Which events trigger a reconcile, and which should not? When did I cause a reconcile storm by writing status?

### Phase 4 — A CRD you don't own: Argo CD AppProject (3 days)
- **Goal:** one `AppProject` per tenant, limited to the tenant's namespaces and source repos.
- **Do:** use `unstructured.Unstructured` first, then decide (ADR) whether to import Argo CD types or keep unstructured (dependency weight vs type safety). Detect at startup whether the CRD exists (RESTMapper) and set `ArgoProjectReady=False, reason=CRDNotInstalled` instead of crashing.
- **Best practice:** keep one controller per Kind; the Tenant controller writes the AppProject but does not reconcile AppProjects as a root object ([Kubebuilder good practices](https://kubebuilder.io/reference/good-practices)).
- **Done when:** envtest installs the AppProject CRD from a fixture; tests cover the "CRD present" and "CRD absent" cases.
- **Lesson prompts:** Cost of `unstructured` vs typed imports? How should an operator degrade when an optional dependency is missing?

### Phase 5 — External state + finalizer: Vault (4–5 days)
- **Goal:** a Vault policy plus a Kubernetes-auth role per tenant, removed when the Tenant is deleted.
- **Do:** define a small `vault.Client` interface (`EnsurePolicy`, `EnsureRole`, `Delete`) with a fake for tests; add a finalizer `platform.learn.dev/vault-cleanup`; make the operations idempotent; authenticate with Vault's Kubernetes auth (no static token); record the external IDs in status.
- **Done when:** deleting a Tenant while Vault is down blocks deletion and retries, then completes once Vault is back; no orphaned policies.
- **Go skills:** interface-based dependency injection, `httptest.Server` fakes, timeouts with `context.WithTimeout`, typed errors for retryable vs permanent failures.
- **Lesson prompts:** When is a finalizer justified (only for external state)? How do I avoid a Tenant stuck in `Terminating`? What's the escape hatch?

### Phase 6 — Admission: CEL first, webhook only if needed (2–3 days)
- **Goal:** defaulting and validation that CEL can't express (e.g. "environment names unique across all Tenants").
- **Do:** first push everything possible into CEL (including transition rules such as making `vault.path` immutable with `self == oldSelf`); add a validating webhook only for cross-object checks; cert-manager for certificates.
- **Done when:** ADR-0004 lists each rule and why it lives in CEL or in the webhook.
- **Lesson prompts:** What happens to the cluster when the webhook is down (failurePolicy)? Is the extra moving part worth it?

### Phase 7 — Production readiness (3–4 days)
- **Goal:** something you would let another team run.
- **Do:**
  - Custom Prometheus metrics (`tenant_reconcile_total{result}`, `tenant_ready`) on top of the built-in controller-runtime metrics; a Grafana dashboard JSON in the repo.
  - Structured logging with consistent keys (`tenant`, `namespace`, `phase`).
  - Leader election on; 2 replicas; PodDisruptionBudget.
  - **Cache scoping**: only cache Namespaces/Quotas carrying your managed-by label (cache `ByObject` label selectors). Measure memory before and after; this is directly useful for your laptop limit.
  - Least-privilege RBAC review of generated `role.yaml`; restricted Pod Security; non-root distroless image; resource requests/limits.
  - Evaluate (don't adopt blindly) the experimental `ReadYourWritesConsistency` feature in controller-runtime v0.25 ([controller-runtime releases](https://github.com/kubernetes-sigs/controller-runtime/releases)).
- **Done when:** a measured memory figure in the lessons file; `kubectl auth can-i --list` for the service account reviewed.
- **Lesson prompts:** Which permissions did kubebuilder markers grant that I didn't need? What's the memory cost of watching all Namespaces?

### Phase 8 — Testing pyramid, CI/CD and release (3–4 days)
- **Goal:** a repeatable release.
- **Do:** unit (builders) → envtest (controller) → e2e on kind (Chainsaw or Ginkgo) in GitHub Actions; build the image with `ko` or Docker buildx (multi-arch); SBOM + cosign signature; Helm chart; semantic-release or tag-based release notes; `govulncheck` in CI.
- **Done when:** a `v0.1.0` tag produces a signed image + chart with no manual steps.
- **Lesson prompts:** What did e2e catch that envtest didn't? How long is the CI feedback loop, and how can it be shorter?

### Phase 9 — GitOps into the homelab + failure drills (2–3 days)
- **Goal:** run it the way a platform team would.
- **Do:** deploy via Argo CD; promote dev → prod-like stage with Kargo; onboard 3 sample tenants from Git; drills: kill the leader mid-reconcile, stop Vault, delete a namespace by hand, upgrade the operator with existing Tenants.
- **Done when:** each drill has a short runbook entry and the expected vs observed behaviour logged.
- **Lesson prompts:** What did I learn that no test covered? What would I change in the API now?

### Stretch (pick any, only after v0.1.0)
- `v1beta1` + conversion webhook (storage version migration).
- Tenant "templates" via a second CRD (`TenantClass`), with its own controller.
- Multi-cluster tenants with `multicluster-runtime`.
- Publish to OperatorHub (OLM bundle, scorecard).

### Timeline at a glance

| Week | Phases | Milestone |
|---|---|---|
| 1 | 0a | Go basics, small tested CLI |
| 2 | 0b | Warm-up controller done, Tenant project scaffolded |
| 3 | 1 | API merged, CI green |
| 4–5 | 2, 3 | **MVP**: namespaces/RBAC/quota/netpol with drift healing |
| 6 | 4 | Argo CD integration |
| 7 | 5, 6 | Vault + finalizer, admission rules |
| 8–9 | 7, 8, 9 | **v0.1.0** released and running in homelab via GitOps |

If time runs short, stop after week 5. The MVP is a complete, working operator, and phases 4–9 can each be picked up later on their own.

---

## 4. Best-practice checklist (tick per phase)

- [ ] One controller reconciles one root Kind ([Kubebuilder good practices](https://kubebuilder.io/reference/good-practices))
- [ ] Reconcile is idempotent; a second run makes zero writes
- [ ] Desired-state builders are pure functions with table tests
- [ ] SSA with a fixed field owner + force ownership, only managed fields sent ([Kubebuilder SSA guide](https://book.kubebuilder.io/reference/server-side-apply))
- [ ] Owner references on every in-cluster child; finalizers only for external state
- [ ] Status only via the status subresource; `observedGeneration` set; conditions follow API conventions
- [ ] Errors wrapped with context; retryable vs permanent errors distinguished
- [ ] Predicates prevent status-write reconcile loops
- [ ] Optional dependencies degrade to a condition, never a crash
- [ ] Cache scoped by label; memory measured
- [ ] RBAC least privilege; restricted PSS; non-root image
- [ ] Metrics, structured logs, Events for user-visible actions
- [ ] Leader election + PDB; graceful shutdown tested
- [ ] envtest + e2e in CI; `govulncheck`; signed images
- [ ] Every non-obvious decision has an ADR

---

## 5. Lessons-learned system

### Per-phase file: `docs/lessons/NN-<phase>.md`

```markdown
# Phase N — <title>
Dates: YYYY-MM-DD → YYYY-MM-DD · Time spent: Xh · Commit: phase-N-done

## Goal (one line)

## Lessons
### L-N.1 <short title>
- Context: what I was doing
- Expected:
- Actually happened: (error message / behaviour, verbatim)
- Root cause:
- Fix: (commit link)
- Rule I'll keep: one sentence, imperative
- Evidence: test name / metric / screenshot
- Source checked: official doc URL

## Go-specific learnings
## What I'd do differently
## Interview story (STAR, 3 lines)
## Open questions → carried to phase N+1
```

### ADR file: `docs/adr/NNNN-<title>.md`

```markdown
# NNNN — <decision>
Status: Accepted | Superseded by NNNN · Date:
Context:
Options considered: (2–3, with trade-offs)
Decision:
Consequences: (what gets easier / harder)
```

### Index: `docs/LESSONS.md`

One line per lesson, so the whole project is readable in five minutes:

```
| ID    | Phase | Rule I'll keep                                              | Link |
|-------|-------|-------------------------------------------------------------|------|
| L-2.1 | 2     | Never compare full objects for drift; let SSA decide.       | ...  |
```

Suggested ADRs to expect: 0001 API shape · 0002 Kubebuilder vs Operator SDK · 0003 unstructured vs typed AppProject · 0004 CEL vs webhook · 0005 Vault auth method · 0006 cache scoping · 0007 release/signing.

---

## 6. Reference pointers

- [Kubebuilder book — quick start](https://book.kubebuilder.io/quick-start) and [What's in a controller?](https://book.kubebuilder.io/cronjob-tutorial/controller-overview.html)
- [Kubebuilder good practices](https://kubebuilder.io/reference/good-practices) · [Server-Side Apply](https://book.kubebuilder.io/reference/server-side-apply) · [Multiple controllers per resource](https://kubebuilder.io/reference/multiple-controllers.html)
- [controller-runtime package docs](https://godocs.io/sigs.k8s.io/controller-runtime) · [releases](https://github.com/kubernetes-sigs/controller-runtime/releases)
- [Kubernetes API conventions](https://github.com/kubernetes/kubernetes/blob/c28ddf9ff8632bf5d545a0de7d84509214f45ea0/docs/devel/api-conventions.md) · [API concepts (watches, resourceVersion, 410 Gone)](https://kubernetes.io/docs/reference/using-api/api-concepts/)
