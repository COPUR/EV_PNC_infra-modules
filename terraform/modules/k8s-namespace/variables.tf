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

variable "namespace_name" {
  type        = string
  description = "Kubernetes namespace name."
}
variable "cpu_limit_quota" {
  type        = string
  default     = "16"
}
variable "memory_limit_quota" {
  type        = string
  default     = "32Gi"
}
