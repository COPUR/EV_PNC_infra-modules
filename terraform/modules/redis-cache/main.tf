terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "redis_cache" {
  input = {
    cluster_name       = var.cluster_name
    engine             = "valkey-8"
    tls_in_transit     = true
    encryption_at_rest = true
    auth_secret_ref    = var.auth_secret_ref
    replica_count      = var.replica_count
    tags               = var.tags
  }
}
