// Package mirrormaker2 validates and renders the INFM-07 / PLT-65 Strimzi
// KafkaMirrorMaker2 cross-DC replication module gated on X-10 national-scale
// throughput baseline validation, KRaft RF=3 durability triad, TLSv1.3 mTLS,
// and loop-free DefaultReplicationPolicy.
package mirrormaker2

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const DefaultReplicationPolicyClass = "org.apache.kafka.connect.mirror.DefaultReplicationPolicy"

var mandatoryTags = []string{"project", "component", "env", "owner"}

// X10BaselineGate captures the prerequisite X-10 national-scale load baseline.
type X10BaselineGate struct {
	Validated                  bool `json:"validated"`
	NationalThroughputMsgPerS  int  `json:"national_throughput_msg_per_s"`
	MeasuredReplicationP99Ms   int  `json:"measured_replication_p99_ms"`
	MaxAllowedReplicationP99Ms int  `json:"max_allowed_replication_p99_ms"`
}

// ClusterEndpoint defines a source or target KRaft Kafka cluster for MM2.
type ClusterEndpoint struct {
	Alias            string `json:"alias"`
	Region           string `json:"region"`
	BootstrapServers string `json:"bootstrap_servers"`
	TLSProtocol      string `json:"tls_protocol"`
	MTLSRequired     bool   `json:"mtls_required"`
	CASecretName     string `json:"ca_secret_name"`
	MTLSSecretName   string `json:"mtls_secret_name"`
}

// DurabilityConfig enforces the Kafka 4.x KRaft durability triad on MM2 topics.
type DurabilityConfig struct {
	KafkaMode             string `json:"kafka_mode"`
	ReplicationFactor     int    `json:"replication_factor"`
	MinInsyncReplicas     int    `json:"min_insync_replicas"`
	UncleanLeaderElection bool   `json:"unclean_leader_election"`
	ProducerAcks          string `json:"producer_acks"`
	IdempotentProducer    bool   `json:"idempotent_producer"`
	CompressionType       string `json:"compression_type"`
}

// ReplicationPolicyConfig controls loop prevention, offset sync, and topic selection.
type ReplicationPolicyConfig struct {
	PolicyClass               string   `json:"policy_class"`
	SyncGroupOffsetsEnabled   bool     `json:"sync_group_offsets_enabled"`
	SyncGroupOffsetsIntervalS int      `json:"sync_group_offsets_interval_s"`
	SyncTopicACLsEnabled      bool     `json:"sync_topic_acls_enabled"`
	TopicsAllowlist           []string `json:"topics_allowlist"`
	TopicsExcludePatterns     []string `json:"topics_exclude_patterns"`
}

// Profile represents the complete INFM-07 cross-DC MirrorMaker 2 configuration.
type Profile struct {
	CardID              string                  `json:"card_id"`
	BacklogID           string                  `json:"backlog_id"`
	PrerequisiteControl string                  `json:"prerequisite_control"`
	UseCaseID           string                  `json:"use_case_id"`
	FeatureID           string                  `json:"feature_id"`
	WorkflowID          string                  `json:"workflow_id"`
	Name                string                  `json:"name"`
	KafkaVersion        string                  `json:"kafka_version"`
	StrimziAPIVersion   string                  `json:"strimzi_api_version"`
	Replicas            int                     `json:"replicas"`
	TasksMax            int                     `json:"tasks_max"`
	X10Baseline         X10BaselineGate         `json:"x10_baseline"`
	SourceCluster       ClusterEndpoint         `json:"source_cluster"`
	TargetCluster       ClusterEndpoint         `json:"target_cluster"`
	Durability          DurabilityConfig        `json:"durability"`
	Replication         ReplicationPolicyConfig `json:"replication"`
	Tags                map[string]string       `json:"tags"`
}

