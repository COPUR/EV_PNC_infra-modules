@PLT-65 @INFM-07 @X-10 @UC-PLT-11 @PLT-FS-06 @PLT-F91 @UC-PLT-BACKLOG @PLT-FS-BACKLOG @PLT-F-65
Feature: Strimzi MirrorMaker 2 Cross-DC Replication Module Gated on National-Scale Throughput Baseline (INFM-07)
  In order to replicate critical EV PnC and Consent Kafka 4.x KRaft topics across tr-istanbul-1 and tr-ankara-1 without data loss, replication loops, or premature cross-DC overhead
  As the PLT Platform DevOps owner
  I want a reusable Strimzi MirrorMaker 2 Terraform module, Helm library template, and Go 1.27 validator CLI enforcing the X-10 throughput baseline gate, KRaft RF=3 durability triad, mTLS TLSv1.3 transport, and loop-free DefaultReplicationPolicy

  Background:
    Given the reusable Strimzi MirrorMaker 2 Terraform module at "terraform/modules/kafka-strimzi-mirrormaker2"
    And the shared Helm library MirrorMaker 2 template at "helm/library/ev-pnc-common/templates/_kafka_mirrormaker2.tpl"
    And the canonical cross-DC replication profile at "observability/infm-07-mirrormaker2-cross-dc.json"
    And the workflow verification pattern "/plt/kafka-kraft-durability/evpnc-platform-infra/mvp-1/mirrormaker2-cross-dc/v01/deploy-mirrormaker2-module"

  @happy @strimzi-mm2 @x10-gate @kraft-durability
  Scenario: Strimzi MirrorMaker 2 module validates post-X-10 cross-DC replication with KRaft RF=3 durability, mTLS, and loop prevention
    When "pnc-mirrormaker2" validates the canonical cross-DC replication profile, Terraform module, and Helm template
    Then the X-10 national-scale throughput baseline gate is verified ("x10_baseline_validated" true with positive measured msg/sec and P99 within ceiling)
    And source ("tr-istanbul-1") and target ("tr-ankara-1") clusters are distinct, enforce "TLSv1.3" mTLS client authentication, and size internal Connect/checkpoint/heartbeat topics at "replication_factor=3" and "min.insync.replicas=2"
    And "MirrorSourceConnector", "MirrorCheckpointConnector", and "MirrorHeartbeatConnector" use "org.apache.kafka.connect.mirror.DefaultReplicationPolicy" with "sync.group.offsets.enabled" true and explicit allowlisted EV PnC topics (excluding internal topics and DLT loops)

  @negative @fail-closed
  Scenario: Unvalidated X-10 throughput baseline, same-DC loop, RF below 3, wildcard topic mirroring, plaintext transport, or missing cost tags fails closed
    Given a MirrorMaker 2 profile or module fixture where "x10_baseline_validated" is false, source and target DCs are identical, internal topic replication factor is below 3, topic allowlist uses ".*", mTLS is disabled, or mandatory cost tags are missing
    When "pnc-mirrormaker2" evaluates the configuration
    Then validation fails closed with explicit ERROR diagnostics and non-zero exit code

  @idempotency
  Scenario: Rendering and validating the Strimzi KafkaMirrorMaker2 manifest is deterministic and side-effect free
    When "RenderKafkaMirrorMaker2YAML" and "pnc-mirrormaker2" run repeatedly on the canonical profile and repository root
    Then every run exits 0 with byte-identical YAML output and zero file mutations
