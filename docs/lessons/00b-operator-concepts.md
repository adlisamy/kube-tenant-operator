# Phase 0b — Operator concepts and a warm-up controller
Dates: 2026-12-15 → YYYY-MM-DD · Time spent: Xh · Commit: phase-0b-done

## Goal (one line)
Understand the controller pattern on a throwaway project, then scaffold this one.

## Checklist
- [ ] Kubebuilder quick start run end to end
- [ ] CronJob tutorial typed out (not pasted)
- [ ] Broke it on purpose: deleted a child, returned an error, wrote status in a loop
- [x] `kubebuilder init` + `create api` (Tenant, cluster-scoped) done in this repo
- [ ] golangci-lint + CI workflow green on the empty project

## Explain in my own words
CRD · controller · operator · reconcile · level-based · manager · informer/cache ·
work queue · owner reference · finalizer · status/conditions · envtest

## Prompts to answer
- What does the Manager own?
- What happens between `kubectl apply` and my `Reconcile` being called?
- Which generated files should I never edit by hand?

## Lessons
### L-0b.1 The scaffold is mostly packaging; three places are code
- Context: ran `kubebuilder init` and got about 45 files.
- Expected: a small project I could read top to bottom.
- Actually happened: felt overwhelming; hard to tell what matters.
- Root cause: Kubebuilder is only a generator. It creates deployment YAML (`config/`), Dockerfile, Makefile, CI and e2e skeleton up front. The library the operator runs on is controller-runtime.
- Fix: read only `cmd/main.go`, `api/v1alpha1/` and `internal/controller/` for now; use `make help` for the rest.
- Rule I'll keep: Learn the three code locations first and treat everything else as tooling until a phase needs it.
- Evidence: `cmd/main.go` creates the Manager (`ctrl.NewManager`) and starts it (`mgr.Start`).
- Source checked: https://book.kubebuilder.io/cronjob-tutorial/controller-overview.html

### L-0b.2 `init` gives no API or controller; `create api` does
- Context: looked for the reconcile code right after `kubebuilder init`.
- Expected: a controller to edit.
- Actually happened: no `api/` and no `internal/controller/` until `kubebuilder create api` was run.
- Root cause: `init` scaffolds the project shell; each resource type and its controller are added separately.
- Fix: ran `create api` for `Tenant` (group `platform`, version `v1alpha1`, cluster-scoped).
- Rule I'll keep: Choose the domain before `create api`, because it becomes part of the API group (`platform.learn.dev`) and is hard to change afterwards.
- Evidence: `PROJECT` shows `domain: learn.dev`; `api/v1alpha1/tenant_types.go` has `+kubebuilder:resource:scope=Cluster`.
- Source checked: https://book.kubebuilder.io/quick-start

### L-0b.3 `kubebuilder init` works in a folder that already has files
- Context: `docs/` and `.gitignore` existed before scaffolding.
- Expected: possibly a refusal or an overwritten `.gitignore`.
- Actually happened: scaffold was generated; my `.gitignore` and `docs/` were kept.
- Root cause: Kubebuilder 4.16 only warns about a non-empty directory; it blocks only if `PROJECT`, `Makefile` or `cmd/main.go` already exist.
- Fix: none needed.
- Rule I'll keep: Keep project notes under `docs/`, which Kubebuilder never writes to.
- Evidence: `git diff .gitignore` is empty after init.
- Source checked: https://raw.githubusercontent.com/kubernetes-sigs/kubebuilder/master/pkg/plugins/golang/v4/init.go

### L-0b.4 A silent operator is not a broken operator
- Context: `make run`, then `kubectl apply -k config/samples/`.
- Expected: some log output showing the Tenant was handled.
- Actually happened: logs stopped at `Starting workers ... "worker count": 1`; nothing after applying the sample.
- Root cause: the generated `Reconcile` discards the logger (`_ = logf.FromContext(ctx)`) and returns immediately. It was called, but it logs nothing.
- Fix: `log := logf.FromContext(ctx)` and `log.Info("reconciling", "name", req.Name)`.
- Rule I'll keep: Log one line at the top of every reconcile with the object name.
- Evidence: (paste the `reconciling` log line here)
- Source checked: https://godocs.io/sigs.k8s.io/controller-runtime

### L-0b.5 `make install` and `make run` act on the current kubeconfig context
- Context: testing on a local kind cluster while `~/.kube/config` also holds other clusters.
- Expected: commands to target the test cluster.
- Actually happened: they use whatever context is current; nothing in the Makefile pins it.
- Root cause: both go through the default kubeconfig loading (`ctrl.GetConfigOrDie()` in `cmd/main.go`).
- Fix: run `kubectl config current-context` first; it must print `kind-kube-tenant-operator-test-e2e`.
- Rule I'll keep: Check the context before every `make install`, `make run` or `make deploy`.
- Evidence: `make setup-test-e2e` creates the kind cluster `kube-tenant-operator-test-e2e`.
- Source checked: Makefile targets `setup-test-e2e`, `install`, `run`

### L-0b.6 Three ways to test, from cheapest to most complete
- `make test`: real API server, no nodes or pods (envtest). No cluster needed.
- `make setup-test-e2e` + `make install` + `make run`: operator on the laptop against kind. Best for learning.
- `make test-e2e`: builds the image, deploys into kind, runs tests, deletes the cluster. Installs cert-manager unless `CERT_MANAGER_INSTALL_SKIP=true`.
- Rule I'll keep: Use the cheapest level that can show the behaviour I'm checking.

### Experiments still to record (level-based behaviour)
Count the `reconciling` lines for each and write what you saw.

| Experiment | Command | Reconcile calls | What I learned |
|---|---|---|---|
| Restart the operator | Ctrl+C, `make run` | | |
| Change the spec | `kubectl patch tenant tenant-sample --type merge -p '{"spec":{"foo":"changed"}}'` | | |
| Add a label | `kubectl label tenant tenant-sample test=1` | | |
| Delete it | `kubectl delete tenant tenant-sample` | | |

## Go-specific learnings

## What I'd do differently

## Open questions → carried to phase 1
