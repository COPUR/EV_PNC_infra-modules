terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "postgres_ha" {
  input = {
    instance_name         = var.instance_name
    engine_version        = "17"
    ha_mode               = "sync-standby"
    standby_region        = var.standby_region
    kms_key_ref           = var.kms_key_ref
    tls_required          = true
    pitr_enabled          = true
    backup_retention_days = var.backup_retention_days
    tags                  = var.tags
  }
}
