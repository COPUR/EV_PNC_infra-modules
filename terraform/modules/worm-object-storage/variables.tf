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

variable "bucket_name" {
  type = string
}
variable "kms_key_ref" {
  type = string
}
variable "retention_days" {
  type    = number
  default = 400
  validation {
    condition     = var.retention_days >= 395
    error_message = "WORM retention must be at least 395 days (13 months) for KVKK audit evidence."
  }
}
variable "lock_mode" {
  type    = string
  default = "COMPLIANCE"
  validation {
    condition     = contains(["COMPLIANCE", "GOVERNANCE"], var.lock_mode)
    error_message = "lock_mode must be COMPLIANCE or GOVERNANCE."
  }
}
