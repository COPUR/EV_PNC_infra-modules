@PLT-41 @M-02 @UC-PLT-33 @PLT-FS-07 @PLT-F74 @UC-PLT-BACKLOG @PLT-FS-BACKLOG @PLT-F-41
Feature: CI Packaging Check and OCPI Model Change Rules (M-02)
  In order to keep cross-repository dependencies acyclic, stable, declared, and strictly versioned
  As the PLT Platform DevOps owner
  I want the reusable packaging workflow to run the strict component graph gate, verify that newly added cross-repo dependencies update components.csv, and enforce ADR + semver bumps for any ocpi-model change

  Background:
    Given the reusable packaging workflow at ".github/workflows/packaging-check.yml"
    And the canonical component dependency graph at "packaging/components.csv"
    And the workflow verification pattern "/plt/reusable-ci-workflows/repo-ci-guardrails/mvp-1/packaging-check-ci/v01/run-packaging-check"

  @happy @reusable-workflow @strict-packaging
  Scenario: Strict packaging gate runs in the reusable workflow and passes on the canonical component graph
    When the reusable workflow contract and "pnc-packaging check packaging/components.csv --strict" are verified
    Then the workflow executes the strict component graph check, the declared cross-repo dependency check, and the conditional OCPI model semver/ADR check
    And the canonical 33-component graph passes strict ADP cycle, SDP stability, and SAP distance (D' <= 0.5) thresholds

  @happy @negative @cross-repo-deps
  Scenario: A pull request that adds a cross-repo dependency must also update components.csv
    Given a caller repository pull request diff from "main" to "HEAD" that adds a new cross-repo dependency in a build manifest or generated Go sub-module
    When "pnc-packaging deps --base main --head HEAD" evaluates the caller repository against an un-updated "components.csv"
    Then the check fails closed reporting the undeclared cross-repo dependency
    When the pull request updates "components.csv" (or pins an auditor-ref whose "components.csv" declares the dependency without violating ADP/SDP/SAP)
    Then the check passes with zero undeclared dependencies

  @happy @negative @ocpi-model-rules
  Scenario: Changes to ocpi-model schema, spec pin, or generated model types require an ADR and a sufficient semver bump
    Given an "EV_PNC_ocpi-model" pull request diff from "main" to "HEAD" modifying "schema/", "tools/ocpi-spec-pin.json", or "generated/"
    When the pull request omits a sufficient semver bump, omits a CHANGELOG section naming "ADR-NNNN", or names an ADR missing from "EV_PNC_docs/docs/adr"
    Then "pnc-packaging model" fails closed with an explicit error for every violated rule
    When the pull request bumps the semver to match the structural change severity and cites an existing "ADR-NNNN" in "CHANGELOG.md"
    Then "pnc-packaging model" passes

  @idempotency
  Scenario: Re-running strict packaging, dependency diff, and model change rules is deterministic and side-effect free
    When "pnc-packaging" check, deps, model, and verify-workflow run repeatedly on the same inputs
    Then the exit codes and diagnostic outputs are identical across runs and zero files are mutated