// LoadProfile strictly decodes the INFM-07 JSON profile.
func LoadProfile(path string) (Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Profile{}, fmt.Errorf("read MM2 profile %s: %w", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var prof Profile
	if err := dec.Decode(&prof); err != nil {
		return Profile{}, fmt.Errorf("decode MM2 profile %s: %w", path, err)
	}
	return prof, nil
}

// ValidateProfile enforces X-10 gating, distinct DCs, TLSv1.3 mTLS, RF>=3, and loop-free replication.
func ValidateProfile(prof Profile) error {
	if prof.CardID != "PLT-65" || prof.BacklogID != "INFM-07" || prof.PrerequisiteControl != "X-10" ||
		prof.UseCaseID != "UC-PLT-11" || prof.FeatureID != "PLT-F91" {
		return fmt.Errorf("invalid INFM-07 traceability metadata: card=%q backlog=%q prereq=%q uc=%q feat=%q",
			prof.CardID, prof.BacklogID, prof.PrerequisiteControl, prof.UseCaseID, prof.FeatureID)
	}
	if prof.Name == "" || prof.StrimziAPIVersion != "kafka.strimzi.io/v1beta2" || prof.Replicas < 2 || prof.TasksMax < 1 {
		return fmt.Errorf("invalid Strimzi KafkaMirrorMaker2 runtime parameters (name=%q api=%q replicas=%d tasks=%d)",
			prof.Name, prof.StrimziAPIVersion, prof.Replicas, prof.TasksMax)
	}
	if !strings.HasPrefix(prof.WorkflowID, "/plt/kafka-kraft-durability/") {
		return fmt.Errorf("invalid workflow_id %q", prof.WorkflowID)
	}

	// Gate 1: X-10 national-scale throughput baseline must be validated before MM2 deployment.
	if !prof.X10Baseline.Validated || prof.X10Baseline.NationalThroughputMsgPerS < 200 {
		return fmt.Errorf("INFM-07 blocked: X-10 national-scale throughput baseline must be validated (>=200 msg/s)")
	}
	if prof.X10Baseline.MeasuredReplicationP99Ms <= 0 ||
		prof.X10Baseline.MaxAllowedReplicationP99Ms <= 0 ||
		prof.X10Baseline.MeasuredReplicationP99Ms > prof.X10Baseline.MaxAllowedReplicationP99Ms {
		return fmt.Errorf("X-10 replication P99 (%d ms) exceeds ceiling (%d ms)",
			prof.X10Baseline.MeasuredReplicationP99Ms, prof.X10Baseline.MaxAllowedReplicationP99Ms)
	}

	// Gate 2: Distinct source/target clusters and regions + TLSv1.3 mTLS on both ends.
	srcC, dstC := prof.SourceCluster, prof.TargetCluster
	if srcC.Alias == "" || dstC.Alias == "" || srcC.Alias == dstC.Alias ||
		srcC.Region == "" || dstC.Region == "" || srcC.Region == dstC.Region ||
		srcC.BootstrapServers == "" || dstC.BootstrapServers == "" || srcC.BootstrapServers == dstC.BootstrapServers {
		return fmt.Errorf("source and target clusters must have distinct non-empty aliases, regions, and bootstrap servers")
	}
	for _, endp := range []ClusterEndpoint{srcC, dstC} {
		if !endp.MTLSRequired || endp.TLSProtocol != "TLSv1.3" || endp.CASecretName == "" || endp.MTLSSecretName == "" {
			return fmt.Errorf("cluster %s must enforce TLSv1.3 mTLS with CA and client certificate secrets", endp.Alias)
		}
	}

	// Gate 3: KRaft 4.x durability triad (RF >= 3, min.insync.replicas >= 2, unclean election false, acks=all, idempotence).
	dur := prof.Durability
	if dur.KafkaMode != "KRaft-4.x" || dur.ReplicationFactor < 3 || dur.MinInsyncReplicas < 2 ||
		dur.UncleanLeaderElection || dur.ProducerAcks != "all" || !dur.IdempotentProducer {
		return fmt.Errorf("durability triad violation: mode=%q rf=%d minISR=%d unclean=%t acks=%q idemp=%t",
			dur.KafkaMode, dur.ReplicationFactor, dur.MinInsyncReplicas, dur.UncleanLeaderElection, dur.ProducerAcks, dur.IdempotentProducer)
	}

	// Gate 4: Loop-free DefaultReplicationPolicy, group offset sync, and explicit non-wildcard topics.
	rep := prof.Replication
	if rep.PolicyClass != DefaultReplicationPolicyClass {
		return fmt.Errorf("replication.policy_class must be %s to prevent active/DR cycles, got %q",
			DefaultReplicationPolicyClass, rep.PolicyClass)
	}
	if !rep.SyncGroupOffsetsEnabled || rep.SyncGroupOffsetsIntervalS <= 0 || rep.SyncTopicACLsEnabled {
		return fmt.Errorf("replication must enable consumer group offset sync (>0s) and keep automatic ACL sync disabled")
	}
	if len(rep.TopicsAllowlist) == 0 {
		return fmt.Errorf("topics_allowlist must not be empty")
	}
	for _, topic := range rep.TopicsAllowlist {
		trimmed := strings.TrimSpace(topic)
		if trimmed == "" || trimmed == ".*" || strings.Contains(trimmed, "*") || strings.HasSuffix(trimmed, ".dlt") {
			return fmt.Errorf("forbidden wildcard or DLT topic in topics_allowlist: %q", topic)
		}
	}

	// Gate 5: Mandatory cost-governance tags.
	for _, tagKey := range mandatoryTags {
		if strings.TrimSpace(prof.Tags[tagKey]) == "" {
			return fmt.Errorf("missing mandatory cost tag %q", tagKey)
		}
	}

	return nil
}

// ValidateModuleArtifacts verifies that the reusable Terraform module and Helm template exist and enforce guardrails.
func ValidateModuleArtifacts(root string) error {
	tfDir := filepath.Join(root, "terraform", "modules", "kafka-strimzi-mirrormaker2")
	for _, fname := range []string{"main.tf", "variables.tf", "outputs.tf"} {
		full := filepath.Join(tfDir, fname)
		raw, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("missing Terraform module file %s: %w", full, err)
		}
		if strings.Contains(string(raw), "0.0.0.0/0") {
			return fmt.Errorf("%s must not contain open CIDR 0.0.0.0/0", full)
		}
	}

	helmTpl := filepath.Join(root, "helm", "library", "ev-pnc-common", "templates", "_kafka_mirrormaker2.tpl")
	tplBytes, err := os.ReadFile(helmTpl)
	if err != nil {
		return fmt.Errorf("missing Helm library MirrorMaker 2 template %s: %w", helmTpl, err)
	}
	tplText := string(tplBytes)
	for _, marker := range []string{
		"kind: KafkaMirrorMaker2",
		DefaultReplicationPolicyClass,
		"runAsNonRoot: true",
		"checkpoints.topic.replication.factor: 3",
		"heartbeats.topic.replication.factor: 3",
	} {
		if !strings.Contains(tplText, marker) {
			return fmt.Errorf("Helm template _kafka_mirrormaker2.tpl missing required marker %q", marker)
		}
	}
	return nil
}

