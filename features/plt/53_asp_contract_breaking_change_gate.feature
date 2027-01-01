@PLT-71 @EL-2.2 @UC-PLT-45 @PLT-FS-10 @PLT-F53 @UC-PLT-BACKLOG @PLT-FS-BACKLOG @PLT-F-71
Feature: Api-Souq-Plus Contract Validation and Breaking-Change CI Gate (EL-2.2)
  In order to prevent breaking API/event/MCP contract changes, enforce public/partner contract presence, normalize Swagger 2.0/OpenAPI 3.0 to OpenAPI 3.1, keep README exposed-services sections synced with api-manifest.yaml, and emit SARIF diagnostics
  As the PLT Platform DevOps and CI/CD owner
  I want a pure-Go contract validator CLI (pnc-contract-gate) and reusable workflow (ci-api-contract-gate.yml) in EV_PNC_infra-modules

  Background:
    Given the reusable contract gate workflow at ".github/workflows/ci-api-contract-gate.yml"
    And the pure-Go contract validator package "internal/contractgate" and CLI "cmd/pnc-contract-gate"
    And the workflow verification pattern "/plt/asp-contract-ci-gate/api-souq-plus-registry/mvp-1/contract-validator-workflow/v01/validate-api-contracts"

  @happy @openapi-normalization @breaking-diff @sarif
  Scenario: Manifest validation, Swagger 2.0 to OpenAPI 3.1 conversion, additive OpenAPI/Avro/AsyncAPI/MCP diffs, README sync, and SARIF 2.1.0 output succeed
    When "pnc-contract-gate" validates a compliant "api-manifest.yaml", discovers conventional Swagger 2.0 or OpenAPI 3.x specs, normalizes them to OpenAPI "3.1.0", compares additive changes against baseline specs, verifies README Sections 2 and 3, and writes SARIF output
    Then validation passes with exit code 0, normalized OpenAPI version "3.1.0", 0 breaking findings, and valid SARIF 2.1.0 output
    And break-glass major version bump (".v2" / SemVer major) or explicit ADR override permits intentional major contract evolution

  @negative @fail-closed
  Scenario: Public/partner service without contract, breaking OpenAPI/Avro/AsyncAPI/MCP mutations, failed Swagger conversion, or out-of-sync README fails closed
    Given a mutated manifest or contract fixture where a public/partner service lacks a contract or gateway policy, an OpenAPI path/operation is deleted or adds a required parameter, an Avro field is added without a default (violating BACKWARD_TRANSITIVE), an AsyncAPI message drops CloudEvents headers or violates topic naming, an MCP tool is removed or adds a required argument or narrows a type or drops an enum value, Swagger conversion fails, or README Sections 2/3 drift from the manifest
    When "pnc-contract-gate" evaluates the inputs
    Then validation fails closed with non-zero exit code, explicit SARIF error results, and zero partial approval

  @idempotency
  Scenario: Re-running OpenAPI 3.1 normalization, README section generation, contract diffs, and SARIF rendering is deterministic and side-effect free
    When "pnc-contract-gate" runs repeatedly on identical manifest, baseline, candidate, and README inputs
    Then every run produces byte-identical normalized OpenAPI 3.1 JSON, README sections, SARIF 2.1.0 output, and exit codes
