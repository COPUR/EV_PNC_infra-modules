# EV PnC context repository CI

These workflows implement [ADR-0026](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/adr/0026-context-per-repository-standard.md). Use the [repository template checklist](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/templates/context-repo-checklist.md) when creating a repository.

Every EV PnC repository can call these reusable workflows from this public repository:

- `.github/workflows/reusable-context-ci.yml` checks CODEOWNERS, the `VERSION` file, the Java 25 hexagonal layout and personal-data annotations, then runs the repository's tests.
- `.github/workflows/reusable-context-release.yml` verifies the same standard and publishes an independent release for a `v<VERSION>` tag.

Copy [templates/ci.yml](templates/ci.yml) to `.github/workflows/ci.yml` and [templates/release.yml](templates/release.yml) to `.github/workflows/release.yml`. Replace every `__INFRA_SHA__` with the same full commit SHA of `COPUR/EV_PNC_infra-modules`. Keep the existing audit, approval and review callers.

## Profiles

| Profile | Use |
|---|---|
| `service` (default) | Java 25 service or modular monolith. Requires `domain`, `application` (with `port` or `ports`) and `adapters` under `src/main/java`. |
| `contracts` | Shared or context-specific contracts. Builds with Gradle, Maven or Go when present. |
| `docs` | Documentation and infrastructure repositories. Runs tests when a supported build exists. |

An optional `contract-test-command` input runs consumer contract tests after the build. Set it only in the calling workflow, never from pull request content.

## Runners

Precedence: the caller's `runner` input, the caller's `CI_RUNNER` repository variable, the caller's `CI_RUNNER_LABELS` JSON array variable, then GitHub-hosted `ubuntu-latest`. Configure the variables on each calling repository as needed. No dedicated self-hosted runner is required.

## Personal data

Mark every schema field that carries personal data with `pii: true`. The checker reads JSON Schema, OpenAPI, AsyncAPI and Avro files under directories named `schemas`, `schema`, `openapi`, `asyncapi` and `contracts`, plus files ending in `.schema.json` or `.avsc`. In the `contracts` profile it also reads `protocols`, `kernel`, `events` and `avro`. It rejects a non-boolean `pii` value and rejects common personal-data field names that are not marked.

Run locally from a checkout of this repository:

```sh
go run ./cmd/pnc-context-check -root <repository> -profile service
```

Existing repositories keep their current workflows until they adopt this standard in a separate change.
