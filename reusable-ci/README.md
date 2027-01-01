# Reusable Multi-Language CI Workflows (`PLT-32` / `P1-01` / `UC-PLT-33`)

`.github/workflows/reusable-service-ci.yml` provides the unified, SHA-pinned `workflow_call` CI pipeline for all EV PnC service repositories (`packaging/components.csv`) and `EV_PnC_Consent_infra`.

## Capabilities

1. **Multi-Language Lint, Build & Test (`Java`, `Go`, `Python`)**:
   - **Java**: Temurin JDK (default `25`, configurable), Gradle (`./gradlew check --no-daemon`) and Maven (`mvn -B verify`).
   - **Go**: `gofmt -l .`, `go vet ./...`, `go build ./...`, and `go test -race ./...`.
   - **Python**: isolated runner virtualenv, `compileall`, `ruff check .` (when present), and `pytest` / `unittest`.
2. **CycloneDX 1.5 SBOM (`sbom.cdx.json`)**:
   - Generated deterministically across Go (`go.mod`), Java (`pom.xml`, `build.gradle*`), and Python (`requirements*.txt`, `pyproject.toml`) via `cmd/pnc-reusable-ci sbom` and published as a workflow artifact.
3. **OCI Container Image via Short-Lived OIDC (`id-token: write`)**:
   - Validates non-root `USER` and pinned base images (`cmd/pnc-reusable-ci verify-container`) before building `ghcr.io/<owner>/<repo>:<sha>`.
   - Cloud/registry federation uses GitHub OIDC (`aws-actions/configure-aws-credentials` `role-to-assume` and `id-token: write`); `cmd/pnc-reusable-ci verify-caller` rejects long-lived static secret keys (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `GCP_SA_KEY`, `AZURE_CREDENTIALS`, `DOCKER_PASSWORD`, `REGISTRY_TOKEN`, `GHCR_PAT`) fail-closed.
4. **Strict `M-02` Packaging Gate**:
   - Runs `pnc-packaging check packaging/components.csv --strict`, `pnc-packaging deps`, and `tools/packaging_check.py --strict` (when present in a calling repo) before compiling or publishing artifacts.

## Consumer Rollout (`EV_PnC_Consent_infra` & All Service Repositories)

- Ready-to-sync `EV_PnC_Consent_infra` caller workflow: [`consumers/EV_PnC_Consent_infra/ci.yml`](consumers/EV_PnC_Consent_infra/ci.yml) (invokes `go vet`, `go test -race`, `go run ./cmd/consent-infra-check`, CycloneDX SBOM, and strict packaging check).
- Roll out idempotently across `EV_PnC_Consent_infra` and all service repositories in `packaging/components.csv`:

```bash
INFRA_REF=$(git rev-parse HEAD) scripts/sync-reusable-ci-prs.sh --all-services
```