// RenderKafkaMirrorMaker2YAML deterministically renders a Strimzi KafkaMirrorMaker2 CR from a validated Profile.
func RenderKafkaMirrorMaker2YAML(prof Profile) (string, error) {
	if err := ValidateProfile(prof); err != nil {
		return "", err
	}
	topicsPattern := strings.Join(prof.Replication.TopicsAllowlist, "|")
	var b strings.Builder
	fmt.Fprintf(&b, "apiVersion: %s\n", prof.StrimziAPIVersion)
	b.WriteString("kind: KafkaMirrorMaker2\n")
	b.WriteString("metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", prof.Name)
	b.WriteString("  labels:\n")
	fmt.Fprintf(&b, "    project: %s\n", prof.Tags["project"])
	fmt.Fprintf(&b, "    component: %s\n", prof.Tags["component"])
	fmt.Fprintf(&b, "    env: %s\n", prof.Tags["env"])
	fmt.Fprintf(&b, "    owner: %s\n", prof.Tags["owner"])
	b.WriteString("spec:\n")
	fmt.Fprintf(&b, "  version: %s\n", prof.KafkaVersion)
	fmt.Fprintf(&b, "  replicas: %d\n", prof.Replicas)
	fmt.Fprintf(&b, "  connectCluster: %s\n", prof.TargetCluster.Alias)
	b.WriteString("  clusters:\n")
	for _, cl := range []ClusterEndpoint{prof.SourceCluster, prof.TargetCluster} {
		fmt.Fprintf(&b, "    - alias: %s\n", cl.Alias)
		fmt.Fprintf(&b, "      bootstrapServers: %s\n", cl.BootstrapServers)
		b.WriteString("      authentication:\n")
		b.WriteString("        type: tls\n")
		b.WriteString("        certificateAndKey:\n")
		fmt.Fprintf(&b, "          secretName: %s\n", cl.MTLSSecretName)
		b.WriteString("          certificate: user.crt\n")
		b.WriteString("          key: user.key\n")
		b.WriteString("      config:\n")
		fmt.Fprintf(&b, "        ssl.protocol: %s\n", cl.TLSProtocol)
		if cl.Alias == prof.TargetCluster.Alias {
			fmt.Fprintf(&b, "        config.storage.replication.factor: %d\n", prof.Durability.ReplicationFactor)
			fmt.Fprintf(&b, "        offsets.storage.replication.factor: %d\n", prof.Durability.ReplicationFactor)
			fmt.Fprintf(&b, "        status.storage.replication.factor: %d\n", prof.Durability.ReplicationFactor)
			fmt.Fprintf(&b, "        min.insync.replicas: %d\n", prof.Durability.MinInsyncReplicas)
			fmt.Fprintf(&b, "        unclean.leader.election.enable: %t\n", prof.Durability.UncleanLeaderElection)
		}
	}
	b.WriteString("  mirrors:\n")
	fmt.Fprintf(&b, "    - sourceCluster: %s\n", prof.SourceCluster.Alias)
	fmt.Fprintf(&b, "      targetCluster: %s\n", prof.TargetCluster.Alias)
	b.WriteString("      sourceConnector:\n")
	fmt.Fprintf(&b, "        tasksMax: %d\n", prof.TasksMax)
	b.WriteString("        config:\n")
	fmt.Fprintf(&b, "          replication.factor: %d\n", prof.Durability.ReplicationFactor)
	fmt.Fprintf(&b, "          min.insync.replicas: %d\n", prof.Durability.MinInsyncReplicas)
	fmt.Fprintf(&b, "          offset-syncs.topic.replication.factor: %d\n", prof.Durability.ReplicationFactor)
	fmt.Fprintf(&b, "          replication.policy.class: %s\n", prof.Replication.PolicyClass)
	fmt.Fprintf(&b, "          sync.topic.acls.enabled: %t\n", prof.Replication.SyncTopicACLsEnabled)
	fmt.Fprintf(&b, "          producer.override.acks: %s\n", prof.Durability.ProducerAcks)
	fmt.Fprintf(&b, "          producer.override.enable.idempotence: %t\n", prof.Durability.IdempotentProducer)
	fmt.Fprintf(&b, "          producer.override.compression.type: %s\n", prof.Durability.CompressionType)
	b.WriteString("      heartbeatConnector:\n")
	b.WriteString("        config:\n")
	fmt.Fprintf(&b, "          heartbeats.topic.replication.factor: %d\n", prof.Durability.ReplicationFactor)
	b.WriteString("      checkpointConnector:\n")
	b.WriteString("        config:\n")
	fmt.Fprintf(&b, "          checkpoints.topic.replication.factor: %d\n", prof.Durability.ReplicationFactor)
	fmt.Fprintf(&b, "          sync.group.offsets.enabled: %t\n", prof.Replication.SyncGroupOffsetsEnabled)
	fmt.Fprintf(&b, "          sync.group.offsets.interval.seconds: %d\n", prof.Replication.SyncGroupOffsetsIntervalS)
	fmt.Fprintf(&b, "          replication.policy.class: %s\n", prof.Replication.PolicyClass)
	fmt.Fprintf(&b, "      topicsPattern: %q\n", topicsPattern)
	return b.String(), nil
}
