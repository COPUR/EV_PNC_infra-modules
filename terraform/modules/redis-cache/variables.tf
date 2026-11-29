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

variable "cluster_name" {
  type = string
}
variable "auth_secret_ref" {
  type        = string
  description = "Vault/SecretManager reference for AUTH password (never plaintext)."
}
variable "replica_count" {
  type    = number
  default = 2
}
