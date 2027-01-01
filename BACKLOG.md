# EV_PNC_infra-modules — TOGAF ADM & SDLC Backlog

## Completed (Wave 1)
- [x] **INFM-01 (`ci-auditor` & `ci-approver`)**: Shared `gitleaks` + `audit.py` repository hygiene gate (including compile/runtime build-artifact detection) and automated `approve.py` merge policy.
- [x] **INFM-02 (`ci-reviewer`)**: Reusable AI PR review workflow (`ci-reviewer.yml`) with hash-pinned dependencies.
- [x] **INFM-03 (`M-02` Packaging Gate)**: Component-graph ADP/SDP/SAP checker (`packaging_check.py`) and model semver+ADR rule (`change_rules.py`).
- [x] **INFM-04 (Terraform Module Suite)**: Six reusable modules (`k8s-namespace`, `postgres-ha`, `redis-cache`, `kafka-strimzi-topics`, `worm-object-storage`, `mtls-gateway`) with mandatory cost-tag validation.
- [x] **INFM-05 (Helm Library & Reusable Language CI)**: `ev-pnc-common` library chart and SHA-pinned reusable Java 26, Go, and Python workflows.

## Next Waves (Wave 2–3)
- [ ] **INFM-06 (`P1-02`)**: Bind cloud-provider-specific Terraform resource providers once the Türkiye hosting provider selection card (`P1-02`) is finalized.
- [x] **INFM-07 (`X-10`)**: Add MirrorMaker 2 cross-DC replication Strimzi module after national-scale throughput baseline validation (`PLT-65`).
