variable "tags" {
  description = "Mandatory cost-governance tags across EV_PNC and EV_PnC_Consent workloads."
  type        = map(string)
  validation {
    condition = alltrue([
      for k in ["project", "component", "env", "owner"] :
      contains(keys(var.tags), k) && length(trimspace(var.tags[k])) > 0
    ])
    error_message = "tags must include non-empty project, component, env, and owner keys."
  }
}

variable "instance_name" {
  type = string
}
variable "kms_key_ref" {
  type        = string
  description = "KMS/HSM key identifier for encryption at rest."
}
variable "backup_retention_days" {
  type    = number
  default = 14
  validation {
    condition     = var.backup_retention_days >= 7
    error_message = "backup_retention_days must be at least 7 days."
  }
}
variable "standby_region" {
  type        = string
  description = "Secondary Turkiye DC/zone for HA/DR replication."
}
