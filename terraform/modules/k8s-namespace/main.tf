terraform {
  required_version = ">= 1.6.0"
}

locals {
  standard_labels = merge(var.tags, {
    "app.kubernetes.io/managed-by" = "terraform"
    "pod-security.kubernetes.io/enforce" = "restricted"
  })
}

resource "terraform_data" "namespace_spec" {
  input = {
    name               = var.namespace_name
    labels             = local.standard_labels
    cpu_limit_quota    = var.cpu_limit_quota
    memory_limit_quota = var.memory_limit_quota
    default_deny_netpol = true
  }
}
