@PLT-752 @UC-PLT-752 @PLT-FS-752 @PLT-F-752
Feature: Fix review verdict failure on EV_PNC_infra-modules PR #33 (least-privilege CI reviewer)

  Scenario: Least-privilege caller passes review verdict
    Given a caller invokes the shared CI reviewer without actions:write
    When the review workflow runs
    Then review / verdict succeeds and all auditor tests pass
    And no write permission escalation occurs

  Scenario: INFRA-BLOCKED remains fail-closed
    Given an infrastructure blocker condition is triggered
    When the reviewer evaluates the PR
    Then the verdict fails closed with INFRA-BLOCKED
    And no bypass is allowed

  Scenario: PR #33 updated in place
    Given PR #33 is already open
    When the fix is pushed to feat/plt-198-reviewer-least-privilege
    Then all checks on PR #33 turn green
    And no duplicate PR is created
