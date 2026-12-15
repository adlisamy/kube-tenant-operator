# Phase 0b — Operator concepts and a warm-up controller
Dates: YYYY-MM-DD → YYYY-MM-DD · Time spent: Xh · Commit: phase-0b-done

## Goal (one line)
Understand the controller pattern on a throwaway project, then scaffold this one.

## Checklist
- [ ] Kubebuilder quick start run end to end
- [ ] CronJob tutorial typed out (not pasted)
- [ ] Broke it on purpose: deleted a child, returned an error, wrote status in a loop
- [ ] `kubebuilder init` + `create api` (Tenant, cluster-scoped) done in this repo
- [ ] golangci-lint + CI workflow green on the empty project

## Explain in my own words
CRD · controller · operator · reconcile · level-based · manager · informer/cache ·
work queue · owner reference · finalizer · status/conditions · envtest

## Prompts to answer
- What does the Manager own?
- What happens between `kubectl apply` and my `Reconcile` being called?
- Which generated files should I never edit by hand?

## Lessons
### L-0b.1 <short title>
- Context:
- Expected:
- Actually happened:
- Root cause:
- Fix:
- Rule I'll keep:
- Evidence:
- Source checked:

## Go-specific learnings

## What I'd do differently

## Open questions → carried to phase 1
