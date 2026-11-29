terraform {
  required_version = ">= 1.6.0"
}

resource "terraform_data" "worm_bucket" {
  input = {
    bucket_name          = var.bucket_name
    object_lock_enabled  = true
    lock_mode            = var.lock_mode
    retention_days       = var.retention_days
    kms_key_ref          = var.kms_key_ref
    block_public_access  = true
    versioning_enabled   = true
    tags                 = var.tags
  }
}
