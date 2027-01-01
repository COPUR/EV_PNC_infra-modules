terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "strimzi_mirrormaker2_cross_dc" {
  input = {
    name                              = var.name
    kafka_mode                        = "KRaft-4.x"
    strimzi_api_version               = "kafka.strimzi.io/v1beta2"
    x10_baseline_validated            = var.x10_baseline_validated
    x10_national_throughput_msg_per_s = var.x10_national_throughput_msg_per_s
    source_cluster_alias              = var.source_cluster_alias
    source_region                     = var.source_region
    source_bootstrap_servers          = var.source_bootstrap_servers
    target_cluster_alias              = var.target_cluster_alias
    target_region                     = var.target_region
    target_bootstrap_servers          = var.target_bootstrap_servers
    tls_protocol                      = "TLSv1.3"
    mtls_client_auth                  = true
    replication_factor                = 3
    min_insync_replicas               = 2
    unclean_leader_election           = false
    replication_policy_class          = "org.apache.kafka.connect.mirror.DefaultReplicationPolicy"
    sync_group_offsets_enabled        = true
    sync_topic_acls_enabled           = false
    topics_allowlist                  = var.topics_allowlist
    replicas                          = var.replicas
    tags                              = var.tags
  }
}
