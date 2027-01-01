# EV_PNC_infra-modules

Reusable Terraform modules, Helm library charts, Go 1.27 packaging/auditor/approver/reviewer CLIs, and shared CI security/review/approval workflows for all `EV_PNC_*` and `EV_PnC_Consent_*` repositories. Contains zero environment-specific values and zero Python (`ADR-0021`).

## Repository Layout

- `terraform/modules/` — Versioned, environment-agnostic Terraform modules enforcing mandatory cost tags (`project`, `component`, `env`, `owner`), TLS 1.3, encryption at rest, and least privilege:
  - `k8s-namespace`, `postgres-ha`, `redis-cache`, `kafka-strimzi-topics` (KRaft RF=3, `min.insync.replicas=2`), `worm-object-storage` (>=13-month Object Lock), `mtls-gateway`.
- `helm/library/ev-pnc-common/` — Helm library chart providing standardized `Deployment` (non-root `10001`, read-only rootfs, separate liveness/readiness probes), `Service`, `HPA`, `PDB`, and `NetworkPolicy` templates.
- `observability/` — Shared OTLP OpenTelemetry collector values (`scrub_secrets`) and API gateway dashboard.
- `templates/spring-service/` & `scripts/sync-spring-template-prs.sh` — Golden-path Spring Boot 4 / Java 25 service template (`X-05` / `PLT-3`) with Spring Modulith transactional outbox (`EventPublicationRegistry`), `UNIQUE (consumer_name, event_id)` idempotent consumer inbox, per-consumer-group DLT (`x-dlt-reason` header + `evpnc.kafka.dlt.published.total` alarm), fail-closed `.anyRequest().denyAll()` `SecurityFilterChain` + three-way security test, Testcontainers Kafka/PostgreSQL integration test, readiness/liveness probes, OTLP tracing, and idempotent template-update PR sync script.
- `reusable-ci/` & `scripts/sync-reusable-ci-prs.sh` — Multi-language (`Java`, `Go`, `Python`) SHA-pinned reusable CI pipeline (`.github/workflows/reusable-service-ci.yml`, `PLT-32` / `P1-01` / `UC-PLT-33`) enforcing OIDC-only credentials (`id-token: write`, zero static keys), CycloneDX 1.5 SBOM generation, non-root container builds, strict `M-02` packaging checks, and idempotent rollout across `EV_PnC_Consent_infra` and all service repos.
- `cmd/` & `internal/` — **Go 1.27** stdlib governance binaries:
  - `cmd/pnc-auditor` (`internal/auditor/audit.go`): hygiene, artifact gate, `zero-python-stack`, `redis-pubsub-payment-guard`, action pinning.
  - `cmd/pnc-approver` (`internal/auditor/approve.go`): automated `ci-approver` merge gate.
  - `cmd/pnc-packaging` (`internal/packaging/`): Tarjan SCC cycle, SDP, SAP, dependency & OCPI model change rules (`M-02`).
  - `cmd/pnc-reviewer` (`internal/reviewer/`): Anthropic Messages API CI review agent.
  - `cmd/pnc-spring-template` (`internal/springtemplate/`): golden-path Spring Boot service generator, contract verifier, and template-sync CLI.
  - `cmd/pnc-reusable-ci` (`internal/reusableci/`): multi-language CycloneDX 1.5 SBOM generator, OIDC/zero-static-key caller verifier, non-root container verifier, and consumer sync CLI.
- `auditor/`, `packaging/`, `reviewer/` — Policies, gitleaks project rules (`TCKN`, `PAN`, `OCPI`, `Kafka JAAS`), `components.csv`, and setup shell helpers.
- `.github/workflows/` — Reusable `workflow_call` pipelines (`ci-auditor.yml`, `ci-approver.yml`, `ci-reviewer.yml`, `packaging-check.yml`, `reusable-java-ci.yml`, `reusable-go-ci.yml`, `reusable-context-ci.yml`, `reusable-context-release.yml`).

The context repository standard is described in [context-standard/README.md](context-standard/README.md).

## Verification

```bash
go vet ./...
go test -race -v ./...
bash auditor/tests/test_gitleaks_rules.sh
bash auditor/tests/test_setup_repos.sh
```

## Status & License

Production-ready shared platform module library · Apache-2.0.
