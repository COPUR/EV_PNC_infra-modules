@PLT-32 @P1-01 @UC-PLT-33 @PLT-FS-07 @PLT-F41
Feature: Reusable multi-language CI workflows with OIDC and strict M-02 packaging gate (UC-PLT-33)
  As the platform DevOps owner of EV_PNC_infra-modules
  I want one governed reusable CI workflow and rollout sync tool for Java, Go, and Python repositories
  So that every service repository and EV_PnC_Consent_infra enforce lint, build, race/unit tests, CycloneDX SBOMs, non-root container builds, OIDC-only credentials, and strict packaging checks

  @happy @uc-plt-33
  Scenario: Multi-language reusable CI workflow enforces strict packaging, lint, build, test, SBOM, and OIDC container build
    Given ".github/workflows/reusable-service-ci.yml" and CLI "cmd/pnc-reusable-ci"
    When Java, Go, and Python repositories are verified and their CycloneDX 1.5 SBOMs are generated
    Then strict packaging ("packaging_check.py --strict" / "pnc-packaging check packaging/components.csv --strict"), lint, test, SBOM components, and non-root container checks all succeed

  @negative @oidc-only
  Scenario: Long-lived static credentials, unpinned workflow refs, or root containers fail closed
    Given a consumer workflow referencing static cloud or registry keys or an unpinned workflow tag
    When "pnc-reusable-ci verify-caller" or "verify-container" executes
    Then verification fails closed with an explicit error and writes no partial artifacts

  @idempotency @consent-infra
  Scenario: Syncing EV_PnC_Consent_infra and service repositories twice produces zero duplicate changes
    Given a rendered consumer workflow for "EV_PnC_Consent_infra" pinned to a 40-character infra-modules SHA
    When "SyncConsumerDir" runs a second time with the identical configuration
    Then Changed is false and no duplicate file write or pull request occurs
