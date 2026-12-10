# 0003: Follow kubelet, not a style guide

**Decision:** every finding matches something kubelet does: a container that can't start, a mount that fails, or an empty directory in place of a file. `optional: true` references that kubelet skips are notes, not findings.

**Why:** a reference checker is only useful if a clean result means the references resolve, and an error means a pod will fail. Style rules (naming, whether to use `envFrom`) belong in other linters.

**Alternatives:** warning on every optional reference to a missing key. Argo CD's install manifest has 173 of them on purpose, so that would bury real findings.
