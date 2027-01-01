# Golden-Path Spring Boot Service Template (`X-05` / `PLT-3`)

Reusable Spring Boot 4 / Java 25 golden-path microservice template for `EV_PNC_*` domain services.

## Included Golden-Path Capabilities

1. **Spring Modulith Transactional Outbox (`EventPublicationRegistry`)**:
   - Domain events annotated with `@Externalized` are published inside `@Transactional` via `ApplicationEventPublisher`, persisted in the Flyway-managed `event_publication` table, and externalized to Kafka with automatic restart republication.
2. **Idempotent Kafka Consumer (`UNIQUE (consumer_name, event_id)`)**:
   - Flyway migration `V1__init_outbox_and_idempotent_consumer.sql` creates `consumed_event_inbox` with `CONSTRAINT uq_consumed_event_consumer_event UNIQUE (consumer_name, event_id)`.
   - `IdempotentConsumerInbox` atomically claims `(consumer_name, event_id)` with `ON CONFLICT DO NOTHING` inside the listener transaction so duplicate deliveries are safely ignored.
3. **Per-Consumer-Group Dead-Letter Topic (`<topic>.<consumerGroup>.dlt`) + Reason Header + Alarm**:
   - `KafkaRetryAndDltConfig` applies exponential backoff and routes exhausted records to `<topic>.<consumerGroup>.dlt` with headers `x-dlt-reason` and `x-dlt-consumer-group`, increments Micrometer counter `evpnc.kafka.dlt.published.total`, logs `DLT_ALARM`, and ships `observability/dlt-alert-rules.yaml`.
4. **Fail-Closed `SecurityFilterChain` Ending in `denyAll()` + Three-Way Security Test**:
   - `SecurityChainConfig` permits only `/actuator/health/liveness` and `/actuator/health/readiness`, guards `/api/v1/**` by required scope, and terminates in `.anyRequest().denyAll()`.
   - `SecurityThreeWayTest` verifies `401 Unauthorized` (unauthenticated), `403 Forbidden` (wrong scope or unmapped route), and `202 Accepted` (authorized).
5. **Probes, OpenTelemetry Tracing, Twelve-Factor Config, and Testcontainers Kafka Sample Test**:
   - Separate Kubernetes liveness/readiness probes and OTLP tracing configured via environment variables in `application.yml`.
   - `KafkaOutboxIdempotencyAndDltIntegrationTest` exercises Modulith outbox publishing, duplicate suppression, and DLT routing with `@Testcontainers` (`KafkaContainer` + `PostgreSQLContainer`).

## Generating a New Service

```bash
bash templates/spring-service/generate.sh \
  --output-dir ../EV_PNC_tariff \
  --service-name ocpi-tariff-worker \
  --package-name com.evpnc.tariff \
  --consumer-group tariff-worker-cg \
  --template-version 1.0.0
```

## Opening Template-Update Pull Requests on Generated Repositories

```bash
TEMPLATE_VERSION=1.1.0 bash scripts/sync-spring-template-prs.sh COPUR/EV_PNC_tariff
```

Set `DRY_RUN=1` to preview all template diffs without pushing branches or opening pull requests.
