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
