terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "strimzi_kraft_topics" {
  input = {
    cluster_name                = var.cluster_name
    kafka_mode                  = "KRaft-4.x"
    replication_factor          = 3
    min_insync_replicas         = 2
    unclean_leader_election     = false
    auto_create_topics          = false
    mtls_client_auth            = true
    topics                      = var.topics
    tags                        = var.tags
  }
}
