@UC-PLT-17 @PLT-FS-07 @PLT-F19 @PLT-9
Feature: Walking Skeleton and CI Guardrails for EV_PNC_infra-modules
  As the platform squad
  I want a protected main branch ruleset, PR CI running lint/tests/secrets/smoke, updated README, and DORA lead-time and deployment-frequency tracking
  So that EV_PNC_infra-modules has a safe, observable walking skeleton from the first merge

  @UC-PLT-17 @PLT-FS-07 @PLT-F19 @p0 @ruleset
  Scenario: Main branch is protected with a single-committer ruleset
    Given "governance/main-branch-ruleset.json"
    When the ruleset is validated
    Then it targets "refs/heads/main", enforces pull_request, blocks force-push/deletion, and restricts merges to the CI/CD agent

  @UC-PLT-17 @PLT-FS-07 @PLT-F19 @p0 @ci
  Scenario: PR CI runs lint, tests, secrets scan, and smoke test on every pull request
    Given "governance/workflows/pr-walking-skeleton.yml"
    When the workflow is validated
    Then it triggers on pull_request and runs go vet, go test -race, gitleaks, and scripts/smoke-test.sh

  @UC-PLT-17 @PLT-FS-07 @PLT-F19 @p0 @readme
  Scenario: README documents owning squad, how to run, and how to test
    Given "README.md"
    When the documentation is validated
    Then it names "platform squad" as the owning squad and includes How to Run and How to Test sections

  @UC-PLT-17 @PLT-FS-07 @PLT-F19 @p0 @dora
  Scenario: Lead time and deployment frequency are computed from merge timestamps
    Given a list of merge events with commit_at and merged_at timestamps
    When ComputeDORA runs
    Then it records lead_time_seconds and deployment_frequency_per_day accurately
