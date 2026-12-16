# Phase 1 — API design first
Dates: 2026-12-16 → YYYY-MM-DD · Time spent: Xh · Commit: phase-1-done

## Goal (one line)
A reviewed `Tenant` API, validated by the API server, before any controller logic.

## Checklist
- [x] `TenantSpec` / `TenantStatus` defined
- [x] Validation markers and CEL rules
- [x] Print columns
- [x] Samples for the four setups (minimal, standard, GitOps, full)
- [x] envtest tests for defaults and validation rules
- [ ] ADR-0001 reviewed and set to Accepted
- [ ] `kubectl apply -k config/samples/` succeeds on kind

## Lessons
### L-1.1 Don't duplicate what Kubernetes already gives you
- Context: first draft had `spec.name` next to `metadata.name`.
- Root cause: a cluster-scoped object's name is already unique and immutable.
- Rule I'll keep: Use `metadata.name` as the identity; add a spec field only for information Kubernetes doesn't hold.

### L-1.2 Derived names inherit length limits
- Context: namespaces are named `<tenant>-<env>`.
- Root cause: namespace names are DNS labels (max 63); `-staging` adds 8.
- Fix: CEL rule `size(self.metadata.name) <= 55` on the Tenant type.
- Rule I'll keep: For every generated name, compute the worst-case length and validate the input for it.

### L-1.3 `uniqueItems` is not allowed in CRDs
- Context: `+kubebuilder:validation:UniqueItems=true` on owners and environments.
- Root cause: structural CRD schemas reject `uniqueItems: true`. The CRD generates, but the API server refuses it on install.
- Fix: `+listType=set` for scalar lists, `+listType=map` with `+listMapKey` for lists of objects.
- Rule I'll keep: Express list uniqueness with `listType`, never `uniqueItems`.

### L-1.4 `omitempty` doesn't help structs or zero values
- Context: `Quota QuotaConfig`, `Pods int32`, `resource.Quantity` with `omitempty`.
- Root cause: `omitempty` never omits a struct, and `0` is indistinguishable from "not set".
- Fix: pointers for optional sub-objects and numbers where 0 is meaningful.
- Rule I'll keep: Optional and "zero is valid" means pointer.

### L-1.5 Put configuration at the level it varies
- Context: Vault `uri` per tenant.
- Root cause: the Vault address is the same for the whole platform.
- Fix: tenant gives only `path`; the address becomes an operator flag.
- Rule I'll keep: Ask "does this vary per tenant?" before adding a field to the CRD.

### L-1.6 Make the destructive path explicit
- Context: removing an environment deletes a namespace.
- Fix: `namespaceDeletionPolicy` (default `Retain`) and a CEL transition rule that blocks removing `prod`.
- Rule I'll keep: Any field change that can destroy data needs a safe default and an explicit opt-in.

### L-1.7 Test validation against the real API server
- Context: CEL rules are just strings in Go comments; typos only show up at runtime.
- Fix: envtest cases in `internal/controller/tenant_controller_test.go` for defaults, name length, SA owner, Argo CD repos, prod removal.
- Rule I'll keep: Every validation rule gets one test that proves it rejects bad input.

## Go-specific learnings
- Go initialisms are all caps: `CPU`, `URI`, `ID` (golangci-lint flags `Cpu`).
- Lists are plural in Go and JSON: `Environments []Environment` / `environments`.
- Typed string constants (`type Environment string`) give enums in Go and in the CRD at once.

## Open questions → carried to phase 2
- With `Retain`, should the RoleBinding and quota be kept in the retained namespace or removed?
- What default requests should the LimitRange set? (operator flag or constant)
