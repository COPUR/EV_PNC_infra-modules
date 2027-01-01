@PLT-32 @P1-01 @UC-PLT-BACKLOG @PLT-FS-BACKLOG @PLT-F-32 @UC-PLT-33 @PLT-FS-07 @PLT-F41 @kaneo-backlog
Feature: Reusable multi-language CI workflows with OIDC authentication, CycloneDX SBOM, container build, and strict packaging gate
  As the platform DevOps owner of EV_PNC_infra-modules
  I want a SHA-pinned reusable CI workflow supporting Java, Go, and Python service and infrastructure repositories
  So that every consuming repository including EV_PnC_Consent_infra runs build, test, lint, CycloneDX SBOM generation, container image build, and strict M-02 packaging checks via short-lived OIDC tokens with zero long-lived secret keys

  @happy @multi-language @sbom @container @packaging
  Scenario: Reusable CI workflow builds, tests, lints, generates CycloneDX SBOMs, builds container images, and runs strict packaging checks for Java, Go, and Python
    Given the reusable workflow ".github/workflows/reusable-service-ci.yml" in EV_PNC_infra-modules
    When the workflow contract and CycloneDX SBOM generator are evaluated against Java, Go, and Python project layouts
    Then all third-party GitHub Actions are pinned to 40-character commit SHAs and runners parameterize via "inputs.runner || vars.CI_RUNNER || 'ubuntu-latest'"
    And the workflow executes strict M-02 packaging checks ("pnc-packaging check packaging/components.csv --strict" and "tools/packaging_check.py --strict") prior to build
    And the workflow executes language-specific lint, build, test, deterministic CycloneDX 1.5 SBOM generation, and non-root container image verification

  @oidc @zero-long-lived-keys @security
  Scenario: Secrets and registry authentication use OIDC token federation and reject long-lived static keys fail closed
    Given a consumer repository workflow calling "reusable-service-ci.yml"
    When caller workflow verification inspects permissions and secret references
    Then workflows using OIDC ("id-token: write") with 40-character SHA pinning pass verification
    And any caller workflow referencing long-lived static credentials ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "GCP_SA_KEY", "AZURE_CREDENTIALS", "DOCKER_PASSWORD", "REGISTRY_TOKEN", "GHCR_PAT") or unpinned refs fails closed

  @consumer @consent-infra @all-service-repos @idempotency
  Scenario: EV_PnC_Consent_infra and all component service repositories consume the reusable workflow idempotently
    Given the component repository catalog in "packaging/components.csv" and consumer repository "EV_PnC_Consent_infra"
    When caller workflows are rendered and synced for a 40-character EV_PNC_infra-modules commit SHA
    Then "EV_PnC_Consent_infra" and every service repository receive a valid OIDC-enabled caller workflow executing their verification checks
    And re-running caller sync or CycloneDX SBOM generation for the same commit SHA is idempotent with zero duplicate diffs or pull requests

  @negative @fail-closed
  Scenario: Invalid caller configuration, unpinned container base images, root container users, or violated workflow contracts fail closed
    Given an unpinned infra-modules ref, an unsupported language selector, an invalid OIDC role ARN, or a container file running as root or using ":latest"
    When reusable CI rendering or verification runs
    Then it fails closed with an explicit error and writes zero partial files
