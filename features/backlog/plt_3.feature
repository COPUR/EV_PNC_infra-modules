@PLT-3 @X-05 @UC-PLT-BACKLOG @PLT-FS-BACKLOG @PLT-F-3 @UC-PLT-13 @PLT-FS-06 @PLT-F15 @kaneo-backlog
Feature: Golden-path Spring Boot service template with Modulith outbox, idempotent consumer, per-group DLT, denyAll security chain, probes, tracing, and template-update PR sync
  As the platform squad owner of EV_PNC_infra-modules
  I want a reusable golden-path Spring Boot service template and automated template-update PR script
  So that every generated EV PnC microservice ships with transactional outbox publishing, unique (consumer, event_id) idempotency, per-group DLT reason headers and alarms, fail-closed denyAll security, probes, OTLP tracing, and governed template updates

  @outbox @idempotent-consumer @happy
  Scenario: Generated service publishes via Spring Modulith publication registry and consumes with unique (consumer_name, event_id) index
    Given the golden-path template at "templates/spring-service"
    When a service "ocpi-tariff-worker" with package "com.evpnc.tariff" and consumer group "tariff-worker-cg" is generated
    Then the generated project contains no unreplaced template placeholders and externalizes all runtime endpoints via Twelve-Factor environment variables
    And outbound domain events publish transactionally through Spring Modulith EventPublicationRegistry backed by the Flyway "event_publication" schema
    And inbound Kafka consumption enforces idempotency through the Flyway "consumed_event_inbox" table with a UNIQUE "(consumer_name, event_id)" constraint

  @dlt @observability @probes @tracing
  Scenario: Per-consumer-group DLT attaches reason header and triggers Micrometer alarm alongside readiness, liveness, and OTLP tracing
    Given a generated service from "templates/spring-service" for consumer group "tariff-worker-cg"
    When Kafka error handling and observability configurations are inspected
    Then exhausted retries publish to "<topic>.tariff-worker-cg.dlt" with header "x-dlt-reason" and increment alarm counter "evpnc.kafka.dlt.published.total"
    And separate Kubernetes liveness and readiness actuator probes and OpenTelemetry OTLP trace export are enabled

  @security @deny-all @three-way-test
  Scenario: SecurityFilterChain terminates in denyAll and ships with a three-way security test and Testcontainers Kafka integration test
    Given a generated service from "templates/spring-service"
    When the Spring Security configuration and test suite are validated
    Then the SecurityFilterChain permits only explicit health probe paths, guards "/api/v1/**" by authority, and ends in ".anyRequest().denyAll()"
    And the generated test suite includes a three-way security test verifying 401 unauthenticated, 403 unauthorized/unmapped, and 202 authorized responses
    And the generated test suite includes a Testcontainers Kafka and PostgreSQL integration test exercising outbox publication, duplicate event suppression, and DLT routing

  @template-sync @idempotency
  Scenario: Template-update script opens pull requests on generated repositories idempotently without duplicates
    Given a generated target repository tracking template metadata
    When "scripts/sync-spring-template-prs.sh" runs for template version "1.1.0"
    Then a template-update pull request targeting "main" is opened on branch "chore/spring-template-sync-v1.1.0"
    When the same sync operation runs again for version "1.1.0"
    Then no duplicate branch commit or duplicate pull request is created

  @negative @fail-closed
  Scenario: Invalid generator inputs or violated template security invariants fail closed with zero partial writes
    Given an invalid service name, invalid Java package identifier, or invalid repository slug
    When service generation or template-update PR sync is invoked
    Then the command fails closed with an explicit validation error and writes no partial files or pull requests
