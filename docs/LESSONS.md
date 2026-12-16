# Lessons learned — index

One line per lesson. Details live in `lessons/NN-<phase>.md`.

| ID | Phase | Rule I'll keep | Link |
|----|-------|----------------|------|
| L-0b.1 | 0b | Learn the three code locations first (`cmd/main.go`, `api/`, `internal/controller/`); the rest is tooling. | [0b](lessons/00b-operator-concepts.md) |
| L-0b.2 | 0b | Choose the domain before `create api`; it becomes part of the API group. | [0b](lessons/00b-operator-concepts.md) |
| L-0b.3 | 0b | Keep project notes under `docs/`, which Kubebuilder never writes to. | [0b](lessons/00b-operator-concepts.md) |
| L-0b.4 | 0b | Log one line at the top of every reconcile with the object name. | [0b](lessons/00b-operator-concepts.md) |
| L-0b.5 | 0b | Check the kubeconfig context before `make install`, `make run` or `make deploy`. | [0b](lessons/00b-operator-concepts.md) |
| L-0b.6 | 0b | Use the cheapest test level that can show the behaviour I'm checking. | [0b](lessons/00b-operator-concepts.md) |
| L-1.1 | 1 | Use `metadata.name` as the identity; add a spec field only for information Kubernetes doesn't hold. | [1](lessons/01-api-design.md) |
| L-1.2 | 1 | For every generated name, compute the worst-case length and validate the input for it. | [1](lessons/01-api-design.md) |
| L-1.3 | 1 | Express list uniqueness with `listType`, never `uniqueItems`. | [1](lessons/01-api-design.md) |
| L-1.4 | 1 | Optional and "zero is valid" means pointer. | [1](lessons/01-api-design.md) |
| L-1.5 | 1 | Ask "does this vary per tenant?" before adding a field to the CRD. | [1](lessons/01-api-design.md) |
| L-1.6 | 1 | Any field change that can destroy data needs a safe default and an explicit opt-in. | [1](lessons/01-api-design.md) |
| L-1.7 | 1 | Every validation rule gets one test that proves it rejects bad input. | [1](lessons/01-api-design.md) |
| L-2.1 | 2 | Never put an owner reference on a child I may need to keep. | [2](lessons/02-reconcile-mvp.md) |
| L-2.2 | 2 | Check a UID before deleting or adopting anything; labels only find objects. | [2](lessons/02-reconcile-mvp.md) |
| L-2.3 | 2 | Test events with a fake recorder; a wrong argument order compiles fine. | [2](lessons/02-reconcile-mvp.md) |
| L-2.4 | 2 | Every new API call gets an RBAC marker in the same commit. | [2](lessons/02-reconcile-mvp.md) |
| L-2.5 | 2 | Every error path updates a condition users can see. | [2](lessons/02-reconcile-mvp.md) |
| L-2.6 | 2 | With SSA, send the full desired state and let the server compute removals. | [2](lessons/02-reconcile-mvp.md) |
| L-2.7 | 2 | Use an optimistic lock when patching lists other controllers also write. | [2](lessons/02-reconcile-mvp.md) |
