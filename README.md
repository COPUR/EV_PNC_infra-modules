# EV_PNC_infra-modules

Reusable Terraform modules, Helm library charts, packaging-graph checks, and shared CI security/review/approval workflows for all `EV_PNC_*` and `EV_PnC_Consent_*` repositories. Contains zero environment-specific values.

## Repository Layout

- `terraform/modules/` — Versioned, environment-agnostic Terraform modules enforcing mandatory cost tags (`project`, `component`, `env`, `owner`), TLS 1.3, encryption at rest, and least privilege:
  - `k8s-namespace`, `postgres-ha`, `redis-cache`, `kafka-strimzi-topics` (KRaft RF=3, `min.insync.replicas=2`), `worm-object-storage` (>=13-month Object Lock), `mtls-gateway`.
- `helm/library/ev-pnc-common/` — Helm library chart providing standardized `Deployment` (non-root `10001`, read-only rootfs, separate liveness/readiness probes), `Service`, `HPA`, `PDB`, and `NetworkPolicy` templates.
- `auditor/` — Shared repository hygiene & compile/runtime build-artifact gate (`audit.py`), project-specific `gitleaks` rules (TCKN, PAN, OCPI token, Kafka JAAS), and automated `ci-approver` policy (`approve.py`).
- `reviewer/` — Reusable PR review agent (`review.py`) and repository setup utilities.
- `packaging/` — Component-graph acyclic/stability/abstractness checker (`packaging_check.py`) and dependency/model ADR rule verifier (`change_rules.py`, card `M-02`).
- `.github/workflows/` — Reusable `workflow_call` pipelines (`ci-auditor.yml`, `ci-approver.yml`, `ci-reviewer.yml`, `packaging-check.yml`, `reusable-java-ci.yml`, `reusable-go-ci.yml`, `reusable-python-ci.yml`).

## Verification

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s auditor/tests -v
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s reviewer/tests -v
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s packaging/tests -v
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s tests -v
```

## Status & License

Production-ready shared platform module library · Apache-2.0.
